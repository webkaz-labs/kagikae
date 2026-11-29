package overview

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
)

func TestManagedSessionActivityKeepsStatusWhenRolloutBelongsToSibling(t *testing.T) {
	store, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store, "sessions", "2026", "11", "17")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const rollout = `{"type":"session_meta","payload":{"id":"side","cwd":"/fixture/side-project"}}
{"timestamp":"2026-11-17T12:00:00Z","type":"response_item","payload":{"type":"function_call","name":"functions.exec_command","call_id":"side"}}
`
	if err := os.WriteFile(filepath.Join(dir, "rollout-test-main.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}

	a, updates := managedActivityApp(t)
	a.ConfigureCallerActivity("main", true, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		source := currentactivity.New(currentactivity.Config{SessionID: "main", Store: store})
		return source.Read, source.Close
	}, a.Publish)

	view := ui.NewTester(a.ManagementView, 560, 650)
	if err := view.Click("side-project / main"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Open saved activity"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if !view.HasText("Active") || !view.HasText("Waiting for approval") {
		t.Fatal("unavailable history hid the selected thread's status", view.Texts())
	}
	const notice = "Source binding is unsafe or changed. Use Back to session, then reopen saved activity."
	if !view.HasText(notice) || view.HasText("Show records") {
		t.Fatal("the sibling rollout was not rejected", view.Texts())
	}
}
