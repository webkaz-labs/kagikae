package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaCollectorSavedCredentialObservation(t *testing.T) {
	for _, tc := range []struct {
		name, tool, state, credential, reason   string
		refAccount                              string
		payload                                 func(time.Time) string
		cached, cooldown, missing, backendError bool
		status, reads, requests                 int
		deadline, checkRevocation, revoke       bool
	}{
		{name: "sampled", state: constants.QuotaSampled, credential: constants.CredentialExpiring, reads: 1, requests: 1, deadline: true},
		{name: "cache replay", state: constants.QuotaCacheReplay, credential: constants.CredentialExpiring, cached: true, reads: 1, deadline: true},
		{name: "cooldown", state: constants.QuotaCooldown, credential: constants.CredentialExpiring, cooldown: true, reads: 1, deadline: true},
		{name: "HTTP 401", state: constants.QuotaRequestFailed, credential: constants.CredentialExpiring, status: http.StatusUnauthorized, reads: 1, requests: 1, deadline: true},
		{name: "HTTP 403", state: constants.QuotaRequestFailed, credential: constants.CredentialExpiring, status: http.StatusForbidden, reads: 1, requests: 1, deadline: true},
		{name: "expired access known refresh expiry", state: constants.QuotaUnavailable, credential: constants.CredentialExpiring, reason: constants.QuotaSavedAccessExpired, payload: func(now time.Time) string { return refreshBackedClaudeCred(now, 3*24*time.Hour) }, reads: 1, deadline: true},
		{name: "expired access at unverified address", state: constants.QuotaUnavailable, credential: constants.CredentialExpiring, refAccount: "side", payload: func(now time.Time) string { return refreshBackedClaudeCred(now, 3*24*time.Hour) }, reads: 1, deadline: true},
		{name: "stale marker no deadline", state: constants.QuotaUnavailable, credential: constants.CredentialStale, payload: func(time.Time) string { return `{"expiresAt":0,"accessToken":"","refreshToken":""}` }, reads: 1},
		{name: "Codex unpublished refresh expiry", tool: constants.ToolCodex, state: constants.QuotaSampled, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"refresh_token":%q,"account_id":%q}}`, jwtWithExp(now.Add(3*24*time.Hour)), quotaTokenCanary, quotaIdentityCanary)
		}, reads: 1, requests: 1},
		{name: "Codex usage scope missing workspace", tool: constants.ToolCodex, state: constants.QuotaUnavailable, credential: constants.CredentialExpiring, deadline: true, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q}}`, jwtWithExp(now.Add(3*24*time.Hour)))
		}, reads: 1, checkRevocation: true, revoke: true},
		{name: "Codex API key unknown", tool: constants.ToolCodex, state: constants.QuotaUnavailable, payload: func(time.Time) string { return fmt.Sprintf(`{"OPENAI_API_KEY":%q}`, quotaTokenCanary) }, reads: 1},
		{name: "missing backend value", state: constants.QuotaUnavailable, missing: true, reads: 1, checkRevocation: true, revoke: true},
		{name: "backend read error", state: constants.QuotaUnavailable, backendError: true, reads: 2, checkRevocation: true},
		{name: "dateable without UsageProber", tool: constants.ToolOpencode, state: constants.QuotaUnavailable, credential: constants.CredentialExpiring, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"access":%q,"expires":%d}`, quotaTokenCanary, now.Add(3*24*time.Hour).UnixMilli())
		}, reads: 1, deadline: true},
		{name: "undateable without UsageProber", tool: constants.ToolCopilot, state: constants.QuotaUnavailable, reads: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			now := app.Now()
			tool := tc.tool
			if tool == "" {
				tool = constants.ToolClaude
			}
			ref := account.SecretRef(tool, "main", "auth")
			if tool == constants.ToolClaude {
				refAccount := tc.refAccount
				if refAccount == "" {
					refAccount = "main"
				}
				ref = account.SecretRef(tool, refAccount, credentialArtifactName(tool))
				saveQuotaWatchClaudeCapture(t, app, "main", ref)
			} else {
				quotaTestAccount(t, app, tool, "main", "")
			}
			payload := endOfLifeClaudeCred(now, 3*24*time.Hour, quotaTokenCanary)
			if tc.payload != nil {
				payload = tc.payload(now)
			}
			mem := secrettest.NewMem()
			if !tc.missing {
				mem.Values[ref] = []byte(payload)
			}
			backend := secrettest.FailingBackend{MemBackend: mem}
			if tc.backendError {
				backend.GetErr = fmt.Errorf("%s %s", quotaTokenCanary, quotaIdentityCanary)
			}
			operations := &accountOperationBackend{Backend: backend}
			counter := &countingBackend{Backend: operations, gets: map[string]int{}}
			app.backendForTest = counter
			metadataPath := filepath.Join(app.Paths.AccountDir(tool, "main"), "account.toml")
			metadata, err := os.ReadFile(metadataPath)
			if err != nil {
				t.Fatal(err)
			}
			if tc.cached || tc.cooldown {
				entry := usageEntry{Tool: tool, Account: "main", ProbedAt: &now}
				if tc.cached {
					entry.Origin, entry.ObservedAt = constants.UsageOriginRemote, now
					entry.Windows = []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: now.Add(5 * time.Hour)}}
				}
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			}
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				hits++
				if req.Method != http.MethodGet || !usageRequestAllowed(req) {
					t.Fatal("saved credential observation changed GET boundary")
				}
				status := tc.status
				if status == 0 {
					status = http.StatusOK
				}
				body := quotaResponse(tool, 10, now.Add(5*time.Hour), false)
				if status != http.StatusOK {
					body = strings.TrimSuffix(body, "}") + `,"message":"PRIVATE-RESPONSE-BODY"}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"X-Private": []string{"PRIVATE-RESPONSE-HEADER"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			start := time.Now()
			collector := newQuotaCollector(app)
			var revoked bool
			collector.revokeHistorySeed = func(toolAccount, string) error {
				revoked = true
				return nil
			}
			report, samples, err := collector.tick(t.Context())
			if tc.checkRevocation && revoked != tc.revoke {
				t.Errorf("restart history revoked=%v, want %v", revoked, tc.revoke)
			}
			t.Logf("backend Gets=%d HTTP requests=%d tick=%s", counter.gets[ref], hits, time.Since(start))
			if err != nil || len(report.Accounts) != 1 {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			row := report.Accounts[0]
			if row.State != tc.state || hits != tc.requests || counter.gets[ref] != tc.reads {
				t.Errorf("state=%s requests=%d reads=%d, want %s/%d/%d", row.State, hits, counter.gets[ref], tc.state, tc.requests, tc.reads)
			}
			encoded, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if got := string(fields["request_authentication"]); tc.status == http.StatusUnauthorized && got != `"rejected"` || tc.status != http.StatusUnauthorized && got != "" {
				t.Errorf("request_authentication = %q for HTTP status %d", got, tc.status)
			}
			wantReason := ""
			if tc.reason != "" {
				wantReason = fmt.Sprintf("%q", tc.reason)
			}
			if got := string(fields["unavailable_reason"]); got != wantReason {
				t.Errorf("unavailable_reason = %q, want %q", got, wantReason)
			}
			var credential, deadline string
			if raw, ok := fields["credential"]; ok {
				if err := json.Unmarshal(raw, &credential); err != nil {
					t.Fatal(err)
				}
			}
			if raw, ok := fields["relogin_by"]; ok {
				if err := json.Unmarshal(raw, &deadline); err != nil {
					t.Fatal(err)
				}
			}
			if credential != tc.credential || (deadline != "") != tc.deadline {
				t.Errorf("saved credential=%q deadline=%q, want %q date=%v", credential, deadline, tc.credential, tc.deadline)
			}
			if tc.deadline && deadline != now.Add(3*24*time.Hour).UTC().Format(time.RFC3339) {
				t.Errorf("deadline=%q", deadline)
			}
			if tc.credential == "" && (fields["credential"] != nil || fields["relogin_by"] != nil) {
				t.Errorf("unknown fields must be absent: %s", encoded)
			}
			for _, op := range operations.ops {
				if !strings.HasPrefix(op, "get ") {
					t.Errorf("observation mutated credentials: %s", op)
				}
			}
			after, err := os.ReadFile(metadataPath)
			if err != nil || string(after) != string(metadata) {
				t.Fatalf("observation changed snapshot metadata: %v", err)
			}
			if _, err := os.Stat(app.Paths.StateFile()); !os.IsNotExist(err) {
				t.Fatalf("observation created state: %v", err)
			}
			history, err := json.Marshal(samples)
			if err != nil {
				t.Fatal(err)
			}
			cache, err := os.ReadFile(app.Paths.UsageCacheFile())
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if tc.status != 0 {
				stored, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, found := stored.byAccount(tool, "main")
				if row.Usage != nil || len(row.Forecasts) != 0 || len(samples) != 0 || !found || len(entry.Windows) != 0 || entry.ProbedAt == nil || !entry.ProbedAt.Equal(now) {
					t.Fatal("failed response became a reading or lost its cooldown")
				}
				next, _, err := newQuotaCollector(app).tick(t.Context())
				if err != nil || len(next.Accounts) != 1 || next.Accounts[0].State != constants.QuotaCooldown || hits != tc.requests {
					t.Fatalf("failed probe retried within cooldown after restart: hits=%d err=%v", hits, err)
				}
				nextJSON, err := json.Marshal(next)
				if err != nil || strings.Contains(string(nextJSON), `"request_authentication"`) {
					t.Fatalf("cooldown retained request authentication: %s err=%v", nextJSON, err)
				}
			}
			for _, disk := range []string{string(history), string(cache)} {
				for _, field := range []string{`"credential"`, `"relogin_by"`, `"request_authentication"`, `"unavailable_reason"`} {
					if strings.Contains(disk, field) {
						t.Errorf("stream-only field persisted: %s", field)
					}
				}
			}
			for _, output := range []string{string(encoded), string(history), string(cache)} {
				for _, canary := range []string{quotaTokenCanary, quotaIdentityCanary, "PRIVATE-RESPONSE-BODY", "PRIVATE-RESPONSE-HEADER", "https://api.anthropic.com", "Authorization", "secret_ref", app.Env.Home} {
					if strings.Contains(output, canary) {
						t.Errorf("saved credential observation leaked %q", canary)
					}
				}
			}
		})
	}
}

