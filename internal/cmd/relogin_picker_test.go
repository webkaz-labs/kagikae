package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/picker"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

func TestReloginChoosesOnlyWhenTerminalAndAmbiguous(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, selected string
		opts                     commonOpts
		interactive, cancelled   bool
		wantPick                 bool
		accountOverride          string
		wantExit                 int
	}{
		{name: "interactive", interactive: true, selected: "codex", wantPick: true},
		{name: "escaped", interactive: true, cancelled: true, wantPick: true, wantExit: constants.ExitCancelled},
		{name: "bad account", interactive: true, accountOverride: "main\x1b[2J", wantExit: constants.ExitUnsafeRefused},
		{name: "piped", wantExit: constants.ExitUsage},
		{name: "json", opts: commonOpts{Format: formatJSON}, interactive: true, wantExit: constants.ExitUsage},
		{name: "yes", opts: commonOpts{Yes: true}, interactive: true, wantExit: constants.ExitUsage},
		{name: "explicit", explicit: "claude", interactive: true, selected: "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, tc.interactive }
			picked := false
			app.pick = func(_ context.Context, items []picker.Item, _ picker.Options) (string, bool, error) {
				picked = true
				var labels []string
				for _, item := range items {
					if item.Kind == picker.Row {
						labels = append(labels, item.Label)
					}
				}
				if !slices.Equal(labels, []string{"claude/main", "codex/side"}) {
					t.Fatalf("unexpected account choices: %v", labels)
				}
				return tc.selected, tc.cancelled, nil
			}
			active := map[string]string{"claude": "main", "codex": "side"}
			if tc.accountOverride != "" {
				active["claude"] = tc.accountOverride
			}
			choose := app.reloginPicker(t.Context(), tc.opts, active)
			var tool string
			var err error
			if tc.accountOverride != "" {
				tool, err = reloginTool(app, "fixture", fragmentInfo{Mode: "isolated", Accounts: active}, "", choose)
			} else {
				tool, err = globalReloginTool(active, tc.explicit, choose)
			}
			if picked != tc.wantPick {
				t.Fatalf("picker shown = %v, want %v", picked, tc.wantPick)
			}
			if tc.wantExit != 0 {
				if err == nil || exitOf(err) != tc.wantExit {
					t.Fatalf("unexpected result: %v", err)
				}
			} else if err != nil || tool != tc.selected {
				t.Fatalf("selected %q, error %v", tool, err)
			}
		})
	}
}

func TestGlobalReloginRefusesDirectoryBoundDuringSelection(t *testing.T) {
	app := testApp(t, nil)
	chdirTemp(t)
	writeFile(t, app.Paths.StateFile(), `{"schema_version":1,"active":{"claude":"main","codex":"side"}}`)
	app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
	app.pick = func(_ context.Context, _ []picker.Item, _ picker.Options) (string, bool, error) {
		writeFile(t, filepath.Clean(fragmentRelPath), fragModePrefix+"isolated\n"+fragAccountPrefix+"claude=main\n")
		return "codex", false, nil
	}
	code, _, stderr := captureBoth(t, func() int {
		return runRelogin(t.Context(), app, commonOpts{Format: formatText}, "")
	})
	if code != constants.ExitUnsafeRefused || !strings.Contains(stderr, "the binding changed before login") {
		t.Fatalf("unexpected result: exit %d, %s", code, stderr)
	}
}
