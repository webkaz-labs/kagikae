package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"

	"github.com/egoist/mygo/ui"
)

func quotaAuthFixture(t *testing.T, fields string) []byte {
	t.Helper()
	return []byte(strings.Replace(string(quotaFixture(t)), `"account":"main"`, `"account":"main"`+fields, 1))
}

func TestQuotaSavedCredentialContract(t *testing.T) {
	for _, tc := range []struct {
		name, fields, credential, deadline string
		invalid                            bool
	}{
		{name: "legacy"},
		{name: "ok", fields: `,"credential":"ok","relogin_by":"2026-12-01T00:00:00Z"`, credential: "ok", deadline: "2026-12-01T00:00:00Z"},
		{name: "expiring", fields: `,"credential":"expiring","relogin_by":"2026-11-18T09:00:00+09:00"`, credential: "expiring", deadline: "2026-11-18T09:00:00+09:00"},
		{name: "stale", fields: `,"credential":"stale","relogin_by":"2026-11-16T00:00:00Z"`, credential: "stale", deadline: "2026-11-16T00:00:00Z"},
		{name: "stale-without-deadline", fields: `,"credential":"stale"`, credential: "stale"},
		{name: "ok-without-deadline", fields: `,"credential":"ok"`, credential: "ok"},
		{name: "expiring-without-deadline", fields: `,"credential":"expiring"`, credential: "expiring"},
		{name: "unknown-state", fields: `,"credential":"CANARY"`, invalid: true},
		{name: "empty-state", fields: `,"credential":""`, invalid: true},
		{name: "null-state", fields: `,"credential":null`, invalid: true},
		{name: "non-string-state", fields: `,"credential":true`, invalid: true},
		{name: "malformed-deadline", fields: `,"credential":"expiring","relogin_by":"CANARY"`, invalid: true},
		{name: "zero-deadline", fields: `,"credential":"ok","relogin_by":"0001-01-01T00:00:00Z"`, invalid: true},
		{name: "null-deadline", fields: `,"credential":"ok","relogin_by":null`, invalid: true},
		{name: "orphan-deadline", fields: `,"relogin_by":"2026-11-18T00:00:00Z"`, invalid: true},
		{name: "unexpected-auth-payload", fields: `,"credential":"ok","access_token":"CANARY"`, invalid: true},
		{name: "unknown-request-authentication", fields: `,"request_authentication":"CANARY"`, invalid: true},
		{name: "empty-request-authentication", fields: `,"request_authentication":""`, invalid: true},
		{name: "null-request-authentication", fields: `,"request_authentication":null`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, tc.fields))
			if tc.invalid {
				if err != errRead || strings.Contains(err.Error(), "CANARY") {
					t.Fatalf("unsafe contract accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			if row.Credential != tc.credential {
				t.Fatalf("credential = %q, want %q", row.Credential, tc.credential)
			}
			if tc.deadline == "" {
				if !row.ReloginBy.IsZero() {
					t.Fatal("missing deadline invented", row.ReloginBy)
				}
			} else if row.ReloginBy.Format(time.RFC3339) != tc.deadline {
				t.Fatalf("deadline = %v, want %s", row.ReloginBy, tc.deadline)
			}
		})
	}
}

