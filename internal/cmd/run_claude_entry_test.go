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
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const testClaudeRecordEnv = "KAE_TEST_CLAUDE_RECORD"

// standInClaude is a directory holding a claude that appends each start to the
// file named by testClaudeRecordEnv: its arguments and its credential variable.
type standInClaude struct {
	bin, record string
}

func newStandInClaude(t *testing.T) standInClaude {
	t.Helper()
	root := t.TempDir()
	s := standInClaude{bin: filepath.Join(root, "bin"), record: filepath.Join(root, "record")}
	if err := os.MkdirAll(s.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n{ echo '--call'; for a in \"$@\"; do printf 'arg:%s\\n' \"$a\"; done; " +
		"printf 'cred:%s\\n' \"$" + claudeadapter.EnvSecureStorageDir + "\"; } >> \"$" + testClaudeRecordEnv + "\"\n"
	writeExecutable(t, filepath.Join(s.bin, "claude"), script)
	t.Setenv(testClaudeRecordEnv, s.record)
	return s
}

func writeExecutable(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// path is a PATH with the stand-in first and the system tools after it.
func (s standInClaude) path() string { return s.bin + ":/usr/bin:/bin" }

// calls returns every recorded start: its arguments and credential variable.
func (s standInClaude) calls(t *testing.T) (args [][]string, creds []string) {
	t.Helper()
	data, err := os.ReadFile(s.record)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		switch {
		case line == "--call":
			args, creds = append(args, []string{}), append(creds, "")
		case strings.HasPrefix(line, "arg:"):
			args[len(args)-1] = append(args[len(args)-1], strings.TrimPrefix(line, "arg:"))
		case strings.HasPrefix(line, "cred:"):
			creds[len(creds)-1] = strings.TrimPrefix(line, "cred:")
		}
	}
	return args, creds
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

// runReal runs kae run -s claude main (target, name) with a real child process.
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
				args, creds := claude.calls(t)
				if len(args) != 1 {
					t.Fatalf("claude started %d times, want once: %q", len(args), args)
				}
				dir, _, _ := settingsEnv(t, args[0])
				want := f.generation(t, "main")
				if canonicalPath(t, dir) != want {
					t.Errorf("claude got --settings naming %s, want main's managed login %s", dir, want)
				}
				if canonicalPath(t, creds[0]) != want {
					t.Errorf("claude's %s = %q, want %s", claudeadapter.EnvSecureStorageDir, creds[0], want)
				}
				if rest := slices.DeleteFunc(slices.Clone(args[0]), func(a string) bool { return a == "--settings" || strings.HasPrefix(a, "{") }); !slices.Equal(rest, []string{"--print", "hi"}) {
					t.Errorf("claude's own arguments changed: %q", args[0])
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
		args, _ := claude.calls(t)
		if len(args) != 1 {
			t.Fatalf("claude started %d times, want once: %q", len(args), args)
		}
		dir, _, doc := settingsEnv(t, args[0])
		if canonicalPath(t, dir) != f.generation(t, "main") {
			t.Errorf("the merged settings name %s, want main's managed login", dir)
		}
		var childEnv map[string]string
		if _, ok := doc["model"]; !ok || json.Unmarshal(doc["env"], &childEnv) != nil || childEnv["KAE_TEST_OWN"] != "kept" {
			t.Errorf("the claude's own settings were dropped: %q", args[0])
		}

		const canary = "kae-test-settings-canary"
		code, out, stderr = runReal(t, f.app, constants.ToolClaude, "main", []string{"sh", "-c", `claude --settings "$0"`, `{"env":"` + canary + `"}`})
		mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
		if args, _ := claude.calls(t); len(args) != 1 {
			t.Errorf("claude started with settings kae could not merge: %q", args)
		}
		if !strings.Contains(stderr, "cannot add its Claude login") || strings.Contains(out+stderr, canary) {
			t.Errorf("the refusal must say what failed without the value: %q", out+stderr)
		}
	})
}

// entryFixture is the entry kae writes, and the stand-in claude beside it.
func entryFixture(t *testing.T) (entry string, claude standInClaude) {
	t.Helper()
	app := testApp(t, nil)
	dir, err := app.ensureClaudeRunEntry()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the entry directory = %v (%v), want mode 0700", info, err)
	}
	// Written once: a second call leaves the same script.
	if again, err := app.ensureClaudeRunEntry(); err != nil || again != dir {
		t.Fatalf("a second preparation = %q, %v", again, err)
	}
	return filepath.Join(dir, "claude"), newStandInClaude(t)
}