func saveQuotaWatchClaudeCapture(t *testing.T, app *App, name, ref string) {
	t.Helper()
	tool := constants.ToolClaude
	artifactName := credentialArtifactName(tool)
	acc := account.Account{
		Version: 1, Tool: tool, Name: name, Driver: constants.DriverClaudeFilePatch, CapturedAt: app.Now().UTC(),
		Artifacts: map[string]account.Artifact{
			artifactName: {Kind: constants.KindJSONPointer, Pointer: "/claudeAiOauth", Present: true, SecretRef: ref},
		},
	}
	if err := account.Save(app.Paths.AccountDir(tool, name), acc); err != nil {
		t.Fatal(err)
	}
}

func TestQuotaWatchClaudeAccessExpiryKeepsAccountReadings(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	mem := secrettest.NewMem()
	counter := &countingBackend{Backend: mem, gets: map[string]int{}}
	app.backendForTest = counter
	artifactName := credentialArtifactName(constants.ToolClaude)
	mainRef := account.SecretRef(constants.ToolClaude, "main", artifactName)
	saveQuotaWatchClaudeCapture(t, app, "main", mainRef)
	mem.Values[mainRef] = []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary))
	ref := account.SecretRef(constants.ToolClaude, "alt", artifactName)
	saveQuotaWatchClaudeCapture(t, app, "alt", ref)
	valid := []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary+"-alt"))
	hits := map[string]int{}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits[req.Header.Get("Authorization")]++
		body := quotaResponse(constants.ToolClaude, 23, start.Add(5*time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	for _, step := range []struct {
		name        string
		payload     []byte
		wantReason  string
		altRequests int
	}{
		{"seed verified reading", valid, "", 1},
		{"expired with recoverable refresh", []byte(refreshBackedClaudeCred(start, 3*24*time.Hour)), constants.QuotaSavedAccessExpired, 0},
		{"unknown expiry", []byte(`{"accessToken":"a","expiresAt":"unknown"}`), "", 0},
		{"successful new reading", valid, "", 1},
	} {
		t.Run(step.name, func(t *testing.T) {
			mem.Values[ref] = step.payload
			clear(hits)
			counter.reset()
			report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(report.Accounts) != 2 {
				t.Fatalf("watch report=%+v err=%v", report, err)
			}
			alt, main := report.Accounts[0], report.Accounts[1]
			if alt.Account != "alt" || alt.UnavailableReason != step.wantReason || alt.RequestAuthentication != "" ||
				main.Account != "main" || main.State != constants.QuotaSampled || main.UnavailableReason != "" {
				t.Fatalf("unexpected account evidence: %+v", report.Accounts)
			}
			if hits["Bearer "+quotaTokenCanary] != 1 || hits["Bearer "+quotaTokenCanary+"-alt"] != step.altRequests ||
				len(hits) != 1+step.altRequests || len(samples) != 1+step.altRequests || counter.gets[ref] != 1 {
				t.Fatalf("request/sample/read counts: requests=%d, samples=%d, alt reads=%d", len(hits), len(samples), counter.gets[ref])
			}
			if alt.Usage == nil || alt.Usage.Windows[0].UsedPercent != 23 {
				t.Fatal("lost the account-attributed value")
			}
			if step.wantReason != "" {
				if alt.Credential != constants.CredentialExpiring || alt.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
					!alt.Usage.readingAt().Equal(start) {
					t.Fatal("expiry changed login freshness or replay provenance", alt)
				}
				projected, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
				if err != nil || len(projected.Accounts) != 2 || projected.Accounts[0].UnavailableReason != "" ||
					projected.Accounts[0].Usage == nil || len(hits) != 1 {
					t.Fatalf("request-free projection carried request evidence: %+v, %v", projected, err)
				}
			}
			clock = clock.Add(usageReadingTTL)
		})
	}
}

func TestQuotaWatchClaudeAccessExpiryAfterClockRollback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		admission time.Duration
	}{
		{"before admission", 4 * time.Minute},
		{"before publication", 6 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now()
			mem := secrettest.NewMem()
			app.backendForTest = mem
			ref := account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
			saveQuotaWatchClaudeCapture(t, app, "main", ref)
			mem.Values[ref] = []byte(endOfLifeClaudeCred(start, 5*time.Minute, quotaTokenCanary))
			times := []time.Duration{0, 0, 6 * time.Minute, tc.admission, 4 * time.Minute}
			app.Now = func() time.Time {
				if len(times) == 0 {
					return start.Add(4 * time.Minute)
				}
				at := start.Add(times[0])
				times = times[1:]
				return at
			}
			report, samples, err := newQuotaCollector(app).tick(t.Context())
			if err != nil || len(times) != 0 || len(report.Accounts) != 1 || len(samples) != 0 {
				t.Fatalf("watch report=%+v samples=%v remaining clock reads=%d err=%v", report, samples, len(times), err)
			}
			if row := report.Accounts[0]; row.UnavailableReason != "" || !report.ObservedAt.Equal(start.Add(4*time.Minute)) {
				t.Fatalf("published expiry after clock rollback: %+v at %v", row, report.ObservedAt)
			}
		})
	}
}