func TestQuotaSavedCredentialReplacesManualAndWatch(t *testing.T) {
	for _, state := range []string{"sampled", "unavailable", "request_failed", "cache_replay"} {
		t.Run(state, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`))
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Accounts[0].State = state
			switch state {
			case "unavailable", "request_failed":
				snapshot.Accounts[0].Usage = nil
				snapshot.Accounts[0].Forecasts = []Forecast{}
			case "cache_replay":
				snapshot.Accounts[0].Usage.Observation.Delivery = "cache_replay"
			}
			a := testApp()
			a.live = true
			a.Accounts = []Account{{Tool: "claude", Name: "main", Credential: "ok", ReloginBy: snapshot.ObservedAt.Add(30 * 24 * time.Hour)}}
			a.accountObservedAt = snapshot.ObservedAt.Add(-time.Hour)
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			if row.Credential != "expiring" || row.ReloginBy.Format(time.RFC3339) != "2026-11-18T00:00:00Z" || !a.accountObservedAt.Equal(snapshot.ObservedAt) {
				t.Fatal("fresh saved credential lost or old manual reading retained", row)
			}
			legacy, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			legacy.ObservedAt = snapshot.ObservedAt.Add(10 * time.Minute)
			a.applyQuota(legacy)
			if a.Accounts[0].Credential != "" || !a.Accounts[0].ReloginBy.IsZero() || a.authBadge(a.Accounts[0]) != a.text("authUnknown") {
				t.Fatal("legacy watch inherited earlier authentication")
			}
			a.Japanese = true
			const unknown = "認証の判定不明"
			view := ui.NewTester(a.View, 450, 500)
			node := accountDisclosure(t, view, "claude / main")
			if view.HasText(unknown) || !strings.Contains(node.Description, unknown) || strings.Contains(node.Description, a.text("authCheckedAt")) {
				t.Fatal("unknown classification should be available without a visible warning or invented check time", node)
			}
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			openAccountReadingDetails(t, a, view)
			if !view.HasText("保存済み認証: "+unknown) || !view.HasText(a.text("savedAuthNoEstimate")) {
				t.Fatal("detail should distinguish a missing saved verdict and a missing estimate", view.Texts())
			}
		})
	}
}

func TestSavedCredentialListTimePrecedesQueuedPresentation(t *testing.T) {
	for _, path := range []string{"foreground", "manual"} {
		t.Run(path, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			queue := make(chan func(), 1)
			a.Publish = func(fn func()) { queue <- fn }
			reader, err := NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			if path == "manual" {
				a.refresh(true)
			} else {
				a.readForeground(true)
			}
			apply := receiveUpdate(t, queue)
			a.Now = func() time.Time { return testNow.Add(time.Hour) }
			apply()
			want := "Saved credential checked: " + testNow.Local().Format("2006-01-02 15:04:05")
			if len(a.Accounts) == 0 || a.credentialCheckedLabel(a.Accounts[0]) != want {
				t.Fatal("saved credential should use the list's completion time", a.accountObservedAt)
			}
		})
	}
}

func TestQuotaCredentialChangeExplainsForecastRestart(t *testing.T) {
	for _, tc := range []struct{ name, reading, want string }{
		{"fresh Codex login", `"delivery":"remote_response","time_basis":"client_response","at":"2026-11-17T00:00:00Z"`, "認証変更・予測を再計測"},
		{"cache replay", `"delivery":"cache_replay","time_basis":"unknown"`, "認証変更・予測を再計測 · 新しい応答なし"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prefix = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[`
			const result = `{"tool":"codex","account":"main","state":"credential_changed","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-17T00:00:00Z","windows":[{"id":"seven_day","minutes":10080,"used_percent":56,"resets_at":"2026-11-19T00:00:00Z"}],"observation":{`
			snapshot, err := decodeQuota([]byte(prefix + result + tc.reading + `}}}]}`))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.Japanese = true
			a.Now = func() time.Time { return snapshot.ObservedAt }
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			view := ui.NewTester(a.View, 360, 520)
			update := a.quotaRowUpdate(a.Accounts[0], snapshot.ObservedAt).text()
			if update != tc.want || !view.HasText("56%") {
				t.Fatalf("update missing or drops the weekly reading: %q", update)
			}
			if glyph, ok := view.Find(tc.want); !ok || glyph.W != 14 {
				t.Fatal("the compact update glyph omitted the reason")
			}
			row := accountDisclosure(t, view, "codex / main")
			if !strings.Contains(row.Description, tc.want) {
				t.Fatal("the account's accessible description omitted the reason")
			}
		})
	}
}

