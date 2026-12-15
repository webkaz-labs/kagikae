package cmd

// kae's claude entry (run_claude_entry.go): a claude that a child of another command
// starts by name under kae run -s claude runs on the account's managed login
// (docs/CLI.md § kae run Semantics). The children here are real processes; the
// claude on PATH is a stand-in that records how it was started.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const testClaudeRecordEnv = "KAE_TEST_CLAUDE_RECORD"

// standInClaude is a directory holding a claude that appends each start to the
// file named by testClaudeRecordEnv: its arguments, its credential variable and
// its CLAUDE_CONFIG_DIR.
type standInClaude struct {
	bin, record string
}

// claudeStart is one recorded start of the stand-in.
type claudeStart struct {
	args               []string
	cred, config       string
	configSet, credSet bool
}

func newStandInClaude(t *testing.T) standInClaude {
	t.Helper()
	root := t.TempDir()
	s := standInClaude{bin: filepath.Join(root, "bin"), record: filepath.Join(root, "record")}
	if err := os.MkdirAll(s.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	cred, config := claudeadapter.EnvSecureStorageDir, isolationEnvVar(constants.ToolClaude)
	script := "#!/bin/sh\n{ echo '--call'; for a in \"$@\"; do printf 'arg:%s\\n' \"$a\"; done; " +
		"[ -n \"$" + "{" + cred + "+set}\" ] && printf 'cred:%s\\n' \"$" + cred + "\"; " +
		"[ -n \"$" + "{" + config + "+set}\" ] && printf 'config:%s\\n' \"$" + config + "\"; " +
		"true; } >> \"$" + testClaudeRecordEnv + "\"\n"
	writeExecutable(t, filepath.Join(s.bin, "claude"), script)
	t.Setenv(testClaudeRecordEnv, s.record)
	return s
}

// path is a PATH with the stand-in first and the system tools after it.
func (s standInClaude) path() string { return s.bin + ":/usr/bin:/bin" }

// starts returns every recorded start.
func (s standInClaude) starts(t *testing.T) []claudeStart {
	t.Helper()
	data, err := os.ReadFile(s.record)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var starts []claudeStart
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "--call" {
			starts = append(starts, claudeStart{args: []string{}})
			continue
		}
		last := &starts[len(starts)-1]
		if v, ok := strings.CutPrefix(line, "arg:"); ok {
			last.args = append(last.args, v)
		} else if v, ok := strings.CutPrefix(line, "cred:"); ok {
			last.cred, last.credSet = v, true
		} else if v, ok := strings.CutPrefix(line, "config:"); ok {
			last.config, last.configSet = v, true
		}
	}
	return starts
}

// withPath gives app the PATH a run resolves the real claude on.
func withPath(app *App, path string) {
	getenv := app.Env.Getenv
	app.Env.Getenv = func(key string) string {
		if key == "PATH" {
			return path
		}
		return getenv(key)
	}
}

// runReal runs kae run -s (target, name) with a real child process.
func runReal(t *testing.T, app *App, target, name string, child []string) (code int, out, stderr string) {
	t.Helper()
	saved := runner.RunInteractive
	runner.RunInteractive = osRunInteractive
	t.Cleanup(func() { runner.RunInteractive = saved })
	return captureBoth(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, target, name, child)
	})
}

// noSecrets fails when kae's output carries a token of the fixture.
func noSecrets(t *testing.T, output string) {
	t.Helper()
	for _, token := range []string{mainToken, sideToken} {
		if strings.Contains(output, token) {
			t.Errorf("the output carries a token: %q", output)
		}
	}
}

// withoutSettings is a start's arguments without kae's --settings and its value.
func withoutSettings(args []string) []string {
	if i := slices.Index(args, "--settings"); i >= 0 && i+1 < len(args) {
		return slices.Delete(slices.Clone(args), i, i+2)
	}
	return args
}

// After kae use claude side, a claude that a shell (or the shell's own shell)
// starts by name under kae run -s claude main runs on main's managed login, with
// its own arguments.
func TestRunSharedClaudeEntryReachesAClaudeTheChildStarts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		child []string
	}{
		{"child", []string{"sh", "-c", "claude --print hi"}},
		{"grandchild", []string{"sh", "-c", `sh -c "claude --print hi"`}},
		// The entry gives the login's directory back to a claude whose shell dropped it.
		{"without CLAUDE_CONFIG_DIR", []string{"sh", "-c", "unset CLAUDE_CONFIG_DIR; claude --print hi"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				f := newRunClaudeFixture(t, env, "main", "side")
				wantClaudeReference(t, f.app, "side")
				claude := newStandInClaude(t)
				withPath(f.app, claude.path())
				before := f.global(t)

				code, out, stderr := runReal(t, f.app, constants.ToolClaude, "main", tc.child)
				mustExit(t, constants.ExitOK, code, out+stderr)
				noSecrets(t, out+stderr)
				starts := claude.starts(t)
				if len(starts) != 1 {
					t.Fatalf("claude started %d times, want once: %+v", len(starts), starts)
				}
				dir, _, _ := settingsEnv(t, starts[0].args)
				want := f.generation(t, "main")
				if canonicalPath(t, dir) != want {
					t.Errorf("claude got --settings naming %s, want main's managed login %s", dir, want)
				}
				if !starts[0].credSet || canonicalPath(t, starts[0].cred) != want {
					t.Errorf("claude's %s = %q, want %s", claudeadapter.EnvSecureStorageDir, starts[0].cred, want)
				}
				if !starts[0].configSet || canonicalPath(t, starts[0].config) != want {
					t.Errorf("claude's CLAUDE_CONFIG_DIR = %q (set: %v), want the login's directory %s", starts[0].config, starts[0].configSet, want)
				}
				if rest := withoutSettings(starts[0].args); !slices.Equal(rest, []string{"--print", "hi"}) {
					t.Errorf("claude's own arguments changed: %q", starts[0].args)
				}
				if after := f.global(t); after != before {
					t.Errorf("the run changed the global login:\n%s\nwas\n%s", after, before)
				}
				wantClaudeReference(t, f.app, "side")
			})
		})
	}
}

