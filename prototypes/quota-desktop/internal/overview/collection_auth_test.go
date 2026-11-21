package overview

import (
	"context"
	"fmt"
	"os"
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
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil || !view.HasText("保存済み認証: "+unknown) {
				t.Fatal("detail should report that the verdict is unknown", err, view.Texts())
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
			want := "Saved credential checked: " + testNow.Local().Format("2006-01-02 15:04:05 -07:00")
			if len(a.Accounts) == 0 || a.credentialCheckedLabel(a.Accounts[0]) != want {
				t.Fatal("saved credential should use the list's completion time", a.accountObservedAt)
			}
		})
	}
}

func TestQuotaRejectedCredentialPreservesSavedFreshness(t *testing.T) {
	raw := `{"schema_version":1,"event":"snapshot","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"credential_changed","request_authentication":"rejected","credential":"stale","relogin_by":"2026-11-16T00:00:00Z","forecasts":[]}]}`
	snapshot, err := decodeQuota([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	row := a.Accounts[0]
	if row.QuotaState != "credential_changed" || row.RequestAuthentication != "rejected" || row.Credential != "stale" || row.ReloginBy.Format(time.RFC3339) != "2026-11-16T00:00:00Z" || row.Usage != nil {
		t.Fatalf("saved credential or rejection lost: %+v", row)
	}
	for i, want := range []string{"Authentication rejected (401)", "取得時に認証を拒否（401）"} {
		a.Japanese = i == 1
		view := ui.NewTesterWith(a.View, 450, 1000, ui.TesterOptions{})
		if !view.HasText(want) {
			t.Fatalf("missing account update %q", want)
		}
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
			checked := "Saved credential checked: " + snapshot.ObservedAt.Local().Format("2006-01-02 15:04:05 -07:00")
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
					for i, day := range []string{"11/18", "11/19"} {
						if !tt.HasText(a.text("savedAuthCompactDeadline") + "\n" + day) {
							t.Fatalf("recorded deadline absent: %s", day)
						}
						node := accountDisclosure(t, tt, a.Accounts[i].Tool+" / "+a.Accounts[i].Name)
						t.Logf("ROW index=%d bounds=%+v visible=%t", i, node.Bounds, node.Bounds.Y+node.Bounds.H <= 500)
						if !strings.Contains(node.Description, a.Accounts[i].ReloginBy.Local().Format("2006-01-02 15:04:05 -07:00")) ||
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
		if !strings.HasSuffix(got, "2026-11-19 03:30:00 +09:00") {
			t.Fatal(got)
		}
	}
	for _, row := range []Account{{Credential: "expiring"}, {ReloginBy: testNow}} {
		if a.reloginDeadlineLabel(row) != "" || a.credentialCheckedLabel(row) != "" {
			t.Fatal("invented deadline")
		}
	}
}