func TestQuotaRejectedCredentialPreservesSavedFreshness(t *testing.T) {
	raw := `{"schema_version":1,"event":"snapshot","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"credential_changed","request_authentication":"rejected","credential":"stale","relogin_by":"2026-11-16T00:00:00Z","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-16T23:50:00Z","windows":[{"id":"five_hour","minutes":300,"used_percent":23,"resets_at":"2026-11-17T01:00:00Z"}],"observation":{"delivery":"cache_replay","time_basis":"unknown"}}}]}`
	snapshot, err := decodeQuota([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	row := a.Accounts[0]
	if row.QuotaState != "credential_changed" || row.RequestAuthentication != "rejected" || row.Credential != "stale" || row.ReloginBy.Format(time.RFC3339) != "2026-11-16T00:00:00Z" || row.Usage == nil {
		t.Fatalf("saved credential or rejection lost: %+v", row)
	}
	for i, want := range []string{"Quota request rejected (401)", "利用枠の取得時に認証を拒否（401）"} {
		a.Japanese = i == 1
		view := ui.NewTesterWith(a.View, 450, 1000, ui.TesterOptions{})
		cached := []string{"Saved reading", "保存済みの記録"}[i]
		update := want + " · " + cached
		description := accountDisclosure(t, view, "claude / main").Description
		readingTime := a.quotaEvidenceTime(row.Usage, "2006-01-02 15:04")
		glyph, ok := view.Find(update + " · " + readingTime)
		if got := a.quotaRowUpdate(row, snapshot.ObservedAt).text(); got != update ||
			!ok || glyph.W != 14 || view.HasText(a.text("quotaRowCredentialChanged")) ||
			!strings.Contains(description, update) || !strings.Contains(description, readingTime) {
			t.Fatalf("collapsed account lacks the saved reading or its original time: %q", description)
		}
		if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
			t.Fatal(err)
		}
		openAccountReadingDetails(t, a, view)
		if !view.HasText(a.text("authSnapshot")+": "+a.text("authStale")) ||
			!view.HasText(a.reloginDeadlineLabel(row)) || !view.HasText(a.text("authSessionState")) {
			t.Fatal("expanded rejection hid the saved login evidence or running-session status", view.Texts())
		}
		texts := view.Texts()
		heading := slices.Index(texts, a.text("details")+": "+row.key())
		if heading < 0 || strings.Count(strings.Join(texts[heading:], "\n"), want) != 1 {
			t.Fatal("expanded account repeats or omits the rejection", view.Texts())
		}
		if rejection, ok := view.Access(want); !ok ||
			!strings.Contains(rejection.Description, snapshot.ObservedAt.Local().Format("2006-01-02 15:04:05")) {
			t.Fatalf("expanded rejection lacks the snapshot time: %+v", rejection)
		}
		a.detailOpen = false
		local := *row.Usage
		local.Source = "local"
		rowWithLocal := row
		rowWithLocal.Usage = &local
		if got := a.quotaRowUpdate(rowWithLocal, snapshot.ObservedAt).text(); got != want+" · "+a.text("quotaRetainedLocal") {
			t.Fatalf("local reading lost its source: %q", got)
		}
		rowWithLocal.Usage = nil
		if got := a.quotaRowUpdate(rowWithLocal, snapshot.ObservedAt).text(); got != want {
			t.Fatalf("rejection without retained reading: %q", got)
		}
	}
	a.Now = func() time.Time { return row.Usage.Windows[0].ResetsAt.Add(time.Minute) }
	view := ui.NewTester(a.View, 360, 520)
	description := accountDisclosure(t, view, "claude / main").Description
	if stamp := a.quotaEvidenceTime(row.Usage, "2006-01-02 15:04"); strings.Count(description, stamp) != 1 {
		t.Fatalf("previous-period timestamp should be read once: %q", description)
	}

	next, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a.applyQuota(next)
	if got := a.Accounts[0].RequestAuthentication; got != "" {
		t.Fatalf("next snapshot retained a rejection: %q", got)
	}
}

func TestQuotaSavedAccessExpiryContract(t *testing.T) {
	const prefix = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[`
	const account = `{"tool":"claude","account":"alt","state":"unavailable","forecasts":[]`
	const marker = `,"unavailable_reason":"saved_access_token_expired"`
	const end = `}]}`
	legacy, err := decodeQuota([]byte(prefix + account + end))
	if err != nil || legacy.Accounts[0].UnavailableReason != "" || !legacy.validLocalOnly() {
		t.Fatal("legacy quota snapshot rejected", err)
	}
	raw := prefix + account + marker + end
	snapshot, err := decodeQuota([]byte(raw))
	if err != nil || snapshot.Accounts[0].UnavailableReason != quotaSavedAccessExpired || snapshot.validLocalOnly() {
		t.Fatal("provider expiry evidence rejected or accepted for local-only", err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"unknown", `"saved_access_token_expired"`, `"CANARY"`},
		{"empty", `"saved_access_token_expired"`, `""`},
		{"null", `"saved_access_token_expired"`, `null`},
		{"other provider", `"claude"`, `"codex"`},
		{"with sample", `"state":"unavailable"`, `"state":"sampled"`},
		{"with rejection", marker, marker + `,"request_authentication":"rejected"`},
		{"baseline", `"complete"`, `"baseline"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeQuota([]byte(strings.Replace(raw, tc.from, tc.to, 1))); err != errRead {
				t.Fatal("invalid expiry evidence accepted", err)
			}
		})
	}
}

