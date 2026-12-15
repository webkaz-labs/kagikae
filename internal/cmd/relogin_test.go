package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const namedClaudeReloginConfig = `
[security]
secret_backend = "file"
[profiles.main.accounts]
claude = "main"
`

func TestNamedClaudeReloginSelectsLoginCommand(t *testing.T) {
	subscription := []string{"claude", "auth", "login", "--claudeai"}
	interactive := []string{"claude", "/login"}
	for _, tc := range []struct {
		credential string
		want       []string
	}{
		{`{"claudeAiOauth":{"scopes":["user:profile","user:inference"],"subscriptionType":"team"}}`, subscription},
		{`{"claudeAiOauth":{"scopes":["user:inference"],"subscriptionType":"enterprise"}}`, subscription},
		{`{"claudeAiOauth":{"scopes":["user:inference"]}}`, subscription},
		{`{"scopes":["user:inference"],"subscriptionType":"unrecognized"}`, subscription},
		{`{"claudeAiOauth":{"scopes":["org:create_api_key","user:profile"]}}`, interactive},
		{`{"claudeAiOauth":{"scopes":["user:inference:extra"]}}`, interactive},
		{`{"claudeAiOauth":{"scopes":"user:inference"}}`, interactive},
		{`{"claudeAiOauth":{"subscriptionType":"max"}}`, interactive},
		{`{"claudeAiOauth":{"accessToken":"fixture"}}`, interactive},
	} {
		if got := namedClaudeLoginCommand([]byte(tc.credential)); !slices.Equal(got, tc.want) {
			t.Errorf("login command = %v, want %v for %s", got, tc.want, tc.credential)
		}
	}
}

func TestNamedClaudeReloginUsesOfficialBrowserFlow(t *testing.T) {
	for _, scope := range []string{constants.ReloginScopeDirectory, constants.ReloginScopeGlobal, constants.ReloginScopeIsolated} {
		t.Run(scope, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			chdirTemp(t)
			seen := []string{}
			credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			var boundHome string
			if scope != constants.ReloginScopeGlobal {
				_, boundHome, credFile = boundStoreForClaudeMain(t, app)
				withInteractive(t, loginInto(t, constants.ToolClaude, reloggedToken, "main-uuid", time.Now().Add(time.Hour), &seen))
			} else {
				withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &seen))
			}
			if scope == constants.ReloginScopeIsolated {
				st, err := app.mutateState(func(s *state.State) { s.Synced = map[string]string{constants.ToolClaude: "main"} })
				if err != nil {
					t.Fatal(err)
				}
				if err := app.regenGlobalFragment(st); err != nil {
					t.Fatal(err)
				}
				home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main")
				if err := os.MkdirAll(home, 0o700); err != nil {
					t.Fatal(err)
				}
				code, preview, stderr := captureBoth(t, func() int {
					return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", scope, "--dry-run", "--json"}, testNewApp)
				})
				mustExit(t, constants.ExitOK, code, preview+stderr)
				if !strings.Contains(preview, `"apply_supported": true`) || strings.Contains(preview, credFile) || stderr != "" {
					t.Fatalf("verified shared-store preview: %s, %s", preview, stderr)
				}
				settings := filepath.Join(boundHome, "settings.json")
				writeFile(t, settings, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/tmp/other-store"}}`)
				checkReloginPreview(t, app, constants.ToolClaude, scope, constants.ExitOK, scope, "unknown", "")
				if err := os.Remove(settings); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, credFile, strings.Replace(
				readFile(t, credFile), `"claudeAiOauth":{`, `"claudeAiOauth":{"scopes":["user:inference"],`, 1,
			))
			code, out, stderr := captureBoth(t, func() int {
				return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", scope}, testNewApp)
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			want := []string{"claude", "auth", "login", "--claudeai"}
			if len(seen) < len(want) || !slices.Equal(seen[:len(want)], want) {
				t.Fatalf("expected Claude's official login, got %v", seen)
			}
			if got := readFile(t, credFile); !strings.Contains(got, reloggedToken) {
				t.Fatal("the selected store did not retain the new credential")
			}
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
				t.Fatal("the expected account did not capture the new credential")
			}
			if strings.Contains(out+stderr, reloggedToken) {
				t.Fatal("a credential reached the output")
			}
		})
	}
}

