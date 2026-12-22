package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// markCodexAppRunning leaves the lock a running app keeps, naming this test.
func markCodexAppRunning(t *testing.T, dir string) {
	t.Helper()
	linkCodexAppLock(t, dir, fmt.Sprintf("host.local-%d", os.Getpid()))
}

func linkCodexAppLock(t *testing.T, dir, target string) {
	t.Helper()
	path := filepath.Join(dir, codexAppUserDataDir, codexAppSingletonLock)
	_ = os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// ageSymlink sets a link's own modification time back by age.
func ageSymlink(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at, err := unix.TimeToTimespec(time.Now().Add(-age))
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{at, at}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
}

func createTestCodexAppHome(t *testing.T, app *App, account string) codexAppHome {
	t.Helper()
	if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	home, err := app.createCodexAppHome(account)
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func TestCodexAppHomeIsPrivateAndFoundByAccount(t *testing.T) {
	app := testApp(t, nil)
	home := createTestCodexAppHome(t, app, "side")
	createTestCodexAppHome(t, app, "main")
	for _, dir := range []string{app.Paths.AppsDir(), home.dir, home.home(), home.userData()} {
		if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, %v", dir, info, err)
		}
	}
	if info, err := os.Lstat(filepath.Join(home.dir, codexAppRecordFile)); err != nil || info.Mode() != 0o600 {
		t.Errorf("app.json: %v, %v", info, err)
	}
	// A creation that stopped before its record, and a directory kae did not make.
	for _, name := range []string{"0123456789abcdef", "notes"} {
		if err := os.Mkdir(filepath.Join(filepath.Dir(home.dir), name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	homes, err := app.codexAppHomesOf(t.Context(), "side")
	if err != nil || len(homes) != 1 || homes[0].dir != home.dir {
		t.Fatalf("homes of side = %+v, %v", homes, err)
	}
	writeFile(t, filepath.Join(home.dir, codexAppRecordFile), "{}")
	if _, err := app.codexAppHomesOf(t.Context(), "side"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("unreadable record: %v", err)
	}
}

// TestCodexAppProcessOfAnotherUser: the app's process id went to a process that
// this user may not signal, as after a restart of the Mac.
func TestCodexAppProcessOfAnotherUser(t *testing.T) {
	for pid := 2; pid < 5000; pid++ {
		if !errors.Is(unix.Kill(pid, 0), unix.EPERM) {
			continue
		}
		home := createTestCodexAppHome(t, testApp(t, nil), "side")
		linkCodexAppLock(t, home.dir, fmt.Sprintf("host-%d", pid))
		if found, running := codexAppProcess(home.dir); running {
			t.Fatalf("process = %d, %t", found, running)
		}
		return
	}
	t.Skip("no process of another user")
}

func TestCodexAppProcessReadsTheAppsOwnLock(t *testing.T) {
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	self := os.Getpid()
	for _, tc := range []struct {
		name    string
		target  string
		age     time.Duration
		wantPID int
		want    bool
	}{
		{name: "no lock"},
		{name: "running", target: fmt.Sprintf("my-host.local-%d", self), wantPID: self, want: true},
		{name: "ended", target: fmt.Sprintf("host-%d", ended.Process.Pid)},
		{name: "a later process took the pid", target: fmt.Sprintf("host-%d", self), age: 24 * time.Hour},
		{name: "no process id", target: "host", want: true},
		{name: "not an app's process id", target: "host-1", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.age != 0 && runtime.GOOS != "darwin" {
				t.Skip("kae app works on macOS only, and elsewhere a process's start is not a wall-clock time")
			}
			home := createTestCodexAppHome(t, testApp(t, nil), "side")
			if tc.target != "" {
				linkCodexAppLock(t, home.dir, tc.target)
			}
			if tc.age != 0 {
				ageSymlink(t, filepath.Join(home.userData(), codexAppSingletonLock), tc.age)
			}
			if pid, running := codexAppProcess(home.dir); pid != tc.wantPID || running != tc.want {
				t.Fatalf("process = %d, %t", pid, running)
			}
		})
	}
}

const codexAppFixtureConfig = `# my settings
model = "fixture-model"
sqlite_home = "/home-of-user/databases"
notify = ["/home-of-user/.codex/computer-use/Notifier.app/Contents/MacOS/notifier", "turn-ended"]

[mcp_servers.node_repl]
command = "node"

[mcp_servers.node_repl.env]
CODEX_HOME = "/home-of-user/.codex"
NODE_REPL_TRUSTED_CODE_PATHS = "/home-of-user/.codex/code"
NODE_REPL_TRUSTED_SERVICES = "service"
NODE_OPTIONS = "--kept"

[mcp_servers.other.env]
CODEX_HOME = "/kept"

[marketplaces.openai-bundled]
source_type = "local"
source = "/home-of-user/.codex/.tmp/bundled-marketplaces/openai-bundled"

[marketplaces.mine]
source_type = "local"
source = "/home-of-user/plugins" # mine
`

func TestCodexAppConfigLeavesOutOnlyWhatTheAppWrites(t *testing.T) {
	got, err := codexAppConfig([]byte(codexAppFixtureConfig))
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"computer-use", "NODE_REPL_TRUSTED", "bundled", "sqlite_home", `CODEX_HOME = "/home-of-user`} {
		if strings.Contains(string(got), gone) {
			t.Errorf("%q is still there:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"# my settings", `model = "fixture-model"`, `NODE_OPTIONS = "--kept"`, `CODEX_HOME = "/kept"`, `source = "/home-of-user/plugins"`, "# mine", `command = "node"`} {
		if !strings.Contains(string(got), kept) {
			t.Errorf("%q is gone:\n%s", kept, got)
		}
	}
	// want is the whole document that stays, decoded without kae's own list.
	type table = map[string]any
	keptEnv := table{"mcp_servers": table{"node_repl": table{"env": table{"KEPT": "b"}}}}
	for name, tc := range map[string]struct {
		in   string
		want table // nil: the text stays as it is
	}{
		"the user's own notify": {in: "notify = [\"/usr/local/bin/my-notify\"]\n"},
		"nothing to leave out":  {in: "model = 'x'   # spacing kept\n"},
		"byte order mark":       {in: "\xef\xbb\xbfmarketplaces.x.source = \"/h/.tmp/bundled-marketplaces/x\"\nmodel = \"x\"\n", want: table{"model": "x"}},
		"inline table": {
			in:   "[mcp_servers.node_repl]\nenv = { CODEX_HOME = \"/a\", NODE_REPL_TRUSTED_SERVICES = \"c\", KEPT = \"b\" }\n",
			want: keptEnv,
		},
		"dotted keys": {
			in:   "mcp_servers.node_repl.env.CODEX_HOME = \"/a\"\nmcp_servers.node_repl.env.KEPT = \"b\"\nmarketplaces.x.source = \"/h/.tmp/bundled-marketplaces/x\"\nmarketplaces.x.source_type = \"local\"\n",
			want: keptEnv,
		},
	} {
		got, err := codexAppConfig([]byte(tc.in))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if tc.want == nil {
			if string(got) != tc.in {
				t.Errorf("%s: changed to %q", name, got)
			}
			continue
		}
		var decoded table
		if _, err := toml.Decode(string(got), &decoded); err != nil || !reflect.DeepEqual(decoded, tc.want) {
			t.Errorf("%s: left %v, %v in %q", name, decoded, err, got)
		}
	}
}

func TestPrepareCodexAppHomeCopiesSettingsOnlyWhenTheUsersChange(t *testing.T) {
	app := testApp(t, nil)
	shared := filepath.Join(app.Env.Home, ".codex")
	config := filepath.Join(shared, codexSharedConfigFile)
	writeFile(t, config, codexAppFixtureConfig)
	writeFile(t, filepath.Join(shared, "AGENTS.md"), "guidance")
	for _, dir := range []string{"skills", "sessions", "archived_sessions"} {
		writeFile(t, filepath.Join(shared, dir, "item"), "shared")
	}
	home := createTestCodexAppHome(t, app, "side")
	private := filepath.Join(home.home(), codexSharedConfigFile)
	prepare := func() constants.AppConfigWrite {
		t.Helper()
		settings, err := app.readCodexAppSettings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		done, _, err := app.prepareCodexAppHome(t.Context(), &home, settings)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	if got := prepare(); got != constants.AppConfigCopied {
		t.Fatalf("first copy = %s", got)
	}
	var written struct {
		SQLiteHome string `toml:"sqlite_home"`
		Model      string `toml:"model"`
	}
	const databases = "/home-of-user/databases" // of codexAppFixtureConfig
	if _, err := toml.Decode(readFile(t, private), &written); err != nil || written.SQLiteHome != databases || written.Model != "fixture-model" {
		t.Errorf("the app's settings = %+v, %v", written, err)
	}
	for name, linked := range map[string]bool{"AGENTS.md": true, "skills": true, "sessions": true, "archived_sessions": true, codexWriterLocks: true, codexSharedConfigFile: false} {
		info, err := os.Lstat(filepath.Join(home.home(), name))
		if isLink := err == nil && info.Mode()&os.ModeSymlink != 0; isLink != linked {
			t.Errorf("%s linked = %t", name, isLink)
		}
	}
	writeFile(t, private, readFile(t, private)+"\n[app]\nwrote = true\n")
	if got := prepare(); got != constants.AppConfigKept || !strings.Contains(readFile(t, private), "wrote = true") {
		t.Fatalf("unchanged settings = %s", got)
	}
	// The data directory moves with the databases of an app that shares no
	// conversations, and the app's own changes stay.
	denyCodexItems(app, codex.HistoryItem)
	if got := prepare(); got != constants.AppConfigKept {
		t.Fatalf("settings of an app kept apart = %s", got)
	}
	moved := filepath.Join(app.Env.Home, "moved")
	if err := os.Rename(app.Paths.DataDir, moved); err != nil {
		t.Fatal(err)
	}
	app.Paths.DataDir = moved
	home = onlyCodexAppHome(t, app)
	private = filepath.Join(home.home(), codexSharedConfigFile)
	if got := prepare(); got != constants.AppConfigKept || !strings.Contains(home.home(), "/moved/") || !strings.Contains(readFile(t, private), "wrote = true") {
		t.Fatalf("settings after the move = %s in %s", got, home.home())
	}
	if _, err := toml.Decode(readFile(t, private), &written); err != nil || written.SQLiteHome != home.home() {
		t.Errorf("sqlite_home after the move = %+v, %v", written, err)
	}
	if _, err := os.Lstat(private + ".previous"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the move kept a previous config.toml: %v", err)
	}
	// A byte order mark at the start of the user's file does not end up inside.
	delete(app.Config.Tools, constants.ToolCodex)
	writeFile(t, config, "\xef\xbb\xbf"+codexAppFixtureConfig+"\n[added]\nby = \"mark\"\n")
	if got := prepare(); got != constants.AppConfigReplaced {
		t.Fatalf("settings with a byte order mark = %s", got)
	}
	written.Model = ""
	if _, err := toml.Decode(readFile(t, private), &written); err != nil || written.SQLiteHome != databases || written.Model != "fixture-model" {
		t.Errorf("settings with a byte order mark = %+v, %v", written, err)
	}
	writeFile(t, private, readFile(t, private)+"\n[app]\nwrote = true\n")
	writeFile(t, config, codexAppFixtureConfig+"\n[added]\nby = \"user\"\n")
	if got := prepare(); got != constants.AppConfigReplaced {
		t.Fatalf("changed settings = %s", got)
	}
	now, previous := readFile(t, private), readFile(t, private+".previous")
	if strings.Contains(now, "wrote = true") || !strings.Contains(now, `by = "user"`) || !strings.Contains(previous, "wrote = true") {
		t.Fatalf("config.toml = %s\nprevious = %s", now, previous)
	}
	if info, err := os.Lstat(private); err != nil || info.Mode() != 0o600 {
		t.Errorf("config.toml mode = %v, %v", info, err)
	}
	if readFile(t, config) != codexAppFixtureConfig+"\n[added]\nby = \"user\"\n" {
		t.Error("the user's config.toml changed")
	}
}

func TestWhatCountsAsAChangeOfCodexAppSettings(t *testing.T) {
	const version = "BROWSER_USE_CODEX_APP_VERSION = \"1\"\n"
	base := strings.Replace(codexAppFixtureConfig, "NODE_OPTIONS", version+"NODE_OPTIONS", 1) +
		"\n[projects.\"/home-of-user/code/main-app\"]\ntrust_level = \"trusted\"\n"
	replaced := func(pairs ...string) string {
		t.Helper()
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(base, pairs[i]) {
				t.Fatalf("no %q in the fixture", pairs[i])
			}
		}
		return strings.NewReplacer(pairs...).Replace(base)
	}
	const bundled = "[marketplaces.openai-bundled]\nsource_type = \"local\"\nsource = \"/home-of-user/.codex/.tmp/bundled-marketplaces/openai-bundled\"\n"
	// Each row is checked from base to config and back.
	for _, tc := range []struct {
		name, config string
		want         constants.AppConfigWrite
	}{
		{"app version", replaced(version, "BROWSER_USE_CODEX_APP_VERSION = \"2\"\n"), constants.AppConfigKept},
		{"app version gone", replaced(version, ""), constants.AppConfigKept},
		{"paths and trust of node_repl", replaced("/.codex/code", "/.codex/code-2", "\"service\"", "\"service-2\"", "CODEX_HOME = \"/home-of-user/.codex\"\n", ""), constants.AppConfigKept},
		{"bundled marketplace", replaced("bundled-marketplaces/openai-bundled", "bundled-marketplaces/openai-bundled-2"), constants.AppConfigKept},
		{"bundled marketplace gone", replaced(bundled, ""), constants.AppConfigKept},
		{"a project trusted", base + "\n[projects.\"/home-of-user/code/side-project\"]\ntrust_level = \"trusted\"\n", constants.AppConfigKept},
		{"no project left", replaced("[projects.\"/home-of-user/code/main-app\"]\ntrust_level = \"trusted\"\n", ""), constants.AppConfigKept},
		{"comments, spacing and quotes", "\xef\xbb\xbf# new\n" + replaced("# my settings\n", "", "model = \"fixture-model\"", "model   =   'fixture-model'"), constants.AppConfigKept},
		{"order", replaced("model = \"fixture-model\"\n", "", "sqlite_home = \"/home-of-user/databases\"\n", "sqlite_home = \"/home-of-user/databases\"\nmodel = \"fixture-model\"\n"), constants.AppConfigKept},

		{"a project from trusted to untrusted and back", replaced("\"trusted\"", "\"untrusted\""), constants.AppConfigReplaced},
		{"an untrusted project added", base + "\n[projects.\"/home-of-user/code/side-project\"]\ntrust_level = \"untrusted\"\n", constants.AppConfigReplaced},
		{"a top-level setting", replaced("fixture-model", "fixture-model-2"), constants.AppConfigReplaced},
		{"the user's own notify", replaced("/home-of-user/.codex/computer-use/Notifier.app/Contents/MacOS/notifier", "/usr/local/bin/my-notify"), constants.AppConfigReplaced},
		{"the user's own MCP server", replaced("CODEX_HOME = \"/kept\"", "BROWSER_USE_CODEX_APP_VERSION = \"1\""), constants.AppConfigReplaced},
		{"another variable of node_repl", replaced("--kept", "--changed"), constants.AppConfigReplaced},
		{"the user's own marketplace", replaced("/home-of-user/plugins", "/home-of-user/plugins-2"), constants.AppConfigReplaced},
		{"another setting of a project", base + "note = \"mine\"\n", constants.AppConfigReplaced},
		{"a number in place of its text", base + "\n[added]\nby = 1\n", constants.AppConfigReplaced},
		{"a list of tables added", base + "\n[[added.hooks]]\nrun = \"x\"\n", constants.AppConfigReplaced},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			config := filepath.Join(app.Env.Home, ".codex", codexSharedConfigFile)
			home := createTestCodexAppHome(t, app, "side")
			private := filepath.Join(home.home(), codexSharedConfigFile)
			prepare := func(content string) constants.AppConfigWrite {
				t.Helper()
				writeFile(t, config, content)
				settings, err := app.readCodexAppSettings(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				done, _, err := app.prepareCodexAppHome(t.Context(), &home, settings)
				if err != nil {
					t.Fatal(err)
				}
				return done
			}
			prepare(base)
			const changed = "\n[app]\nwrote = true\n"
			for _, step := range []struct{ name, config string }{{"to the row", tc.config}, {"back to base", base}} {
				writeFile(t, private, readFile(t, private)+changed)
				if got := prepare(step.config); got != tc.want {
					t.Errorf("%s: settings %s, want %s", step.name, got, tc.want)
				}
				if left := strings.Contains(readFile(t, private), changed); left != (tc.want == constants.AppConfigKept) {
					t.Errorf("%s: the app's own change left = %t", step.name, left)
				}
			}
		})
	}
}

func TestCodexAppConfigDigestTakesWhatTOMLAllows(t *testing.T) {
	for _, content := range []string{"", "a = [1, 'x', { b = 2 }]\n", "a = [[{ b = 1 }], []]\n", "a = nan\nb = -inf\n", "a = 2026-12-17\nb = 07:32:00\nc = 2026-12-17T07:32:00\nd = 2026-12-17T07:32:00.5Z\n", "a = {}\nb = []\n'' = 1\n", "projects = 1\nmcp_servers = 2\n"} {
		if _, err := codexAppConfigDigest([]byte(content)); err != nil {
			t.Errorf("%q: %v", content, err)
		}
	}
}

func TestReadCodexAppSettingsRefusesAnotherLoginMethod(t *testing.T) {
	app := testApp(t, nil)
	writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedConfigFile), "chatgpt_base_url = \"https://example.com\"\n")
	if _, err := app.readCodexAppSettings(t.Context()); exitOf(err) != constants.ExitUnsupported {
		t.Fatalf("error = %v", err)
	}
}

func TestRemoveCodexAppHome(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "kept"), "kept")
	fill := func(t *testing.T) codexAppHome {
		home := createTestCodexAppHome(t, testApp(t, nil), "side")
		writeFile(t, filepath.Join(home.userData(), "Cache", "deep", "entry"), "data")
		if err := os.Symlink(outside, filepath.Join(home.home(), "skills")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home.dir, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home.userData(), "Cache", "out")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(home.userData(), "Cache", "deep", "entry"), 0o400); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{"Cache/deep", "Cache"} {
			if err := os.Chmod(filepath.Join(home.userData(), dir), 0o500); err != nil {
				t.Fatal(err)
			}
		}
		return home
	}
	home := fill(t)
	if err := os.Chmod(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })
	if err := removeCodexAppHome(home); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Dir(home.dir)); err != nil || len(entries) != 0 {
		t.Fatalf("left %v, %v", entries, err)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o500 || readFile(t, filepath.Join(outside, "kept")) != "kept" {
		t.Fatalf("what a link names changed: %v, %v", info, err)
	}

	// An app that started after the last look keeps everything.
	home = fill(t)
	markCodexAppRunning(t, home.dir)
	if err := removeCodexAppHome(home); exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "is open") {
		t.Fatalf("open app: %v", err)
	}
	if record, err := readCodexAppRecord(t.Context(), home.dir); err != nil || record.Account != "side" {
		t.Fatalf("open app after the refusal: %+v, %v", record, err)
	}
	if readFile(t, filepath.Join(home.userData(), "Cache", "deep", "entry")) != "data" {
		t.Fatal("part of an open app was deleted")
	}
	// Its name cannot be given back while something else has it.
	parentRoot, err := os.OpenRoot(filepath.Dir(home.dir))
	if err != nil {
		t.Fatal(err)
	}
	defer parentRoot.Close()
	renamed := codexAppRemovingPrefix + filepath.Base(home.dir)
	if err := parentRoot.Rename(filepath.Base(home.dir), renamed); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home.dir, "new"), "")
	if err := keepOpenCodexAppHome(parentRoot, home, renamed); exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "could not give its folder its name back") {
		t.Fatalf("name taken: %v", err)
	}
	// A removal left half way is not continued under an open app.
	home.dir = filepath.Join(filepath.Dir(home.dir), renamed)
	if err := removeCodexAppHome(home); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("open app of an unfinished removal: %v", err)
	}
	if err := os.Remove(filepath.Join(home.userData(), codexAppSingletonLock)); err != nil {
		t.Fatal(err)
	}
	if err := removeCodexAppHome(home); err != nil {
		t.Fatalf("the removal after the app was closed: %v", err)
	}

	// A directory in the app home's place that is a link is refused.
	home = fill(t)
	if err := removeCodexAppHome(home); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(home.dir)
	if err := os.Symlink(outside, home.dir); err != nil {
		t.Fatal(err)
	}
	if err := removeCodexAppHome(home); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("link in place of the app home: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(parent, filepath.Base(home.dir))); err != nil {
		t.Fatal(err)
	}
}