func TestQuotaWatchClaudeAccessExpiryText(t *testing.T) {
	now := time.Unix(1800000000, 0)
	fresh := usageJSON{
		Source: constants.UsageSourceCache, observedAt: now,
		Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 23, ResetsAt: now.Add(time.Hour)},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 55, ResetsAt: now.Add(24 * time.Hour)},
		},
	}
	old := fresh
	old.observedAt = now.Add(-usageReadingTTL)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{
		{Tool: constants.ToolClaude, Account: "alt", State: constants.QuotaUnavailable, UnavailableReason: constants.QuotaSavedAccessExpired, Usage: &old},
		{Tool: constants.ToolClaude, Account: "main", State: constants.QuotaUnavailable, UnavailableReason: constants.QuotaSavedAccessExpired, Usage: &fresh},
	}}
	for _, tc := range []struct{ locale, reason string }{
		{"en", "saved access token expired"},
		{"ja", "保存済みアクセストークンの期限切れ"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			if tc.locale == "ja" {
				l10ntest.UseJapanese(t)
			}
			_, output := captureStdout(t, func() int {
				printQuotaSnapshot(report)
				return constants.ExitOK
			})
			beforeMain, _, found := strings.Cut(output, "claude/main")
			if !found || !strings.Contains(beforeMain, tc.reason) || strings.Count(output, tc.reason) != 1 ||
				strings.Count(output, "23%") != 2 || strings.Count(output, "55%") != 2 {
				t.Fatalf("reason should accompany the stale reading only: %s", output)
			}
		})
	}
}

