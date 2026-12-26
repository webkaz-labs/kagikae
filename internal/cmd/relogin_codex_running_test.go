package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex/codextest"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestManagedCodexGlobalGrantChecksBothSources(t *testing.T) {
	const (
		distinctGrant = "distinct"
		sharedGrant   = "managed"
	)
	for _, tc := range []struct {
		name, recordedGrant, effectiveGrant string
		want                                codex.ManagedLoginGrantRelation
	}{
		{"recorded grant matches", sharedGrant, distinctGrant, codex.ManagedLoginGrantShared},
		{"effective grant matches", distinctGrant, sharedGrant, codex.ManagedLoginGrantShared},
		{"both distinct", distinctGrant, distinctGrant, codex.ManagedLoginGrantIndependent},
		{"one match and one ambiguous login", sharedGrant, "malformed", codex.ManagedLoginGrantUnverified},
		{"one distinct and one ambiguous login", distinctGrant, "malformed", codex.ManagedLoginGrantUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			effective := t.TempDir()
			app := testApp(t, map[string]string{"CODEX_HOME": effective})
			recorded, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("side")
			writeFile(t, filepath.Join(home, codexSharedSourceFile), recorded)
			now := app.Now()
			managed := runningCodexLoginFixture(now, now.Add(time.Hour), sharedGrant, "fixture-managed-token")
			for _, source := range []struct{ dir, grant string }{
				{recorded, tc.recordedGrant}, {effective, tc.effectiveGrant},
			} {
				payload := []byte("{}")
				if source.grant != "malformed" {
					payload = runningCodexLoginFixture(now, now.Add(time.Hour), source.grant, "fixture-global-token")
				}
				writeFile(t, filepath.Join(source.dir, codexSharedAuthFile), string(payload))
			}
			if got := app.managedLoginGrantRelationToGlobal(t.Context(), codex.Codex{}, "side", managed); got != tc.want {
				t.Fatalf("grant relation = %v, want %v", got, tc.want)
			}
			if tc.want == codex.ManagedLoginGrantIndependent {
				replacement := runningCodexLoginFixture(now, now.Add(time.Hour), sharedGrant, "fixture-global-token")
				if got := app.managedLoginGrantRelationToGlobal(t.Context(), codex.Codex{}, "side", managed, replacement); got != codex.ManagedLoginGrantShared {
					t.Fatalf("grant relation with a copied replacement token = %v, want shared", got)
				}
			}
		})
	}
}

type managedGrantCompareFunc func(current, source []byte) codex.ManagedLoginGrantRelation

func (compare managedGrantCompareFunc) CompareManagedLoginGrants(current, source []byte) codex.ManagedLoginGrantRelation {
	return compare(current, source)
}

func TestManagedCodexGlobalGrantRechecksEffectiveHome(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recorded bool
	}{
		{"with recorded source", true},
		{"without recorded source", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alias := filepath.Join(t.TempDir(), "effective-home")
			effective, replacement := t.TempDir(), t.TempDir()
			if err := os.Symlink(effective, alias); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(replacement, alias+"-next"); err != nil {
				t.Fatal(err)
			}
			app := testApp(t, map[string]string{"CODEX_HOME": alias})
			now := app.Now()
			managed := runningCodexLoginFixture(now, now.Add(time.Hour), "managed", "fixture-managed-token")
			ordinary := runningCodexLoginFixture(now, now.Add(time.Hour), "ordinary", "fixture-ordinary-token")
			writeFile(t, filepath.Join(effective, codexSharedAuthFile), string(ordinary))
			writeFile(t, filepath.Join(replacement, codexSharedAuthFile), string(managed))
			home := app.codexSharedRunHome("side")
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			if tc.recorded {
				recorded, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(recorded, codexSharedAuthFile),
					string(runningCodexLoginFixture(now, now.Add(time.Hour), "recorded", "fixture-recorded-token")))
				writeFile(t, filepath.Join(home, codexSharedSourceFile), recorded)
			}
			ad := codex.Codex{}
			if got := app.managedLoginGrantRelationToGlobal(t.Context(), ad, "side", managed); got != codex.ManagedLoginGrantIndependent {
				t.Fatalf("stable effective alias: got %v, want independent", got)
			}
			compare := managedGrantCompareFunc(func(current, source []byte) codex.ManagedLoginGrantRelation {
				result := ad.CompareManagedLoginGrants(current, source)
				if bytes.Equal(source, ordinary) {
					if err := os.Rename(alias+"-next", alias); err != nil {
						t.Fatal(err)
					}
				}
				return result
			})
			if got := app.managedLoginGrantRelationToGlobal(t.Context(), compare, "side", managed); got != codex.ManagedLoginGrantUnverified {
				t.Fatalf("retargeted effective alias: got %v, want unverified", got)
			}
		})
	}
}