func TestQuotaSavedAccessExpiryInNativeOverview(t *testing.T) {
	const expired = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"alt","state":"unavailable","unavailable_reason":"saved_access_token_expired","credential":"ok","relogin_by":"2026-12-17T00:00:00Z","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-16T22:00:00Z","windows":[{"id":"five_hour","minutes":300,"used_percent":23,"resets_at":"2026-11-17T01:00:00Z"},{"id":"seven_day","minutes":10080,"used_percent":55,"resets_at":"2026-11-18T01:00:00Z"}],"observation":{"delivery":"cache_replay","time_basis":"unknown"}}}]}`
	snapshot, err := decodeQuota([]byte(expired))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		locale, reason string
		japanese       bool
	}{
		{"en", "Saved access token expired", false},
		{"ja", "保存済みアクセストークンの期限切れ", true},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.Japanese = tc.japanese
			a.Now = func() time.Time { return snapshot.ObservedAt }
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			view := ui.NewTester(a.View, 450, 1000)
			view.Frame()
			row := a.Accounts[0]
			node := accountDisclosure(t, view, "claude / alt")
			update := a.quotaRowUpdate(row, a.Now()).text()
			glyph, ok := view.Find(update)
			if !ok || glyph.W != 14 || !strings.Contains(node.Description, tc.reason) ||
				!view.HasText("23%") || !view.HasText("55%") || a.reloginRowWarns(row) {
				t.Fatal("collapsed overview lacks expiry evidence or changed quota/login status", node, view.Texts())
			}
			a.selected = row.key()
			a.openDetail(row.key())
			view.Frame()
			openAccountReadingDetails(t, a, view)
			if !view.HasText(update) {
				t.Fatal("reading details omitted expiry reason", view.Texts())
			}
			fresh := strings.Replace(expired, "2026-11-16T22:00:00Z", "2026-11-16T23:59:00Z", 1)
			unknown := strings.Replace(expired, `,"unavailable_reason":"saved_access_token_expired"`, "", 1)
			success := strings.ReplaceAll(string(quotaFixture(t)), `"account":"main"`, `"account":"alt"`)
			for _, nextRaw := range []string{fresh, unknown, success} {
				next, err := decodeQuota([]byte(nextRaw))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(next)
				nextRow := a.Accounts[0]
				if strings.Contains(a.quotaRowUpdate(nextRow, a.Now()).text(), tc.reason) {
					t.Fatal("new reading or unmarked update retained the expiry message")
				}
			}
		})
	}
}

func TestQuotaLiveFileStatusInNativeOverview(t *testing.T) {
	const prefix = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[`
	for _, tc := range []struct {
		name, row, want string
	}{
		{"outside selection", `"live_file_status":"outside_isolated_selection"`, "Codexの独立環境の選択対象外"},
		{"unverified login", `"live_file_status":"file_login_unverified"`, "現在のCodex認証を確認できず"},
		{"unknown flag", `"live_file_status":"CANARY"`, ""},
		{"null flag", `"live_file_status":null`, ""},
		{"inconsistent request", `"live_file_status":"file_login_unverified","request_authentication":"rejected"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := prefix + `{"tool":"codex","account":"main","state":"unavailable","forecasts":[],` + tc.row + `}]}`
			snapshot, err := decodeQuota([]byte(raw))
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid trial status accepted")
				}
				return
			}
			if err != nil || snapshot.validLocalOnly() {
				t.Fatalf("provider trial status rejected or accepted as a local observation: %v", err)
			}
			a := testApp()
			a.Japanese = true
			a.applyQuota(snapshot)
			view := ui.NewTester(a.View, 450, 900)
			view.Frame()
			if !view.HasText(tc.want) {
				t.Fatalf("missing availability reason %q", tc.want)
			}
		})
	}
}

func TestQuotaLiveFileSampleRequiresNewResponse(t *testing.T) {
	const marker = `"live_file_status":"file_login_sampled",`
	const responseAt = "2026-11-16T09:00:00Z"
	const snapshotAt = "2026-11-16T09:00:01Z"
	const windows = `[{"id":"five_hour","used_percent":30,"resets_at":"2026-11-16T10:00:00Z"}]`
	const usage = `"usage":{"source":"cache","observed_at":"2026-11-16T08:59:59Z","windows":` + windows +
		`,"observation":{"delivery":"remote_response","time_basis":"client_response","at":"` + responseAt + `"}},`
	const forecast = `"forecasts":[{"id":"five_hour","state":"insufficient_history","basis":"client_response"}]`
	const sampled = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"` + snapshotAt +
		`","selection_state":"unknown","accounts":[{"tool":"codex","account":"main","state":"sampled",` + marker + usage + forecast + `}]} `
	for _, tc := range []struct {
		name, from, to string
	}{
		{"another provider", `"codex"`, `"claude"`},
		{"unavailable state", `"state":"sampled"`, `"state":"unavailable"`},
		{"baseline", `"phase":"complete"`, `"phase":"baseline"`},
		{"retained sample", marker, marker + `"sampled_snapshot_at":"` + responseAt + `",`},
		{"rejected", marker, marker + `"request_authentication":"rejected",`},
		{"missing usage", usage, ""},
		{"empty windows", windows + `,"observation"`, `[],"observation"`},
		{"cache replay", `"remote_response"`, `"cache_replay"`},
		{"unknown response time basis", `"client_response"`, `"unknown"`},
		{"missing response time", `,"at":"` + responseAt + `"`, ""},
		{"response after snapshot", responseAt, "2026-11-16T09:00:02Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(sampled, tc.from, tc.to, 1)
			// No forecast is needed to validate the sample marker itself.
			raw = strings.Replace(raw, forecast, `"forecasts":[]`, 1)
			if _, err := decodeQuota([]byte(raw)); err == nil {
				t.Fatal("accepted trial success without a new Codex response")
			}
		})
	}
	for _, tc := range []struct {
		state, label, badge, forecastLabel string
		japanese                           bool
	}{
		{"sampled", "Quota fetched with verified Codex file login", "File login verified for quota", "Not enough observations", false},
		{"credential_changed", "確認済みの Codex ファイル認証で利用枠を取得", "利用枠でファイル認証確認済み", "観測がまだ不足しています", true},
	} {
		t.Run(tc.state, func(t *testing.T) {
			raw := strings.Replace(sampled, `"state":"sampled"`, `"state":"`+tc.state+`"`, 1)
			snapshot, err := decodeQuota([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.Japanese = tc.japanese
			a.Now = func() time.Time { return snapshot.ObservedAt }
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			a.selected = "codex/main"
			view := ui.NewTester(a.View, 450, 1000)
			view.Frame()
			node := accountDisclosure(t, view, "codex / main")
			if glyph, ok := view.Find(tc.badge); !ok || glyph.W != 14 || !strings.Contains(node.Description, tc.label) {
				t.Fatal("collapsed account omitted scoped file-login evidence", node, view.Texts())
			}
			if row := a.Accounts[0]; a.reloginOverviewStatus(row, false) != tc.badge {
				t.Fatal("re-login list omitted scoped file-login evidence")
			}
			gapJSON := strings.Replace(raw, `"phase":"complete"`, `"phase":"complete","refresh_projection":true`, 1)
			gap, err := decodeQuota([]byte(gapJSON))
			if err != nil {
				t.Fatal(err)
			}
			a.applyQuota(gap)
			if got := a.reloginOverviewStatus(a.Accounts[0], false); got != tc.badge {
				t.Fatalf("genuine gap response lost file authentication evidence: %q", got)
			}
			if tc.state == "credential_changed" {
				if _, ok := view.Find(a.text("quotaRowCredentialChanged")); !ok {
					t.Fatal("collapsed account omitted credential change", view.Texts())
				}
			}
			row := a.Accounts[0]
			row.Credential = "stale"
			want := tc.badge + " · " + a.text("authSnapshot") + ": " + a.text("authStale")
			if got := a.reloginOverviewStatus(row, true); got != want {
				t.Fatalf("re-login list lost its saved warning or file evidence: %q", got)
			}
			row.managedLogin = codexLoginObservation{codexLoginRequired, snapshot.ObservedAt}
			want = a.text("codexLoginScope") + " · " + a.text("codexLoginRequired") +
				" · " + a.text("authSnapshot") + ": " + a.text("authStale")
			if label, description, _ := a.quotaAuthLabel(row); label != a.text("codexLoginRequired") ||
				!strings.Contains(description, tc.label) || a.reloginOverviewStatus(row, true) != want {
				t.Fatalf("file evidence overrode managed login or its saved warning: %q, %q", label, description)
			}
			a.openDetail(a.selected)
			view.Frame()
			openAccountReadingDetails(t, a, view)
			if row := a.Accounts[0]; row.QuotaState != tc.state || row.Usage.Observation.At.Format(time.RFC3339) != responseAt {
				t.Fatalf("trial provenance replaced sample state or time: %+v", row)
			}
			auth := a.loginStatusDescription(a.Accounts[0])
			verifiedAt := a.Accounts[0].Usage.Observation.At.Local().Format(localDateTimeSeconds)
			if !strings.Contains(auth, tc.label+" · "+verifiedAt) || !strings.Contains(auth, "App Server") ||
				!strings.Contains(auth, a.text("codexLoginUnverified")) || strings.Contains(auth, a.text("codexLoginSignedIn")) {
				t.Fatalf("file response failed to preserve its time or asserted an active managed login: %q", auth)
			}
			responseLabel := a.Accounts[0].Usage.Observation.At.Local().Format("01/02 15:04")
			for _, want := range []string{tc.label, tc.forecastLabel, a.text("quotaObservationDetails"), responseLabel, auth} {
				if !view.HasText(want) {
					t.Fatalf("missing detail text %q", want)
				}
			}
			if view.HasText(a.text("sourceCache")) {
				t.Fatal("the new reading was labelled as remembered")
			}
			unmarked := strings.Replace(raw, marker, "", 1)
			next, err := decodeQuota([]byte(unmarked))
			if err != nil {
				t.Fatalf("older CLI snapshot rejected: %v", err)
			}
			a.applyQuota(next)
			view.Frame()
			if view.HasText(tc.label) || view.HasText(a.text("sourceCache")) || !view.HasText(a.text("sourceProvider")) || !view.HasText(tc.forecastLabel) {
				t.Fatal("an unmarked snapshot retained trial provenance or lost its forecast state")
			}
			if _, description, _ := a.quotaAuthLabel(a.Accounts[0]); !strings.Contains(description, a.text("quotaRequestAuthAccepted")+" · "+verifiedAt) ||
				!strings.Contains(description, a.text("codexLoginUnverified")) {
				t.Fatalf("provider response and managed login need separate evidence: %q", description)
			}
			for _, change := range []struct{ from, to string }{
				{`"source":"cache"`, `"source":"local"`},
				{`"state":"` + tc.state + `"`, `"state":"cache_replay"`},
				{windows, "[]"},
			} {
				inconsistent := strings.NewReplacer(change.from, change.to, forecast, `"forecasts":[]`).Replace(unmarked)
				decoded, err := decodeQuota([]byte(inconsistent))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(decoded)
				if description := a.loginStatusDescription(a.Accounts[0]); strings.Contains(description, a.text("quotaRequestAuthAccepted")) {
					t.Fatalf("inconsistent quota reading supplied authentication evidence: %q", description)
				}
			}
			baseline := strings.NewReplacer(`"phase":"complete"`, `"phase":"baseline"`, forecast, `"forecasts":[]`).Replace(unmarked)
			if _, err := decodeQuota([]byte(baseline)); err == nil {
				t.Fatal("accepted a sampled quota result in a request-free baseline")
			}
			replayJSON := strings.NewReplacer(
				`"state":"`+tc.state+`"`, `"state":"cache_replay"`,
				`"delivery":"remote_response","time_basis":"client_response","at":"`+responseAt+`"`,
				`"delivery":"cache_replay","time_basis":"unknown"`,
			).Replace(unmarked)
			replayed, err := decodeQuota([]byte(replayJSON))
			if err != nil {
				t.Fatalf("cache replay snapshot rejected: %v", err)
			}
			a.applyQuota(replayed)
			view.Frame()
			if !view.HasText(a.text("sourceCache")) || view.HasText(a.text("sourceProvider")) || view.HasText(tc.label) {
				t.Fatal("cache replay was not identified as saved information", view.Texts())
			}
			if _, description, _ := a.quotaAuthLabel(a.Accounts[0]); strings.Contains(description, a.text("quotaRequestAuthAccepted")) {
				t.Fatalf("cache replay supplied authentication evidence: %q", description)
			}
			if got := a.reloginOverviewStatus(a.Accounts[0], false); got == tc.badge {
				t.Fatal("cache replay supplied file authentication evidence in re-login")
			}
			rollbackJSON := strings.NewReplacer(snapshotAt, "2026-11-16T08:59:59Z", forecast, `"forecasts":[]`).Replace(unmarked)
			rolledBack, err := decodeQuota([]byte(rollbackJSON))
			if err != nil {
				t.Fatalf("rollback snapshot rejected: %v", err)
			}
			a.applyQuota(rolledBack)
			view.Frame()
			if !view.HasText(a.text("sourceCache")) || !view.HasText(a.text("responseTimeUnknown")) ||
				view.HasText(a.text("sourceProvider")) || view.HasText(responseLabel) {
				t.Fatal("a later render disguised a response after the snapshot as timely", view.Texts())
			}
			a.detailOpen = false
			view.Frame()
			if _, ok := view.Find(tc.badge); ok || strings.Contains(accountDisclosure(t, view, "codex / main").Description, tc.label) {
				t.Fatal("unmarked account retained compact file-login source")
			}
		})
	}

	snapshot, err := decodeQuota([]byte(sampled))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		invalidate func(*App)
	}{
		{"expired response", func(a *App) {
			a.Now = func() time.Time { return snapshot.Accounts[0].Usage.Observation.At.Add(readingFreshness) }
		}},
		{"stopped collection", func(a *App) { a.collectionState = "stopped" }},
		{"failed refresh", func(a *App) { a.failed = true }},
		{"partial inventory", func(a *App) { a.accountInventory.status = "partial" }},
		{"conflicting inventory", func(a *App) { a.accountInventory.watchConflict = true }},
		{"response before switch", func(a *App) { a.switchUsageAfter = snapshot.ObservedAt }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Now = func() time.Time { return snapshot.ObservedAt }
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			tc.invalidate(a)
			row := a.Accounts[0]
			label, description, _ := a.quotaAuthLabel(row)
			if label != "" || strings.Contains(description, "Quota fetched with verified Codex file login") ||
				a.reloginOverviewStatus(row, false) != "Shared login · Login unverified" {
				t.Fatalf("obsolete file response supplied authentication evidence: %q, %q, %q", label, description, a.reloginOverviewStatus(row, false))
			}
		})
	}
}

