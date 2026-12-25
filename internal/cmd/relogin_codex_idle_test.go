package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestIdleManagedCodexRenewal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		watch      bool
		starts     bool
		wantStatus string
		wantReason string
		saved      bool // the renewed login is on disk despite wantReason
	}{
		{name: "due", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshed},
		{name: "due ahead of codex", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshed},
		{name: "scheduled failure", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshUnconfirmed, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "cooldown", watch: true, wantStatus: constants.ReloginWatchRetryLater},
		{name: "ancestor sync failure", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "directory sync failure", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "healthy", watch: true, wantStatus: constants.ReloginWatchNotDue},
		{name: "prepared", watch: true, wantStatus: constants.ReloginWatchRetryLater},
		{name: "expired preparation", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshed},
		{name: "copied grant", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "unknown grant", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "unmarked logins of other sign-ins", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshed},
		{name: "unmarked saved copy", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "unmarked ordinary copy", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "stale socket reference", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshed},
		{name: "unconfirmed socket reference", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "competing daemon", watch: true, wantStatus: constants.ReloginWatchUnavailable},
		{name: "named healthy login", starts: true},
		{name: "named expired preparation", starts: true},
		{name: "startup renewal", starts: true},
		{name: "unsafe effective config", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "ambiguous refresh", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "contradictory signed-out reply", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "cancelled", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "cancelled with a renewal in flight", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed, saved: true},
		{name: "still running", starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "still running in a watch", watch: true, starts: true, wantStatus: constants.ReloginWatchRefreshUnconfirmed, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "still running after an interrupted watch", watch: true, starts: true, wantReason: constants.ReloginReasonManagedRefreshUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			timedOut := &timedOutContext{Context: ctx, done: make(chan struct{})}
			expire := sync.OnceFunc(func() { close(timedOut.done) })
			defer expire()
			app := testApp(t, map[string]string{"OPENAI_API_KEY": "ambient-canary", "CODEX_HOME": t.TempDir()})
			configureBrowserVerificationFixture(t, app)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			backend := testBackend(t, app)
			start := app.Now()
			expires := start.Add(5 * time.Minute)
			if strings.Contains(tc.name, "healthy") {
				expires = start.Add(time.Hour)
			}
			capture := runningCodexLoginFixture(start.Add(-2*time.Hour), expires, "saved", "fixture-saved")
			before := runningCodexLoginFixture(start.Add(-time.Hour), expires, "managed", "fixture-managed")
			after := runningCodexLoginFixture(start, start.Add(time.Hour), "managed", "fixture-renewed")
			switch tc.name {
			case "due ahead of codex":
				before = withCodexClaimTime(t, runningCodexLoginFixture(start.Add(-time.Hour), start.Add(20*time.Minute), "managed", "fixture-managed"), "iat", start.Add(-240*time.Hour))
			case "unmarked logins of other sign-ins", "unmarked saved copy", "unmarked ordinary copy":
				signedIn := start.Add(-2 * time.Hour)
				before = withCodexClaimTime(t, before, "auth_time", signedIn)
				after = withCodexClaimTime(t, after, "auth_time", signedIn)
				// A copy whose refresh token went its own way and which lost the mark.
				unmarked := func(copied bool, login []byte) []byte {
					at := start.Add(-72 * time.Hour)
					if copied {
						at = signedIn
					}
					return withCodexClaimTime(t, bytes.ReplaceAll(login, []byte(`"login_owner_id":"saved",`), nil), "auth_time", at)
				}
				ordinary := runningCodexLoginFixture(start.Add(-2*time.Hour), expires, "saved", "fixture-ordinary")
				capture = unmarked(tc.name == "unmarked saved copy", capture)
				writeFile(t, filepath.Join(app.Env.Getenv("CODEX_HOME"), "auth.json"), string(unmarked(tc.name == "unmarked ordinary copy", ordinary)))
			case "copied grant":
				before = capture
			case "unknown grant":
				before = bytes.ReplaceAll(before, []byte(`"login_owner_id":"managed",`), nil)
			}
			if err := backend.Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			target := filepath.Join(home, codexSharedAuthFile)
			retryPath := filepath.Join(app.Paths.StateDir, reloginWatchRetryFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, target, string(before))
			switch tc.name {
			case "cooldown":
				if got := app.updateCodexWatchRetries(ctx, "main", true); got != "" {
					t.Fatalf("existing reservation = %q", got)
				}
			case "ancestor sync failure", "directory sync failure":
				failDir := app.Env.Home
				if tc.name == "directory sync failure" {
					if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
						t.Fatal(err)
					}
					failDir = app.Paths.StateDir
				}
				failReloginWatchDirectorySync(t, failDir)
			case "stale socket reference", "unconfirmed socket reference":
				_, reference := seedMissingCodexRuntime(t, home)
				path := filepath.Join(home, codexTUIReference)
				ended := tc.name == "stale socket reference"
				app.codexSocketUnusedForTest = func(context.Context, string, string) bool { return ended }
				defer func() {
					raw, err := os.ReadFile(path)
					if ended && !errors.Is(err, os.ErrNotExist) {
						t.Errorf("the reference of a server that ended remains: %v", err)
					}
					if !ended && string(raw) != reference {
						t.Error("scheduled renewal altered the reference of a server that can still run")
					}
				}()
			case "competing daemon":
				writeFile(t, filepath.Join(home, "app-server-control", "app-server-control.sock"), "")
			case "prepared":
				seedCodexWatchPreparation(t, app, "main", before, capture, start.Add(time.Minute))
			case "expired preparation", "named expired preparation":
				seedCodexWatchPreparation(t, app, "main", before, capture, start)
			case "named healthy login":
				writeFile(t, retryPath, "unreadable retry metadata")
			}

			// What kae app open says about the login agrees with what the watch does,
			// but a leftover reference counts against a due login until a pass removed it.
			blocked := slices.Contains([]string{"copied grant", "unknown grant", "unmarked saved copy", "unmarked ordinary copy", "stale socket reference", "unconfirmed socket reference", "competing daemon"}, tc.name)
			if got := app.codexLoginRenewable(ctx, "main", app.codexLoginRenewal(ctx, "main", capture)); got == blocked {
				t.Errorf("renewable = %v", got)
			}

			binary := filepath.Join(t.TempDir(), "codex")
			app.Env.LookPath = func(name string) (string, error) {
				if name != constants.ToolCodex {
					t.Fatalf("looked up unexpected executable %s", name)
				}
				if !tc.starts && !strings.HasSuffix(tc.name, "sync failure") {
					t.Fatal("ineligible login looked up Codex")
				}
				return binary, nil
			}
			if err := os.WriteFile(binary, []byte(idleCodexTestScript(tc.name)), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, binary+".next", string(after))
			oldRunner := runner.RunLeasedStdioRenewal
			t.Cleanup(func() { runner.RunLeasedStdioRenewal = oldRunner })
			calls := 0
			var work string
			var stillHeld func()
			runner.RunLeasedStdioRenewal = func(ctx context.Context, bin, cwd string, env, args []string, leases []*lock.Lock, settle, limit time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
				calls++
				work = cwd
				const answer = codex.RenewalAnswerTimeout
				deadline, _ := ctx.Deadline()
				if wait := time.Until(deadline); wait <= answer+15*time.Second || settle <= answer || limit <= wait+settle+answer {
					t.Fatalf("a renewal could be cut short: wait %s, settle %s, limit %s", wait, settle, limit)
				}
				// Codex exits within 30 seconds of its input's end.
				if settle+30*time.Second > 2*time.Minute {
					t.Fatalf("kae says to wait two minutes, but codex may run for %s", settle+30*time.Second)
				}
				for _, name := range []string{codexSharedRunLockName("main"), isolationLifecycleLockName(constants.ToolCodex), constants.ToolCodex} {
					if other, err := lock.Acquire(app.Paths.LocksDir(), name); !errors.Is(err, lock.ErrBusy) {
						other.Release()
						t.Fatalf("writer started without %s: %v", name, err)
					}
				}
				otherRuntime := *app
				otherRuntime.Paths.RuntimeDir = t.TempDir()
				if held, err := otherRuntime.acquirePreparedCodexLock(ctx, "main"); exitOf(err) != constants.ExitLockBusy {
					held.Release()
					t.Fatalf("writer did not hold the pending approval across runtime directories: %v", err)
				}
				if fence, err := otherRuntime.lockCodexStoreFence(ctx, "main"); exitOf(err) != constants.ExitLockBusy {
					if fence != nil {
						fence.lease.Release()
						fence.close()
					}
					t.Fatalf("writer did not hold the data-root credential lease: %v", err)
				}
				const wantLeases = 5
				if len(leases) != wantLeases || cwd == home {
					t.Fatal("writer lacks inherited locks or its cwd is the credential store")
				}
				if tc.watch {
					if other, err := lock.Acquire(app.Paths.LocksDir(), reloginWatchLock); !errors.Is(err, lock.ErrBusy) {
						other.Release()
						t.Fatalf("scheduled writer started without the renewal lease: %v", err)
					}
					want := fmt.Sprintf(`{"schema_version":1,"attempted_at":{"main":%q}}`, start.Format(time.RFC3339))
					if readFile(t, retryPath) != want {
						t.Fatal("expected only the account label and attempt time before writer startup")
					}
					if info, err := os.Lstat(retryPath); err != nil || info.Mode() != 0o600 {
						t.Fatalf("expected a private retry record: %v %v", info, err)
					}
				}
				switch {
				case tc.name == "cancelled":
					cancel()
				case tc.saved:
					go func() {
						for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
							if _, err := os.Stat(bin + ".sent"); err == nil {
								break
							}
						}
						cancel()
						// Leave a runner that stops the server time to do so.
						time.Sleep(300 * time.Millisecond)
						_ = os.WriteFile(bin+".release", nil, 0o600)
					}()
				case strings.HasPrefix(tc.name, "still running"):
					stillHeld = leftToServer(t, app, leases)
					switch tc.name {
					case "still running after an interrupted watch":
						cancel()
					case "still running in a watch":
						expire()
						<-ctx.Done()
					}
					return runner.ErrOwnedGroupStillRunning
				}
				if tc.name == "scheduled failure" {
					return errors.New("fixture writer exited without acknowledgement")
				}
				return osRunLeasedStdioRenewal(ctx, bin, cwd, env, args, leases, settle, limit, exchange)
			}

			if tc.name == "still running after an interrupted watch" {
				code, stdout, stderr := captureBoth(t, func() int {
					return runReloginWatch(ctx, app, commonOpts{Format: formatJSON}, nil)
				})
				if code != constants.ExitOK || stdout != "" || strings.Count(stderr, "\n") != 1 ||
					!strings.HasPrefix(stderr, "kae: note: Codex is still finishing an authentication refresh for codex/main") {
					t.Fatalf("interrupted watch exit = %d, stdout %q, stderr %q", code, stdout, stderr)
				}
			} else if tc.name == "still running in a watch" {
				// The pass ran out of time and its row says so; only an interrupt,
				// which prints no row, needs the note.
				next := 0
				var report reloginWatchReport
				var err error
				_, stderr := captureStderr(t, func() int {
					report, err = app.foregroundReloginWatchPass(timedOut, &next)
					return 0
				})
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != tc.wantStatus || stderr != "" {
					t.Fatalf("timed-out watch report = %+v, error = %v, stderr %q", report, err, stderr)
				}
			} else if tc.watch {
				next := 0
				report, err := app.foregroundReloginWatchPass(ctx, &next)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != tc.wantStatus {
					t.Fatalf("watch report = %+v, error = %v", report, err)
				}
				wantBlocked := map[string]constants.ReloginAutomaticCheckReason{
					"ancestor sync failure":        constants.ReloginAutomaticRetryRecordUnusable,
					"directory sync failure":       constants.ReloginAutomaticRetryRecordUnusable,
					"copied grant":                 constants.ReloginAutomaticStoreUnverified,
					"unknown grant":                constants.ReloginAutomaticOwnershipUnverified,
					"unmarked saved copy":          constants.ReloginAutomaticOwnershipUnverified,
					"unmarked ordinary copy":       constants.ReloginAutomaticOwnershipUnverified,
					"unconfirmed socket reference": constants.ReloginAutomaticStoreInUse,
					"competing daemon":             constants.ReloginAutomaticStoreInUse,
				}
				if got := report.Accounts[0].blocked; got != wantBlocked[tc.name] {
					t.Errorf("blocked = %q, want %q", got, wantBlocked[tc.name])
				}
				switch {
				case tc.name == "cooldown", tc.name == "directory sync failure":
					if _, err := os.Stat(retryPath); err != nil {
						t.Fatalf("expected retry record: %v", err)
					}
				case !tc.starts:
					if _, err := os.Lstat(retryPath); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("a skipped renewal left a retry record: %v", err)
					}
				case tc.name == "scheduled failure":
					restarted := testAppAtHome(app.Env.Home, map[string]string{"OPENAI_API_KEY": "ambient-canary", "CODEX_HOME": app.realToolHome(constants.ToolCodex)})
					configureBrowserVerificationFixture(t, restarted)
					restarted.Env.LookPath = app.Env.LookPath
					next = 0
					report, err := restarted.foregroundReloginWatchPass(ctx, &next)
					if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != constants.ReloginWatchRetryLater {
						t.Fatalf("restarted watch report = %+v, error = %v", report, err)
					}
				}
			} else {
				report, err := app.reloginManagedCodex(ctx, "main", func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
					t.Fatal("an unconfirmed refresh opened browser approval")
					return codex.OfficialQuotaPrincipal{}, nil
				})
				if tc.wantReason == "" {
					if err != nil || report.Method != constants.ReloginMethodAppServerRefresh || report.PreservationID != "" {
						t.Fatalf("refresh report = %+v, error = %v", report, err)
					}
				} else {
					var refusal *cmdError
					if !errors.As(err, &refusal) || refusal.reason != tc.wantReason {
						t.Fatalf("refresh reason = %v, want %s", err, tc.wantReason)
					}
				}
			}
			if work != "" {
				_, err := os.Stat(work)
				if kept := err == nil; kept != strings.HasPrefix(tc.name, "still running") {
					t.Fatalf("work directory kept = %t", kept)
				}
				_ = os.RemoveAll(work)
			}
			if stillHeld != nil {
				stillHeld()
			}
			if tc.name == "named healthy login" && readFile(t, retryPath) != "unreadable retry metadata" {
				t.Fatal("manual renewal changed the watch's retry metadata")
			}
			if (calls == 1) != tc.starts {
				t.Fatalf("started %d owned writers, want one: %t", calls, tc.starts)
			}
			want := before
			if tc.starts && (tc.wantReason == "" || tc.saved) {
				want = after
			}
			if readFile(t, target) != string(want) || !bytes.Equal(app.sharedCodexCapture(t.Context(), "main"), capture) {
				t.Fatal("managed credential or registered capture changed unexpectedly")
			}
		})
	}
}