func TestQuotaCollectorSavedCredentialChangesBetweenTicks(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	ref := account.SecretRef(constants.ToolClaude, "main", "auth")
	mem := secrettest.NewMem()
	counter := &countingBackend{Backend: mem, gets: map[string]int{}}
	app.backendForTest = counter
	hits, status := 0, http.StatusOK
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 10, start.Add(5*time.Hour), false)))}, nil
	})}
	collector := newQuotaCollector(app)
	for i, tc := range []struct {
		minute, requests, status             int
		payload, credential, deadline, state string
	}{
		{0, 1, http.StatusOK, endOfLifeClaudeCred(start, 3*24*time.Hour, quotaTokenCanary), constants.CredentialExpiring, start.Add(3 * 24 * time.Hour).Format(time.RFC3339), constants.QuotaSampled},
		{1, 1, http.StatusOK, endOfLifeClaudeCred(start, 30*24*time.Hour, quotaTokenCanary+"-rotated"), constants.CredentialOK, start.Add(30 * 24 * time.Hour).Format(time.RFC3339), constants.QuotaCredentialChanged},
		{2, 1, http.StatusOK, fmt.Sprintf(`{"accessToken":%q,"refreshToken":%q,"expiresAt":%d}`, quotaTokenCanary+"-rotated", quotaTokenCanary, start.Add(30*24*time.Hour).UnixMilli()), "", "", constants.QuotaCacheReplay},
		{10, 2, http.StatusUnauthorized, endOfLifeClaudeCred(start, 30*24*time.Hour, quotaTokenCanary+"-rotated-again"), constants.CredentialOK, start.Add(30 * 24 * time.Hour).Format(time.RFC3339), constants.QuotaCredentialChanged},
	} {
		clock = start.Add(time.Duration(tc.minute) * time.Minute)
		status = tc.status
		mem.Values[ref] = []byte(tc.payload)
		counter.reset()
		report, samples, err := collector.tick(t.Context())
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("tick %d: report=%+v err=%v", i, report, err)
		}
		encoded, err := json.Marshal(report.Accounts[0])
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		credential, _ := fields["credential"].(string)
		deadline, _ := fields["relogin_by"].(string)
		if credential != tc.credential || deadline != tc.deadline || report.Accounts[0].State != tc.state || counter.gets[ref] != 1 || hits != tc.requests {
			t.Errorf("tick %d credential=%q deadline=%q state=%s reads=%d requests=%d", i, credential, deadline, report.Accounts[0].State, counter.gets[ref], hits)
		}
		if i > 0 && len(samples) != 0 {
			t.Errorf("tick %d added a sample without a successful request", i)
		}
		if tc.status == http.StatusUnauthorized {
			row := report.Accounts[0]
			if fields["request_authentication"] != "rejected" || len(row.Forecasts) != 0 || row.Usage == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay {
				t.Fatalf("rejection lost or changed the provenance of the prior reading: %+v", row)
			}
		}
	}
}

