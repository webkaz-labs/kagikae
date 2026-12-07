package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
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
