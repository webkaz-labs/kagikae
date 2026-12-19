package overview

import (
	"context"
	"testing"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// Only claude and codex are offered a switch or a browser re-login. opencode's
// switching is stopped in kae (exit 5), so its rows stay listed without either
// action; the other credential-switching tools are not offered them here either.
func TestSwitchAndReloginAreOfferedForClaudeAndCodexOnly(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	for _, tc := range []struct {
		tool    string
		offered bool
	}{
		{"claude", true},
		{"codex", true},
		{"opencode", false},
		{"agy", false},
		{"cursor", false},
		{"copilot", false},
	} {
		row := Account{Tool: tc.tool, Name: "side"}
		if _, ok := a.switchTargetForAccount(row, false); ok != tc.offered {
			t.Errorf("%s: switch offered = %v, want %v", tc.tool, ok, tc.offered)
		}
		if _, ok := a.overviewSwitchOffer(row); tc.offered == false && ok {
			t.Errorf("%s: the Overview row offers a switch", tc.tool)
		}
		if tc.offered == false && a.canBrowserRelogin(row) {
			t.Errorf("%s: a browser re-login is offered", tc.tool)
		}
	}
}
