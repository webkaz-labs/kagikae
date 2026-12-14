package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// userSettingsApp is managedSourceApp with a real Claude home whose user
// settings hold content, the comment JSONC allows.
func userSettingsApp(t *testing.T, settings string) (*App, string) {
	t.Helper()
	app := managedSourceApp(t)
	path := filepath.Join(app.Env.Home, ".claude", "settings.json")
	if settings != "" {
		writeFile(t, path, settings)
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return app, path
}

func TestUserSettingsRefKeepsJSONCCommentsAndRecordsTheReference(t *testing.T) {
	app, path := userSettingsApp(t, "{\n  // keep me\n  \"model\": \"opus\",\n}\n")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	if !strings.Contains(got, "// keep me") || !strings.Contains(got, `"model": "opus"`) {
		t.Fatalf("settings lost content: %s", got)
	}
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || !ref.Present || ref.Value != dir {
		t.Fatalf("ref = %+v, %v; want %s", ref, err, dir)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v; want the file's own 0640", info, err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	record := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]
	if record.Account != "main" || record.LoginDir != dir || record.Previous != "" || !record.PreviousAbsent {
		t.Fatalf("record = %+v", record)
	}
	if !strings.Contains(readFile(t, app.Paths.StateFile()), `"state_version": 3`) {
		t.Fatal("state.json holding the reference is not marked with its state version")
	}
}

func TestUserSettingsRefCreatesAMissingFile(t *testing.T) {
	app, path := userSettingsApp(t, "")
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("created settings = %v, %v", info, err)
	}
}

func TestUserSettingsRefRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, app *App, path string)
	}{
		{"a symlinked settings file", func(t *testing.T, app *App, path string) {
			target := filepath.Join(app.Env.Home, "dotfiles-settings.json")
			writeFile(t, target, "{}")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"a value kae did not write", func(t *testing.T, app *App, path string) {
			writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/own"}}`)
		}},
		{"an empty value", func(t *testing.T, app *App, path string) {
			writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`)
		}},
		{"an env that is not an object", func(t *testing.T, app *App, path string) {
			writeFile(t, path, `{"env":["x"]}`)
		}},
		{"a hard-linked settings file", func(t *testing.T, app *App, path string) {
			if err := os.Link(path, filepath.Join(app.Env.Home, "settings-twin.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link in a kae directory that kae cannot resolve", func(t *testing.T, app *App, path string) {
			dir := app.Paths.SharedDir("pin-x", "claude")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(app.Env.Home, "gone", "settings.json"), filepath.Join(dir, "settings.json")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, path := userSettingsApp(t, "{}")
			tc.setup(t, app, path)
			before, _ := os.ReadFile(path)
			dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
			err := app.writeClaudeUserSettingsRef("main", dir)
			if exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("err = %v, want exit 10", err)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Fatalf("refused write changed the settings: %s", after)
			}
			if st, _ := app.loadState(); st != nil && st.ClaudeManagedBindings != nil {
				t.Fatalf("refused write recorded %+v", st.ClaudeManagedBindings)
			}
		})
	}
}

// An empty login directory would select the ordinary login and is refused.
func TestUserSettingsRefRefusesAnEmptyLoginDir(t *testing.T) {
	app, path := userSettingsApp(t, "{}")
	if err := app.writeClaudeUserSettingsRef("main", ""); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("err = %v, want exit 10", err)
	}
	if got := readFile(t, path); got != "{}" {
		t.Fatalf("settings = %s", got)
	}
}

// A file that changed after the writer read it is not overwritten: the
// replace reports the change, and the writer starts over.
func TestUserSettingsRefReplaceNoticesAChangedFile(t *testing.T) {
	_, path := userSettingsApp(t, `{"model":"opus"}`)
	file, err := readOwnedClaudeUserSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `{"model":"sonnet"}`)
	if err := replaceClaudeUserSettings(file, []byte(`{"model":"opus","env":{}}`)); !errors.Is(err, integration.ErrChanged) {
		t.Fatalf("err = %v, want the change reported", err)
	}
	if got := readFile(t, path); got != `{"model":"sonnet"}` {
		t.Fatalf("settings = %s; the concurrent edit was lost", got)
	}
}

// A real settings.json kae cannot read, such as a link to nothing, is linked
// as before rather than stopping the preparation.
func TestUserSettingsCopyLinksAnUnreadableSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "settings.json")
	if err := os.Symlink(filepath.Join(root, "gone.json"), source); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "bound", "settings.json")
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := linkBindItem("claude", source, dest); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(dest); err != nil || target != source {
		t.Fatalf("settings = %q, %v; want a link", target, err)
	}
}

// A value kae wrote, the current one, the one its record replaced or a
// managed generation after the record was lost, is kae's to replace.
func TestUserSettingsRefReplacesItsOwnValues(t *testing.T) {
	app, path := userSettingsApp(t, "{}")
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, false)
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	for _, dir := range []string{first, second} {
		if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
			t.Fatal(err)
		}
	}
	// A crash after the record and before the file leaves the replaced value.
	writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"`+first+`"}}`)
	if err := app.writeClaudeUserSettingsRef("main", second); err != nil {
		t.Fatalf("kae refused its own earlier value: %v", err)
	}
	// An older kae rewrote state.json without the record.
	if _, err := app.mutateState(func(st *state.State) {
		deleteClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome)
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.writeClaudeUserSettingsRef("main", first); err != nil {
		t.Fatalf("kae refused a generation it rendered after losing the record: %v", err)
	}
}

// A selection change moves the reference with the account's other bindings,
// leaves it alone when it already names the selection, and names the command
// that points it again when it cannot be written.
func TestRerenderMovesTheRealHomeRef(t *testing.T) {
	app, path := userSettingsApp(t, "{}")
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", first); err != nil {
		t.Fatal(err)
	}
	if stale, err := app.rerenderClaudeManagedBindings("main", first); err != nil || len(stale) != 0 {
		t.Fatalf("stale = %v, %v", stale, err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if record := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; record.Previous != "" {
		t.Fatalf("an unchanged selection rewrote the reference: %+v", record)
	}
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if stale, err := app.rerenderClaudeManagedBindings("main", second); err != nil || len(stale) != 0 {
		t.Fatalf("stale = %v, %v", stale, err)
	}
	if ref, err := app.readClaudeUserSettingsRef(); err != nil || ref.Value != second {
		t.Fatalf("ref = %+v, %v; want %s", ref, err, second)
	}
	if err := os.Link(path, filepath.Join(app.Env.Home, "settings-twin.json")); err != nil {
		t.Fatal(err)
	}
	_, stderr := captureStderr(t, func() int {
		app.warnClaudeManagedRerender("main", first)
		return 0
	})
	if !strings.Contains(stderr, "kae use claude main") || strings.Contains(stderr, "kae pin") {
		t.Fatalf("warning = %q; want the command that points the user settings again", stderr)
	}
}

// Every kae-owned configuration directory that links the real user settings
// takes a copy without the entry once the reference is written, so a bound
// directory keeps its own credential directory; a private override is left
// as it is, and a directory linked to another file keeps its link.
func TestUserSettingsRefTurnsLinksIntoCopies(t *testing.T) {
	app, path := userSettingsApp(t, `{"model":"opus"}`)
	linked := []string{
		app.Paths.SharedDir("pin-a", "claude"),
		app.Paths.TreeDir("pin-b", "claude"),
		app.Paths.IsolatedConfigDir("pin-c", "claude", "side"),
		app.Paths.GlobalIsolatedHomeDir("claude", "side"),
		app.Paths.ClaudeSharedRunDir("side"),
	}
	for _, dir := range linked {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := linkBindItem("claude", path, filepath.Join(dir, "settings.json")); err != nil {
			t.Fatal(err)
		}
	}
	override := app.Paths.SharedDir("pin-d", "claude")
	writeFile(t, filepath.Join(override, "settings.json"), `{"own":true}`)
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := linkBindItem("claude", path, filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range append(linked, dir) {
		dest := filepath.Join(d, "settings.json")
		info, err := os.Lstat(dest)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s = %v, %v; want a copy", dest, info, err)
		}
		got := readFile(t, dest)
		if strings.Contains(got, "SECURESTORAGE") || !strings.Contains(got, "opus") {
			t.Fatalf("%s = %s; want the real settings without the entry", dest, got)
		}
	}
	if got := readFile(t, filepath.Join(override, "settings.json")); got != `{"own":true}` {
		t.Fatalf("private override changed: %s", got)
	}
	// An edit of the real file reaches a copy at the next preparation, and a
	// reference removed by hand turns the copy back into a link.
	writeFile(t, path, `{"model":"sonnet","env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"`+dir+`"}}`)
	dest := filepath.Join(linked[0], "settings.json")
	if err := linkBindItem("claude", path, dest); err != nil || !strings.Contains(readFile(t, dest), "sonnet") {
		t.Fatalf("copy not rendered again: %v", err)
	}
	writeFile(t, path, `{"model":"sonnet"}`)
	if err := linkBindItem("claude", path, dest); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(dest); err != nil || target != path {
		t.Fatalf("settings = %q, %v; want the link back", target, err)
	}
	if _, err := os.Stat(dest + claudeSettingsCopyMarkSuffix); !os.IsNotExist(err) {
		t.Fatalf("copy mark left behind: %v", err)
	}
}

// The retention check counts the generation the real user settings name, even
// after the record is lost.
func TestRetentionCountsTheRealHomeRef(t *testing.T) {
	app, _ := userSettingsApp(t, "{}")
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, false)
	seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if app.claudeGenerationReferenced(t.Context(), "main", first) {
		t.Fatal("an unreferenced generation counted as referenced")
	}
	if err := app.writeClaudeUserSettingsRef("main", first); err != nil {
		t.Fatal(err)
	}
	if _, err := app.mutateState(func(st *state.State) {
		deleteClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome)
	}); err != nil {
		t.Fatal(err)
	}
	if !app.claudeGenerationReferenced(t.Context(), "main", first) {
		t.Fatal("the generation the user settings name was not counted")
	}
}

func TestWithClaudeCredentialSettings(t *testing.T) {
	const dir = "/data/credstore/claude/side"
	env := `"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"` + dir + `"}`
	file := filepath.Join(t.TempDir(), "my.json")
	writeFile(t, file, `{"model":"opus","env":{"KAE_TEST_OWN":"kept"}}`)
	fromFile := []string{"claude", "--settings", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"` + dir + `","KAE_TEST_OWN":"kept"},"model":"opus"}`, "-p"}
	for _, tc := range []struct {
		name  string
		child []string
		named bool
		want  []string
	}{
		{"no reference", []string{"claude", "-p"}, false, []string{"claude", "-p"}},
		{"a settings file kae cannot read", []string{"claude", "--settings", "not-json"}, true, nil},
		{"null settings", []string{"claude", "--settings", "null"}, true, nil},
		{"a JSON array", []string{"claude", "--settings={\"env\":[]}"}, true, nil},
		{"no value", []string{"claude", "-p", "--settings"}, true, nil},
		{"an empty inline value", []string{"claude", "--settings="}, true, nil},
		{"twice", []string{"claude", "--settings", "{}", "--settings={}"}, true, nil},
		{"a settings file", []string{"claude", "--settings", file, "-p"}, true, fromFile},
		{"a settings file inline", []string{"claude", "--settings=" + file, "-p"}, true, fromFile},
		{
			"inline JSON",
			[]string{"claude", `--settings={"model":"opus"}`},
			true,
			[]string{"claude", "--settings", "{" + env + `,"model":"opus"}`},
		},
		{"another child", []string{"sh", "-c", "claude"}, true, []string{"sh", "-c", "claude"}},
		{"inserted first", []string{"claude", "-p", "--", "--settings"}, true, []string{"claude", "--settings", "{" + env + "}", "-p", "--", "--settings"}},
		{
			"merged into permissions",
			[]string{"claude", "--settings", `{"permissions":{"deny":["Bash"]}}`},
			true,
			[]string{"claude", "--settings", "{" + env + `,"permissions":{"deny":["Bash"]}}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := withClaudeCredentialSettings(tc.child, dir, tc.named)
			if tc.want == nil {
				if exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "cannot add its Claude login to the command's --settings") {
					t.Fatalf("got %q, %v; want exit 10 naming the --settings kae cannot merge", got, err)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A write that replaced no entry records an empty previous value that names
// nothing: an empty value the user writes afterwards is theirs, while the empty
// value a restore writes stays kae's.
func TestUserSettingsRefOwnsAnEmptyValueOnlyAsARestoreWroteIt(t *testing.T) {
	app, path := userSettingsApp(t, "{}")
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`)
	if err := app.writeClaudeUserSettingsRef("main", dir); err == nil {
		t.Fatal("kae took over an empty value the user wrote over an entry that was absent")
	}

	writeFile(t, path, "{}")
	if err := app.writeClaudeUserSettingsValue("", ""); err != nil {
		t.Fatal(err)
	}
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatalf("kae refused the empty value its restore wrote: %v", err)
	}
}

// The reference kae wrote into the real user settings is no authentication override
// for the checks of the routes that take their own credential directory through
// --settings or launch nothing: the activation of a managed login (its relogin, the
// periodic browser renewal and the desktop app's update), a named global relogin and
// a managed launch from the home directory, where the real file is also the
// project's settings. A value kae did not write still is, and so is kae's own for a
// fixed-store launch, whose child takes the user settings over its environment.
func TestClaudeAuthChecksLeaveOutKaesReference(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode claudeAuthSettingsMode
		// home is the checked configuration directory: the real one, or the managed
		// generation with the home directory as the working directory.
		managed bool
	}{
		{name: "managed login activation", mode: claudeAuthNative},
		{name: "named global relogin", mode: claudeAuthNamedRelogin},
		{name: "managed launch from the home directory", mode: claudeAuthNative, managed: true},
	} {
		for _, value := range []struct {
			name    string
			kae     bool
			refused bool
		}{
			{name: "kae's reference", kae: true},
			{name: "a value kae did not write", refused: true},
		} {
			t.Run(tc.name+"/"+value.name, func(t *testing.T) {
				app, path := userSettingsApp(t, "{}")
				dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
				if value.kae {
					if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
						t.Fatal(err)
					}
				} else {
					writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/elsewhere"}}`)
				}
				home := app.realToolHome(constants.ToolClaude)
				if tc.managed {
					home = dir
					t.Chdir(app.Env.Home)
				}
				err := validateClaudeAuthSettings(context.Background(), home, app.Env.Home, tc.mode, app.claudeKaeReferenceFile())
				if (err != nil) != value.refused {
					t.Fatalf("check = %v, want refused: %v", err, value.refused)
				}
			})
		}
	}
	t.Run("fixed store", func(t *testing.T) {
		app, _ := userSettingsApp(t, "{}")
		dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
		if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
			t.Fatal(err)
		}
		if err := checkClaudeUserSecureStorage(context.Background(), app.realToolHome(constants.ToolClaude)); err == nil {
			t.Fatal("a fixed-store launch must still refuse the reference its child would follow")
		}
	})
}