// An open ordinary Claude session can refresh its credentials while the
// official sign-in fails. The command keeps a usable live login and asks for a
// retry. Only a completed sign-in captures the newer credential.
func TestNamedGlobalClaudeReloginKeepsTheWorkingLoginAnOpenSessionRefreshed(t *testing.T) {
	const refreshedToken = "sk-ant-oat01-OPEN-SESSION-ffff"
	ownProfile := claudeOAuthAccount("main-uuid", "main-uuid@example.com")
	otherProfile := claudeOAuthAccount("side-uuid", "main-uuid@example.com")
	for _, tc := range []struct {
		name      string
		loginExit int
		want      int
		foreign   bool
		rotated   bool
		missing   bool
		noProfile bool
		canceled  bool
		// profile writes only the account profile, as a partial login can.
		profile string
		// absent removes the live credential before the login; stale makes the
		// live credential older than the snapshot; noop writes nothing.
		absent, stale, noop bool
		startingProfile     string
	}{
		{name: "official login failed", loginExit: 1, want: constants.ExitAuthUnchanged},
		{name: "official login failed while Claude rotated its refresh grant", loginExit: 1, want: constants.ExitAuthUnchanged, rotated: true},
		{name: "official login succeeded", want: constants.ExitOK, rotated: true},
		{name: "failed login changed the account profile", loginExit: 1, want: constants.ExitUnsafeRefused, foreign: true, rotated: true},
		{name: "failed login removed the credential", loginExit: 1, want: constants.ExitAuthMissing, missing: true},
		{name: "failed login left a credential without the profile", loginExit: 1, want: constants.ExitAuthUnchanged, noProfile: true},
		{name: "canceled after the open session refreshed", loginExit: -1, want: constants.ExitAuthUnchanged, rotated: true, canceled: true},
		{name: "canceled after another account was written", loginExit: -1, want: constants.ExitUnsafeRefused, foreign: true, rotated: true, canceled: true},
		{name: "canceled after only another account's profile was written", loginExit: -1, want: constants.ExitUnsafeRefused, foreign: true, canceled: true, profile: otherProfile},
		{name: "failed login refreshed only the account's own profile", loginExit: 1, want: constants.ExitAuthUnchanged, profile: ownProfile},
		{name: "canceled after only another account's profile was written without a live credential", loginExit: -1, want: constants.ExitUnsafeRefused, foreign: true, canceled: true, profile: otherProfile, absent: true},
		{name: "failed login left a stale credential beside a fresher snapshot", loginExit: 1, want: constants.ExitAuthUnchanged, stale: true, noop: true},
		{name: "failed login rebuilt the account's own profile from null", loginExit: 1, want: constants.ExitAuthUnchanged, profile: ownProfile, startingProfile: "null"},
		{name: "failed login rebuilt the account's own profile from an empty object", loginExit: 1, want: constants.ExitAuthUnchanged, profile: ownProfile, startingProfile: "{}"},
		{name: "failed login wrote a foreign profile in place of null", loginExit: 1, want: constants.ExitUnsafeRefused, foreign: true, profile: otherProfile, startingProfile: "null"},
		{name: "failed login wrote a foreign profile in place of an empty object", loginExit: 1, want: constants.ExitUnsafeRefused, foreign: true, profile: otherProfile, startingProfile: "{}"},
		{name: "failed login wrote only a partial profile", loginExit: 1, want: constants.ExitAuthUnchanged, profile: `{"accountUuid":"side-uuid"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			chdirTemp(t)
			credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			writeFile(t, credFile, strings.Replace(
				readFile(t, credFile), `"claudeAiOauth":{`, `"claudeAiOauth":{"scopes":["user:inference"],`, 1,
			))
			refreshGrant := "rt-" + mainToken
			if tc.rotated {
				refreshGrant = "rt-rotated-fixture"
			}
			refreshed := fmt.Sprintf(`{"claudeAiOauth":{"scopes":["user:inference"],"accessToken":%q,"refreshToken":%q,`+
				`"expiresAt":%d,"refreshTokenExpiresAt":%d,"subscriptionType":"max"}}`,
				refreshedToken, refreshGrant, app.Now().Add(2*time.Hour).UnixMilli(), app.Now().Add(27*24*time.Hour).UnixMilli())
			if tc.absent {
				if err := os.Remove(credFile); err != nil {
					t.Fatal(err)
				}
			}
			if tc.startingProfile != "" {
				claudeJSON(t, app, `{"oauthAccount":`+tc.startingProfile+`}`)
			}
			if tc.stale {
				writeFile(t, credFile, strings.Replace(claudeOAuthPayload(mainToken, app.Now().Add(-time.Hour)),
					`"claudeAiOauth":{`, `"claudeAiOauth":{"scopes":["user:inference"],`, 1))
			}
			var before string
			written := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			if !tc.absent {
				before = readFile(t, credFile)
				// An old modification time shows whether the flow rewrote the file.
				if err := os.Chtimes(credFile, written, written); err != nil {
					t.Fatal(err)
				}
			}
			seen := []string{}
			// The terminal command reads no deadline even on a verified route.
			reads := stubOrdinaryClaudeReadback(t, "fixture-owner", dated(24*time.Hour), dated(27*24*time.Hour))
			runCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			withInteractive(t, func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error) {
				seen = append(append([]string{name}, args...), extraEnv...)
				if runner.InteractiveOutputWithheld(ctx) {
					t.Error("the terminal command must show the official login")
				}
				if tc.profile != "" {
					claudeJSON(t, app, `{"oauthAccount":`+tc.profile+`}`)
				} else if tc.missing {
					if err := os.Remove(credFile); err != nil {
						t.Fatal(err)
					}
				} else if !tc.noop {
					writeFile(t, credFile, refreshed)
				}
				if tc.foreign && tc.profile == "" {
					claudeJSON(t, app, `{"oauthAccount":`+claudeOAuthAccount("side-uuid", "you@example.com")+`}`)
				}
				if tc.noProfile {
					claudeJSON(t, app, "{}")
				}
				if tc.canceled {
					cancel()
				}
				return tc.loginExit, nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return cmdRelogin(runCtx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal}, testNewApp)
			})
			mustExit(t, tc.want, code, out+stderr)
			if reads.reads != 0 {
				t.Fatalf("the terminal command read the official status %d times", reads.reads)
			}
			if tc.noProfile && strings.Contains(out+stderr, "was captured without one") {
				t.Fatal("failed sign-in must not claim to have captured the account")
			}
			if want := []string{"claude", "auth", "login", "--claudeai"}; !tc.absent && (len(seen) < len(want) || !slices.Equal(seen[:len(want)], want)) {
				t.Fatalf("expected Claude's official login, got %v", seen)
			}
			if tc.missing {
				if !strings.Contains(out+stderr, "no live claude auth state") || strings.Contains(out+stderr, "current login was kept") {
					t.Fatalf("the command must report the missing credential: %q", stderr)
				}
				if captured := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(captured, mainToken) {
					t.Fatal("failed sign-in must leave the snapshot available for recovery")
				}
				return
			}
			profile := readFile(t, filepath.Join(app.Env.Home, ".claude.json"))
			if tc.absent {
				if _, err := os.Stat(credFile); !os.IsNotExist(err) || !strings.Contains(profile, "main-uuid") {
					t.Fatal("an identity-only foreign write must restore the profile and leave the absent credential absent")
				}
				return
			}
			live := readFile(t, credFile)
			if tc.profile != "" || tc.noop {
				refreshed = before
			}
			if info, err := os.Stat(credFile); tc.profile != "" && (err != nil || !info.ModTime().Equal(written)) {
				t.Fatal("an identity-only restore rewrote the unchanged credential")
			}
			if tc.foreign {
				wantProfile := ownProfile
				if tc.startingProfile != "" {
					wantProfile = tc.startingProfile
				}
				if !strings.Contains(live, mainToken) || strings.Contains(live, refreshedToken) || !strings.Contains(profile, wantProfile) {
					t.Fatal("the failed foreign login must restore the previous account and credential")
				}
			} else if live != refreshed {
				t.Fatal("the live login written by the flow must stay live")
			} else if tc.profile != "" && !strings.Contains(profile, tc.profile) {
				t.Fatal("the profile written by the flow must stay live")
			}
			captured := strings.Contains(snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"), refreshedToken)
			if tc.want == constants.ExitOK {
				if !captured {
					t.Fatal("a successful official login was not captured")
				}
			} else {
				if captured {
					t.Fatal("a refresh after a failed sign-in was captured as a re-login")
				}
				if !tc.foreign && !strings.Contains(out+stderr, "kae relogin claude main --scope global") {
					t.Fatalf("the refusal must name the retry: %q", stderr)
				}
			}
			if got := activeClaude(t, app); got != "main" {
				t.Fatalf("active must stay main, got %q", got)
			}
			if strings.Contains(out+stderr, refreshedToken) || strings.Contains(out+stderr, mainToken) {
				t.Fatal("a credential reached the output")
			}
		})
	}
}

// A completed named ordinary re-login whose replaced and replacement
// credentials name the same Claude user and organization keeps the
// registration's quota history: observations recorded under the replaced
// capture stay in the account-scoped report at their own times. A cached
// profile cannot vouch for another credential, and a credential without
// identifiers starts a new series.
func TestNamedGlobalClaudeReloginContinuesQuotaHistory(t *testing.T) {
	const refreshedToken = "sk-ant-oat01-CONTINUED-ffff"
	for _, tc := range []struct {
		name                          string
		credentialUser, credentialOrg string
		misbound, continued           bool
		wantRefusal                   bool
		dropProfile, staleSavedOwner  bool
		// unregistered drops the registered profile and its digest, so nothing
		// confirms the credential and the saved credential's owner decides.
		unregistered bool
		refusal      string // what the refusal's JSON says; ownership_mismatch when empty
	}{
		{name: "verified same registration", credentialUser: "main-uuid", credentialOrg: "org-1", continued: true},
		{name: "another credential despite the cached profile", credentialUser: "side-uuid", credentialOrg: "org-2", wantRefusal: true},
		{name: "another credential without a live profile", credentialUser: "side-uuid", credentialOrg: "org-2", dropProfile: true, wantRefusal: true},
		{name: "correct credential repairs earlier capture without a live profile", credentialUser: "main-uuid", credentialOrg: "org-1", dropProfile: true, staleSavedOwner: true},
		{
			name: "another credential without a live or registered profile", credentialUser: "side-uuid", credentialOrg: "org-2",
			dropProfile: true, unregistered: true, wantRefusal: true, refusal: "kae cannot confirm it is the account that snapshot records",
		},
		{name: "predecessor with a different account's credential reference", credentialUser: "main-uuid", credentialOrg: "org-1", misbound: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			chdirTemp(t)
			dir := app.Paths.AccountDir(constants.ToolClaude, "main")
			replaced, _, err := account.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			primary := credentialArtifactName(constants.ToolClaude)
			artifact := replaced.Artifacts[primary]
			if tc.misbound {
				artifact.SecretRef = account.SecretRef(constants.ToolClaude, "side", primary)
				replaced.Artifacts[primary] = artifact
			}
			if tc.unregistered {
				delete(replaced.Artifacts, claude.OAuthIdentityArtifact)
				replaced.ClaudeIdentityDigest = ""
			}
			if tc.misbound || tc.unregistered {
				if err := account.Save(dir, replaced); err != nil {
					t.Fatal(err)
				}
			}
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			oldUser, oldOrg := "main-uuid", "org-1"
			if tc.staleSavedOwner {
				oldUser, oldOrg = "side-uuid", "org-2"
			}
			storedCredential := claudeLineageCredential(false, oldUser, oldOrg)
			if err := be.Set(t.Context(), artifact.SecretRef, []byte(storedCredential)); err != nil {
				t.Fatal(err)
			}
			credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			writeFile(t, credFile, strings.Replace(readFile(t, credFile), `"claudeAiOauth":{`, `"claudeAiOauth":{"scopes":["user:inference"],`, 1))
			// Observations of the replaced capture, before the re-login.
			start := time.Now().UTC().Add(-time.Hour)
			reset := start.Add(3 * time.Hour)
			var samples []quotaHistorySample
			for i := range 4 {
				samples = append(samples, periodSample(constants.ToolClaude, accountGeneration(replaced.CapturedAt), constants.QuotaHistoryClaudeSaved,
					constants.UsageWindowFiveHour, start.Add(time.Duration(i)*5*time.Minute), reset, float64(10+i)))
			}
			if err := commitQuotaHistory(app.quotaHistoryFile(), quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: samples}); err != nil {
				t.Fatal(err)
			}
			stubOrdinaryClaudeReadback(t, "fixture-owner")
			loginUser, loginOrg, loginToken := tc.credentialUser, tc.credentialOrg, refreshedToken
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				ids := fmt.Sprintf(`,"accountUuid":%q,"organizationUuid":%q`, loginUser, loginOrg)
				writeFile(t, credFile, fmt.Sprintf(`{"claudeAiOauth":{"scopes":["user:inference","user:profile","user:sessions:claude_code"],"accessToken":%q,"refreshToken":"rt-continued",`+
					`"expiresAt":%d,"refreshTokenExpiresAt":%d,"subscriptionType":"max"%s}}`,
					loginToken, time.Now().Add(2*time.Hour).UnixMilli(), time.Now().Add(27*24*time.Hour).UnixMilli(), ids))
				if tc.dropProfile {
					writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), "{}")
				}
				return 0, nil
			})
			args := []string{"claude", "main", "--scope", constants.ReloginScopeGlobal}
			if tc.wantRefusal {
				args = append(args, "--json")
			}
			code, out, stderr := captureBoth(t, func() int {
				return cmdRelogin(t.Context(), args, testNewApp)
			})
			if tc.wantRefusal {
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				if !strings.Contains(out, cmp.Or(tc.refusal, constants.ReloginReasonOwnershipMismatch)) {
					t.Fatalf("unexpected re-login failure: %s", out)
				}
				current, _, err := account.Load(dir)
				if err != nil || !current.CapturedAt.Equal(replaced.CapturedAt) {
					t.Fatal("a mismatched sign-in changed the registration")
				}
				if saved, ok := storedPayload(t.Context(), be, current, primary); !ok || string(saved) != storedCredential {
					t.Fatal("a mismatched sign-in changed the saved credential")
				}
				for _, private := range []string{mainToken, refreshedToken, "side-uuid", "org-2"} {
					if strings.Contains(out+stderr, private) {
						t.Fatal("the refusal exposed a credential or provider identifier")
					}
				}
				live := readFile(t, credFile)
				if !strings.Contains(live, mainToken) || strings.Contains(live, refreshedToken) {
					t.Fatal("a mismatched sign-in did not restore the previous login")
				}
				return
			}
			mustExit(t, constants.ExitOK, code, out+stderr)
			current, _, err := account.Load(dir)
			if err != nil || !current.CapturedAt.After(replaced.CapturedAt) {
				t.Fatalf("the re-login did not capture a new generation: %+v %v", current, err)
			}
			if tc.dropProfile {
				loginUser, loginOrg, loginToken = "side-uuid", "org-2", "fixture-foreign-login"
				code, out, stderr = captureBoth(t, func() int {
					return cmdRelogin(t.Context(), append(args, "--json"), testNewApp)
				})
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				live := readFile(t, credFile)
				if !strings.Contains(out, constants.ReloginReasonOwnershipMismatch) ||
					!strings.Contains(live, refreshedToken) || strings.Contains(live, loginToken) ||
					!strings.Contains(live, "main-uuid") || strings.Contains(live, "side-uuid") {
					t.Fatal("a second re-login without a live profile must reject the foreign account and restore the previous credential")
				}
			}
			app.Now = func() time.Time { return time.Now() }
			report, err := app.quotaAccountHistory(constants.ToolClaude, "main")
			if err != nil || report.QuotaGeneration != accountGeneration(current.CapturedAt) {
				t.Fatalf("report = %+v %v", report, err)
			}
			if !tc.continued {
				if len(report.Periods) != 0 {
					t.Fatalf("an unproven re-login continued the history: %+v", report.Periods)
				}
				return
			}
			if len(report.Periods) != 1 || !slices.Equal(periodSegmentSizes(report.Periods[0].Current), []int{4}) ||
				!report.Periods[0].Current.Segments[0].Points[0].ObservedAt.Equal(start) {
				t.Fatalf("the re-login dropped the earlier observations: %+v", report.Periods)
			}
		})
	}
}

// JSON output hides the terminal that Claude's interactive /login needs, so a
// machine caller without the noninteractive route gets the terminal command.
func TestNamedGlobalClaudeJSONReloginRefusesTheInteractiveLogin(t *testing.T) {
	app := overlayTestApp(t)
	isolateProcessEnv(t, app)
	writeConfigFile(t, app, namedClaudeReloginConfig)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	chdirTemp(t)
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("the interactive login started without a terminal")
		return 1, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"}, testNewApp)
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if !strings.Contains(out, "Run kae relogin claude main --scope global without --json.") {
		t.Fatalf("refusal: %s", out)
	}
}

// Keychain reads and writes run as context-aware subprocesses, so the
// comparison and restoration after a canceled login need a context of their
// own that still ends.
func TestNamedClaudeCleanupOutlivesTheCanceledCaller(t *testing.T) {
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	cleanup, stop := namedClaudeCleanupContext(caller)
	defer stop()
	deadline, bounded := cleanup.Deadline()
	if cleanup.Err() != nil || !bounded || time.Until(deadline) > namedClaudeCleanupTimeout {
		t.Fatalf("cleanup context: err %v, deadline %v %v", cleanup.Err(), deadline, bounded)
	}
}

// assertGlobalClaudeReloginJSON checks the machine result Overview reads: only
// a captured official login reports applied with its deadline readback, and
// stdout carries one JSON value. An empty deadline expects no applied report.
func assertGlobalClaudeReloginJSON(t *testing.T, out, deadline string, expiresAt time.Time) {
	t.Helper()
	report := decodeReport[globalClaudeReloginReport](t, out, "relogin_claude_global_report")
	applied := managedClaudeReloginReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: "main",
		Scope: constants.ReloginScopeGlobal, Status: constants.ReloginStatusApplied,
	}
	if (report.managedClaudeReloginReport == applied) != (deadline != "") || report.LoginDeadline != deadline {
		t.Fatalf("report = %+v, want deadline %q", report, deadline)
	}
	if !report.LoginExpiresAt.Equal(expiresAt) || strings.Contains(out, `"login_expires_at"`) == expiresAt.IsZero() {
		t.Fatalf("report deadline = %v, want %v: %s", report.LoginExpiresAt, expiresAt, out)
	}
}

func TestNamedBoundClaudeReloginRequiresVerifiedCapture(t *testing.T) {
	for _, tc := range []struct {
		name, uuid string
		lifetime   time.Duration
	}{
		{"foreign account", "side-uuid", 8 * time.Hour},
		{"retained snapshot", "main-uuid", 30 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			now := time.Now()
			captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
			_, _, credFile := boundStoreForClaudeMain(t, app)
			be := testBackend(t, app)
			before := snapshotPayload(t, app, be, constants.ToolClaude, "main")
			seen := []string{}
			withInteractive(t, loginInto(t, constants.ToolClaude, reloggedToken, tc.uuid, now.Add(tc.lifetime), &seen))

			code, out, stderr := captureBoth(t, func() int {
				return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", "directory", "--json"}, testNewApp)
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if !strings.Contains(out, `"error_code": "unsafe_refused"`) {
				t.Fatalf("no structured refusal: %s", out)
			}
			if got := readFile(t, credFile); !strings.Contains(got, reloggedToken) {
				t.Fatal("the provider's new login did not remain in the bound store")
			}
			if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); got != before {
				t.Fatal("the unconfirmed login altered the snapshot")
			}
			if strings.Contains(out+stderr, reloggedToken) {
				t.Fatal("a credential reached the output")
			}
		})
	}
}

func TestNamedClaudeReloginRefusesBeforeProvider(t *testing.T) {
	sharedConfigExit := constants.ExitUnsafeRefused
	if runtime.GOOS != "darwin" {
		sharedConfigExit = constants.ExitUnsupported
	}
	for _, tc := range []struct {
		name, account, scope, authEnv    string
		bound, isolated, linkedAuth, yes bool
		settingsOverride                 string
		exit                             int
	}{
		{name: "inactive global account", account: "side", scope: "global", exit: constants.ExitNotFound},
		{name: "directory cannot fall back", account: "main", scope: "directory", exit: constants.ExitNotFound},
		{name: "global cannot override directory", account: "main", scope: "global", bound: true, exit: constants.ExitNotFound},
		{name: "bound account cannot change", account: "side", bound: true, exit: constants.ExitNotFound},
		{name: "bound auth symlink", account: "main", bound: true, linkedAuth: true, exit: constants.ExitUnsafeRefused},
		{name: "recorded isolation outside activated shell", account: "main", scope: "global", isolated: true, exit: constants.ExitUnsafeRefused},
		{name: "managed --yes without a prepared Chrome profile", account: "main", scope: "shared-config", yes: true, exit: sharedConfigExit},
		{name: "settings redirect the managed store", account: "main", scope: "shared-config", settingsOverride: "CLAUDE_SECURESTORAGE_CONFIG_DIR", exit: sharedConfigExit},
		{name: "isolated without a verified binding", account: "main", scope: "isolated", exit: constants.ExitNotFound},
		{name: "bound store without an isolated selection", account: "main", scope: "isolated", bound: true, exit: constants.ExitNotFound},
		{name: "inherited auth override", account: "main", authEnv: "ANTHROPIC_API_KEY", exit: constants.ExitUnsafeRefused},
		{name: "empty inherited config directory", account: "main", scope: "global", authEnv: "CLAUDE_CONFIG_DIR", exit: constants.ExitUnsafeRefused},
		{name: "settings redirect the global store", account: "main", scope: "global", settingsOverride: "CLAUDE_CONFIG_DIR", exit: constants.ExitUnsafeRefused},
		{name: "settings redirect the bound store", account: "main", scope: "directory", bound: true, settingsOverride: "CLAUDE_CONFIG_DIR", exit: constants.ExitUnsafeRefused},
		{name: "inherited refresh grant for global", account: "main", scope: "global", authEnv: "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", exit: constants.ExitUnsafeRefused},
		{name: "inherited refresh grant for directory", account: "main", scope: "directory", bound: true, authEnv: "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", exit: constants.ExitUnsafeRefused},
		{name: "configured refresh grant for global", account: "main", scope: "global", settingsOverride: "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", exit: constants.ExitUnsafeRefused},
		{name: "configured refresh grant for directory", account: "main", scope: "directory", bound: true, settingsOverride: "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", exit: constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			captureClaudeAt(t, app, "side", sideToken, app.Now().Add(time.Hour))
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			chdirTemp(t)
			settingsDir := filepath.Join(app.Env.Home, ".claude")
			if tc.bound {
				_, configDir, boundCred := boundStoreForClaudeMain(t, app)
				settingsDir = configDir
				if tc.linkedAuth {
					if err := os.Remove(boundCred); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filepath.Join(app.Env.Home, ".claude", ".credentials.json"), boundCred); err != nil {
						t.Fatal(err)
					}
				}
			}
			const override = "fixture-credential-override"
			if tc.settingsOverride != "" {
				writeFile(t, filepath.Join(settingsDir, "settings.json"), fmt.Sprintf(`{"env":{%q:%q}}`, tc.settingsOverride, override))
			}
			if tc.isolated {
				if _, err := app.mutateState(func(st *state.State) {
					st.Synced = map[string]string{constants.ToolClaude: "main"}
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.authEnv != "" {
				value := override
				if tc.authEnv == "CLAUDE_CONFIG_DIR" {
					value = ""
				}
				t.Setenv(tc.authEnv, value)
			}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("a refused named target must not reach the provider")
				return 1, nil
			})
			backups := backupCount(t, app)
			args := []string{"claude", tc.account}
			if tc.scope != "" {
				args = append(args, "--scope", tc.scope)
			}
			if tc.yes {
				args = append(args, "--yes")
			}
			code, out, stderr := captureBoth(t, func() int { return cmdRelogin(t.Context(), args, testNewApp) })
			mustExit(t, tc.exit, code, out+stderr)
			if strings.Contains(out+stderr, override) {
				t.Fatal("a credential override reached the output")
			}
			records, err := preservation.ListRecords(app.Paths.PreservationsDir())
			if err != nil || len(records) != 0 || backupCount(t, app) != backups || activeClaude(t, app) != "main" {
				t.Fatalf("a refused named target changed live selection or created recovery data: %v", err)
			}
		})
	}
}

func TestNamedClaudeReloginRetryKeepsGlobalTarget(t *testing.T) {
	app := overlayTestApp(t)
	isolateProcessEnv(t, app)
	writeConfigFile(t, app, namedClaudeReloginConfig)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	chdirTemp(t)
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 1, nil })
	code, out, stderr := captureBoth(t, func() int {
		return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", "global"}, testNewApp)
	})
	mustExit(t, constants.ExitAuthUnchanged, code, out+stderr)
	if !strings.Contains(stderr, "kae relogin claude main --scope global") {
		t.Fatal("retry lost the selected account or global scope", stderr)
	}
}

// loginInto returns a RunInteractive stand-in that behaves like the real login
// flow: it writes a credential (and the identity that names its account) into the
// directory the **environment it was handed** points at, and records the argv and
// env it saw.
//
// Honoring the env rather than a path captured from the test is the point. kae's
// whole reason for exporting the isolation variable here is that the login must land
// in the bound store; a fake that wrote to a directory the test chose would pass just
// as happily if kae passed the wrong value, or none.
func loginInto(t *testing.T, tool, token, uuid string, expiresAt time.Time, seen *[]string) func(context.Context, []string, string, ...string) (int, error) {
	t.Helper()
	return func(_ context.Context, extraEnv []string, name string, args ...string) (int, error) {
		*seen = append(append([]string{name}, args...), extraEnv...)
		dir, credDir := "", ""
		for _, entry := range extraEnv {
			if rest, ok := strings.CutPrefix(entry, isolationEnvVar(tool)+"="); ok {
				dir = rest
			}
			if credVar := credentialEnvVar(tool); credVar != "" {
				if rest, ok := strings.CutPrefix(entry, credVar+"="); ok {
					credDir = rest
				}
			}
		}
		if dir == "" {
			return 1, nil // no isolation variable: the login would hit the real home
		}
		// The two halves land where the tool puts them, which is the split this fake
		// has to reproduce: the credential follows the credential variable and the
		// identity follows the home. A fake that wrote both into the home would report
		// success for a kae that exported only one of the two.
		if credDir == "" {
			credDir = dir
		}
		writeFile(t, filepath.Join(credDir, ".credentials.json"), claudeOAuthPayload(token, expiresAt))
		writeFile(t, filepath.Join(dir, ".claude.json"), claudeIdentityFile(uuid))
		return 0, nil
	}
}

// The command's reason to exist, both halves in one run: the login is driven into
// the directory's own store (so it cannot land in the real home when the pin is not
// active in this shell — mise is never active under test, which is exactly the
// hazard), and the result is captured back into the account snapshot at the moment
// it is the newest copy.
func TestReloginLogsIntoTheBoundStoreAndCapturesItBack(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	_, storeDir, credFile := boundStoreForClaudeMain(t, app)

	const refreshed = "sk-ant-oat01-RELOGGED-aaaa"
	seen := []string{}
	login := loginInto(t, constants.ToolClaude, refreshed, "main-uuid", now.Add(8*time.Hour), &seen)
	withInteractive(t, func(ctx context.Context, env []string, name string, args ...string) (int, error) {
		lease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
		lease.Release()
		if !errors.Is(err, lock.ErrBusy) {
			t.Fatalf("expected relogin to hold the exclusive account lease during login, got %v", err)
		}
		return login(ctx, env, name, args...)
	})

	code, out, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)

	// The argv, not just the effect: a test that only checked the outcome would keep
	// passing if kae stopped running the tool's own login flow.
	if len(seen) < 2 || seen[0] != "claude" || seen[1] != "/login" {
		t.Fatalf("kae must launch the tool's own login flow: %v", seen)
	}
	if want := isolationEnvVar(constants.ToolClaude) + "=" + storeDir; !slices.Contains(seen, want) {
		t.Fatalf("the login must be pointed at the bound store (%s): %v", want, seen)
	}
	if got := readFile(t, credFile); !strings.Contains(got, refreshed) {
		t.Fatalf("the login did not land in the bound store: %s", got)
	}
	be := testBackend(t, app)
	if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(got, refreshed) {
		t.Fatalf("the new login was not captured back into the snapshot: %s", got)
	}
	if !strings.Contains(stderr, "harvested") {
		t.Errorf("the capture back must be reported: %q", stderr)
	}
	// The strong wording, which kae may print only where it observed all three of: the
	// store changed, what is there now is not a tombstone, and the harvest attributed
	// it to this account. Without this assertion every gate below could be inverted
	// into always printing the weak line and nothing would fail.
	if !strings.Contains(out, "Captured the changed claude credential for claude/main from this directory's store") {
		t.Errorf("the changed credential capture must be reported: %q", out)
	}
	if strings.Contains(stderr, refreshed) {
		t.Fatalf("a credential must never reach a message: %q", stderr)
	}
}

// The repair doctor names for a disowned saved credential while the user settings
// name a managed login (credential_owner_mismatch): a relogin in a directory bound to
// the account's own store replaces the store's login and harvests it into the
// snapshot, and the finding clears. The global relogin is not an option there.
func TestReloginInABoundDirectoryReplacesADisownedSnapshotUnderAReference(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	_, storeDir := bindClaudeHere(t, app, "main")
	credFile := dirCredFile(app, constants.ToolClaude, "main", storeDir)
	saveClaudeCredentialOf(t, app, "main", "stranger-uuid", "org-1")
	if err := app.writeClaudeUserSettingsValue("main", enrollClaudeManagedLogin(t, app, "main")); err != nil {
		t.Fatal(err)
	}
	if !app.ordinaryClaudeReadsManagedLogin() {
		t.Fatal("the settings should name a managed login")
	}
	findings := func() int {
		return len(ownerMismatchRows(doctorRowsOf(buildDoctor(ctx, app, constants.ToolClaude, doctorOptIns{}).Checks)))
	}
	if got := findings(); got != 1 {
		t.Fatalf("the fixture must start with the finding, got %d", got)
	}

	const refreshed = "sk-ant-oat01-RELOGGED-aaaa"
	var seen []string
	login := loginInto(t, constants.ToolClaude, refreshed, "main-uuid", now.Add(30*time.Hour), &seen)
	withInteractive(t, func(ctx context.Context, env []string, name string, args ...string) (int, error) {
		code, err := login(ctx, env, name, args...)
		// The login carries the ids of its account, as a real one does.
		writeFile(t, credFile, `{"claudeAiOauth":`+attributedClaudeOAuthIn(refreshed, "main-uuid", "org-1", now.Add(30*time.Hour), now.Add(60*24*time.Hour))+`}`)
		return code, err
	})
	code, _, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, refreshed) {
		t.Fatalf("the new login did not replace the disowned snapshot: %s\n%s", got, stderr)
	}
	if got := findings(); got != 0 {
		t.Errorf("the finding must clear after the relogin, got %d", got)
	}
}

// A second directory reading the same store whose identity cache names another
// account makes the readers disagree, so the harvest is refused and the snapshot
// stays disowned (docs/CLI.md § kae doctor --json). The refusal must not send the
// user to kae use, which a reference makes pointless for the stale copy.
func TestReloginUnderAReferenceKeepsADisownedSnapshotWhenReadersDisagree(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	_, poisoned := bindClaudeHere(t, app, "main")
	writeFile(t, filepath.Join(poisoned, ".claude.json"), claudeIdentityFile("side-uuid"))
	_, storeDir := bindClaudeHere(t, app, "main")
	credFile := dirCredFile(app, constants.ToolClaude, "main", storeDir)
	saveClaudeCredentialOf(t, app, "main", "stranger-uuid", "org-1")
	if err := app.writeClaudeUserSettingsValue("main", enrollClaudeManagedLogin(t, app, "main")); err != nil {
		t.Fatal(err)
	}

	const refreshed = "sk-ant-oat01-RELOGGED-aaaa"
	var seen []string
	login := loginInto(t, constants.ToolClaude, refreshed, "main-uuid", now.Add(30*time.Hour), &seen)
	withInteractive(t, func(ctx context.Context, env []string, name string, args ...string) (int, error) {
		code, err := login(ctx, env, name, args...)
		writeFile(t, credFile, `{"claudeAiOauth":`+attributedClaudeOAuthIn(refreshed, "main-uuid", "org-1", now.Add(30*time.Hour), now.Add(60*24*time.Hour))+`}`)
		return code, err
	})
	code, _, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); strings.Contains(got, refreshed) {
		t.Fatalf("readers that disagree must keep the snapshot unchanged: %s", got)
	}
	if got := len(ownerMismatchRows(doctorRowsOf(buildDoctor(ctx, app, constants.ToolClaude, doctorOptIns{}).Checks))); got != 1 {
		t.Errorf("the finding must remain, got %d", got)
	}
	// The refusal names the disagreement and, under the reference, does not send the
	// user to kae use, which applies no snapshot copy there.
	if !strings.Contains(stderr, "disagree about whose login it is") || strings.Contains(stderr, "kae use") {
		t.Errorf("the refusal must name the disagreement without a kae use hint: %q", stderr)
	}
}

// A harvest that cannot save the newer login must not be reported as a capture.
// This is the case that fails if captureBackAfterRelogin stops requiring preserved.
func TestReloginDoesNotReportCaptureWhenSnapshotSaveFails(t *testing.T) {
	app := overlayTestApp(t)
	expiry := app.Now().Add(time.Hour)
	captureClaudeAt(t, app, "main", mainToken, expiry)
	_, _, store := boundStoreForClaudeMain(t, app)
	backend := testBackend(t, app)
	app.backendForTest = setFailBackend{Backend: backend, failFor: "main"}

	const newToken = "sk-ant-oat01-RELOGGED-aaaa"
	var seen []string
	withInteractive(t, loginInto(t, constants.ToolClaude, newToken, "main-uuid", expiry.Add(time.Hour), &seen))
	code, out, stderr := captureBoth(t, func() int {
		return runRelogin(context.Background(), app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if out != "Ran the claude login flow in this directory\n" {
		t.Fatalf("reported a capture without saving the credential: %q", out)
	}
	if got := snapshotPayload(t, app, backend, constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
		t.Fatal("expected the original snapshot")
	}
	if !strings.Contains(readFile(t, store), newToken) {
		t.Fatal("login did not write the directory credential")
	}
}

// A sibling can refresh the shared store while this directory's login flow fails.
// The capture is attributable to main, but its cause is not the failed login flow.
func TestReloginReportsCaptureWhenASiblingRefreshesDuringFailedFlow(t *testing.T) {
	app := overlayTestApp(t)
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	dir, storeDir, credFile := boundStoreForClaudeMain(t, app)
	_, _, siblingCred := boundStoreForClaudeMain(t, app)
	if siblingCred != credFile {
		t.Fatalf("the bindings must share a credential store: %s vs %s", siblingCred, credFile)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	identityBefore := readFile(t, filepath.Join(storeDir, ".claude.json"))
	const refreshed = "sk-ant-oat01-SIBLING-REFRESHED-aaaa"
	withInteractive(t, func(_ context.Context, extraEnv []string, name string, args ...string) (int, error) {
		if name != "claude" || !slices.Equal(args, []string{"/login"}) {
			t.Fatalf("unexpected login command: %s %v", name, args)
		}
		if !slices.Contains(extraEnv, isolationEnvVar(constants.ToolClaude)+"="+storeDir) {
			t.Fatalf("the flow must target this directory: %v", extraEnv)
		}
		// The sibling writes its shared credential; this flow changes no identity.
		writeFile(t, siblingCred, claudeOAuthPayload(refreshed, now.Add(8*time.Hour)))
		return 1, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRelogin(context.Background(), app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if !strings.Contains(stderr, "claude exited with 1") || !strings.Contains(stderr, "harvested") {
		t.Errorf("the failed flow and capture must both be reported: %q", stderr)
	}
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, refreshed) {
		t.Fatal("the sibling's refreshed credential was not captured")
	}
	if got := readFile(t, filepath.Join(storeDir, ".claude.json")); got != identityBefore {
		t.Fatal("this directory's identity must remain unchanged")
	}
	if out != "Captured the changed claude credential for claude/main from this directory's store\n" {
		t.Errorf("report the observed capture: %q", out)
	}
	if strings.Contains(out, "Logged claude in") {
		t.Errorf("the sibling's refresh must not be reported as a login: %q", out)
	}
	if strings.Contains(out+stderr, refreshed) || strings.Contains(out+stderr, "main-uuid") {
		t.Error("credential and identity values must not reach output")
	}
}

// The one thing that must be undetectable-proof: a login as somebody else. The
// store is now that account's, and filing its token under this directory's account
// name would be invisible afterwards — the token is opaque, so live, snapshot and
// doctor would all agree on a label that is simply wrong.
func TestReloginDoesNotFileAnotherAccountsLoginUnderThisAccount(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	_, _, credFile := boundStoreForClaudeMain(t, app)

	const foreign = "sk-ant-oat01-SIDE-bbbb"
	seen := []string{}
	withInteractive(t, loginInto(t, constants.ToolClaude, foreign, "side-uuid", now.Add(8*time.Hour), &seen))

	code, out, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, stderr)

	// The stdout line is the one a skimming reader keeps, so it must not name the
	// account the warning has just said this login is *not*. Two lines disagreeing is
	// worse than one weak line.
	if strings.Contains(out, "claude/main") {
		t.Errorf("the success line must not name an account kae could not attribute: %q", out)
	}
	if !strings.Contains(out, "Ran the claude login flow") {
		t.Errorf("the success line must still say what kae did: %q", out)
	}

	if got := readFile(t, credFile); !strings.Contains(got, foreign) {
		t.Fatalf("the login still belongs in the store it was made in: %s", got)
	}
	be := testBackend(t, app)
	if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
		t.Fatalf("another account's login must not reach this snapshot: %s", got)
	}
	if !strings.Contains(stderr, "belongs to an account other than claude/main") {
		t.Errorf("the refusal must say why: %q", stderr)
	}
	// Never a login remedy for a conflict: logging in again would mint a fresh chain
	// and invalidate the copy kae just left in place. The re-bind is the fix.
	if !strings.Contains(stderr, "kae pin claude") {
		t.Errorf("the remedy for a conflict is a re-bind: %q", stderr)
	}
	if strings.Contains(stderr, "relogin") {
		t.Errorf("a conflict must not be answered with another login: %q", stderr)
	}
}

// Outside a binding the command logs in the active global account
// (relogin_global_test.go); with no account active there is nothing to log in, and
// nothing may be launched.
func TestReloginRefusesOutsideABoundDirectory(t *testing.T) {
	app := overlayTestApp(t)
	chdirTemp(t)
	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})
	code, stderr := captureStderr(t, func() int {
		return runRelogin(context.Background(), app, commonOpts{Format: formatText}, "")
	})
	if code != constants.ExitNotFound {
		t.Fatalf("exit = %d, want %d: %s", code, constants.ExitNotFound, stderr)
	}
	if ran {
		t.Fatal("no login may be launched when there is no account to log in")
	}
	if !strings.Contains(stderr, "kae add <tool> <account>") {
		t.Errorf("the refusal must name the registration path: %q", stderr)
	}
}

// A tool the directory does not bind has no store here either, and running its login
// with no isolation variable set is precisely the accident this command exists to
// prevent: it would refresh the real home's login instead.
func TestReloginRefusesAToolThisDirectoryDoesNotBind(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	boundStoreForClaudeMain(t, app)
	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})

	code, stderr := captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, constants.ToolCodex)
	})
	if code != constants.ExitNotFound {
		t.Fatalf("exit = %d, want %d: %s", code, constants.ExitNotFound, stderr)
	}
	if ran {
		t.Fatal("no login may be launched for a tool this directory does not bind")
	}
	if !strings.Contains(stderr, "it binds claude") {
		t.Errorf("the refusal must say what the directory does bind: %q", stderr)
	}
}

// The store a login is driven into is the one the *fragment* describes, and the
// fragment is what mise exports — so a directory that was unpinned has no store to
// speak of even though its store tree survives on purpose (a re-pin restores its
// sessions). Without the fragment gate this would log in to a directory nothing
// points at. Unbound, the command is the global re-login, so the flow runs with
// no isolation variable at all.
func TestReloginRefusesAfterUnpin(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	_, _, credFile := boundStoreForClaudeMain(t, app)
	code, out := captureStdout(t, func() int {
		return runUnpin(ctx, app, commonOpts{Format: formatText}, false)
	})
	mustExit(t, constants.ExitOK, code, out)
	// The store survives an unpin; only the binding is gone. Without this the test
	// would be asserting the refusal for the wrong reason.
	if _, err := os.Stat(credFile); err != nil {
		t.Fatalf("unpin must keep the store: %v", err)
	}

	ran := false
	withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
		ran = true
		if len(extraEnv) != 0 {
			t.Errorf("an unpinned directory's store must not be exported: %v", extraEnv)
		}
		return 0, nil
	})
	before := readFile(t, credFile)
	code, stderr := captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	// The fake changes nothing, so the global flow refuses as auth_unchanged.
	if code != constants.ExitAuthUnchanged || !ran {
		t.Fatalf("an unpinned directory runs the global re-login: exit=%d ran=%v %s", code, ran, stderr)
	}
	if readFile(t, credFile) != before {
		t.Fatal("the surviving store must not be written")
	}
}

// A directory can bind several tools kae could log in, and two interactive login
// flows from one word is not a thing to do by default. Taking the first candidate
// instead would silently log in the tool the user did not mean.
func TestReloginRefusesToChooseBetweenTwoBoundTools(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{
		constants.ToolClaude: "main", constants.ToolCodex: "main",
	}}
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	seedCodex(t, app, "codex-token")
	code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitOK, code, out)
	boundStoreForClaudeMain(t, app)

	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})
	code, stderr := captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	if code != constants.ExitUsage || ran {
		t.Fatalf("an ambiguous directory must refuse: exit=%d ran=%v %s", code, ran, stderr)
	}
	for _, want := range []string{"claude", "codex", "relogin <tool>"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal must name the choice (%q): %q", want, stderr)
		}
	}
	// And naming one of them works, so the refusal is the ambiguity and not a
	// directory this command cannot handle at all.
	withInteractive(t, loginInto(t, constants.ToolClaude, "sk-ant-oat01-PICKED-cccc", "main-uuid",
		app.Now().Add(8*time.Hour), &[]string{}))
	code, stderr = captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude)
	})
	mustExit(t, constants.ExitOK, code, stderr)
}

// A flow the user aborted leaves the store exactly as it was, and the one claim
// this command must never make is that a login happened. The whole reason to run it
// is that the directory was already stale, so "logged in" here would send the user
// away believing it is fixed.
func TestReloginRefusesWhenTheFlowChangedNothing(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	_, _, credFile := boundStoreForClaudeMain(t, app)
	unchanged := readFile(t, credFile)

	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 1, nil // the tool exited non-zero and wrote nothing
	})
	code, stderr := captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	if !ran {
		t.Fatal("the login flow must still be launched")
	}
	if code != constants.ExitAuthUnchanged {
		t.Fatalf("exit = %d, want %d: %s", code, constants.ExitAuthUnchanged, stderr)
	}
	if !strings.Contains(stderr, "left this directory's credential unchanged") {
		t.Errorf("the refusal must say the flow changed nothing: %q", stderr)
	}
	if readFile(t, credFile) != unchanged {
		t.Fatal("nothing may have touched the store")
	}
	// Positive control: the same fixture with a flow that does write reports the
	// login, so the refusal above is the comparison and not a path that always
	// refuses.
	withInteractive(t, loginInto(t, constants.ToolClaude, "sk-ant-oat01-WROTE-dddd", "main-uuid",
		app.Now().Add(8*time.Hour), &[]string{}))
	code, out := captureStdout(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, out)
}

// An unreadable existing credential must stop the flow before it can destroy a
// copy that preservation could not save.
func TestReloginSaysSoWhenItCannotTellWhetherAnythingChanged(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	_, _, credFile := boundStoreForClaudeMain(t, app)
	// A credential path that is a *directory* reads as an error rather than as absent,
	// which is the distinction the comparison turns on: absent-then-present is a
	// change, unreadable-then-unreadable is kae not knowing.
	if err := os.Remove(credFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(credFile, 0o700); err != nil {
		t.Fatal(err)
	}

	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	if ran {
		t.Fatal("an unreadable credential must prevent login")
	}
	mustExit(t, constants.ExitUnsafeRefused, code, stderr)
	if !strings.Contains(stderr, "cannot preserve") || strings.Contains(out, "Captured") {
		t.Fatalf("refusal must describe preservation failure: %q / %q", stderr, out)
	}
}

// The store path is recomputed from a hash of this directory's current path, while
// what the tool reads there is the literal value in the fragment mise exports. A
// directory that moved keeps its fragment and gets a different pin id, so logging in
// would create a store nothing reads — and report success. `kae pin` always
// materializes the store, so its absence is the signal that the two have diverged.
func TestReloginRefusesWhenTheBoundStoreIsNotThere(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	_, storeDir, _ := boundStoreForClaudeMain(t, app)
	if err := os.RemoveAll(storeDir); err != nil {
		t.Fatal(err)
	}

	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})
	code, stderr := captureStderr(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
	})
	if code != constants.ExitNotFound || ran {
		t.Fatalf("a store that is not there must refuse before launching: exit=%d ran=%v %s", code, ran, stderr)
	}
	if !strings.Contains(stderr, "kae pin claude main") {
		t.Errorf("the remedy is a re-bind at the current path: %q", stderr)
	}
}

// The state a stale bound directory actually reaches, in both of its shapes — and
// they are one state to the classifier that already owns the question
// (readLiveCredential's liveNothing is "absent, **or** present with nothing left to
// authenticate or refresh with"). The first version of this gate tested `Revoked`
// alone, which is false for an absent payload, so an emptied store printed a login
// with no warning at all.
func TestReloginDoesNotCallAnEmptiedStoreALogin(t *testing.T) {
	tombstone := func(now time.Time) string {
		return fmt.Sprintf(
			`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"refreshTokenExpiresAt":%d}}`,
			now.Add(27*24*time.Hour).UnixMilli(),
		)
	}
	for _, tc := range []struct {
		name, wantSaid string
		leave          func(t *testing.T, now time.Time, credFile string)
	}{
		// Blanked in place: claude tries to refresh on startup, gets invalid_grant and
		// overwrites the credential with empty tokens, before the user reaches a prompt.
		{
			"tombstone", "read no usable claude token",
			func(t *testing.T, now time.Time, credFile string) { writeFile(t, credFile, tombstone(now)) },
		},
		// Removed. Reachable with no failure at all: under the file driver a successful
		// `claude /login` writes the keychain item and deletes the plaintext file kae is
		// reading, so kae's own spec resolves to something that is now absent.
		{
			"absent", "found no claude credential",
			func(t *testing.T, _ time.Time, credFile string) {
				if err := os.Remove(credFile); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			ctx := context.Background()
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			boundStoreForClaudeMain(t, app)

			withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
				// Keyed on the *credential* variable: that is where the login flow writes,
				// so it is the copy an aborted or emptied flow leaves behind. Reading the
				// home variable here would leave a file nothing looks at and let this
				// assert about a store kae never read.
				for _, entry := range extraEnv {
					if dir, ok := strings.CutPrefix(entry, credentialEnvVar(constants.ToolClaude)+"="); ok {
						tc.leave(t, app.Now(), filepath.Join(dir, ".credentials.json"))
					}
				}
				return 1, nil
			})

			code, out, stderr := captureBoth(t, func() int {
				return runRelogin(ctx, app, commonOpts{Format: formatText}, "")
			})
			mustExit(t, constants.ExitOK, code, stderr)

			// The bytes differ, so this is not the auth_unchanged path — which is exactly
			// why this needs a gate of its own.
			if code == constants.ExitAuthUnchanged {
				t.Fatalf("the store did change; this is a different failure: %s", stderr)
			}
			if strings.Contains(out, "Captured the changed claude credential") {
				t.Errorf("a store with nothing usable in it is not a login: %q", out)
			}
			if !strings.Contains(stderr, tc.wantSaid) {
				t.Errorf("kae must say what it read in the store: %q", stderr)
			}
			// And it may not claim more than it read. `Revoked` is derived from fields that
			// are empty *or absent*, so an upstream rename of the token keys reads the same
			// as a tombstone — "the login failed, run it again" would loop forever against a
			// login that is fine, on the day kae's parser is the stale thing.
			//
			// Scoped to the warning lines and matched on word boundaries: the pre-login
			// banner contains "against", and a bare substring test for "again" fails on it
			// — the same shape as asserting a path prefix and matching a sibling.
			//
			// The list below is **illustrative, not a fence**. It pins the three phrasings
			// that were actually wrong once; a reworded regression ("re-run the flow to
			// finish it") matches none of them. The real property — no imperative, and no
			// claim about what the tool can do — is not mechanically testable, so a green
			// run here is not the property holding. The line filter has the same character:
			// a warning that ever wrapped would hide its continuation from it.
			warnings := ""
			for _, line := range strings.Split(stderr, "\n") {
				if strings.HasPrefix(line, "kae: warning:") {
					warnings += line + "\n"
				}
			}
			if warnings == "" {
				t.Fatalf("no warning line to check: %q", stderr)
			}
			for _, forbidden := range []string{`\bagain\b`, `did not complete`, `cannot log in`} {
				if regexp.MustCompile(forbidden).MatchString(warnings) {
					t.Errorf("the warning may not claim more than kae read (%s): %q", forbidden, warnings)
				}
			}
			be := testBackend(t, app)
			if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
				t.Fatalf("an unusable payload must never be harvested: %s", got)
			}
		})
	}
}

// A tool whose rotation is unmeasured harvests nothing, so nothing checked whose
// login landed in the store either — and "Logged codex in for codex/main" would be
// asserting an attribution kae never made. Absence of a refusal is not confirmation,
// which is the same rule dirIdentityConfirms follows one level down.
func TestReloginDoesNotClaimAnAccountItNeverAttributed(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{
		constants.ToolClaude: "main", constants.ToolCodex: "main",
	}}
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	seedCodex(t, app, "codex-token")
	code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitOK, code, out)
	boundStoreForClaudeMain(t, app)

	withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
		for _, entry := range extraEnv {
			if dir, ok := strings.CutPrefix(entry, isolationEnvVar(constants.ToolCodex)+"="); ok {
				writeFile(t, filepath.Join(dir, "auth.json"),
					`{"tokens":{"access_token":"codex-relogged"}}`)
			}
		}
		return 0, nil
	})
	code, stdout, stderr := captureBoth(t, func() int {
		return runRelogin(ctx, app, commonOpts{Format: formatText}, constants.ToolCodex)
	})
	mustExit(t, constants.ExitOK, code, stderr)

	if strings.Contains(stdout, "codex/main") {
		t.Errorf("kae never attributed this login, so it may not name the account: %q", stdout)
	}
	if !strings.Contains(stdout, "Ran the codex login flow") {
		t.Errorf("kae must still say what it did: %q", stdout)
	}
	// Positive control for the fixture: the login really did land in the bound store,
	// so the weak wording above is the attribution rule and not a flow that never ran.
	storeDir, bound := app.boundStoreDir(paths.PinID(mustCwdAbs(t)), constants.ToolCodex, mustFragment(t))
	if !bound {
		t.Fatal("the directory must bind codex for this test to mean anything")
	}
	if got := readFile(t, filepath.Join(storeDir, "auth.json")); !strings.Contains(got, "codex-relogged") {
		t.Fatalf("the login did not land in the bound codex store: %q", got)
	}
}

// mustFragment is the read the assertion above needs to name the store the way
// runRelogin does, rather than rebuilding the path by hand. Its sibling is
// mustCwdAbs (ls_test.go).
func mustFragment(t *testing.T) fragmentInfo {
	t.Helper()
	info, exists, err := readDirFragment()
	if err != nil || !exists {
		t.Fatalf("read fragment: exists=%v err=%v", exists, err)
	}
	return info
}

// Even a flow capable of repairing an unreadable store must not run without
// preserving the preexisting state; the snapshot must remain untouched too.
func TestReloginWillNotClaimALoginItCouldNotCompareAgainst(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	_, _, credFile := boundStoreForClaudeMain(t, app)
	be := testBackend(t, app)
	before := snapshotPayload(t, app, be, constants.ToolClaude, "main")
	if err := os.Remove(credFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(credFile, 0o700); err != nil {
		t.Fatal(err)
	}
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("unpreserved flow launched")
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int { return runRelogin(ctx, app, commonOpts{Format: formatText}, "") })
	mustExit(t, constants.ExitUnsafeRefused, code, stderr)
	if strings.Contains(out, "Captured") {
		t.Fatal("refused login reported capture")
	}
	if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); got != before {
		t.Fatal("refusal changed snapshot")
	}
}

// The invariant `kae relogin`'s reasoning rests on and nothing guarded: for every
// tool kae materializes a per-directory credential for, a successful `Artifacts`
// returns a spec under exactly the name `credentialArtifactName` gives.
//
// `reloginCredentialSpec` expects a resolved spec set to name the credential it
// compares, so `haveSpec=false` means a comparison could not start.
//
// A real guard rather than a test that cannot fail: it fails the day an adapter grows
// a spec set without its credential, or a name here drifts from the adapter's own
// `Spec.Name`.
func TestCredentialArtifactNameMatchesEveryAdapter(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	checked := []string{}
	for _, tool := range constants.Tools {
		artName := credentialArtifactName(tool)
		if artName == "" {
			continue // kae materializes no per-directory credential for this tool
		}
		adp, err := adapter.ForTool(tool)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		specs, err := adp.Artifacts(ctx, app.Env)
		if err != nil {
			// A refusal is a legitimate answer (an unsupported store mode, a platform kae
			// cannot read); it is a spec set *without* the credential that breaks the
			// invariant, not the absence of one.
			continue
		}
		checked = append(checked, tool)
		if _, ok := specByName(specs, artName); !ok {
			names := []string{}
			for _, sp := range specs {
				names = append(names, sp.Name)
			}
			t.Errorf("%s: credentialArtifactName is %q but Artifacts returned %v", tool, artName, names)
		}
	}
	// The guard on the guard, and it has to be the **exact set**, not a non-empty one.
	// Both `continue`s above are per tool, so an emptiness test passes with coverage
	// silently halved when one adapter refuses — and a real drift on the refusing side
	// goes with it (measured: claude's Artifacts made to refuse *and* its name drifted
	// leaves this green). The realistic trigger is not exotic — claude's Artifacts
	// opens with `driver(env)`, so any environment where the driver refuses drops it.
	//
	// A refusal is a legitimate answer for an adapter, but not for this test's
	// environment: testApp hands both tools a temp HOME with nothing to refuse over.
	// If a platform-conditional adapter ever does refuse here, this assertion is meant
	// to be the alarm and to be updated deliberately.
	want := []string{}
	for _, tool := range constants.Tools {
		if credentialArtifactName(tool) != "" {
			want = append(want, tool)
		}
	}
	if !slices.Equal(checked, want) {
		t.Fatalf("only %v of %v reached the assertion; a tool whose Artifacts refuses is silently uncovered",
			checked, want)
	}
}

// The refusal's frame may claim no more than the reason it interpolates. It used to say
// kae "cannot attribute" the login and that the snapshot holds "the **older** copy" — an
// ordering claim, next to a reason that says kae could not read or date the payload at all.
//
// Reaching this arm needs the payload written where relogin actually resolves the store: a
// first attempt wrote it elsewhere, read back absent, and landed on the silent-success arm,
// which is what made the arm look unreachable.
func TestReloginRefusalDoesNotClaimAnOrderingItCannotMake(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))

	credDir := t.TempDir()
	// Known to claude's parser (expiresAt present), not a tombstone, and undated.
	writeFile(t, filepath.Join(credDir, ".credentials.json"),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-LIVE","refreshToken":"r1","expiresAt":%q}}`,
			fmt.Sprint(now.Add(8*time.Hour).UnixMilli())))
	writeFile(t, filepath.Join(credDir, ".claude.json"), claudeIdentityFile("main-uuid"))

	dirs := bindDirs{Config: credDir}
	specs, err := app.dirSpecs(ctx, constants.ToolClaude, dirs)
	if err != nil {
		t.Fatal(err)
	}
	var captured bool
	_, stderr := captureStderr(t, func() int {
		captured = app.captureBackAfterRelogin(ctx, testBackend(t, app), specs,
			constants.ToolClaude, "main", dirs, []byte(readFile(t, filepath.Join(credDir, ".credentials.json"))))
		return 0
	})
	if captured {
		t.Fatalf("a copy kae cannot judge must not be captured back: %q", stderr)
	}
	if !strings.Contains(stderr, "cannot confirm the claude login") {
		t.Errorf("the frame must claim only that kae cannot confirm whose login it is: %q", stderr)
	}
	for _, forbidden := range []string{"the older copy", "that older one"} {
		if strings.Contains(stderr, forbidden) {
			t.Errorf("kae could not order the two, so it must not call either the older: %q", stderr)
		}
	}
}