func TestQuotaRetainedSavedCredentialKeepsObservation(t *testing.T) {
	for _, state := range []string{"collecting", "stopped", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.Collector = &Collector{}
			a.collectionState = state
			a.Now = func() time.Time { return snapshot.ObservedAt.Add(24 * time.Hour) }
			a.selected = a.Accounts[0].key()
			a.detailOpen = true
			view := ui.NewTesterWith(a.View, 450, 1000, ui.TesterOptions{})
			openAccountReadingDetails(t, a, view)
			checked := "Saved credential checked: " + snapshot.ObservedAt.Local().Format("2006-01-02 15:04:05")
			for _, text := range []string{a.text("authSnapshot") + ": " + a.text("authExpiring"), checked, a.reloginDeadlineLabel(a.Accounts[0])} {
				if !view.HasText(text) {
					t.Fatal("saved observation lost its scope/time", text)
				}
			}
			if view.HasText(a.text("authStale")) || !a.accountObservedAt.Equal(snapshot.ObservedAt) {
				t.Fatal("retained classification was silently re-observed")
			}
		})
	}
}

func TestSavedCredentialDeadlinePresentation(t *testing.T) {
	original := time.Local
	time.Local = time.UTC
	defer func() { time.Local = original }()
	for _, meters := range []int{0, 1, 2} {
		for _, width := range []int{360, 450} {
			for _, japanese := range []bool{false, true} {
				for _, dark := range []bool{false, true} {
					a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
						t.Fatal("render invoked switch runner")
						return runner.ReadResult{}, nil
					})
					a.Japanese = japanese
					a.Accounts = a.Accounts[:2]
					for i := range a.Accounts {
						if meters == 0 {
							a.Accounts[i].Usage = nil
						} else {
							a.Accounts[i].Usage.Windows = a.Accounts[i].Usage.Windows[:meters]
						}
						a.Accounts[i].Credential = "expiring"
						a.Accounts[i].ReloginBy = time.Date(2026, 11, 18+i, 0, 0, 0, 0, time.UTC)
					}
					a.accountObservedAt = testNow
					a.Manage = func() { t.Fatal("render invoked management") }
					tt := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: 1.5}})
					compactEstimate, savedEstimate := "Est.", "Saved expiry estimate"
					if japanese {
						compactEstimate, savedEstimate = "目安", "保存済み認証の期限目安"
					}
					for i, day := range []string{"11/18", "11/19"} {
						if !tt.HasText(compactEstimate + " " + day) {
							t.Fatalf("recorded deadline absent: %s", day)
						}
						node := accountDisclosure(t, tt, a.Accounts[i].Tool+" / "+a.Accounts[i].Name)
						t.Logf("ROW index=%d bounds=%+v visible=%t", i, node.Bounds, node.Bounds.Y+node.Bounds.H <= 500)
						if !strings.Contains(node.Description, savedEstimate) ||
							!strings.Contains(node.Description, a.Accounts[i].ReloginBy.Local().Format("2006-01-02 15:04:05")) ||
							!strings.Contains(node.Description, a.text("savedAuthExpiring")) || !strings.Contains(node.Description, a.credentialCheckedLabel(a.Accounts[i])) {
							t.Fatal("deadline inaccessible", node)
						}
					}
					writeTestPNG(t, os.Getenv("KAE_DEADLINE_RENDER_DIR"), fmt.Sprintf("overview-m%d-%d-ja%t-dark%t", meters, width, japanese, dark), tt.Image())
					t.Logf("meters=%d width=%d ja=%t dark=%t texts=%q", meters, width, japanese, dark, tt.Texts())
				}
			}
		}
	}
}

