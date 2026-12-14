package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestScheduledClaudeOrdinaryDeadline(t *testing.T) {
	for _, scenario := range []string{"due", "new deadline", "changed while saving", "changed after saving", "consent withdrawn", "file fallback", "different active account", "legacy consent", "flag-like account"} {
		t.Run(scenario, func(t *testing.T) {
			app := testApp(t, nil)
			app.Env.GOOS = "darwin"
			configDoc := "version = 1\nclaude_automatic_login_maintenance = true\n"
			if scenario != "legacy consent" {
				configDoc += "claude_ordinary_login_observation = true\n"
			}
			writeFile(t, app.ConfigPath, configDoc)
			name := "main"
			if scenario == "flag-like account" {
				name = "-main"
			}
			active := name
			if scenario == "different active account" {
				active = "side"
			}
			capture := saveOrdinaryClaudeRegistration(t, app, name, active, claudeOAuthAccount("fixture-user", "you@example.com"))
			configured := app.Paths.DataDir
			if scenario == "file fallback" {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), "{}")
			}
			ctx := t.Context()
			now := app.Now().UTC()
			app.Now = func() time.Time { return now }
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute).Truncate(time.Second)}
			deadline := claude.LoginDeadline{Reported: true, Latest: now.Add(time.Hour)}
			if scenario == "new deadline" {
				deadline.Latest = now.Add(reloginLeadTime + time.Hour)
			}
			consent, reads, observations := true, 0, 0
			original := probeClaudeOrdinaryRevision
			t.Cleanup(func() { probeClaudeOrdinaryRevision = original })
			probeClaudeOrdinaryRevision = func(pinned *App, ctx context.Context, root, name, owner string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
				if !ordinary || root != configured || name != capture.Name || owner == "" || owner != pinned.ordinaryClaudeDeadlineOwner(ctx, capture) {
					t.Fatal("scheduled read did not select the ordinary default login")
				}
				reads++
				result := claudeDeadlineRevisionResponse{LoginItemRevision: revision}
				if observe {
					observations++
					result.Deadline = &deadline
					switch scenario {
					case "changed while saving":
						revision.Modified = revision.Modified.Add(time.Second)
					case "consent withdrawn":
						consent = false
					}
				}
				return result, nil
			}
			if err := scheduledClaudeBrowserPass(ctx, app, func() bool { return consent }); err != nil {
				t.Fatal(err)
			}
			receipt := filepath.Join(app.Paths.AccountDir(capture.Tool, capture.Name), claudeOrdinaryDeadlineFile)
			switch scenario {
			case "changed while saving", "consent withdrawn", "file fallback", "different active account", "legacy consent", "flag-like account":
				if _, err := os.Lstat(receipt); !os.IsNotExist(err) {
					t.Fatalf("invalid observation was published: %v", err)
				}
			default:
				if _, err := os.Lstat(receipt); err != nil {
					t.Fatalf("valid observation was not published: %v", err)
				}
			}
			if scenario == "due" {
				now = now.Add(time.Minute)
				if err := scheduledClaudeBrowserPass(ctx, app, func() bool { return consent }); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "changed after saving" {
				revision.Modified = revision.Modified.Add(time.Second)
			}
			want, generation := "", time.Time{}
			if scenario == "due" {
				want = capture.Name
				generation = capture.CapturedAt
			}
			if got, capturedAt := app.ordinaryClaudeReloginDue(ctx); got != want || !capturedAt.Equal(generation) {
				t.Fatalf("ordinary re-login account = %q at %v, want %q at %v", got, capturedAt, want, generation)
			}
			if scenario == "due" {
				assertOrdinaryClaudeStatusJSON(t, app, capture)
			}
			if scenario == "file fallback" || scenario == "different active account" || scenario == "legacy consent" || scenario == "flag-like account" {
				if reads != 0 {
					t.Fatalf("an unverified ordinary login reached the Keychain probe %d times", reads)
				}
			} else if observations != 1 {
				t.Fatalf("scheduled observations = %d, want one", observations)
			}
		})
	}
}