func TestRunningManagedCodexRelogin(t *testing.T) {
	const (
		readAccount        = "read account"
		checkBeforeRefresh = "check session before refresh"
		refreshAccount     = "refresh account"
		checkAfterRefresh  = "check session after refresh"
	)
	for _, tc := range []struct {
		name         string
		code         int
		noDial       bool
		stopBefore   string
		persistGrant string
		watchStatus  string
	}{
		{name: "refresh", code: constants.ExitOK, persistGrant: "managed"},
		{name: "watch refreshes before expiry", code: constants.ExitOK, persistGrant: "managed", watchStatus: constants.ReloginWatchRefreshed},
		{name: "watch defers to prepared approval", code: constants.ExitOK, noDial: true, watchStatus: constants.ReloginWatchRetryLater},
		{name: "watch leaves an unmarked login that is not due", noDial: true, watchStatus: constants.ReloginWatchNotDue},
		{name: "watch cooldown", noDial: true, watchStatus: constants.ReloginWatchRetryLater},
		{name: "watch directory sync failure", stopBefore: refreshAccount, watchStatus: constants.ReloginWatchUnavailable},
		{name: "unchanged", code: constants.ExitAuthMissing},
		{name: "rpc-error", code: constants.ExitAuthMissing, stopBefore: checkAfterRefresh},
		{name: "different-grant-after", code: constants.ExitAuthMissing, persistGrant: "replacement"},
		{name: "cached-different-after", code: constants.ExitAuthMissing, persistGrant: "managed"},
		{name: "colliding-token-after", code: constants.ExitAuthMissing, persistGrant: "managed"},
		{name: "wrong-server-account", code: constants.ExitAuthMissing, stopBefore: checkBeforeRefresh},
		{name: "cached-different-grant", code: constants.ExitAuthMissing, stopBefore: readAccount},
		{name: "copied-capture", code: constants.ExitUnsafeRefused, noDial: true},
		{name: "copied-global-grant", code: constants.ExitUnsafeRefused, noDial: true},
		{name: "copied-global-grant with distinct launch source", code: constants.ExitUnsafeRefused, noDial: true},
		{name: "unknown-server", code: constants.ExitLockBusy, noDial: true},
		{name: "ordinary-shared", code: constants.ExitLockBusy, noDial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			switch tc.name {
			case "rpc-error", "wrong-server-account", "cached-different-grant", "unknown-server":
				configureBrowserVerificationFixture(t, app)
			}
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			if tc.name == "refresh" {
				captureOfficialQuotaFixture(t, app, "side", officialQuotaFixtureOtherUser)
				if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "side", "auth"), []byte("{}")); err != nil {
					t.Fatal(err)
				}
			}
			home := app.codexSharedRunHome("main")
			expires := app.Now().Add(-time.Minute)
			if tc.watchStatus != "" {
				expires = app.Now().Add(4 * time.Minute)
			}
			if tc.watchStatus == constants.ReloginWatchNotDue {
				expires = app.Now().Add(48 * time.Hour)
			}
			before := runningCodexLoginFixture(app.Now().Add(-time.Hour), expires, "managed", "fixture-managed-token")
			capture := runningCodexLoginFixture(app.Now().Add(-2*time.Hour), app.Now().Add(-time.Minute), "saved", "fixture-saved-token")
			switch tc.name {
			case "copied-capture":
				capture = before
			case "watch leaves an unmarked login that is not due":
				capture = bytes.ReplaceAll(capture, []byte(`"login_owner_id":"saved",`), nil)
			}
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, target, string(before))
			switch tc.name {
			case "watch defers to prepared approval":
				seedCodexWatchPreparation(t, app, "main", before, capture, app.Now().Add(time.Minute))
			case "watch cooldown":
				if got := app.updateCodexWatchRetries(t.Context(), "main", true); got != "" {
					t.Fatalf("existing reservation = %q", got)
				}
			case "watch directory sync failure":
				if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
					t.Fatal(err)
				}
				failReloginWatchDirectorySync(t, app.Paths.StateDir)
			}
			global := filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile)
			if strings.HasPrefix(tc.name, "copied-global-grant") {
				writeFile(t, global, string(runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "managed", "fixture-global-token")))
			}
			if tc.name == "copied-global-grant with distinct launch source" {
				source, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(home, codexSharedSourceFile), source)
			}
			holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			mode := constants.RunConnectionTerminalLocal
			if tc.name == "ordinary-shared" {
				mode = constants.RunConnectionShared
			}
			var socket string
			var done <-chan error
			if tc.noDial {
				socket, _ = wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
				app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("an ineligible refresh dialed the server")
					return nil, os.ErrPermission
				}
			} else {
				socket, done = wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
					if err := peer.Upgrade(); err != nil {
						return err
					}
					principal := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
					beforeReply := principal
					if tc.name == "wrong-server-account" {
						beforeReply = officialQuotaFixturePrincipal(officialQuotaFixtureOtherUser)
					}
					active := "managed"
					if tc.name == "cached-different-grant" {
						active = "previous"
					}
					refreshReply := `{"id":4,"result":` + principal + `}`
					if tc.name == "rpc-error" {
						refreshReply = `{"id":4,"error":{"code":-32603,"message":"fixture-private-diagnostic"}}`
					}
					observedAfter := "managed"
					if tc.name == "cached-different-after" {
						observedAfter = "replacement"
					}
					for _, step := range []struct{ name, request, reply string }{
						{"initialize", `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_relogin","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`, `{"id":1,"result":{}}`},
						{"initialized", `{"method":"initialized"}`, ""},
						{"check initial session", `{"id":7,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`, `{"id":7,"result":` + fixtureCodexActiveSession(active) + `}`},
						{readAccount, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + beforeReply + `}`},
						{checkBeforeRefresh, `{"id":3,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`, `{"id":3,"result":` + fixtureCodexActiveSession(active) + `}`},
						{refreshAccount, `{"id":4,"method":"account/read","params":{"refreshToken":true}}`, refreshReply},
						{checkAfterRefresh, `{"id":5,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`, `{"id":5,"result":` + fixtureCodexActiveSession(observedAfter) + `}`},
					} {
						if step.name == tc.stopBefore {
							break
						}
						frame, err := peer.ReadFrame()
						if err != nil || frame.Op != wsrpctest.OpText || string(frame.Payload) != step.request {
							return fmt.Errorf("unexpected request at %s: %q, %v", step.name, frame.Payload, err)
						}
						if step.name == refreshAccount && tc.persistGrant != "" {
							token := "fixture-next-token"
							if tc.name == "colliding-token-after" {
								token = "fixture-saved-token"
							}
							after := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), tc.persistGrant, token)
							if err := os.WriteFile(target, after, 0o600); err != nil {
								return err
							}
						}
						if step.reply != "" {
							if err := peer.Send(wsrpctest.Text(step.reply)); err != nil {
								return err
							}
						}
					}
					frame, err := peer.ReadFrame()
					if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
						return fmt.Errorf("expected the connection to close, got %q, %v", frame.Payload, err)
					}
					return nil
				})
			}
			route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			generation := runner.CodexAppServerGeneration(route, os.Getpid())
			if tc.name == "unknown-server" {
				generation = "different generation"
			}
			observeOfficialQuotaFixtureTerminal(t, app, mode, generation)
			var report managedCodexReloginReport
			var err error
			if tc.watchStatus != "" {
				next := 0
				snapshot, watchErr := app.foregroundReloginWatchPass(t.Context(), &next)
				if watchErr != nil || len(snapshot.Accounts) != 1 || snapshot.Accounts[0].Status != tc.watchStatus {
					t.Fatalf("scheduled refresh = %+v, error = %v", snapshot, watchErr)
				}
			} else {
				report, err = app.reloginManagedCodex(t.Context(), "main", func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
					t.Fatal("running server took the browser route")
					return codex.OfficialQuotaPrincipal{}, nil
				})
			}
			if done != nil {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			if exitOf(err) != tc.code {
				t.Fatalf("relogin = %v, want exit %d", err, tc.code)
			}
			if err != nil && strings.Contains(err.Error(), "fixture-private-diagnostic") {
				t.Fatal("upstream diagnostic leaked")
			}
			if tc.watchStatus == "" && tc.code == constants.ExitOK && (report.Method != constants.ReloginMethodAppServerRefresh || report.PreservationID != "") {
				t.Fatalf("unexpected live refresh report: %+v", report)
			}
			saved, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			wantChanged := tc.persistGrant != ""
			if changed := !bytes.Equal(saved, before); changed != wantChanged {
				t.Fatalf("managed credential changed = %v, want %v", changed, wantChanged)
			}
		})
	}
}