func TestQuotaForecastRestartsAfterAuthenticationRejection(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	status, used, requests := http.StatusOK, 10.0, 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		body := quotaResponse(constants.ToolCodex, used, start.Add(5*time.Hour), false)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	for _, step := range []struct {
		minute, status, requests, samples int
		used                              float64
		state, forecast                   string
	}{
		{0, http.StatusOK, 1, 1, 10, constants.QuotaSampled, constants.ForecastInsufficientHistory},
		{10, http.StatusOK, 2, 1, 20, constants.QuotaSampled, constants.ForecastInsufficientHistory},
		{20, http.StatusOK, 3, 1, 30, constants.QuotaSampled, constants.ForecastNumeric},
		{30, http.StatusUnauthorized, 4, 0, 40, constants.QuotaRequestFailed, ""},
		{31, http.StatusOK, 4, 0, 40, constants.QuotaCooldown, constants.ForecastInsufficientHistory},
		{40, http.StatusOK, 5, 1, 50, constants.QuotaSampled, constants.ForecastInsufficientHistory},
		{50, http.StatusOK, 6, 1, 60, constants.QuotaSampled, constants.ForecastInsufficientHistory},
		{60, http.StatusOK, 7, 1, 70, constants.QuotaSampled, constants.ForecastNumeric},
	} {
		clock, status, used = start.Add(time.Duration(step.minute)*time.Minute), step.status, step.used
		report, samples, err := collector.tick(t.Context())
		if err != nil || len(report.Accounts) != 1 || requests != step.requests || len(samples) != step.samples {
			t.Fatalf("minute %d: accounts=%d requests=%d samples=%d err=%v", step.minute, len(report.Accounts), requests, len(samples), err)
		}
		row := report.Accounts[0]
		if row.State != step.state || (row.RequestAuthentication == constants.QuotaRequestAuthRejected) != (status == http.StatusUnauthorized) {
			t.Fatalf("minute %d: state=%s request authentication=%q", step.minute, row.State, row.RequestAuthentication)
		}
		if step.forecast == "" {
			if len(row.Forecasts) != 0 || row.Usage == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay {
				t.Fatalf("minute %d: rejection did not preserve only the cached reading: %+v", step.minute, row)
			}
		} else if len(row.Forecasts) != 1 || row.Forecasts[0].State != step.forecast {
			t.Errorf("minute %d: forecasts=%+v, want %s", step.minute, row.Forecasts, step.forecast)
		}
	}
}