// A claude started through the entry with its own --settings gets one merged
// value; one kae cannot merge stops that claude with exit 10 and does not echo it.
func TestRunSharedClaudeEntryMergesTheSettingsOfTheClaudeItStarts(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		claude := newStandInClaude(t)
		withPath(f.app, claude.path())
		own := `{"model":"opus","env":{"KAE_TEST_OWN":"kept"}}`
		code, out, stderr := runReal(t, f.app, constants.ToolClaude, "main", []string{"sh", "-c", `claude --settings "$0"`, own})
		mustExit(t, constants.ExitOK, code, out+stderr)
		starts := claude.starts(t)
		if len(starts) != 1 {
			t.Fatalf("claude started %d times, want once: %+v", len(starts), starts)
		}
		dir, _, doc := settingsEnv(t, starts[0].args)
		if canonicalPath(t, dir) != f.generation(t, "main") {
			t.Errorf("the merged settings name %s, want main's managed login", dir)
		}
		var childEnv map[string]string
		if _, ok := doc["model"]; !ok || json.Unmarshal(doc["env"], &childEnv) != nil || childEnv["KAE_TEST_OWN"] != "kept" {
			t.Errorf("the claude's own settings were dropped: %q", starts[0].args)
		}

		const canary = "kae-test-settings-canary"
		code, out, stderr = runReal(t, f.app, constants.ToolClaude, "main", []string{"sh", "-c", `claude --settings "$0"`, `{"env":"` + canary + `"}`})
		mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
		if starts := claude.starts(t); len(starts) != 1 {
			t.Errorf("claude started with settings kae could not merge: %+v", starts)
		}
		if !strings.Contains(stderr, "cannot add its Claude login") || strings.Contains(out+stderr, canary) {
			t.Errorf("the refusal must say what failed without the value: %q", out+stderr)
		}
	})
}

// entryFixture is the entry kae writes for app, and the stand-in claude.
func entryFixture(t *testing.T) (app *App, entry string, claude standInClaude) {
	t.Helper()
	app = testApp(t, nil)
	if err := app.ensureClaudeRunEntry(t.Context()); err != nil {
		t.Fatal(err)
	}
	return app, filepath.Join(app.Paths.ClaudeRunEntryDir(), "claude"), newStandInClaude(t)
}

// startEntry runs the entry with exactly env, as a process outside kae would.
func startEntry(t *testing.T, entry string, env []string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(entry, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); ok {
		return exitErr.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, string(out)
}

// markEnv is the environment a run's child hands the entry: the entry first on
// PATH, then path, and the mark for login and executable under the run pid.
func markEnv(entry, path, login, executable string, pid int, extra ...string) []string {
	return append([]string{
		"PATH=" + filepath.Dir(entry) + ":" + path, testClaudeRecordEnv + "=" + os.Getenv(testClaudeRecordEnv),
		constants.EnvKaeClaudeRunLogin + "=" + login, constants.EnvKaeClaudeRunExecutable + "=" + executable,
		constants.EnvKaeClaudeRunPID + "=" + strconv.Itoa(pid),
	}, extra...)
}

// endedPID is the pid of a process that has exited.
func endedPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// Without the mark of a running run, the entry starts the next claude on PATH
// with the arguments unchanged and without the mark: no mark at all, or the mark
// of a run that has ended (a terminal multiplexer started inside it outlives it).
// The ended run's login leaves with its mark; a credential variable of the user's
// own stays.
func TestClaudeRunEntryWithoutARunPassesThrough(t *testing.T) {
	const own = "/opt/own-login"
	cred := credentialEnvVar(constants.ToolClaude)
	for _, tc := range []struct {
		name string
		env  func(t *testing.T, entry, login string, claude standInClaude) []string
		want string // the credential variable claude gets; "" for none
	}{
		{"no mark", func(_ *testing.T, entry, _ string, claude standInClaude) []string {
			return []string{"PATH=" + filepath.Dir(entry) + ":" + claude.path(), testClaudeRecordEnv + "=" + claude.record}
		}, ""},
		{"ended run", func(t *testing.T, entry, login string, claude standInClaude) []string {
			return markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), endedPID(t))
		}, ""},
		{"ended run with its login", func(t *testing.T, entry, login string, claude standInClaude) []string {
			return markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), endedPID(t), cred+"="+login)
		}, ""},
		{"ended run with the user's own login", func(t *testing.T, entry, login string, claude standInClaude) []string {
			return markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), endedPID(t), cred+"="+own)
		}, own},
		{"no mark with the user's own login", func(_ *testing.T, entry, _ string, claude standInClaude) []string {
			return []string{"PATH=" + filepath.Dir(entry) + ":" + claude.path(), testClaudeRecordEnv + "=" + claude.record, cred + "=" + own}
		}, own},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, entry, claude := entryFixture(t)
			code, out := startEntry(t, entry, tc.env(t, entry, t.TempDir(), claude), "--resume", "abc", "--settings", "x")
			mustExit(t, constants.ExitOK, code, out)
			starts := claude.starts(t)
			if len(starts) != 1 || !slices.Equal(starts[0].args, []string{"--resume", "abc", "--settings", "x"}) ||
				starts[0].credSet != (tc.want != "") || starts[0].cred != tc.want {
				t.Errorf("claude started as %+v, want the arguments unchanged and %s=%q", starts, cred, tc.want)
			}
		})
	}
}

