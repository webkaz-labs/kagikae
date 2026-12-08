package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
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
	for _, scenario := range []string{"verified store", "legacy date only", "changed item", "changed binding", "changed organization", "missing organization", "no opt-in", "eligibility", "revoked eligibility"} {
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
			report := claudeAutomaticReport{binding: binding, automaticReloginReport: automaticReloginReport{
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
			if report.OrdinaryStoreGeneration.Equal(capture.CapturedAt) != (scenario == "verified store") ||
				(report.OrdinaryStoreAccount == capture.Name) != (scenario == "verified store") ||
				(bytes.Contains(raw, []byte(`"ordinary_store_account":"main"`)) != (scenario == "verified store")) {
				t.Fatalf("estimate was attributed without matching identity and opt-in: %s", raw)
			}
			if scenario == "verified store" || scenario == "legacy date only" || scenario == "missing organization" {
				if !report.OrdinaryStoreDeadline.Equal(want) {
					t.Fatalf("did not report the default store deadline: %s", raw)
				}
			} else if !report.OrdinaryStoreDeadline.IsZero() {
				t.Fatalf("unverified date was reported: %s", raw)
			}
		})
	}
}
