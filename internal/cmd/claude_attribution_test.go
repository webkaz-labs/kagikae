package cmd

// claude's credential names its own account and organization ids, so both
// recaptures and `kae add` into an existing account also ask the adapter's owner
// comparison (liveOwnerDiffers), which decides when the live identity record is
// absent and keepSnapshotIdentity has no evidence (docs/ADAPTERS.md § Claude Code).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeOutsideToken marks the live login a case writes, so the tests can tell
// whether it reached the snapshot or the backup.
const claudeOutsideToken = "sk-ant-oat01-CLAUDE-OUTSIDE-gggg"

type claudeAttributionCase struct {
	name string
	// user and org are the ids the live credential carries ("" for none); side's
	// snapshot credential carries side-uuid in org-1.
	user, org string
	decline   bool
}

// claudeAttributionCases leave the live identity record absent throughout, so
// only the credential's own ids can attribute the live login.
var claudeAttributionCases = []claudeAttributionCase{
	{name: "credential names another account", user: "stranger-uuid", org: "org-1", decline: true},
	{name: "credential names the same account", user: "side-uuid", org: "org-1"},
	{name: "credential carries no ids", user: "", org: ""},
}

// liveClaude is the case's live credential, later than side's snapshot.
func (tc claudeAttributionCase) liveClaude(now time.Time) string {
	return `{"claudeAiOauth":` + attributedClaudeOAuthIn(claudeOutsideToken, tc.user, tc.org,
		now.Add(8*time.Hour), now.Add(27*24*time.Hour)) + `}`
}

// seedClaudeAttribution captures main and side, both with ids in their
// credentials and identity records, and leaves side active.
func seedClaudeAttribution(t *testing.T, env targetRecaptureEnv) {
	t.Helper()
	app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
	now := app.Now()
	for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
		env.setLive(liveClaude(acc.token, acc.name+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc.name+"-uuid")
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc.name) })
		mustExit(t, constants.ExitOK, code, out)
	}
	seedManagedLoginsOf(t, app, "main", "side")
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
	mustExit(t, constants.ExitOK, code, out)
}

// checkClaudeAttribution asserts one recapture's outcome on claude/side: declined
// with the outside-login reason, or recaptured. A declined login stays where it
// was: a switch by reference leaves the global item unwritten (docs/CLI.md § kae
// use Semantics), so live still holds it; a run -s copy overwrites it, so the named
// backup holds it (remedyScope names that backup's scope; "" for a switch).
func checkClaudeAttribution(t *testing.T, env targetRecaptureEnv, tc claudeAttributionCase, stderr, remedyScope string) {
	t.Helper()
	app := env.app
	const reason = "the live claude identity is not the one kae applied for claude/side; " +
		"claude was probably logged in again outside kae; snapshot claude/side left unchanged"
	for _, pii := range []string{"stranger-uuid", "side-uuid", "main-uuid", "@example.com", claudeOutsideToken} {
		if strings.Contains(stderr, pii) {
			t.Errorf("identity/credential value %q must not reach stderr: %q", pii, stderr)
		}
	}
	snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "side")
	if !tc.decline {
		if strings.Contains(stderr, "outside kae") || strings.Contains(stderr, "preserved only in backup") {
			t.Errorf("the recapture must proceed: %q", stderr)
		}
		if !strings.Contains(snapshot, claudeOutsideToken) {
			t.Errorf("snapshot claude/side was not refreshed from the live login: %s", snapshot)
		}
		return
	}
	if !strings.Contains(stderr, reason) {
		t.Errorf("expected the outside-login refusal naming claude/side: %q", stderr)
	}
	if !strings.Contains(snapshot, sideToken) || strings.Contains(snapshot, claudeOutsideToken) {
		t.Errorf("an outside login was filed under claude/side: %s", snapshot)
	}
	if remedyScope == "" {
		if !strings.Contains(env.readLive(), claudeOutsideToken) {
			t.Error("a switch by reference must leave the declined login in the global item")
		}
		if strings.Contains(stderr, "preserved only in backup") {
			t.Errorf("a switch by reference backs up no login, so it must not name a backup for it: %q", stderr)
		}
		return
	}
	id := backupIDFromWarning(t, stderr)
	if !strings.Contains(stderr, "preserved only in backup "+id+" ("+remedyScope+") — "+
		"to keep it as its own account, run: kae rollback --to "+id+", then kae add --no-login claude <account>\n") {
		t.Errorf("the remedy must name the backup and the two-step, in full: %q", stderr)
	}
	if !backupHolds(t, app, id, constants.ToolClaude, claudeOutsideToken) {
		t.Errorf("backup %s does not hold the declined login", id)
	}
}

// TestSwitchAwayComparesTheClaudeCredentialOwner runs under the Keychain driver,
// where the live credential and the identity record are separate stores; the file
// driver reaches the same guard through the same read, so it adds no path.
func TestSwitchAwayComparesTheClaudeCredentialOwner(t *testing.T) {
	for _, tc := range claudeAttributionCases {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				seedClaudeAttribution(t, env)
				// The global item is live only while the user settings select it.
				pointClaudeSettingsAtTheOrdinaryLogin(t, app)
				env.setLive(tc.liveClaude(app.Now()), "")

				code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out+stderr)
				checkClaudeAttribution(t, env, tc, stderr, "")
			})
		})
	}
}

func TestRunSharedComparesTheClaudeCredentialOwner(t *testing.T) {
	for _, tc := range claudeAttributionCases {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				seedClaudeAttribution(t, env)
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					env.setLive(tc.liveClaude(app.Now()), "")
					return 0, nil
				})

				code, out, stderr := captureBoth(t, func() int {
					return runRun(ctx, app, opts, runModeShared, constants.ToolClaude, "side", []string{"claude"})
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
				checkClaudeAttribution(t, env, tc, stderr,
					"that backup covers only the tools whose recapture kae declined")
			})
		})
	}
}

// `kae add --no-login` into the existing side: refused (exit 10, snapshot unchanged)
// exactly when the owner comparison declines the recaptures.
func TestAddComparesTheClaudeCredentialOwner(t *testing.T) {
	for _, tc := range claudeAttributionCases {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				seedClaudeAttribution(t, env)
				env.setLive(tc.liveClaude(app.Now()), "")

				code, out, stderr := captureBoth(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "side") })
				snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "side")
				if !tc.decline {
					mustExit(t, constants.ExitOK, code, out+stderr)
					if !strings.Contains(snapshot, claudeOutsideToken) {
						t.Errorf("the live login must be captured as claude/side: %s", snapshot)
					}
					return
				}
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				if !strings.Contains(stderr, "kae cannot confirm it is the account that snapshot records") {
					t.Errorf("expected the another-account refusal: %q", stderr)
				}
				if !strings.Contains(snapshot, sideToken) || strings.Contains(snapshot, claudeOutsideToken) {
					t.Errorf("another account's login was captured as claude/side: %s", snapshot)
				}
				for _, pii := range []string{"stranger-uuid", "side-uuid", claudeOutsideToken} {
					if strings.Contains(out+stderr, pii) {
						t.Errorf("identity/credential value %q must not reach the output: %q", pii, out+stderr)
					}
				}
			})
		})
	}
}