// The entry never starts itself: not when it is the only claude on PATH, not when
// the run's executable names it, and not when a claude on PATH starts claude by
// name again, with or without exec.
func TestClaudeRunEntryDoesNotStartItself(t *testing.T) {
	_, entry, claude := entryFixture(t)
	dir := filepath.Dir(entry)

	code, out := startEntry(t, entry, []string{"PATH=" + dir + ":/usr/bin:/bin"})
	mustExit(t, constants.ExitUnsupported, code, out)

	login := t.TempDir()
	code, out = startEntry(t, entry, markEnv(entry, claude.path(), login, entry, os.Getpid()), "--print", "hi")
	mustExit(t, constants.ExitOK, code, out)
	if starts := claude.starts(t); len(starts) != 1 || !slices.Contains(starts[0].args, "--print") {
		t.Errorf("the entry must start the claude after it on PATH: %+v", starts)
	} else if got, _, _ := settingsEnv(t, starts[0].args); got != login {
		t.Errorf("claude got --settings naming %q, want %q", got, login)
	}

	for _, wrapper := range []string{"exec claude \"$@\"", "claude \"$@\""} {
		t.Run(wrapper, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "claude")
			writeExecutable(t, path, "#!/bin/sh\n"+wrapper+"\n")
			code, out := startEntry(t, entry, markEnv(entry, filepath.Dir(path)+":/usr/bin:/bin", login, path, os.Getpid()))
			mustExit(t, constants.ExitUnsafeRefused, code, out)
			if !strings.Contains(out, "starts claude by name again") {
				t.Errorf("the loop must be named: %q", out)
			}
		})
	}
}

// A CLAUDE_CONFIG_DIR that names kae's own Claude home, which keeps its own login,
// stops a claude the entry starts with exit 10; the user's own stays as it is.
func TestClaudeRunEntryKeepsOrRefusesClaudeConfigDir(t *testing.T) {
	app, entry, claude := entryFixture(t)
	login := t.TempDir()
	config := isolationEnvVar(constants.ToolClaude)
	home := "HOME=" + app.Env.Home

	code, out := startEntry(t, entry, markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), os.Getpid(),
		home, config+"="+app.Paths.IsolatedConfigDir("0123456789abcdef", constants.ToolClaude, "side")))
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if starts := claude.starts(t); len(starts) != 0 {
		t.Fatalf("claude started under kae's isolated home: %+v", starts)
	}

	own := t.TempDir()
	code, out = startEntry(t, entry, markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), os.Getpid(),
		home, config+"="+own))
	mustExit(t, constants.ExitOK, code, out)
	starts := claude.starts(t)
	if len(starts) != 1 || starts[0].config != own || starts[0].cred != login {
		t.Errorf("claude started as %+v, want %s=%s kept and the run's login", starts, config, own)
	}

	// Unset or empty, it becomes the login's directory, where the run's child runs.
	for _, unset := range [][]string{{home}, {home, config + "="}} {
		code, out = startEntry(t, entry, markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), os.Getpid(), unset...))
		mustExit(t, constants.ExitOK, code, out)
	}
	if starts := claude.starts(t)[1:]; len(starts) != 2 || starts[0].config != login || starts[1].config != login {
		t.Errorf("claude started as %+v, want %s=%s", starts, config, login)
	}

	// The login's directory is a kae-owned home, and the run's own: it stays.
	managed := filepath.Join(app.Paths.ClaudeSharedRunDir("main"), "generation")
	code, out = startEntry(t, entry, markEnv(entry, claude.path(), managed, filepath.Join(claude.bin, "claude"), os.Getpid(),
		home, config+"="+managed))
	mustExit(t, constants.ExitOK, code, out)
	if starts := claude.starts(t)[3:]; len(starts) != 1 || starts[0].config != managed || starts[0].cred != managed {
		t.Errorf("claude started as %+v, want %s=%s and the login kept", starts, config, managed)
	}
}