func TestReloginClaudeContinuesOrdinaryReminder(t *testing.T) {
	for _, tc := range []struct {
		name           string
		changeOn       int
		fileDriver     bool
		badFragment    bool
		lateProject    bool
		explicitConfig bool
		reassigned     bool
	}{
		{name: "opens mapped profile"},
		{name: "stale before command", changeOn: 1},
		{name: "changed before backup", changeOn: 2},
		{name: "changed during backup", changeOn: 3},
		{name: "file driver", fileDriver: true},
		{name: "dangling binding fragment", badFragment: true},
		{name: "project override during backup", lateProject: true},
		{name: "stale with explicit config", changeOn: 1, explicitConfig: true},
		{name: "reassigned before explicit retry", changeOn: 1, reassigned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.fileDriver {
				env[constants.EnvKaeClaudeDriver] = constants.DriverValueFile
			}
			app := testApp(t, env)
			app.Env.GOOS = "darwin"
			app.Config.Browser = &config.Browser{
				Profiles: map[string]config.BrowserProfile{"main": {Directory: "Default"}},
				Accounts: map[string]map[string]string{constants.ToolClaude: {"main": "main"}},
			}
			mkdirs(t, filepath.Join(app.Env.Home, reloginChromeDataRoot, "Default"))
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\nclaude_ordinary_login_observation = true\n[security]\nsecret_backend = \"file\"\n")
			capture := saveOrdinaryClaudeRegistration(t, app, "main", "main", claudeOAuthAccount("fixture-user", "you@example.com"))
			chdirTemp(t)
			if tc.badFragment {
				mkdirs(t, filepath.Dir(fragmentRelPath))
				if err := os.Symlink("missing.toml", fragmentRelPath); err != nil {
					t.Fatal(err)
				}
			}
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Minute)}
			deadline := claude.LoginDeadline{Reported: true, Latest: app.Now().Add(time.Hour)}
			original := probeClaudeOrdinaryRevision
			t.Cleanup(func() { probeClaudeOrdinaryRevision = original })
			check := 0
			probingRelogin := false
			probeClaudeOrdinaryRevision = func(_ *App, _ context.Context, _, name, _ string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
				if !ordinary || name != capture.Name {
					t.Fatal("did not check the ordinary Claude registration")
				}
				if probingRelogin {
					check++
					if check == tc.changeOn {
						revision.Modified = revision.Modified.Add(time.Second)
					}
					if check == 3 && tc.lateProject {
						writeFile(t, filepath.Join(".claude", "settings.local.json"),
							`{"env":{"CLAUDE_CODE_OAUTH_REFRESH_TOKEN":"fixture"}}`)
					}
				}
				result := claudeDeadlineRevisionResponse{LoginItemRevision: revision}
				if observe {
					result.Deadline = &deadline
				}
				return result, nil
			}
			ctx := t.Context()
			if err := scheduledClaudeBrowserPass(ctx, app, func() bool { return true }); err != nil {
				t.Fatal(err)
			}
			probingRelogin = true
			launched := false
			withInteractive(t, func(_ context.Context, env []string, bin string, args ...string) (int, error) {
				launched = true
				if bin != "claude" || !slices.Equal(args, []string{"auth", "login", "--claudeai"}) {
					t.Fatalf("official subscription sign-in got %s %v", bin, args)
				}
				self, err := os.Executable()
				if err != nil || !slices.Contains(env, "BROWSER="+self) ||
					!slices.Contains(env, claudeChromeProfileEnv+"=Default\n"+self) {
					t.Fatal("official subscription sign-in did not use the registered Chrome profile")
				}
				return 1, nil
			})
			opts := commonOpts{Format: formatJSON}
			if tc.explicitConfig {
				opts.ConfigPath = app.ConfigPath
			}
			fake := &runnertest.SecurityFake{Stdout: `{"claudeAiOauth":{"scopes":["user:inference"]}}` + "\n"}
			useProc(app, fake)
			code, out, stderr := captureBoth(t, func() int {
				return runRelogin(ctx, app, opts, constants.ToolClaude)
			})
			named := "kae relogin claude main --scope global"
			if tc.changeOn != 0 {
				want := "run: " + named
				if tc.explicitConfig {
					want = "run " + named + " with the same --config option"
				}
				if !strings.Contains(out, want) || tc.explicitConfig && strings.Contains(out, "run: "+named) {
					t.Fatalf("an unverified reminder did not name the explicit re-login for this context: %s %s", out, stderr)
				}
			}
			if tc.changeOn != 0 || tc.fileDriver || tc.badFragment || tc.lateProject {
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				wantBackups := 0
				if tc.changeOn == 3 || tc.lateProject {
					wantBackups = 1
				}
				if launched || backupCount(t, app) != wantBackups ||
					!tc.badFragment && !tc.lateProject && !strings.Contains(out, `"reason": "scope_unavailable"`) {
					t.Fatalf("changed login must require a fresh decision before opening Chrome: %s %s", out, stderr)
				}
				if tc.changeOn != 1 || tc.explicitConfig {
					return
				}
				if tc.reassigned {
					// 案内を受けた後に別の登録が有効になったら、明示の再試行も main を side に当てない。
					saveOrdinaryClaudeRegistration(t, app, "side", "side", claudeOAuthAccount("fixture-side", "you@example.com"))
					isolateProcessEnv(t, app)
					code, out, stderr = captureBoth(t, func() int {
						return cmdRelogin(ctx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"}, testNewApp)
					})
					mustExit(t, constants.ExitNotFound, code, out+stderr)
					if launched || backupCount(t, app) != 0 ||
						strings.Contains(out+stderr, "claude/side") {
						t.Fatalf("the explicit retry reached the reassigned selection: exit %d %s %s", code, out, stderr)
					}
					return
				}
				// 示した名前付きの経路は、古い案内に頼らず通常の確認を通って公式ログインへ進む。
				code, out, stderr = captureBoth(t, func() int {
					return runReloginFor(ctx, app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main", constants.ReloginScopeGlobal)
				})
				mustExit(t, constants.ExitAuthUnchanged, code, out+stderr)
				if !launched {
					t.Fatalf("the named re-login did not open the official login: %s %s", out, stderr)
				}
				return
			}
			mustExit(t, constants.ExitAuthUnchanged, code, out+stderr)
			if !launched || len(fake.Calls) == 0 || !slices.Contains(fake.Args(), claude.KeychainService) {
				t.Fatalf("ordinary Keychain login was not attempted: %q", fake.Calls)
			}
		})
	}
}