func TestInterruptedSavedQuotaCheckDoesNotRevokeRestartHistory(t *testing.T) {
	for _, mode := range []string{"cancelled", "clock rollback"} {
		t.Run(mode, func(t *testing.T) {
			app := testApp(t, nil)
			quotaTestAccount(t, app, constants.ToolClaude, "main", "")
			clock := app.Now()
			app.Now = func() time.Time { return clock }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			interrupted := false
			app.backendForTest = &quotaRetryBackend{Backend: secrettest.NewMem(), onRetry: func() {
				interrupted = true
				if mode == "cancelled" {
					cancel()
				} else {
					clock = clock.Add(-time.Second)
				}
			}}
			collector := newQuotaCollector(app)
			collector.revokeHistorySeed = func(toolAccount, string) error {
				t.Error("an interrupted check revoked restart history")
				return nil
			}
			_, samples, err := collector.tick(ctx)
			if !interrupted || len(samples) != 0 || mode == "cancelled" && !errors.Is(err, context.Canceled) || mode != "cancelled" && err != nil {
				t.Fatalf("saved scope interruption was not exercised: samples=%d err=%v", len(samples), err)
			}
		})
	}
}

func TestSavedQuotaCheckAfterIntraTickClockRollbackKeepsRestartHistory(t *testing.T) {
	app := testApp(t, nil)
	const tool = constants.ToolClaude
	quotaTestAccount(t, app, tool, "main", "-main")
	quotaTestAccount(t, app, tool, "side", "-side")
	start := app.Now()
	if err := testBackend(t, app).Delete(t.Context(), account.SecretRef(tool, "side", "auth")); err != nil {
		t.Fatal(err)
	}
	var providerReturned, responseDated bool
	app.Now = func() time.Time {
		if !providerReturned {
			return start
		}
		if !responseDated {
			responseDated = true
			return start.Add(30 * time.Second)
		}
		return start.Add(10 * time.Second)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		providerReturned = true
		body := quotaResponse(tool, 10, start.Add(5*time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.revokeHistorySeed = func(key toolAccount, _ string) error {
		t.Errorf("clock rollback revoked restart history for %v", key)
		return nil
	}
	report, samples, err := collector.tick(t.Context())
	if err != nil || !responseDated || len(samples) != 0 || len(report.Accounts) != 2 ||
		len(report.Accounts[0].Forecasts) != 1 || report.Accounts[0].Forecasts[0].State != constants.ForecastClockReversed {
		t.Fatalf("same-tick clock rollback not exercised: report=%+v samples=%d err=%v", report, len(samples), err)
	}
}

func TestQuotaWatchRevokesRestartHistoryAfter401(t *testing.T) {
	for _, tc := range []struct {
		name       string
		middle     int
		cancel     bool
		revokeSeed bool
	}{
		{"omitted tick", 0, false, false},
		{"HTTP 403", http.StatusForbidden, false, false},
		{"HTTP 401", http.StatusUnauthorized, false, true},
		{"HTTP 401 during cancellation", http.StatusUnauthorized, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().UTC()
			clock := start
			app.Now = func() time.Time { return clock }
			quotaTestAccount(t, app, constants.ToolCodex, "main", "")
			generation := accountGeneration(start)
			sample := quotaHistorySample{
				Tool: constants.ToolCodex, Account: "main", AccountGeneration: generation,
				Sample: usagelimit.Sample{At: start.Add(-30 * time.Minute), Window: usagelimit.Window{
					ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 40, ResetsAt: start.Add(24 * time.Hour),
				}},
			}
			side, priorCapture := sample, sample
			side.Account = "side"
			priorCapture.AccountGeneration = accountGeneration(start.Add(-time.Hour))
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{sample, side, priorCapture}}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, start); err != nil {
				t.Fatal(err)
			}
			run := func(minute int, status int, percent float64, cancelBeforeReturn bool) quotaSnapshot {
				t.Helper()
				clock = start.Add(time.Duration(minute) * time.Minute)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					if cancelBeforeReturn {
						cancel()
					}
					body := quotaResponse(constants.ToolCodex, percent, start.Add(5*time.Hour), false)
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				ticks := make(chan time.Time)
				close(ticks)
				code, out := captureStdout(t, func() int { return runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, ticks) })
				var result quotaSnapshot
				if code != constants.ExitOK || cancelBeforeReturn && out != "" {
					t.Fatalf("minute %d exit %d output %q", minute, code, out)
				}
				if !cancelBeforeReturn {
					if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Accounts) != 1 {
						t.Fatalf("minute %d invalid stream: %s: %v", minute, out, err)
					}
				}
				return result
			}
			run(0, http.StatusOK, 10, false)
			run(10, http.StatusOK, 20, false)
			before, err := loadQuotaHistory(app.quotaHistoryFile())
			if err != nil || len(before.Samples) != 5 {
				t.Fatalf("before rejection: %v, %+v", err, before)
			}
			if tc.middle != 0 {
				result := run(20, tc.middle, 30, tc.cancel)
				if !tc.cancel && (result.Accounts[0].RequestAuthentication == constants.QuotaRequestAuthRejected) != tc.revokeSeed {
					t.Fatal("wrong request authentication outcome")
				}
			}
			after, err := loadQuotaHistory(app.quotaHistoryFile())
			if err != nil || len(after.Samples) != len(before.Samples) {
				t.Fatalf("a failed request changed the observation count: %v, %+v", err, after)
			}
			for i, want := range before.Samples {
				if tc.revokeSeed && want.Account == "main" && want.AccountGeneration == generation {
					want.AccountGeneration = ""
				}
				if got := after.Samples[i]; got != want {
					t.Fatalf("history point %d = %+v, want %+v", i, got, want)
				}
			}
			run(30, http.StatusOK, 40, false)
			result := run(40, http.StatusOK, 50, false)
			want := constants.ForecastNumeric
			if tc.revokeSeed {
				want = constants.ForecastInsufficientHistory
			}
			if forecasts := result.Accounts[0].Forecasts; len(forecasts) != 1 || forecasts[0].State != want {
				t.Fatalf("restart forecast %+v, want %s", forecasts, want)
			}
			if result := run(50, http.StatusOK, 60, false); result.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
				t.Fatal("three new observations did not restore the forecast")
			}
		})
	}
}