func TestRecordedCredentialDeadlineLocalInstant(t *testing.T) {
	original := time.Local
	time.Local = time.FixedZone("JST", 9*60*60)
	defer func() { time.Local = original }()
	a := testApp()
	a.live = true
	for _, value := range []string{"2026-11-18T18:30:00Z", "2026-11-19T03:30:00+09:00"} {
		instant, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		got := a.reloginDeadlineLabel(Account{Credential: "expiring", ReloginBy: instant})
		if got != "Saved expiry estimate: 2026-11-19 03:30:00" {
			t.Fatal(got)
		}
	}
	for _, row := range []Account{{Credential: "expiring"}, {ReloginBy: testNow}} {
		if a.reloginDeadlineLabel(row) != "" || a.credentialCheckedLabel(row) != "" {
			t.Fatal("invented deadline")
		}
	}
}

func TestQuotaLiveFileRefreshRetainsOriginalForecastTime(t *testing.T) {
	scheduled, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	scheduled.Phase = "complete"
	row := &scheduled.Accounts[0]
	row.Tool = "codex"
	row.LiveFileStatus = quotaLiveFileSampled
	scheduled.ObservedAt = row.Usage.Observation.At.Add(time.Second)
	a := testApp()
	a.live = true
	a.collectionState = "collecting"
	a.applyQuota(scheduled)
	if got := a.remainingForecast(a.Accounts[0], row.Usage.Windows[0], scheduled.ObservedAt); got != time.Hour-time.Second {
		t.Fatalf("initial forecast = %s", got)
	}

	row.LiveFileStatus = ""
	row.SampledSnapshotAt = scheduled.ObservedAt
	originalResponseAt := row.Usage.Observation.At
	refreshAt := originalResponseAt.Add(time.Minute)
	scheduled.ObservedAt = refreshAt
	raw, err := json.Marshal(scheduled)
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := decodeQuota(raw)
	if err != nil {
		t.Fatal(err)
	}
	a.applyQuota(refreshed)
	got := a.Accounts[0]
	if !got.QuotaObservedAt.Equal(originalResponseAt.Add(time.Second)) || !got.Usage.Observation.At.Equal(originalResponseAt) ||
		a.remainingForecast(got, got.Usage.Windows[0], refreshAt) != 59*time.Minute {
		t.Fatalf("refresh lost or redated the original forecast: %+v", got)
	}
}

