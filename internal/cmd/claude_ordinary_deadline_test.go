package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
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
			identity := claudeOAuthAccount("fixture-user", "you@example.com")
			capture := account.Account{
				Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now(),
				ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(identity)),
			}
			if scenario == "flag-like account" {
				capture.Name = "-main"
			}
			if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
				t.Fatal(err)
			}
			configured := app.Paths.DataDir
			ordinaryHome := filepath.Join(app.Env.Home, ".claude")
			if err := os.Mkdir(ordinaryHome, 0o700); err != nil && !os.IsExist(err) {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
				`{"oauthAccount":`+identity+`}`)
			active := state.New()
			active.Active[constants.ToolClaude] = capture.Name
			if scenario == "different active account" {
				active.Active[constants.ToolClaude] = "side"
			}
			if err := state.Save(app.Paths.StateFile(), active); err != nil {
				t.Fatal(err)
			}
			if scenario == "file fallback" {
				writeFile(t, filepath.Join(ordinaryHome, ".credentials.json"), "{}")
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
			want := ""
			if scenario == "due" {
				want = capture.Name
			}
			if got := app.ordinaryClaudeReloginDue(ctx); got != want {
				t.Fatalf("ordinary re-login account = %q, want %q", got, want)
			}
			if scenario == "due" {
				assertOrdinaryClaudeStatusJSON(t, app, capture.Name)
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

func assertOrdinaryClaudeStatusJSON(t *testing.T, app *App, name string) {
	t.Helper()
	env := app.Env.Getenv
	t.Cleanup(func() { app.Env.Getenv = env })
	for _, optIn := range []bool{false, true} {
		app.Env.Getenv = func(key string) string {
			if optIn && key == ordinaryClaudeReloginEnv {
				return "1"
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
		if optIn {
			if len(fields) != 4 || fields["ordinary_relogin_account"] != name {
				t.Fatalf("ordinary status must report only the confirmed name: %s", raw)
			}
		} else if len(fields) != 3 || strings.Contains(string(raw), "ordinary") {
			t.Fatalf("legacy status changed: %s", raw)
		}
	}
}

func TestOrdinaryClaudeStoreDeadlineStatus(t *testing.T) {
	for _, scenario := range []string{"verified store", "changed item", "redirected config", "no opt-in"} {
		t.Run(scenario, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			app.Env.GOOS = "darwin"
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\nclaude_ordinary_login_observation = true\n")
			agent := newAutomaticClaudeAgent(app.Env.Home)
			if err := agent.ensurePlistDirectory(); err != nil {
				t.Fatal(err)
			}
			if err := agent.writePlist(binding, false, false); err != nil {
				t.Fatal(err)
			}
			const statusCanary = "do-not-report-this@example.com"
			identity := claudeOAuthAccount("fixture-user", "you@example.com")
			capture := account.Account{
				Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now(),
				ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(identity)),
			}
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+identity+`}`)
			if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
				t.Fatal(err)
			}
			active := state.New()
			active.Active[constants.ToolClaude] = capture.Name
			if err := state.Save(app.Paths.StateFile(), active); err != nil {
				t.Fatal(err)
			}
			ordinaryHome := filepath.Join(app.Env.Home, ".claude")
			mkdirs(t, ordinaryHome)
			app.Env.Getenv = func(key string) string {
				if scenario == "no opt-in" {
					return ""
				}
				switch key {
				case ordinaryClaudeReloginEnv:
					return "2"
				case constants.ClaudeOrdinaryStoreDeadlineEnv:
					return "1"
				}
				return ""
			}
			previousProbe, previousStatus := probeClaudeOrdinaryRevision, runner.RunOwnedStdioGroup
			t.Cleanup(func() {
				probeClaudeOrdinaryRevision, runner.RunOwnedStdioGroup = previousProbe, previousStatus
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
			runner.RunOwnedStdioGroup = func(_ context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				providerCalls++
				if binary != binding.toolPath || dir == ordinaryHome || dir == app.Env.Home ||
					!slices.Equal(args, []string{"auth", "status", "--json"}) ||
					!slices.Contains(env, "HOME="+app.Env.Home) ||
					slices.ContainsFunc(env, func(item string) bool {
						return strings.HasPrefix(item, "CLAUDE_CONFIG_DIR=") || strings.HasPrefix(item, "CLAUDE_SECURESTORAGE_CONFIG_DIR=")
					}) {
					t.Fatalf("ordinary status used an unexpected route")
				}
				configPath := ordinaryHome
				if scenario == "redirected config" {
					configPath = filepath.Join(app.Env.Home, "redirected")
				}
				if scenario == "changed item" {
					revision.Modified = revision.Modified.Add(time.Second)
				}
				payload, err := json.Marshal(map[string]any{
					"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
					"subscriptionType": "fixture", "configDirectory": configPath,
					"loginExpiresAt": want, "email": statusCanary,
				})
				if err != nil {
					t.Fatal(err)
				}
				pr, pw := io.Pipe()
				defer pr.Close()
				defer pw.Close()
				return exchange(pw, bytes.NewReader(payload))
			}
			report := claudeAutomaticReport{automaticReloginReport: automaticReloginReport{
				SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive,
			}}
			app.setOrdinaryClaudeReloginStatus(t.Context(), &report, commonOpts{Format: formatJSON})
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(statusCanary)) || report.OrdinaryReloginAccount != "" {
				t.Fatalf("store date supplied account routing or provider identity: %s", raw)
			}
			if scenario == "no opt-in" {
				if providerCalls != 0 || report.OrdinaryObservation != "" {
					t.Fatalf("ordinary status ran for an old consumer: %s", raw)
				}
			} else if providerCalls != 1 || report.OrdinaryObservation != constants.ClaudeOrdinaryObservationSnapshot {
				t.Fatalf("ordinary diagnostic changed, calls %d: %s", providerCalls, raw)
			}
			if scenario == "verified store" {
				if !report.OrdinaryStoreDeadline.Equal(want) {
					t.Fatalf("did not report the default store deadline: %s", raw)
				}
			} else if !report.OrdinaryStoreDeadline.IsZero() {
				t.Fatalf("unverified date was reported: %s", raw)
			}
		})
	}
}