// startEntry runs the entry with exactly env, as a process outside kae run would.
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

// Without the mark of a run, the entry starts the next claude on PATH with the
// arguments unchanged.
func TestClaudeRunEntryWithoutARunPassesThrough(t *testing.T) {
	entry, claude := entryFixture(t)
	path := filepath.Dir(entry) + ":" + claude.path()
	code, out := startEntry(t, entry, []string{"PATH=" + path, testClaudeRecordEnv + "=" + claude.record}, "--resume", "abc", "--settings", "x")
	mustExit(t, constants.ExitOK, code, out)
	args, _ := claude.calls(t)
	if len(args) != 1 || !slices.Equal(args[0], []string{"--resume", "abc", "--settings", "x"}) {
		t.Errorf("claude got %q, want the arguments unchanged", args)
	}
}

// The entry never starts itself: not when it is the only claude on PATH, not when
// the run's executable names it, and not when the claude it started starts the
// entry again in the same process.
func TestClaudeRunEntryDoesNotStartItself(t *testing.T) {
	entry, claude := entryFixture(t)
	dir := filepath.Dir(entry)

	code, out := startEntry(t, entry, []string{"PATH=" + dir + ":/usr/bin:/bin"})
	mustExit(t, constants.ExitUnsupported, code, out)

	login := t.TempDir()
	code, out = startEntry(t, entry, []string{
		"PATH=" + dir + ":" + claude.path(), testClaudeRecordEnv + "=" + claude.record,
		constants.EnvKaeClaudeRunLogin + "=" + login, constants.EnvKaeClaudeRunExecutable + "=" + entry,
	}, "--print", "hi")
	mustExit(t, constants.ExitOK, code, out)
	if args, _ := claude.calls(t); len(args) != 1 || !slices.Contains(args[0], "--print") {
		t.Errorf("the entry must start the claude after it on PATH: %q", args)
	} else if got, _, _ := settingsEnv(t, args[0]); got != login {
		t.Errorf("claude got --settings naming %q, want %q", got, login)
	}

	// A wrapper that execs claude by name reaches the entry again in its own process.
	wrapper := filepath.Join(t.TempDir(), "claude")
	writeExecutable(t, wrapper, "#!/bin/sh\nexec claude \"$@\"\n")
	code, out = startEntry(t, entry, []string{
		"PATH=" + dir + ":" + filepath.Dir(wrapper) + ":/usr/bin:/bin",
		constants.EnvKaeClaudeRunLogin + "=" + login, constants.EnvKaeClaudeRunExecutable + "=" + wrapper,
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if !strings.Contains(out, "again through the entry") {
		t.Errorf("the loop must be named: %q", out)
	}
}

// The kae shell function's claude (kae run --current claude) inside a run's child
// starts claude as the entry does, rather than the global Claude.
func TestRunCurrentClaudeInsideARunStartsThroughTheEntry(t *testing.T) {
	claude := newStandInClaude(t)
	real := filepath.Join(claude.bin, "claude")
	app := testApp(t, map[string]string{
		"PATH": claude.path(), constants.EnvKaeClaudeRunLogin: "/login", constants.EnvKaeClaudeRunExecutable: real,
	})
	var argv []string
	saved := execClaude
	execClaude = func(path string, args []string, _ []string) error {
		argv = append([]string{path}, args[1:]...)
		return nil
	}
	t.Cleanup(func() { execClaude = saved })
	// The stand-in exec returns, so the command reports a failed start; the real
	// one does not return.
	captureBoth(t, func() int {
		return runCurrentArgs(context.Background(), commonOpts{Format: formatText}, runFlagValues{}, runModeDefault,
			[]string{constants.ToolClaude}, []string{"--print", "hi"}, func(string) *App { return app })
	})
	if len(argv) == 0 || argv[0] != real {
		t.Fatalf("claude started as %q, want %s", argv, real)
	}
	if dir, _, _ := settingsEnv(t, argv); dir != "/login" {
		t.Errorf("claude got --settings naming %q, want the run's login", dir)
	}
	if !slices.Contains(argv, "--print") {
		t.Errorf("claude's own arguments were dropped: %q", argv)
	}
}

// The run resolves the real claude past the entry directory, even when the PATH
// kae itself runs under has the entry first (kae run -s inside a run's child).
func TestClaudeRunEntryEnvResolvesTheRealClaude(t *testing.T) {
	app := testApp(t, nil)
	claude := newStandInClaude(t)
	dir, err := app.ensureClaudeRunEntry()
	if err != nil {
		t.Fatal(err)
	}
	withPath(app, dir+":"+claude.path())
	env, err := app.claudeRunEntryEnv(context.Background(), "/login")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := envValue(env, constants.EnvKaeClaudeRunExecutable); v != filepath.Join(claude.bin, "claude") {
		t.Errorf("%s = %q, want the stand-in", constants.EnvKaeClaudeRunExecutable, v)
	}
	if v, _ := envValue(env, "PATH"); !strings.HasPrefix(v, dir+":") {
		t.Errorf("PATH = %q, want the entry directory first", v)
	}

	// No claude on PATH: nothing for the entry to start, so no entry.
	withPath(app, "/nonexistent")
	if env, err := app.claudeRunEntryEnv(context.Background(), "/login"); err != nil || env != nil {
		t.Errorf("without a claude the run adds %q (%v), want nothing", env, err)
	}
}

// A run of a profile that includes claude starts a child that is not claude, a
// codex here, where it used to stop with exit 10 under the user settings' reference,
// and hands it the entry.
func TestRunSharedClaudeProfileStartsAnotherChild(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		wantClaudeReference(t, f.app, "side")
		f.app.Config.Profiles["work"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main"}}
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
			return runRun(context.Background(), f.app, commonOpts{Format: formatText}, runModeShared, "all", "work", []string{"codex"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !slices.Equal(started, []string{"codex"}) {
			t.Fatalf("the child = %q, want codex untouched", started)
		}
		want := f.generation(t, "main")
		if v, ok := envValue(childEnv, constants.EnvKaeClaudeRunLogin); !ok || canonicalPath(t, v) != want {
			t.Errorf("the child's %s = %q, want %s", constants.EnvKaeClaudeRunLogin, v, want)
		}
		if v, _ := envValue(childEnv, "PATH"); !strings.HasPrefix(v, f.app.Paths.ClaudeRunEntryDir()+":") {
			t.Errorf("the child's PATH = %q, want kae's entry first", v)
		}
		if after := f.global(t); after != before {
			t.Errorf("the run wrote the global login:\n%s\nwas\n%s", after, before)
		}
	})
}

// A claude that bypasses the entry and changes ~/.claude.json is not seen while it
// runs; after the child kae writes the identity back and warns, without changing
// the child's exit code and without printing a token.
func TestRunSharedClaudeWarnsWhenTheIdentityChanged(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		path := filepath.Join(f.app.Env.Home, ".claude.json")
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
		if !strings.Contains(stderr, "~/.claude.json changed while the child ran") || !strings.Contains(stderr, "claude/main") {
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
		if strings.Contains(stderr, "~/.claude.json changed") {
			t.Errorf("a run that changed nothing warned: %q", stderr)
		}
	})
}
