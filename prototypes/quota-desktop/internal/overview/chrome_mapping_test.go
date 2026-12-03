package overview

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestChromeMappingSavesOnlyReviewedAccount(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Chrome profile selection is available on macOS")
	}
	revision := strings.Repeat("a", 64)
	requests := make(chan runner.ReadRequest, 2)
	published := make(chan func(), 2)
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		requests <- req
		choice := "Profile 2"
		if len(req.Args) == 5 {
			choice = "dedicated"
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"claude","account":"side","selection":"` + choice +
			`","directories":["Default","Profile 2"],"selection_revision":"` + revision + `"}`)}, nil
	})
	a.Publish = func(fn func()) { published <- fn }
	a.Japanese = true
	row := Account{Tool: "claude", Name: "side"}
	view := ui.NewTester(func(c *ui.Context) { a.chromeMappingView(c, row) }, 450, 500)
	complete := func(want string) {
		t.Helper()
		select {
		case fn := <-published:
			req := <-requests
			if strings.Join(req.Args, " ") != want || req.BrowserRelogin {
				t.Fatalf("unexpected command: %+v", req)
			}
			fn()
			view.Frame()
		case <-time.After(3 * time.Second):
			t.Fatal("no Chrome mapping response")
		}
	}
	if err := view.Click(a.text("chromeMapping")); err != nil {
		t.Fatal(err)
	}
	complete("__chrome-profiles claude side")
	if a.chromeMapping.choice != "Profile 2" {
		t.Fatal("current profile was not preselected")
	}
	a.chromeMapping.choice = ownChromeProfile
	view.Frame()
	if err := view.Click(a.text("chromeMappingSave")); err != nil {
		t.Fatal(err)
	}
	if a.CanQuit() {
		t.Fatal("saving did not own the mutation")
	}
	complete("__chrome-profiles claude side dedicated " + revision)
	if !view.HasText(a.text("chromeMappingSaved")) || !a.CanQuit() {
		t.Fatal(view.Texts())
	}
}