func TestCodexLoginStatusDoesNotReplaceSavedDeadline(t *testing.T) {
	const snapshot = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"unknown","accounts":[{"tool":"codex","account":"main","state":"unavailable","forecasts":[]`
	a := testApp()
	a.Japanese = true
	for _, tc := range []struct{ fields, badge, label string }{
		{`,"managed_login":"signed_in"`, "ログイン済み", "ログイン済み"},
		{`,"managed_login":"login_required"`, "再ログインが必要", "再ログインが必要"},
		{"", "", "状態未確認"},
	} {
		s, err := decodeQuota([]byte(snapshot + tc.fields + `}]}`))
		if err != nil {
			t.Fatal(err)
		}
		a.applyQuota(s)
		label, description, _ := a.quotaAuthLabel(a.Accounts[0])
		if label != tc.badge || !strings.HasPrefix(description, a.text("codexManagedLogin")+" · "+tc.label) ||
			!strings.Contains(description, "保存済み認証: 期限の目安なし") || strings.Contains(description, a.text("authUnknown")) {
			t.Fatalf("overview=%q, description=%q; want badge %q and %q with separate saved deadline", label, description, tc.badge, tc.label)
		}
		if tc.fields != "" && s.validLocalOnly() {
			t.Fatal("local-only protocol accepted a managed server observation")
		}
	}
	projection := strings.Replace(snapshot, `"phase":"complete"`, `"phase":"complete","refresh_projection":true`, 1)
	if _, err := decodeQuota([]byte(projection + `,"managed_login":"signed_in"}]}`)); err == nil {
		t.Fatal("a local projection supplied a new server login observation")
	}
	if _, err := decodeQuota([]byte(snapshot + `,"managed_login":"unknown"}]}`)); err == nil {
		t.Fatal("unknown managed login token was accepted")
	}
}

func TestOverviewSeparatesClaudeSharedLoginFromSnapshotDeadline(t *testing.T) {
	const fields = `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z","shared_config_login_at":"2026-11-16T08:42:00Z"`
	for _, path := range []string{"cached list", "watch"} {
		t.Run(path, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.live = true
			a.Now = func() time.Time {
				selected := testNow.Add(-18 * time.Minute).Local()
				return time.Date(selected.Year(), selected.Month(), selected.Day(), 23, 59, 0, 0, time.Local)
			}
			var row Account
			if path == "watch" {
				snapshot, err := decodeQuota(quotaAuthFixture(t, fields))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				row = a.Accounts[0]
			} else {
				result, err := decodeAccountInventory([]byte(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main"` + fields + `}]}`))
				if err != nil {
					t.Fatal(err)
				}
				row = result.accounts[0]
			}
			label, detail, dated := a.quotaAuthLabel(row)
			if !dated || label != "共有期限 未確認" ||
				!strings.Contains(detail, "共有実行用認証の更新") || !strings.Contains(detail, "共有実行用認証の期限目安なし") ||
				!strings.Contains(detail, "保存済み認証") || !strings.Contains(detail, testNow.Add(39*time.Hour).Local().Format(localDateTimeSeconds)) {
				t.Fatalf("overview label %q and detail %q do not distinguish both authentication stores", label, detail)
			}
			row.GlobalMode, row.IsolatedAccount = "isolated", row.Name
			label, detail, dated = a.quotaAuthLabel(row)
			if !dated || label != "目安 "+row.ReloginBy.Local().Format("01/02") ||
				!strings.Contains(detail, a.text("claudeSharedLoginDeadlineUnknown")) ||
				!strings.Contains(detail, a.reloginDeadlineLabel(row)) {
				t.Fatalf("isolated overview label %q and detail %q should show the saved expiry separately", label, detail)
			}
		})
	}
}