// After the run has ended, the entry drops a CLAUDE_CONFIG_DIR that still names the
// run's login, as it drops the credential variable; the user's own value stays.
func TestClaudeRunEntryWithoutARunDropsTheLoginsDirectory(t *testing.T) {
	_, entry, claude := entryFixture(t)
	login, own := t.TempDir(), t.TempDir()
	config := isolationEnvVar(constants.ToolClaude)
	for _, value := range []string{login, own} {
		code, out := startEntry(t, entry, markEnv(entry, claude.path(), login, filepath.Join(claude.bin, "claude"), endedPID(t), config+"="+value))
		mustExit(t, constants.ExitOK, code, out)
	}
	starts := claude.starts(t)
	if len(starts) != 2 || starts[0].configSet || starts[1].config != own {
		t.Errorf("claude started as %+v, want no %s for the ended run's login and %s kept", starts, config, own)
	}
}

// What ensureClaudeRunEntry finds where the entry goes: it makes or repairs what
// is kae's and refuses what it cannot trust, and leaves a correct script alone.
func TestEnsureClaudeRunEntryChecksItsDirectory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, dir string)
		owner   int
		refuse  bool
	}{
		{name: "absent"},
		{name: "wider mode", prepare: func(t *testing.T, dir string) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "other script", prepare: func(t *testing.T, dir string) {
			mkdirPrivate(t, dir)
			writeExecutable(t, filepath.Join(dir, "claude"), "#!/bin/sh\nexec /elsewhere/claude \"$@\"\n")
		}},
		{name: "script mode", prepare: func(t *testing.T, dir string) {
			mkdirPrivate(t, dir)
			writeExecutable(t, filepath.Join(dir, "claude"), "x")
			if err := os.Chmod(filepath.Join(dir, "claude"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "script link", prepare: func(t *testing.T, dir string) {
			mkdirPrivate(t, dir)
			if err := os.Symlink("/bin/sh", filepath.Join(dir, "claude")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "directory link", refuse: true, prepare: func(t *testing.T, dir string) {
			target := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, dir); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "regular file", refuse: true, prepare: func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "not a directory")
		}},
		{name: "other owner", refuse: true, owner: os.Geteuid() + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			dir := app.Paths.ClaudeRunEntryDir()
			if tc.prepare != nil {
				tc.prepare(t, dir)
			}
			if tc.owner != 0 {
				saved := claudeRunEntryOwner
				claudeRunEntryOwner = func() int { return tc.owner }
				t.Cleanup(func() { claudeRunEntryOwner = saved })
			}
			err := app.ensureClaudeRunEntry(t.Context())
			if tc.refuse {
				if exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("ensure = %v, want exit 10", err)
				}
				if _, err := os.Lstat(filepath.Join(dir, "claude")); err == nil {
					t.Error("kae wrote its script into a directory it refused")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			kae, err := app.claudeRunEntryKae(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantEntry(t, dir, string(claudeRunEntryScript(kae, dir)))

			// A correct script is left alone: aged, it keeps its modification time.
			old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
			script := filepath.Join(dir, "claude")
			if err := os.Chtimes(script, old, old); err != nil {
				t.Fatal(err)
			}
			if err := app.ensureClaudeRunEntry(t.Context()); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(script); err != nil || !info.ModTime().Equal(old) {
				t.Errorf("a correct script was rewritten: %v (%v)", info, err)
			}
		})
	}
}

func mkdirPrivate(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// wantEntry checks that dir is a 0700 directory holding the script want, a 0700
// regular file.
func wantEntry(t *testing.T, dir, want string) {
	t.Helper()
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("the entry directory = %v (%v), want a 0700 directory", info, err)
	}
	script := filepath.Join(dir, "claude")
	info, err := os.Lstat(script)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o700 {
		t.Fatalf("the entry script = %v (%v), want a 0700 file", info, err)
	}
	if got := readFile(t, script); got != want {
		t.Errorf("the entry script = %q, want %q", got, want)
	}
}

// kae leaves the entry when it starts inside a run's child: it drops the mark and
// the entry directory, so what it looks up and starts on its own (a managed
// launch, an isolated run, a relogin) is the real claude without the outer
// run's login, and it keeps the mark for kae run --current claude.
func TestLeaveClaudeRunEntryKeepsTheOuterRunOutOfKae(t *testing.T) {
	_, entry, claude := entryFixture(t)
	dir := filepath.Dir(entry)
	path := dir + ":" + claude.path()
	t.Setenv("PATH", path)
	for _, entry := range markEnv(entry, claude.path(), "/outer-login", entry, os.Getpid(), claudeRunEntryDepthEnv+"=2") {
		key, value, _ := strings.Cut(entry, "=")
		if key != "PATH" {
			t.Setenv(key, value)
		}
	}
	mark := leaveClaudeRunEntry(func() string { return dir })
	if mark.login != "/outer-login" || mark.path != path || !mark.active() {
		t.Errorf("the kept mark = %+v", mark)
	}
	for _, key := range append(slices.Clone(claudeRunMarkEnv), claudeRunEntryDepthEnv) {
		if _, set := os.LookupEnv(key); set {
			t.Errorf("kae kept %s", key)
		}
		if _, set := envValue(runner.Environ(), key); set {
			t.Errorf("a child kae starts inherits %s", key)
		}
	}
	if got := os.Getenv("PATH"); got != claude.path() {
		t.Errorf("PATH = %q, want %q", got, claude.path())
	}
	if found, err := exec.LookPath("claude"); err != nil || found != filepath.Join(claude.bin, "claude") {
		t.Errorf("kae finds claude at %q (%v), want the real one", found, err)
	}
}

// An isolated run inside a run's child starts its claude without the outer
// run's mark once kae has left the entry.
func TestRunIsolatedInsideARunCarriesNoOuterLogin(t *testing.T) {
	_, entry, claude := entryFixture(t)
	t.Setenv("PATH", filepath.Dir(entry)+":"+claude.path())
	t.Setenv(constants.EnvKaeClaudeRunLogin, "/outer-login")
	t.Setenv(constants.EnvKaeClaudeRunExecutable, entry)
	t.Setenv(constants.EnvKaeClaudeRunPID, strconv.Itoa(os.Getpid()))
	leaveClaudeRunEntry(func() string { return filepath.Dir(entry) })

	app := applyTestApp(t, nil)
	var full []string
	saved := runner.RunInteractive
	runner.RunInteractive = func(_ context.Context, req runner.Request) (int, error) {
		full = req.Env
		return constants.ExitOK, nil
	}
	t.Cleanup(func() { runner.RunInteractive = saved })
	code, out := captureStdout(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatJSON}, runModeIsolated, "claude", "main", []string{"claude"})
	})
	mustExit(t, constants.ExitOK, code, out)
	if full == nil {
		t.Fatal("the isolated child did not start")
	}
	for _, key := range claudeRunMarkEnv {
		if v, set := envValue(full, key); set {
			t.Errorf("the isolated child inherits %s=%q from the outer run", key, v)
		}
	}
	if v, _ := envValue(full, "PATH"); strings.Contains(v, filepath.Dir(entry)) {
		t.Errorf("the isolated child's PATH = %q, want no entry", v)
	}
}