// timedOutContext ends with DeadlineExceeded when done closes, without
// announcing a deadline, so a test reaches a pass that ran out of time after it
// was let in.
type timedOutContext struct {
	context.Context
	done chan struct{}
}

func (c *timedOutContext) Done() <-chan struct{} { return c.done }

func (c *timedOutContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func idleCodexTestScript(mode string) string {
	answer := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
	server := fmt.Sprintf(`#!/bin/sh
[ "$#" -eq 11 ] &&
[ "$1 $2 $3" = 'app-server --listen stdio://' ] &&
[ "$5" = 'chatgpt_base_url="https://chatgpt.com/backend-api/"' ] &&
[ "$7" = analytics.enabled=false ] &&
[ "$9" = 'cli_auth_credentials_store="file"' ] &&
[ "${11}" = features.secret_auth_storage=false ] &&
[ "${OPENAI_API_KEY-unset}" = unset ] &&
[ . -ef "$HOME" ] && [ . -ef "$TMPDIR" ] && [ ! . -ef "$CODEX_HOME" ] || exit 81
expect() {
    IFS= read -r request && [ "$request" = "$1" ] || exit 82
}
expect '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_relogin","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}'
printf '%%s\n' '{"id":1,"result":{}}'
expect '{"method":"initialized"}'
expect '{"id":6,"method":"config/read","params":{"includeLayers":false}}'
printf '%%s\n' '{"id":6,"result":{"config":{"cli_auth_credentials_store":"%s","chatgpt_base_url":"https://chatgpt.com/backend-api/"}}}'
expect '{"id":7,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}'
printf '%%s\n' '{"id":7,"result":%s}'
`, map[bool]string{true: "keyring", false: "file"}[mode == "unsafe effective config"], fixtureCodexActiveSession("managed"))
	if mode == "startup renewal" {
		server += `/bin/cp "$0.next" "$CODEX_HOME/auth.json" || exit 83
`
	}
	if mode == "contradictory signed-out reply" {
		return server + `expect '{"id":2,"method":"account/read","params":{"refreshToken":false}}'
printf '%s
' '{"id":2,"result":{"account":null,"userId":"fixture-contradiction","requiresOpenaiAuth":true}}'
if IFS= read -r request; then exit 84; fi
`
	}
	server += fmt.Sprintf(`expect '{"id":2,"method":"account/read","params":{"refreshToken":false}}'
printf '%%s\n' '{"id":2,"result":%s}'
expect '{"id":3,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}'
printf '%%s\n' '{"id":3,"result":%s}'
`, answer, fixtureCodexActiveSession("managed"))
	if mode != "startup renewal" {
		server += `expect '{"id":4,"method":"account/read","params":{"refreshToken":true}}'
`
		if mode == "ambiguous refresh" {
			return server + `printf '%s\n' '{"id":4,"result":{"account":null,"requiresOpenaiAuth":true}}'
exit 0
`
		}
		if mode == "cancelled with a renewal in flight" {
			// The server exits without saving if its input ends first.
			server += `exec 3<&0
{ /bin/cat <&3; : > "$0.ended"; } >/dev/null &
: > "$0.sent"
while [ ! -e "$0.release" ]; do
    [ ! -e "$0.ended" ] || exit 85
    /bin/sleep 0.02
done
/bin/cp "$0.next" "$CODEX_HOME/auth.json"
exit 0
`
		}
		server += fmt.Sprintf(`/bin/cp "$0.next" "$CODEX_HOME/auth.json" || exit 83
printf '%%s\n' '{"id":4,"result":%s}'
expect '{"id":5,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}'
printf '%%s\n' '{"id":5,"result":%s}'
`, answer, fixtureCodexActiveSession("managed"))
	}
	return server + `if IFS= read -r request; then exit 84; fi
`
}

// withCodexClaimTime adds a claim that holds a time to the tokens of a fixture login.
func withCodexClaimTime(t *testing.T, login []byte, claim string, at time.Time) []byte {
	t.Helper()
	var document map[string]any
	if err := json.Unmarshal(login, &document); err != nil {
		t.Fatal(err)
	}
	tokens := document["tokens"].(map[string]any)
	for _, name := range []string{"id_token", "access_token"} {
		parts := strings.Split(tokens[name].(string), ".")
		claims, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			t.Fatal(err)
		}
		claims = fmt.Appendf(nil, `{%q:%d,%s`, claim, at.Unix(), claims[1:])
		parts[1] = base64.RawURLEncoding.EncodeToString(claims)
		tokens[name] = strings.Join(parts, ".")
	}
	updated, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return updated
}

func seedCodexWatchPreparation(t *testing.T, app *App, account string, live, capture []byte, expiry time.Time) {
	t.Helper()
	ctx := t.Context()
	spec, err := app.codexSharedCredentialSpec(ctx, account)
	if err != nil {
		t.Fatal(err)
	}
	var source quotaSourceFile
	if _, err := source.read(ctx, spec.Target, true); err != nil {
		t.Fatal(err)
	}
	credential := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "other", "fixture-prepared")
	preparation := preparedCodexLogin{
		Identity: preparedCodexFileIdentity(&source, live, capture), ExpiresAt: expiry, Credential: credential,
	}
	payload, err := json.Marshal(preparation)
	if err != nil {
		t.Fatal(err)
	}
	store, err := app.preparedCodexStore(account)
	if err != nil {
		t.Fatal(err)
	}
	if err := testBackend(t, app).Set(ctx, store.key, payload); err != nil {
		t.Fatal(err)
	}
}