// Listings and quota watch rows mark the claude account whose managed login the
// real user settings name while kae's real-home record names it too: its
// shared-config update also renews ordinary terminals. No entry, the empty value,
// a value that is not a managed login and a reference without the record, as an
// older kae leaves when it rewrites state.json, mark no row; neither does an
// inventory without a claude account, which leaves the settings unread.
func TestUserSettingsReferenceMarksTheNamedAccountRow(t *testing.T) {
	writeReference := func(t *testing.T, app *App, _ string) {
		dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
		if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name       string
		write      func(t *testing.T, app *App, path string)
		claudeRows bool
		want       string
	}{
		{"no entry", func(*testing.T, *App, string) {}, true, ""},
		{"the empty value", func(t *testing.T, app *App, _ string) { pointClaudeSettingsAtTheOrdinaryLogin(t, app) }, true, ""},
		{"a value the user wrote", func(t *testing.T, _ *App, path string) {
			writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/elsewhere"}}`)
		}, true, ""},
		{"a managed login without kae's record", func(t *testing.T, app *App, path string) {
			dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
			value, err := json.Marshal(dir)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":`+string(value)+`}}`)
		}, true, ""},
		{"a managed login", writeReference, true, "main"},
		{"an inventory without claude", writeReference, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, path := userSettingsApp(t, "")
			tc.write(t, app, path)
			if !tc.claudeRows {
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolClaude, "main")); err != nil {
					t.Fatal(err)
				}
			} else if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, "main"), account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now()}); err != nil {
				t.Fatal(err)
			}
			report, _, st, err := app.quotaInventory(t.Context(), app.Now())
			if err != nil {
				t.Fatal(err)
			}
			if report.userSettingsAccount != tc.want {
				t.Fatalf("watch reference account = %q, want %q", report.userSettingsAccount, tc.want)
			}
			listing := lsReport{Accounts: []accountItem{{Tool: constants.ToolCodex, Account: "main"}}}
			if tc.claudeRows {
				listing.Accounts = []accountItem{
					{Tool: constants.ToolClaude, Account: "main"}, {Tool: constants.ToolClaude, Account: "side"}, {Tool: constants.ToolCodex, Account: "main"},
				}
			}
			for _, row := range listing.Accounts {
				report.Accounts = append(report.Accounts, quotaAccount{Tool: row.Tool, Account: row.Account})
			}
			report.setAccountDecisions(func() bool { return true })
			referenced := claudeUserSettingsReferenceAccount(app, st, listing.Accounts, func(item accountItem) (string, string) { return string(item.Tool), item.Account })
			if referenced != tc.want {
				t.Fatalf("listing reference account = %q, want %q", referenced, tc.want)
			}
			listing.setAccountDecisions(nil, referenced, func() bool { return true })
			for i := range listing.Accounts {
				want := tc.want != "" && i == 0
				if listing.Accounts[i].UserSettingsReference != want || report.Accounts[i].UserSettingsReference != want {
					t.Fatalf("row %s/%s: listing %v, watch %v, want %v", listing.Accounts[i].Tool, listing.Accounts[i].Account,
						listing.Accounts[i].UserSettingsReference, report.Accounts[i].UserSettingsReference, want)
				}
			}
		})
	}
}