func fixtureCodexActiveSession(owner string) string {
	return fmt.Sprintf(`{"activeSessionId":%q,"sessions":[{"sessionId":%q,"isActive":true,"userId":%q,"selectedWorkspaceAccountId":%q}]}`,
		owner, owner, officialQuotaFixtureUser, officialQuotaFixtureWorkspace)
}

func runningCodexLoginFixture(at, expires time.Time, grant, refresh string) []byte {
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, expires)
	return bytes.Replace(payload, []byte(`"tokens":{`),
		fmt.Appendf(nil, `"last_refresh":%q,"tokens":{"login_owner_id":%q,"refresh_token":%q,`, at.Format(time.RFC3339Nano), grant, refresh), 1)
}

func TestDefaultManagedCodexReloginAppliesBrowserApprovalWhenIdle(t *testing.T) {
	for _, tc := range []struct {
		name                string
		mode                string
		copiedGrant         bool
		refreshMissing      bool
		refreshMalformed    string
		closeDuringApproval bool
		replaceProfile      bool
	}{
		{name: "signed out", mode: constants.RunConnectionTerminalLocal},
		{name: "clients close during approval", mode: constants.RunConnectionTerminalLocal, closeDuringApproval: true},
		{name: "copied capture grant", mode: constants.RunConnectionTerminalLocal, copiedGrant: true},
		{name: "fresh reviewed profile replaces stale approval", mode: constants.RunConnectionTerminalLocal, copiedGrant: true, replaceProfile: true},
		{name: "expired login with no refresh token", mode: constants.RunConnectionTerminalLocal, refreshMissing: true},
		{name: "malformed refresh token", mode: constants.RunConnectionTerminalLocal, refreshMalformed: `"refresh_token":42`},
		{name: "aliased refresh token", mode: constants.RunConnectionTerminalLocal, refreshMalformed: `"Refresh_Token":"fixture-invalid-alias"`},
		{name: "ordinary shared", mode: constants.RunConnectionShared},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			env := make(map[string]string)
			app := testApp(t, env)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			capture := runningCodexLoginFixture(app.Now().Add(-2*time.Hour), app.Now().Add(-time.Minute), "saved", "fixture-saved-token")
			before := runningCodexLoginFixture(app.Now().Add(-time.Hour), app.Now().Add(-time.Minute), "managed", "fixture-managed-token")
			accountReply := `{"account":null,"requiresOpenaiAuth":true}`
			if tc.copiedGrant || tc.refreshMissing || tc.mode == constants.RunConnectionShared {
				accountReply = officialQuotaFixturePrincipal(officialQuotaFixtureUser)
			}
			switch {
			case tc.copiedGrant:
				capture = before
			case tc.refreshMissing:
				before = bytes.ReplaceAll(before, []byte(`"refresh_token":"fixture-managed-token",`), nil)
			case tc.refreshMalformed != "":
				before = bytes.ReplaceAll(before, []byte(`"refresh_token":"fixture-managed-token"`), []byte(tc.refreshMalformed))
			}
			if err := testBackend(t, app).Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			path := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, path, string(before))
			lease, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(lease.Release)
			closeClients := func() {
				t.Helper()
				if err := os.Remove(filepath.Join(home, codexTUIReference)); err != nil {
					t.Fatal(err)
				}
				lease.Release()
			}

			outcomes := make(chan error, 2)
			var connections atomic.Int32
			peer, _ := wsrpctest.ServeEach(t, func(p *wsrpctest.Peer) {
				firstCheck := connections.Add(1) == 1
				outcomes <- serveDefaultReloginReadFixture(p, accountReply, firstCheck && (tc.name == "signed out" || tc.closeDuringApproval))
			})
			socket := pointOfficialQuotaFixtureAtSocket(t, home, peer, os.Getpid(), tc.mode)
			observeOfficialQuotaFixtureTerminal(t, app, tc.mode, runner.CodexAppServerGeneration(socket, os.Getpid()))
			assertPeer := func() {
				t.Helper()
				select {
				case err := <-outcomes:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("expected a read-only check of the running Codex server")
				}
			}

			next := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "next", "fixture-new-token")
			browserRuns := 0
			browser := func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				browserRuns++
				if tc.closeDuringApproval {
					closeClients()
				}
				if err := os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), next, 0o600); err != nil {
					return codex.OfficialQuotaPrincipal{}, err
				}
				user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
				workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
				return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace}, nil
			}
			report, err := app.reloginManagedCodex(ctx, "main", browser)
			if tc.refreshMalformed != "" {
				if exitOf(err) != constants.ExitUnsafeRefused || browserRuns != 0 || readFile(t, path) != string(before) {
					t.Fatalf("malformed credential reached approval or changed store: %+v, error = %v", report, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertPeer()
			wantBrowserRuns := 1
			if !tc.closeDuringApproval {
				for attempt := range 2 {
					if attempt != 0 {
						report, err = app.reloginManagedCodex(ctx, "main", browser)
						if err != nil {
							t.Fatal(err)
						}
						assertPeer()
					}
					if report.Status != constants.ReloginStatusPrepared || report.PreservationID != "" || readFile(t, path) != string(before) {
						t.Fatalf("busy result = %+v, want prepared with the live credential intact", report)
					}
					// A verified version could not load the new login there either.
					if (tc.copiedGrant || tc.mode == constants.RunConnectionShared) && report.UnverifiedCodexVersion != "" {
						t.Fatalf("busy result blames the running version: %+v", report)
					}
					_, stdout, _ := captureBoth(t, func() int { return finishManagedCodexRelogin(commonOpts{Format: formatText}, report, nil) })
					if deadline := app.Now().Add(preparedCodexLoginLifetime).Local().Format(time.Kitchen); !strings.Contains(stdout, "until "+deadline) {
						t.Fatalf("saved approval does not give its deadline: %q", stdout)
					}
				}
				closeClients()
				if tc.replaceProfile {
					profile := app.reloginChromeProfile(constants.ToolCodex, "main")
					dir := filepath.Join(app.Env.Home, reloginChromeDataRoot, profile.Directory)
					if err := os.Rename(dir, dir+"-old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					env[reviewedChromeProfileEnv] = app.chromeReviewID(ctx, profile)
					if env[reviewedChromeProfileEnv] == "" {
						t.Fatal("the new Chrome selection could not be reviewed")
					}
					wantBrowserRuns++
				}
				report, err = app.reloginManagedCodex(ctx, "main", browser)
			}
			if err != nil || report.Status != constants.ReloginStatusApplied || report.PreservationID == "" ||
				readFile(t, path) != string(next) || browserRuns != wantBrowserRuns {
				t.Fatalf("idle result = %+v, browser runs = %d, error = %v", report, browserRuns, err)
			}
			_, preserved, err := app.preservationStore(testBackend(t, app)).Load(ctx, report.PreservationID)
			if err != nil || !bytes.Equal(preserved, before) || !bytes.Equal(app.sharedCodexCapture(ctx, "main"), capture) {
				t.Fatalf("prepared apply did not preserve the original and saved login: %v", err)
			}
		})
	}
}