func TestSavedExpiryEvidenceKeepsUnverifiedRowsNeutral(t *testing.T) {
	a := testApp()
	a.live = true
	row := Account{Tool: "copilot", Name: "main", Usage: a.Accounts[0].Usage}
	label, description, dated := a.quotaAuthLabel(row)
	if label != "" || dated || a.reloginRowWarns(row) ||
		!strings.Contains(description, a.text("authUnknown")) ||
		!strings.Contains(description, a.text("savedAuthNoEstimate")) ||
		!strings.Contains(description, a.text("authSessionState")) {
		t.Fatalf("cached usage changed missing authentication evidence: %q (%q)", label, description)
	}

	row.Tool, row.Credential, row.ReloginBy = "claude", "ok", testNow.Add(30*24*time.Hour)
	label, description, dated = a.quotaAuthLabel(row)
	if label != "" || dated || a.reloginRowWarns(row) ||
		!strings.Contains(description, a.reloginDeadlineLabel(row)) || strings.Contains(description, a.text("savedAuthNoEstimate")) {
		t.Fatalf("recorded estimate changed row layout or lost its date: %q (%q)", label, description)
	}

	a.Reader = &Reader{}
	a.Manage = func() { t.Fatal("hover must not open management") }
	view := ui.NewTester(func(c *ui.Context) { a.accountRow(c, row, testNow, 1) }, 450, 250)
	key := a.text("reloginGuide") + " · claude / main"
	button, ok := view.AccessByRole(ui.RoleButton, key)
	if !ok {
		t.Fatal("overview has no account key")
	}
	view.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	view.Advance(time.Second)
	if !strings.Contains(strings.Join(view.Texts(), "\n"), key+"\n"+a.credentialDescription(row)) {
		t.Fatalf("hover must show the saved expiry evidence: %v", view.Texts())
	}
}
