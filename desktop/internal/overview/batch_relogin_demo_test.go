package overview

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBatchReloginDemo(t *testing.T) {
	var demo batchReloginDemo
	window := ui.NewTester(demo.View, 360, 540)
	click := func(label string) {
		t.Helper()
		if err := window.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	show := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if !window.HasText(label) {
				t.Fatalf("expected %q, got %v", label, window.Texts())
			}
		}
	}
	account := func(want, absent string) {
		t.Helper()
		show(want)
		if window.HasText(absent) || !window.Focused("Approve simulated re-login") {
			t.Fatalf("only %q should await approval, got %v", want, window.Texts())
		}
	}
	const review = "Review selected accounts"
	const approve = "Approve simulated re-login"
	show("Fictional accounts")
	if button, ok := window.AccessByRole(ui.RoleButton, review); !ok || !button.Disabled {
		t.Fatal("review must require a selection")
	}
	click("claude / main")
	click("claude / side")
	click("codex / side")
	click(review)
	account("claude / main", "claude / side")
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "batch-approve-en", window.Image())
	window.Key(0, ui.KeyEnter)
	show("Succeeded", "Next account")
	if window.HasText(approve) || window.HasText("claude / side") {
		t.Fatal("the next account appeared before the first result was reviewed")
	}
	click("Next account")
	account("claude / side", "codex / side")
	click(approve)
	show("Failed", "different identity")
	click("Next account")
	account("codex / side", "claude / side")
	click("Skip this account")
	show("Skipped", "Show results")
	click("Show results")
	show("Simulation results", "Succeeded", "Failed", "Skipped", "claude / main", "claude / side", "codex / side")
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "batch-results-en", window.Image())
	click("Choose accounts again")
	click("codex / side")
	click(review)
	account("codex / side", "claude / main")
	click(approve)
	show("Show results")
	click("Show results")
	if window.HasText("claude / main") || window.HasText("claude / side") {
		t.Fatal("the second simulation included unselected accounts")
	}
}
