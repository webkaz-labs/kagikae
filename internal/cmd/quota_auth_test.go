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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaCollectorSavedCredentialObservation(t *testing.T) {
	for _, tc := range []struct {
		name, tool, reason                      string
		state                                   constants.QuotaWatchState
		credential                              constants.CredentialState
		refAccount                              string
		payload                                 func(time.Time) string
		cached, cooldown, missing, backendError bool
		status, reads, requests                 int
		deadline, checkRevocation, revoke       bool
	}{
		{name: "sampled", state: constants.QuotaSampled, credential: constants.CredentialExpiring, reads: 2, requests: 1, deadline: true},
		{name: "cache replay", state: constants.QuotaCacheReplay, credential: constants.CredentialExpiring, cached: true, reads: 1, deadline: true},
		{name: "cooldown", state: constants.QuotaCooldown, credential: constants.CredentialExpiring, cooldown: true, reads: 1, deadline: true},
		{name: "HTTP 401", state: constants.QuotaRequestFailed, credential: constants.CredentialExpiring, status: http.StatusUnauthorized, reads: 2, requests: 1, deadline: true},
		{name: "HTTP 403", state: constants.QuotaRequestFailed, credential: constants.CredentialExpiring, status: http.StatusForbidden, reads: 2, requests: 1, deadline: true},
		{name: "expired access known refresh expiry", state: constants.QuotaWatchUnavailable, credential: constants.CredentialExpiring, reason: constants.QuotaSavedAccessExpired, payload: func(now time.Time) string { return refreshBackedClaudeCred(now, 3*24*time.Hour) }, reads: 1, deadline: true},
		{name: "expired access at unverified address", state: constants.QuotaWatchUnavailable, credential: constants.CredentialExpiring, refAccount: "side", reason: constants.QuotaCaptureUnverified, payload: func(now time.Time) string { return refreshBackedClaudeCred(now, 3*24*time.Hour) }, reads: 1, deadline: true},
		{name: "stale marker no deadline", state: constants.QuotaWatchUnavailable, credential: constants.CredentialStale, reason: constants.QuotaSavedCredentialUnusable, payload: func(time.Time) string { return `{"expiresAt":0,"accessToken":"","refreshToken":""}` }, reads: 1},
		{name: "Codex unpublished refresh expiry", tool: constants.ToolCodex, state: constants.QuotaSampled, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"refresh_token":%q,"account_id":%q}}`, jwtWithExp(now.Add(3*24*time.Hour)), quotaTokenCanary, quotaIdentityCanary)
		}, reads: 2, requests: 1},
		{name: "Codex usage scope missing workspace", tool: constants.ToolCodex, state: constants.QuotaWatchUnavailable, credential: constants.CredentialExpiring, deadline: true, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q}}`, jwtWithExp(now.Add(3*24*time.Hour)))
		}, reads: 2, checkRevocation: true, revoke: true},
		{name: "Codex API key unknown", tool: constants.ToolCodex, state: constants.QuotaWatchUnavailable, reason: constants.QuotaSavedCredentialUnusable, payload: func(time.Time) string { return fmt.Sprintf(`{"OPENAI_API_KEY":%q}`, quotaTokenCanary) }, reads: 2},
		{name: "missing backend value", state: constants.QuotaWatchUnavailable, reason: constants.QuotaSavedCredentialMissing, missing: true, reads: 1, checkRevocation: true, revoke: true},
		{name: "backend read error", state: constants.QuotaWatchUnavailable, reason: constants.QuotaSavedCredentialUnreadable, backendError: true, reads: 2, checkRevocation: true},
		{name: "dateable without UsageProber", tool: constants.ToolOpencode, state: constants.QuotaWatchUnavailable, reason: constants.QuotaSourceUnsupported, credential: constants.CredentialExpiring, payload: func(now time.Time) string {
			return fmt.Sprintf(`{"access":%q,"expires":%d}`, quotaTokenCanary, now.Add(3*24*time.Hour).UnixMilli())
		}, reads: 1, deadline: true},
		{name: "undateable without UsageProber", tool: constants.ToolCopilot, state: constants.QuotaWatchUnavailable, reason: constants.QuotaSourceUnsupported, reads: 0},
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
			if credential != string(tc.credential) || (deadline != "") != tc.deadline {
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

func TestQuotaWatchSavedCredentialUnreadableStream(t *testing.T) {
	const env = "KAE_QUOTA_SAVED_CREDENTIAL_REASON"
	const reason = "saved_credential_unreadable"
	for _, tc := range []struct {
		name, optIn, refAccount, trial            string // optIn sets KAE_QUOTA_SAVED_CREDENTIAL_REASON
		localOnly, gaps, human, absent, misplaced bool
		savedReading, cooldown, wantReason        bool
		// otherReason is the reason a published row gives instead.
		otherReason           string
		rollbackRead          int
		rollbackWithinReceipt bool
	}{
		{name: "denied canonical Keychain item", wantReason: true},
		// The reason does not depend on KAE_QUOTA_SAVED_CREDENTIAL_REASON.
		{name: "variable set", optIn: "1", wantReason: true},
		{name: "human watch", human: true, wantReason: true},
		{name: "alias Keychain item", refAccount: "side", otherReason: constants.QuotaCaptureUnverified},
		{name: "canonical-looking item from misplaced registration", misplaced: true, otherReason: constants.QuotaCaptureUnverified},
		{name: "canonical item absent", absent: true, otherReason: constants.QuotaSavedCredentialMissing},
		{name: "saved reading survives the read failure", savedReading: true, wantReason: true},
		{name: "cooldown omits the read failure", savedReading: true, cooldown: true},
		{name: "rollback before publication withholds future cache replay", savedReading: true, rollbackRead: 5},
		{name: "rollback before tick completion withholds future cache replay", savedReading: true, rollbackRead: 4},
		{name: "rollback between admission and response withholds cached receipt", savedReading: true, rollbackRead: 5, rollbackWithinReceipt: true},
		{name: "local-only watch", localOnly: true},
		// The projection repeats no saved-credential read, so the watch carries
		// the scheduled row's diagnosis (docs/CLI.md § kae quota Semantics).
		{name: "provider gap refresh carries the scheduled reason", gaps: true, wantReason: true},
		// The Codex file trials verify their own login and carry nothing.
		{name: "live-file trial", trial: "live-file", wantReason: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]string{env: tc.optIn, constants.QuotaRefreshProjectionEnv: "1"}
			if tc.gaps {
				values[constants.QuotaRefreshGapsEnv] = "1"
			}
			app := testApp(t, values)
			refAccount := tc.refAccount
			if refAccount == "" {
				refAccount = "main"
			}
			ref := account.SecretRef(constants.ToolClaude, refAccount, credentialArtifactName(constants.ToolClaude))
			capturedAt := app.Now()
			saveQuotaWatchClaudeCapture(t, app, "main", ref)
			if tc.misplaced {
				if err := os.Rename(app.Paths.AccountDir(constants.ToolClaude, "main"), app.Paths.AccountDir(constants.ToolClaude, "side")); err != nil {
					t.Fatal(err)
				}
			}
			observedAt := capturedAt.Add(usageReadingTTL)
			rolledBackAt := observedAt.Add(-time.Second)
			if tc.savedReading {
				now := observedAt.Add(usageReadingTTL)
				reads := 0
				app.Now = func() time.Time {
					reads++
					if tc.rollbackRead > 0 && reads >= tc.rollbackRead {
						return rolledBackAt
					}
					return now
				}
				entry := usageEntry{
					Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
					CapturedAt: capturedAt, ObservedAt: observedAt, Windows: []usagelimit.Window{{
						ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 23, ResetsAt: now.Add(time.Hour),
					}},
				}
				if tc.rollbackWithinReceipt {
					rolledBackAt = observedAt.Add(time.Second)
					entry.recordClaudeReceipt(observedAt.Add(2*time.Second), observedAt.Add(3*time.Second))
				}
				if tc.cooldown {
					probedAt := now.Add(-time.Minute)
					entry.ProbedAt = &probedAt
				}
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			}
			be, err := secret.Resolve(secret.BackendKeychain, "darwin", "", nil, runnertest.DefaultProc())
			if err != nil {
				t.Fatal(err)
			}
			counter := &countingBackend{Backend: be, gets: map[string]int{}}
			app.backendForTest = counter
			fake := &runnertest.Fake{Code: 51, Stderr: "User interaction is not allowed. PRIVATE-KEYCHAIN-ERROR"}
			if tc.absent {
				fake.Stderr = "The specified item could not be found in the keychain."
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("watch sent a quota request without a readable saved credential")
				return nil, errors.New("unexpected request")
			})}
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			refresh := &quotaRefreshInput{ready: ready}
			ticks := make(chan time.Time)
			var code int
			var raw string
			runner.With(fake, func() {
				code, raw = captureStdout(t, func() int {
					opts := commonOpts{Format: formatJSON}
					if tc.localOnly {
						return runLocalQuotaWatch(t.Context(), app, opts, ticks, refresh)
					}
					if tc.human {
						opts.Format = formatText
					}
					flags := quotaFlags{includeLocalUsage: !tc.human && !tc.savedReading}
					switch tc.trial {
					case "live-file":
						flags.codexLiveFile = true
					}
					return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, flags, refresh)
				})
			})
			if code != constants.ExitOK || strings.Contains(raw, "PRIVATE-KEYCHAIN-ERROR") || strings.Contains(raw, ref) {
				t.Fatalf("unsafe or failed stream: exit=%d output=%s", code, raw)
			}
			if !tc.localOnly && (fake.Name != "security" ||
				!slices.Equal(fake.Args, []string{"find-generic-password", "-s", "kagikae", "-a", ref, "-w"}) ||
				len(counter.gets) != 1) {
				t.Fatalf("unexpected Keychain reads: %s %v, counts %v", fake.Name, fake.Args, counter.gets)
			}
			if tc.human {
				var headings []string
				for _, line := range strings.Split(raw, "\n") {
					if heading, ok := strings.CutPrefix(line, "  claude/main: "); ok {
						headings = append(headings, heading)
					}
				}
				const message = "could not read saved quota credential"
				if len(headings) != 2 || !strings.Contains(headings[0], message) || strings.Contains(headings[1], message) {
					t.Fatalf("unexpected reason on scheduled and projected headings: %s", raw)
				}
				return
			}
			for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
				var report quotaSnapshot
				if err := json.Unmarshal([]byte(line), &report); err != nil || len(report.Accounts) != 1 {
					t.Fatalf("invalid snapshot: %s (%v)", line, err)
				}
				published := report.Phase != constants.QuotaPhaseBaseline && !report.RefreshProjection
				// The JSON normal overview carries the scheduled reason on both
				// refresh paths.
				normalOverview := !tc.savedReading && tc.trial == ""
				want := tc.wantReason && (published || normalOverview && report.RefreshProjection)
				row := report.Accounts[0]
				if tc.otherReason != "" {
					if published && row.UnavailableReason != tc.otherReason || !published && row.UnavailableReason != "" {
						t.Fatalf("unexpected reason, want %q when published: %s", tc.otherReason, line)
					}
					continue
				}
				if (row.UnavailableReason == reason) != want || want && (row.State != constants.QuotaWatchUnavailable ||
					row.QuotaGeneration != accountGeneration(capturedAt) || row.RequestAuthentication != "" ||
					row.Credential != "" || row.ReloginBy != "" || len(row.Forecasts) != 0) {
					t.Fatalf("unexpected scheduled quota evidence: %s", line)
				}
				if !want && strings.Contains(line, "\"unavailable_reason\"") {
					t.Fatalf("unexpected projection or compatibility field: %s", line)
				}
				if tc.rollbackRead > 0 && published {
					if !report.ObservedAt.Equal(rolledBackAt) || row.Usage != nil || row.QuotaGeneration != "" {
						t.Fatalf("watch published evidence after the rolled-back clock: %s", line)
					}
				} else if tc.savedReading && published && (row.Usage == nil || len(row.Usage.Windows) != 1 || row.Usage.Windows[0].UsedPercent != 23 ||
					row.Usage.ObservedAt != observedAt.UTC().Format(time.RFC3339) || row.Usage.Observation == nil ||
					row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay) {
					t.Fatalf("watch lost the saved reading or promoted it to a new one: %s", line)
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

func TestQuotaWatchClaudeSavedResponseProvenance(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		legacy, expired, recaptured, conflict bool
		wantSample, wantVerified              bool
	}{
		{name: "canonical response under lease", wantSample: true, wantVerified: true},
		{name: "expired primary with usable foreign artifact", expired: true, conflict: true},
		{name: "obsolete capture after baseline", recaptured: true},
		{name: "legacy response remains display and history evidence", legacy: true, wantSample: true},
		{name: "legacy response cannot clear conflict", legacy: true, conflict: true, wantSample: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			now := app.Now()
			app.Now = func() time.Time { return now }
			const tool, name = constants.ToolClaude, "main"
			primary := credentialArtifactName(tool)
			primaryRef := account.SecretRef(tool, name, primary)
			alternativeName, alternativeAccount := "z_auth", "side"
			if tc.legacy {
				alternativeName, alternativeAccount = "auth", name
			}
			alternativeRef := account.SecretRef(tool, alternativeAccount, alternativeName)
			acc := account.Account{
				Version: 1, Tool: tool, Name: name, Driver: constants.DriverClaudeFilePatch, CapturedAt: now,
				Artifacts: map[string]account.Artifact{
					alternativeName: {Kind: constants.KindFile, Present: true, SecretRef: alternativeRef},
				},
			}
			mem := secrettest.NewMem()
			mem.Values[alternativeRef] = []byte(endOfLifeClaudeCred(now, time.Hour, quotaTokenCanary+"-alternative"))
			if !tc.legacy {
				acc.Artifacts[primary] = account.Artifact{Kind: constants.KindJSONPointer, Pointer: "/claudeAiOauth", Present: true, SecretRef: primaryRef}
				mem.Values[primaryRef] = []byte(endOfLifeClaudeCred(now, time.Hour, quotaTokenCanary))
				if tc.expired {
					mem.Values[primaryRef] = []byte(refreshBackedClaudeCred(now, time.Hour))
				}
			}
			counter := &countingBackend{Backend: mem, gets: map[string]int{}}
			app.backendForTest = counter
			dir := app.Paths.AccountDir(tool, name)
			reset := now.Add(time.Hour)
			if tc.conflict {
				acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
			}
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			if tc.conflict {
				t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
				destination := func() claudeadapter.StatuslineDestination {
					return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
				}
				for _, percent := range []int{25, 14, 25} {
					now = now.Add(time.Second)
					input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`, percent, reset.Unix())
					if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), now, destination); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chtimes(claudeadapter.Claude{}.UsageRecordPath(dir), now, now); err != nil {
					t.Fatal(err)
				}
			}
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				wantToken := quotaTokenCanary
				if tc.legacy {
					wantToken += "-alternative"
				}
				if req.Header.Get("Authorization") != "Bearer "+wantToken {
					t.Error("watch sent the wrong saved credential")
				}
				body := usageCompletionReader{
					Reader: strings.NewReader(quotaResponse(tool, 10, reset, false)),
					complete: func() {
						if tc.legacy {
							return
						}
						writer, err := lock.Acquire(app.Paths.LocksDir(), tool)
						writer.Release()
						if !errors.Is(err, lock.ErrBusy) {
							t.Error("watch released the Claude capture lease before consuming the response body")
						}
					},
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
			})}
			collector := newQuotaCollector(app)
			report, samples, err := collector.tickWithUsage(t.Context(), true, func(baseline quotaSnapshot) error {
				if !tc.recaptured {
					return nil
				}
				if len(baseline.Accounts) != 1 || baseline.Accounts[0].State != constants.QuotaPending {
					t.Fatalf("eligible capture did not appear in baseline: %+v", baseline.Accounts)
				}
				now = now.Add(time.Minute)
				acc.CapturedAt = now
				return account.Save(app.Paths.AccountDir(tool, name), acc)
			})
			if err != nil || len(report.Accounts) != 1 {
				t.Fatalf("watch account count=%d, err=%v", len(report.Accounts), err)
			}
			row := report.Accounts[0]
			if tc.conflict && (row.Usage == nil || len(row.Usage.Windows) != 0 || len(row.Usage.Conflicts) != 1 || len(row.Forecasts) != 0) {
				t.Fatalf("provider evidence displaced the disputed statusline window: %+v", row.Usage)
			}
			receipt := ""
			if row.Usage != nil && row.Usage.Observation != nil {
				receipt = row.Usage.Observation.ClaudeProviderReceivedAt
			}
			wantReceipt := ""
			if tc.wantVerified {
				wantReceipt = now.UTC().Format(time.RFC3339Nano)
			}
			if receipt != wantReceipt {
				t.Fatalf("watch Claude provider receipt = %q, want %q", receipt, wantReceipt)
			}
			if !tc.legacy && counter.gets[alternativeRef] != 0 {
				t.Error("watch read an alternative credential from a canonical registration")
			}
			if tc.expired && row.UnavailableReason != constants.QuotaSavedAccessExpired {
				t.Errorf("expired primary reason=%q", row.UnavailableReason)
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			entry, found := cache.byAccount(tool, name)
			if !tc.wantSample {
				if requests != 0 || len(samples) != 0 || found || row.State != constants.QuotaWatchUnavailable {
					t.Fatalf("capture without current access produced evidence: state=%s requests=%d samples=%d cache=%v", row.State, requests, len(samples), found)
				}
				return
			}
			if requests != 1 || len(samples) != 1 || !found || row.State != constants.QuotaSampled || len(entry.Windows) != 1 {
				t.Fatalf("eligible capture did not supply display and history: state=%s requests=%d samples=%d cache=%v", row.State, requests, len(samples), found)
			}
			if tc.wantVerified {
				if !entry.ResponseAt.Equal(now) || !entry.SnapshotAt.Equal(report.ObservedAt) || !verifiedClaudeReceipt(entry, report.ObservedAt) {
					t.Fatalf("canonical response lacks a verified receipt: %+v", entry)
				}
				counter.reset()
				cached, samples, err := collector.tick(t.Context())
				if err != nil || len(cached.Accounts) != 1 || cached.Accounts[0].State != constants.QuotaCacheReplay ||
					len(samples) != 0 || requests != 1 || counter.gets[primaryRef] != 1 {
					t.Fatalf("current cache repeated a lease read: requests=%d, primary reads=%d, samples=%d, err=%v", requests, counter.gets[primaryRef], len(samples), err)
				}
			} else if !entry.ResponseAt.IsZero() || !entry.SnapshotAt.IsZero() || verifiedClaudeReceipt(entry, report.ObservedAt) {
				t.Fatalf("legacy response received verified timestamps: %+v", entry)
			}
		})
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
		{"unknown expiry", []byte(`{"accessToken":"a","expiresAt":"unknown"}`), constants.QuotaSavedCredentialUnusable, 0},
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
				len(hits) != 1+step.altRequests || len(samples) != 1+step.altRequests || counter.gets[ref] != 1+step.altRequests {
				t.Fatalf("request/sample/read counts: requests=%d, samples=%d, alt reads=%d", len(hits), len(samples), counter.gets[ref])
			}
			if alt.Usage == nil || alt.Usage.Windows[0].UsedPercent != 23 {
				t.Fatal("lost the account-attributed value")
			}
			if step.wantReason == constants.QuotaSavedAccessExpired {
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
		{Tool: constants.ToolClaude, Account: "alt", State: constants.QuotaWatchUnavailable, UnavailableReason: constants.QuotaSavedAccessExpired, Usage: &old},
		{Tool: constants.ToolClaude, Account: "main", State: constants.QuotaWatchUnavailable, UnavailableReason: constants.QuotaSavedAccessExpired, Usage: &fresh},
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
		{0, 1, http.StatusOK, endOfLifeClaudeCred(start, 3*24*time.Hour, quotaTokenCanary), string(constants.CredentialExpiring), start.Add(3 * 24 * time.Hour).Format(time.RFC3339), string(constants.QuotaSampled)},
		{1, 1, http.StatusOK, endOfLifeClaudeCred(start, 30*24*time.Hour, quotaTokenCanary+"-rotated"), string(constants.CredentialOK), start.Add(30 * 24 * time.Hour).Format(time.RFC3339), string(constants.QuotaCredentialChanged)},
		{2, 1, http.StatusOK, fmt.Sprintf(`{"accessToken":%q,"refreshToken":%q,"expiresAt":%d}`, quotaTokenCanary+"-rotated", quotaTokenCanary, start.Add(30*24*time.Hour).UnixMilli()), "", "", string(constants.QuotaCacheReplay)},
		{10, 2, http.StatusUnauthorized, endOfLifeClaudeCred(start, 30*24*time.Hour, quotaTokenCanary+"-rotated-again"), string(constants.CredentialOK), start.Add(30 * 24 * time.Hour).Format(time.RFC3339), string(constants.QuotaCredentialChanged)},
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
		if credential != tc.credential || deadline != tc.deadline || report.Accounts[0].State != constants.QuotaWatchState(tc.state) || counter.gets[ref] != 1 || hits != tc.requests {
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
		state                             constants.QuotaWatchState
		forecast                          constants.ForecastState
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