func TestQuotaWatchReportsRevocationWriteFailureDuringCancellation(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	path := app.quotaHistoryFile()
	history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{{
		Tool: constants.ToolCodex, Account: "main", AccountGeneration: accountGeneration(now),
		Sample: usagelimit.Sample{At: now.Add(-time.Minute), Window: usagelimit.Window{
			ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 20, ResetsAt: now.Add(time.Hour),
		}},
	}}}
	if err := writeQuotaHistory(path, &history, now); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		// Prevent an atomic rename after the watch has read its original history.
		if err := os.Rename(path, path+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		cancel()
		return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	code, out := captureStdout(t, func() int { return runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, make(chan time.Time)) })
	var result errorReport
	if code != constants.ExitError || json.Unmarshal([]byte(out), &result) != nil || result.Message != "cannot write quota history" {
		t.Fatalf("uncommitted revocation appeared successful: exit %d, output %q", code, out)
	}
}

func TestQuotaWatchRevokesFutureHistoryAfterClockRollback(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now().UTC()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	deadline := start.Add(5 * time.Hour)
	point := quotaHistorySample{
		Tool: constants.ToolCodex, Account: "main", AccountGeneration: accountGeneration(start),
		Sample: usagelimit.Sample{At: start.Add(5 * time.Minute), Window: usagelimit.Window{
			ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 20, ResetsAt: deadline,
		}},
	}
	next, side := point, point
	next.At, next.Window.UsedPercent = start.Add(15*time.Minute), 30
	side.Account = "side"
	path := app.quotaHistoryFile()
	want := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{point, next, side}}
	if err := writeQuotaHistory(path, &want, start.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()
		return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	code, out := captureStdout(t, func() int { return runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, make(chan time.Time)) })
	if code != constants.ExitOK || out != "" {
		t.Fatalf("cancelled after observing a 401: exit %d, output %q", code, out)
	}
	got, err := loadQuotaHistory(path)
	if err != nil || len(got.Samples) != len(want.Samples) {
		t.Fatalf("revocation lost records during clock rollback: %v, %+v", err, got)
	}
	want.Samples[0].AccountGeneration, want.Samples[1].AccountGeneration = "", ""
	for i, sample := range got.Samples {
		if sample != want.Samples[i] {
			t.Fatalf("record %d changed incorrectly: %+v", i, sample)
		}
	}
	clock = start.Add(25 * time.Minute)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolCodex, 40, deadline, false)))}, nil
	})}
	collector := newQuotaCollectorWithHistory(app, got.Samples)
	report, _, err := collector.tick(t.Context())
	if err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 ||
		report.Accounts[0].Forecasts[0].State != constants.ForecastInsufficientHistory {
		t.Fatalf("clock catch-up reused revoked history: %v, %+v", err, report)
	}
}

func TestQuotaStreamCancellationStillSuppressesUnrelatedError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	code, out := captureStdout(t, func() int {
		return runQuotaStream(ctx, commonOpts{Format: formatJSON}, nil, nil, nil, false, func(func(quotaSnapshot) error) (quotaSnapshot, error) {
			cancel()
			return quotaSnapshot{}, errors.New("fixture ordinary read failure")
		})
	})
	if code != constants.ExitOK || out != "" {
		t.Fatalf("ordinary cancellation changed: exit %d, output %q", code, out)
	}
}

func TestQuotaStreamLocalizesRevocationFailure(t *testing.T) {
	l10ntest.UseJapanese(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	code, out := captureStderr(t, func() int {
		return runQuotaStream(ctx, commonOpts{Format: formatText}, nil, nil, nil, false, func(func(quotaSnapshot) error) (quotaSnapshot, error) {
			cancel()
			return quotaSnapshot{}, quotaHistoryRevocationError{l10n.Errorf("cannot write quota history")}
		})
	})
	if code != constants.ExitError || out != "kae: 利用枠の記録を書き込めません\n" {
		t.Fatalf("localization of revocation failure: exit %d, output %q", code, out)
	}
}