// The kae shell function's claude (kae run --current claude) inside a run's child
// starts claude as the entry does, rather than the global Claude.
func TestRunCurrentClaudeInsideARunStartsThroughTheEntry(t *testing.T) {
	claude := newStandInClaude(t)
	real := filepath.Join(claude.bin, "claude")
	app := testApp(t, map[string]string{"PATH": claude.path()})
	ctx := withInheritedClaudeRun(t.Context(), claudeRunMark{login: "/login", executable: real, run: claudeRunProcess(os.Getpid()), path: claude.path()})
	var argv, env []string
	savedExec := execClaude
	execClaude = func(path string, args []string, environ []string) error {
		argv, env = append([]string{path}, args[1:]...), environ
		return os.ErrInvalid
	}
	t.Cleanup(func() { execClaude = savedExec })
	// The stand-in exec returns, so the command reports a failed start; the real
	// one does not return.
	captureBoth(t, func() int {
		return runCurrentArgs(ctx, commonOpts{Format: formatText}, runFlagValues{}, runModeDefault,
			[]string{constants.ToolClaude}, []string{"--print", "hi"}, func(string) *App { return app })
	})
	if len(argv) == 0 || argv[0] != real {
		t.Fatalf("claude started as %q, want %s", argv, real)
	}
	if dir, _, _ := settingsEnv(t, argv); dir != "/login" {
		t.Errorf("claude got --settings naming %q, want the run's login", dir)
	}
	if !slices.Equal(withoutSettings(argv[1:]), []string{"--print", "hi"}) {
		t.Errorf("claude's own arguments changed: %q", argv)
	}
	// The mark goes on to that claude's own descendants.
	if v, _ := envValue(env, constants.EnvKaeClaudeRunLogin); v != "/login" {
		t.Errorf("claude's %s = %q, want the run's login", constants.EnvKaeClaudeRunLogin, v)
	}
}

