package overview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// terminalsJSON is a Codex preview whose session item carries counts.
func terminalsJSON(counts string) string {
	return strings.Replace(switchJSON(true, true), `{"kind":"session","observed":"unknown","outcome":"warned"}`, `{"kind":"session","observed":"present","outcome":"warned","terminals":`+counts+`}`, 1)
}

// The review shows how many Codex terminals keep their account and how to move
// one; they never hold back the switch.
func TestSwitchShowsCodexTerminalsItLeaves(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		raw := terminalsJSON(`{"staying":2,"own_login":1,"unknown":1}`)
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{Stdout: []byte(raw)}, nil
		})
		a.Japanese = japanese
		target := switchTarget{Tool: "codex", Account: "side", Restart: true}
		result := a.Switcher.execute(t.Context(), target, true)
		if !result.Confirmed || result.stopsConversations() {
			t.Fatalf("the preview was not accepted: %+v", result)
		}
		a.quickSwitchOpen, a.quickSwitchTarget, a.switchPlan = true, &target, &result
		tt := ui.NewTester(a.View, 450, 620)
		wants := []string{"Codex terminals outside the daemon", "Staying on the account they started with: 2 · Not confirmed: 1 · Separate login: 1", "Keeps its account"}
		if japanese {
			wants = []string{"管理デーモン外の Codex の端末", "起動時のアカウントのまま 2 件、未確認 1 件、自分のログイン 1 件", "アカウントは変わらない"}
		}
		for _, want := range append(wants, a.text("codexTerminalsMove")) {
			if !tt.HasText(want) {
				t.Errorf("ja=%t: missing %q: %v", japanese, want, tt.Texts())
			}
		}
		writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("codex-terminals-%t", japanese), tt.Image())
	}
}

func TestSwitchRejectsCountsItCannotPlace(t *testing.T) {
	for name, raw := range map[string]string{
		"a negative count": terminalsJSON(`{"staying":-1,"own_login":0,"unknown":0}`),
		"another item's":   strings.Replace(terminalsJSON(`{"staying":1,"own_login":0,"unknown":0}`), `"kind":"session"`, `"kind":"daemon"`, 1),
	} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{Stdout: []byte(raw)}, nil
		})
		if a.Switcher.execute(t.Context(), switchTarget{Tool: "codex", Account: "side", Restart: true}, true).Confirmed {
			t.Errorf("%s was accepted", name)
		}
	}
}