// saveOrdinaryClaudeRegistration registers name with identity, selects active
// as the global Claude account and writes the ordinary home and identity cache.
func saveOrdinaryClaudeRegistration(t *testing.T, app *App, name, active, identity string) account.Account {
	t.Helper()
	capture := account.Account{
		Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now(),
		ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(identity)),
	}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
		t.Fatal(err)
	}
	selected := state.New()
	selected.Active[constants.ToolClaude] = active
	if err := state.Save(app.Paths.StateFile(), selected); err != nil {
		t.Fatal(err)
	}
	mkdirs(t, filepath.Join(app.Env.Home, ".claude"))
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+identity+`}`)
	return capture
}

func assertOrdinaryClaudeStatusJSON(t *testing.T, app *App, capture account.Account) {
	t.Helper()
	env := app.Env.Getenv
	t.Cleanup(func() { app.Env.Getenv = env })
	for _, mode := range []string{"", "1", "2", constants.ClaudeOrdinaryReloginWithGeneration} {
		app.Env.Getenv = func(key string) string {
			if key == ordinaryClaudeReloginEnv {
				return mode
			}
			return env(key)
		}
		init := automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive}
		report := claudeAutomaticReport{automaticReloginReport: init}
		app.setOrdinaryClaudeReloginStatus(t.Context(), &report, commonOpts{Format: formatJSON})
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		wantFields := 3
		if mode != "" {
			wantFields++
			if fields["ordinary_relogin_account"] != capture.Name {
				t.Fatalf("ordinary status lost the confirmed name in mode %q: %s", mode, raw)
			}
			// The command beside the account is the re-login the text names.
			wantFields++
			argv, _ := app.ordinaryClaudeRelogin(capture.Name)
			got, _ := json.Marshal(fields["ordinary_relogin_command"])
			if want, _ := json.Marshal(argv); string(got) != string(want) {
				t.Fatalf("ordinary status command = %s, want %q", got, argv)
			}
		}
		if mode == "2" {
			wantFields++
			if fields["ordinary_observation"] != constants.ClaudeOrdinaryObservationVerified {
				t.Fatalf("ordinary status lost the verified observation: %s", raw)
			}
		}
		if mode == constants.ClaudeOrdinaryReloginWithGeneration {
			wantFields++
			if fields["ordinary_relogin_generation"] != capture.CapturedAt.UTC().Format(time.RFC3339Nano) {
				t.Fatalf("ordinary status lost the confirmed registration: %s", raw)
			}
		}
		if len(fields) != wantFields {
			t.Fatalf("unexpected ordinary status fields in mode %q: %s", mode, raw)
		}
	}
}