// The run resolves the real claude past the entry directory, even when the PATH
// it reads has the entry first.
func TestPrepareClaudeRunEntryResolvesTheRealClaude(t *testing.T) {
	app, entry, claude := entryFixture(t)
	dir := filepath.Dir(entry)
	withPath(app, dir+":"+claude.path())
	prepared, err := app.prepareClaudeRunEntry(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	env := prepared.env("/login", 42)
	if v, _ := envValue(env, constants.EnvKaeClaudeRunExecutable); v != filepath.Join(claude.bin, "claude") {
		t.Errorf("%s = %q, want the stand-in", constants.EnvKaeClaudeRunExecutable, v)
	}
	if v, _ := envValue(env, "PATH"); !strings.HasPrefix(v, dir+":") {
		t.Errorf("PATH = %q, want the entry directory first", v)
	}
	if v, _ := envValue(env, constants.EnvKaeClaudeRunPID); v != claudeRunProcess(42) {
		t.Errorf("%s = %q, want the run's pid", constants.EnvKaeClaudeRunPID, v)
	}

	// No claude on PATH: nothing for the entry to start, so no entry.
	withPath(app, "/nonexistent")
	if prepared, err := app.prepareClaudeRunEntry(context.Background()); err != nil || prepared.env("/login", 42) != nil {
		t.Errorf("without a claude the run adds %+v (%v), want nothing", prepared, err)
	}
}

// A run of a profile that includes claude starts a child that is not claude, a
// codex here, where it used to stop with exit 10 under the user settings' reference,
// and hands it the entry.
func TestRunSharedClaudeProfileStartsAnotherChild(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		wantClaudeReference(t, f.app, "side")
		// Named main, as AGENTS.md's example names ask of profiles too.
		f.app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main"}}
		claude := newStandInClaude(t)
		withPath(f.app, claude.path())
		before := f.global(t)
		var started []string
		var childEnv []string
		withInteractive(t, func(_ context.Context, extraEnv []string, name string, args ...string) (int, error) {
			started, childEnv = append([]string{name}, args...), extraEnv
			return 0, nil
		})
		code, out, stderr := captureBoth(t, func() int {
			return runRun(context.Background(), f.app, commonOpts{Format: formatText}, runModeShared, "all", "main", []string{"codex"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !slices.Equal(started, []string{"codex"}) {
			t.Fatalf("the child = %q, want codex untouched", started)
		}
		want := f.generation(t, "main")
		if v, ok := envValue(childEnv, constants.EnvKaeClaudeRunLogin); !ok || canonicalPath(t, v) != want {
			t.Errorf("the child's %s = %q, want %s", constants.EnvKaeClaudeRunLogin, v, want)
		}
		if v, _ := envValue(childEnv, constants.EnvKaeClaudeRunPID); v != claudeRunProcess(os.Getpid()) {
			t.Errorf("the child's %s = %q, want the run's pid", constants.EnvKaeClaudeRunPID, v)
		}
		if v, _ := envValue(childEnv, "PATH"); !strings.HasPrefix(v, f.app.Paths.ClaudeRunEntryDir()+":") {
			t.Errorf("the child's PATH = %q, want kae's entry first", v)
		}
		if after := f.global(t); after != before {
			t.Errorf("the run wrote the global login:\n%s\nwas\n%s", after, before)
		}
	})
}

// Under the user's own CLAUDE_CONFIG_DIR, a claude that changes the identity in that
// directory is not seen while it runs; after the child kae writes the identity back
// and warns that the run's claude most likely changed it, without changing the
// child's exit code and without printing a token.
func TestRunSharedClaudeWarnsWhenTheIdentityChanged(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		own := t.TempDir()
		path := filepath.Join(own, ".claude.json")
		writeFile(t, path, `{"oauthAccount":`+claudeOAuthAccount("side-uuid", "side-uuid@example.com")+`}`)
		withUserClaudeConfig(f.app, own)
		before := readFile(t, path)
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			writeFile(t, path, `{"oauthAccount":`+claudeOAuthAccount("stranger-uuid", "stranger@example.com")+`}`)
			return 3, nil
		})
		code, out, stderr := captureBoth(t, func() int {
			return runRun(context.Background(), f.app, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"sh", "-c", "/abs/claude"})
		})
		mustExit(t, 3, code, out+stderr)
		noSecrets(t, out+stderr)
		if !strings.Contains(stderr, path+" changed while the child ran") || !strings.Contains(stderr, "claude/main most likely changed it") {
			t.Errorf("no warning for the changed identity: %q", stderr)
		}
		if got, want := oauthAccountOf(t, readFile(t, path)), oauthAccountOf(t, before); got != want {
			t.Errorf("the identity was not written back: %s, want %s", got, want)
		}

		// Unchanged: no warning.
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
		code, out, stderr = captureBoth(t, func() int {
			return runRun(context.Background(), f.app, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"sh"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if strings.Contains(stderr, "changed while the child ran") {
			t.Errorf("a run that changed nothing warned: %q", stderr)
		}
	})
}

// setOuterRun puts the mark of a running claude kae run -s and its entry on
// kae's own environment, as a kae run inside that run's child finds them.
func setOuterRun(t *testing.T, entry string, claude standInClaude) {
	t.Helper()
	t.Setenv("PATH", filepath.Dir(entry)+":"+claude.path())
	t.Setenv(constants.EnvKaeClaudeRunLogin, "/outer-login")
	t.Setenv(constants.EnvKaeClaudeRunExecutable, filepath.Join(claude.bin, "claude"))
	t.Setenv(constants.EnvKaeClaudeRunPID, claudeRunProcess(os.Getpid()))
}

// root takes every command but the entry out of a run's entry, and keeps the
// mark for the command: --version leaves nothing behind, the entry's own command
// keeps it, and kae run --current claude still starts claude on the run's login.
func TestRootLeavesTheClaudeRunEntry(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		args                 []string
		leaves, startsClaude bool
	}{
		{"version", []string{"--version"}, true, false},
		{"entry", []string{claudeRunEntryCommand}, false, false},
		{"run current claude", []string{"run", "--current", "claude", "--", "--print"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The entry under the data directory root resolves from this process's
			// environment, which TestMain isolates.
			app := testNewApp("")
			if err := app.ensureClaudeRunEntry(t.Context()); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(app.Paths.ClaudeRunEntryDir(), "claude")
			claude := newStandInClaude(t)
			setOuterRun(t, entry, claude)
			var argv []string
			savedExec := execClaude
			execClaude = func(path string, args []string, _ []string) error {
				argv = append([]string{path}, args[1:]...)
				return os.ErrInvalid
			}
			t.Cleanup(func() { execClaude = savedExec })

			captureBoth(t, func() int { return root(tc.args, testNewApp) })
			_, kept := os.LookupEnv(constants.EnvKaeClaudeRunLogin)
			if kept == tc.leaves {
				t.Errorf("after kae %q the mark is set: %v, want %v", tc.args, kept, !tc.leaves)
			}
			if inPath := strings.Contains(os.Getenv("PATH"), filepath.Dir(entry)); inPath == tc.leaves {
				t.Errorf("after kae %q PATH = %q", tc.args, os.Getenv("PATH"))
			}
			if tc.startsClaude {
				if len(argv) == 0 {
					t.Fatal("kae run --current claude did not start claude")
				}
				if dir, _, _ := settingsEnv(t, argv); dir != "/outer-login" {
					t.Errorf("claude got --settings naming %q, want the run's login", dir)
				}
			}
		})
	}
}

