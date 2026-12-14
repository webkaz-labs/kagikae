package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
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
	if record.Account != "main" || record.LoginDir != dir || record.Previous != "" {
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

// A value kae wrote, the current one or the one its record replaced, is
// kae's to replace.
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
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range append(linked, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), ".native-login", managedSourceFirst)) {
		dest := filepath.Join(d, "settings.json")
		info, err := os.Lstat(dest)
		if os.IsNotExist(err) {
			continue // the generation seeded no settings
		}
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
	for _, tc := range []struct {
		name  string
		child []string
		named bool
		want  []string
	}{
		{"no reference", []string{"claude", "-p"}, false, []string{"claude", "-p"}},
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
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