func serveDefaultReloginReadFixture(peer *wsrpctest.Peer, accountReply string, cachedSignedOut bool) error {
	if err := peer.Upgrade(); err != nil {
		return err
	}
	type step struct{ request, reply string }
	steps := []step{
		{`"method":"initialize"`, `{"id":1,"result":` + fmt.Sprintf(codextest.RunningHelloFormat, unverifiedStockVersion) + `}`},
		{`{"method":"initialized"}`, ""},
	}
	if cachedSignedOut {
		steps = append(steps, step{`"id":7,"method":"accountSession/list"`, `{"id":7,"result":{"activeSessionId":null,"sessions":[]}}`})
	}
	steps = append(steps, step{`{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + accountReply + `}`})
	for _, step := range steps {
		frame, err := peer.ReadFrame()
		if err != nil || frame.Op != wsrpctest.OpText || !strings.Contains(string(frame.Payload), step.request) {
			return fmt.Errorf("unexpected sign-in check request: %q, %v", frame.Payload, err)
		}
		if step.reply != "" {
			if err := peer.Send(wsrpctest.Text(step.reply)); err != nil {
				return err
			}
		}
	}
	frame, err := peer.ReadFrame()
	if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
		return fmt.Errorf("unexpected request after sign-in check: %q, %v", frame.Payload, err)
	}
	return nil
}