// A mark names the run's process by pid and start time: a later process with the
// run's pid does not keep it applying.
func TestClaudeRunMarkNamesTheRunsProcess(t *testing.T) {
	own := claudeRunProcess(os.Getpid())
	if !strings.Contains(own, "@") {
		t.Skip("this platform gives kae no process start time")
	}
	pid, _, _ := strings.Cut(own, "@")
	for _, tc := range []struct {
		run    string
		active bool
	}{
		{own, true},
		{pid + "@1.0", false},
		{pid, true},
		{strconv.Itoa(endedPID(t)), false},
	} {
		if got := (claudeRunMark{login: "/login", run: tc.run}).active(); got != tc.active {
			t.Errorf("a mark of %q is active: %v, want %v", tc.run, got, tc.active)
		}
	}
}

// A launch kae starts inside a running run's child that does not point claude at
// a login of its own hands the child that run's mark and entry; one that does
// keeps its own.
func TestKeepClaudeRunHandsTheOuterRunToOtherChildren(t *testing.T) {
	_, entry, claude := entryFixture(t)
	path := filepath.Dir(entry) + ":" + claude.path()
	mark := claudeRunMark{login: "/outer-login", executable: filepath.Join(claude.bin, "claude"), run: claudeRunProcess(os.Getpid()), path: path}
	ctx := withInheritedClaudeRun(t.Context(), mark)
	own := []string{"KAE_ACCOUNT=codex/side"}
	if got := keepClaudeRun(ctx, own, true); !slices.Equal(got, own) {
		t.Errorf("a launch that points claude got %q", got)
	}
	ended := mark
	ended.run = strconv.Itoa(endedPID(t))
	if got := keepClaudeRun(withInheritedClaudeRun(t.Context(), ended), own, false); !slices.Equal(got, own) {
		t.Errorf("the mark of an ended run was handed on: %q", got)
	}

	// The executor of a terminal-local Codex connection runs the session's
	// commands in this terminal, so it gets them; the client gets them where it
	// starts (launchSharedConfigChild).
	client, executor := codexTUITerminalEnvs(ctx, own, nil)
	if !slices.Equal(client, own) {
		t.Errorf("the terminal-local client's own entries = %q, want %q", client, own)
	}
	if v, _ := envValue(executor, constants.EnvKaeClaudeRunLogin); v != "/outer-login" {
		t.Errorf("the executor's %s = %q, want the outer run's login", constants.EnvKaeClaudeRunLogin, v)
	}
	if v, _ := envValue(executor, "PATH"); v != path {
		t.Errorf("the executor's PATH = %q, want %q with the entry", v, path)
	}
}

// Each launch a kae command inside a running run's child starts without pointing
// claude at a login of its own hands its child that run's mark and entry, reached
// through root as the kae shell function or a nested kae command reaches it:
// kae run -s codex side -- zsh is the example docs/CLI.md names.
func TestRootHandsTheOuterRunToOtherChildren(t *testing.T) {
	captureCodex := func(t *testing.T, app *App) {
		for _, name := range []string{"main", "side"} {
			seedCodex(t, app, "codex-"+name+"-token")
			code, out := captureStdout(t, func() int { return runCapture(t.Context(), app, commonOpts{Format: formatText}, "codex", name) })
			mustExit(t, constants.ExitOK, code, out)
		}
	}
	for _, tc := range []struct {
		name  string
		args  []string
		setup func(t *testing.T, app *App)
	}{
		{"run current codex", []string{"run", "--current", "codex"}, nil},
		{"run -s", []string{"run", "-s", "codex", "side", "--", "zsh"}, captureCodex},
		{"run -i", []string{"run", "-i", "codex", "side", "--", "zsh"}, captureCodex},
		{"run --env", []string{"run", "--env", "codex", "ci", "--", "zsh"}, func(t *testing.T, app *App) {
			code, out := captureStdout(t, func() int {
				return runEnvSet(t.Context(), app, commonOpts{Format: formatText}, []string{"codex", "ci", "OPENAI_ORG_ID=org-test"})
			})
			mustExit(t, constants.ExitOK, code, out)
		}},
		{"edit", []string{"edit"}, func(t *testing.T, app *App) { writeFile(t, app.ConfigPath, "") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			// The entry under the data directory root resolves from this process's
			// environment, which TestMain isolates.
			outer := testNewApp("")
			if err := outer.ensureClaudeRunEntry(t.Context()); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(outer.Paths.ClaudeRunEntryDir(), "claude")
			claude := newStandInClaude(t)
			app := testApp(t, nil)
			if tc.setup != nil {
				tc.setup(t, app)
			}
			setOuterRun(t, entry, claude)
			var childEnv []string
			started := false
			withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
				childEnv, started = extraEnv, true
				return 0, nil
			})
			code, out, stderr := captureBoth(t, func() int { return root(tc.args, func(string) *App { return app }) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			if !started {
				t.Fatalf("kae %q started no child", tc.args)
			}
			if v, _ := envValue(childEnv, constants.EnvKaeClaudeRunLogin); v != "/outer-login" {
				t.Errorf("the child's %s = %q, want the outer run's login", constants.EnvKaeClaudeRunLogin, v)
			}
			if v, _ := envValue(childEnv, "PATH"); v != filepath.Dir(entry)+":"+claude.path() {
				t.Errorf("the child's PATH = %q, want the entry first", v)
			}
		})
	}
}