func TestOrdinaryClaudeStoreDeadlineStatus(t *testing.T) {
	for _, scenario := range []string{"verified store", "empty settings entry", "legacy date only", "changed item", "changed binding", "changed organization", "missing organization", "no opt-in", "eligibility", "revoked eligibility"} {
		t.Run(scenario, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			app.Env.GOOS = "darwin"
			consent := scenario != "revoked eligibility"
			writeFile(t, app.ConfigPath, fmt.Sprintf("version = 1\nclaude_automatic_login_maintenance = true\nclaude_ordinary_login_observation = %t\n", consent))
			agent := newAutomaticClaudeAgent(app.Env.Home)
			if err := agent.ensurePlistDirectory(); err != nil {
				t.Fatal(err)
			}
			if err := agent.writePlist(binding, false, false); err != nil {
				t.Fatal(err)
			}
			identity := claudeOAuthAccount("fixture-user", "you@example.com")
			if scenario == "missing organization" {
				identity = strings.Replace(identity, "org-1", "", 1)
			}
			capture := saveOrdinaryClaudeRegistration(t, app, "main", "main", identity)
			if scenario == "empty settings entry" {
				// A rollback past the first switch by reference leaves the empty
				// value, which selects this default login.
				writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`)
			}
			verified := scenario == "verified store" || scenario == "empty settings entry"
			app.Env.Getenv = func(key string) string {
				switch scenario {
				case "no opt-in":
					return ""
				case "eligibility", "revoked eligibility":
					if key == constants.ClaudeOrdinaryStoreDeadlineEnv {
						return constants.ClaudeOrdinaryStoreDeadlineEligibility
					}
					return ""
				}
				switch key {
				case ordinaryClaudeReloginEnv:
					return "2"
				case constants.ClaudeOrdinaryStoreDeadlineEnv:
					if scenario == "legacy date only" {
						return "1"
					}
					return "2"
				}
				return ""
			}
			previousProbe, previousStatus := probeClaudeOrdinaryRevision, observeOrdinaryClaudeStatus
			t.Cleanup(func() {
				probeClaudeOrdinaryRevision, observeOrdinaryClaudeStatus = previousProbe, previousStatus
			})
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Minute).Truncate(time.Second)}
			probeClaudeOrdinaryRevision = func(_ *App, _ context.Context, _, _, _ string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
				if !ordinary {
					t.Fatal("ordinary lookup used the managed scope")
				}
				if observe {
					return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationSnapshot}, nil
				}
				return claudeDeadlineRevisionResponse{LoginItemRevision: revision}, nil
			}
			providerCalls := 0
			want := app.Now().UTC().Add(time.Hour)
			observeOrdinaryClaudeStatus = func(_ context.Context, binary string, env adapter.Env) (claude.LoginDeadline, error) {
				providerCalls++
				if binary != binding.toolPath || env.Home != app.Env.Home {
					t.Fatal("status did not use the verified scheduled executable and home")
				}
				switch scenario {
				case "changed item":
					revision.Modified = revision.Modified.Add(time.Second)
				case "changed organization":
					changed := strings.Replace(identity, "org-1", "org-2", 1)
					writeFile(t, filepath.Join(env.Home, ".claude.json"), `{"oauthAccount":`+changed+`}`)
				case "changed binding":
					if err := agent.writePlist(automaticAgentBinding{kae: binding.kae, toolPath: binding.kae}, true, false); err != nil {
						t.Fatal(err)
					}
				}
				return claude.LoginDeadline{Reported: true, Latest: want}, nil
			}
			report := claudeAutomaticReport{binding: binding, toolPath: binding.toolPath, automaticReloginReport: automaticReloginReport{
				SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive,
			}}
			app.setOrdinaryClaudeReloginStatus(t.Context(), &report, commonOpts{Format: formatJSON})
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte("fixture-user")) || report.OrdinaryReloginAccount != "" {
				t.Fatalf("store date supplied account routing or provider identity: %s", raw)
			}
			if wantEligibility := scenario == "eligibility"; bytes.Contains(raw, []byte(`"ordinary_store_observation_allowed":true`)) != wantEligibility {
				t.Fatalf("eligibility field did not match the request and consent: %s", raw)
			}
			if scenario == "no opt-in" || scenario == "eligibility" || scenario == "revoked eligibility" {
				if providerCalls != 0 || report.OrdinaryObservation != "" {
					t.Fatalf("a compatibility or eligibility read probed the provider: %s", raw)
				}
			} else if providerCalls != 1 || report.OrdinaryObservation != constants.ClaudeOrdinaryObservationSnapshot {
				t.Fatalf("ordinary diagnostic changed, calls %d: %s", providerCalls, raw)
			}
			if report.OrdinaryStoreGeneration.Equal(capture.CapturedAt) != verified ||
				(report.OrdinaryStoreAccount == capture.Name) != verified ||
				(bytes.Contains(raw, []byte(`"ordinary_store_account":"main"`)) != verified) {
				t.Fatalf("estimate was attributed without matching identity and opt-in: %s", raw)
			}
			if verified || scenario == "legacy date only" || scenario == "missing organization" {
				if !report.OrdinaryStoreDeadline.Equal(want) {
					t.Fatalf("did not report the default store deadline: %s", raw)
				}
			} else if !report.OrdinaryStoreDeadline.IsZero() {
				t.Fatalf("unverified date was reported: %s", raw)
			}
		})
	}
}
