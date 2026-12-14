package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Once the user settings name a managed login, ordinary claude no longer reads the
// global login item, and ~/.claude.json names the account the reference selects, not
// the owner of whatever the item still holds. A claude switch then recaptures nothing
// from that item, into the account it leaves or the one it selects (docs/CLI.md § kae
// use Semantics). The item holds a login whose credential carries no account ids, so
// only the identity record could attribute it, and that record names the wrong owner.
func TestUseClaudeRecapturesNoGlobalLoginWhileTheSettingsNameOne(t *testing.T) {
	const later = "sk-ant-oat01-GLOBAL-LATER-gggg"
	for _, tc := range []struct {
		name     string
		keychain bool
		// identity is the live identity record beside the later login: main, as the
		// switch to main wrote it, or side, as a login outside kae would leave it.
		identity string
	}{
		{name: "round trip main to side and back", identity: "main-uuid"},
		{name: "round trip under the Keychain driver", keychain: true, identity: "main-uuid"},
		{name: "identity record names the target", identity: "side-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, tc.keychain, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				now := app.Now()
				for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
					env.setLive(liveClaude(acc.token, acc.name+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc.name+"-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc.name) })
					mustExit(t, constants.ExitOK, code, out)
					enrollClaudeManagedLogin(t, app, acc.name, acc.name)
				}
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)

				env.setLive(liveClaude(later, "", now.Add(8*time.Hour), now.Add(27*24*time.Hour)), tc.identity)
				live := env.readLive()
				var stderr string
				for _, target := range []string{"side", "main"} {
					code, out, errOut := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, target) })
					mustExit(t, constants.ExitOK, code, out+errOut)
					stderr += errOut
				}
				if strings.Contains(stderr, "refreshed claude/") {
					t.Errorf("a switch recaptured the global item the user settings no longer select: %q", stderr)
				}
				for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
					snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, acc.name)
					if strings.Contains(snap, later) || !strings.Contains(snap, acc.token) {
						t.Errorf("snapshot claude/%s took the global item's login: %s", acc.name, snap)
					}
				}
				if got := env.readLive(); got != live {
					t.Errorf("the switch wrote the global login: %s, want %s", got, live)
				}
			})
		})
	}
}