// A claude launch kae starts inside a running run's child points claude at its
// own account, so its child does not get the outer run's mark.
func TestClaudeLaunchInsideARunCarriesNoOuterLogin(t *testing.T) {
	app := applyTestApp(t, nil)
	chdirTemp(t)
	_, entry, claude := entryFixture(t)
	path := filepath.Dir(entry) + ":" + claude.path()
	ctx := withInheritedClaudeRun(t.Context(), claudeRunMark{
		login: "/outer-login", executable: filepath.Join(claude.bin, "claude"), run: claudeRunProcess(os.Getpid()), path: path,
	})
	var childEnv []string
	started := false
	withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
		childEnv, started = extraEnv, true
		return constants.ExitOK, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(ctx, app, commonOpts{Format: formatJSON}, runModeSharedConfig, "claude", "main", nil)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !started {
		t.Fatal("the claude launch started no child")
	}
	if v, set := envValue(childEnv, constants.EnvKaeClaudeRunLogin); set {
		t.Errorf("the claude launch's child got %s=%q from the outer run", constants.EnvKaeClaudeRunLogin, v)
	}
	if v, _ := envValue(childEnv, "PATH"); strings.Contains(v, filepath.Dir(entry)) {
		t.Errorf("the claude launch's child PATH = %q, want no entry", v)
	}
}

// The entry script starts the first kae it lists that exists, and the last one
// when none before it does.
func TestClaudeRunEntryScriptFallsBack(t *testing.T) {
	bin := t.TempDir()
	record := filepath.Join(bin, "record")
	recorder := func(name string) string {
		path := filepath.Join(bin, name)
		writeExecutable(t, path, "#!/bin/sh\nprintf '"+name+" %s\\n' \"$*\" >> '"+record+"'\n")
		return path
	}
	first, second := recorder("first"), recorder("second")
	missing := filepath.Join(bin, "missing")
	for _, tc := range []struct {
		kaes []string
		want string
	}{
		{[]string{first, second}, "first"},
		{[]string{missing, second}, "second"},
		{[]string{first}, "first"},
	} {
		if err := os.Remove(record); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		script := filepath.Join(bin, "claude")
		writeExecutable(t, script, string(claudeRunEntryScript(tc.kaes, "/entry dir")))
		if out, err := exec.Command(script, "--print", "hi").CombinedOutput(); err != nil {
			t.Fatalf("the script failed: %v %s", err, out)
		}
		if got, want := readFile(t, record), tc.want+" "+claudeRunEntryCommand+" /entry dir --print hi\n"; got != want {
			t.Errorf("with %q the script ran %q, want %q", tc.kaes, got, want)
		}
	}
}

// The entry script calls kae by the name on PATH when that is a link to this
// executable, and this executable before a mise shim mise resolves to it. Any
// other kae on PATH, a shim mise resolves elsewhere included, does not count.
func TestClaudeRunEntryKaePrefersASteadyName(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	link := filepath.Join(bin, "kae")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	shims := filepath.Join(t.TempDir(), "shims")
	mkdirPrivate(t, shims)
	mise := filepath.Join(t.TempDir(), "mise")
	writeExecutable(t, mise, "#!/bin/sh\n")
	if err := os.Symlink(mise, filepath.Join(shims, "kae")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "kae")
	writeExecutable(t, other, "#!/bin/sh\n")
	shim := filepath.Join(shims, "kae")
	for _, tc := range []struct {
		name, onPath, resolves string
		want                   []string
	}{
		{"link", link, "", []string{link}},
		{"mise shim", shim, self, []string{self, shim}},
		{"mise shim to another kae", shim, other, []string{self}},
		{"another kae", other, "", []string{self}},
		{"none", "", "", []string{self}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := runner.QueryBounded
			runner.QueryBounded = func(_ context.Context, _ string, name string, args ...string) (string, int) {
				if name == mise && slices.Equal(args, []string{"which", "kae"}) && tc.resolves != "" {
					return tc.resolves + "\n", 0
				}
				t.Errorf("unexpected query %s %q", name, args)
				return "", 1
			}
			t.Cleanup(func() { runner.QueryBounded = saved })
			app := testApp(t, nil)
			app.Env.LookPath = func(name string) (string, error) {
				switch {
				case name == "kae" && tc.onPath != "":
					return tc.onPath, nil
				case name == "mise":
					return mise, nil
				}
				return "", os.ErrNotExist
			}
			if got, err := app.claudeRunEntryKae(t.Context()); err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("the entry calls %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}
