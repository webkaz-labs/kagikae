package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// writeAutomaticExecutable creates a private executable fixture at path.
func writeAutomaticExecutable(t *testing.T, path string) {
	t.Helper()
	mkdirs(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte("fixture\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticToolNowSearchesAgainBeforeTheRegisteredPath(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	home, ctx, notFound := app.Env.Home, t.Context(), app.Env.LookPath
	codex := automaticAgentBinding{kae: binding.kae, toolPath: filepath.Join(home, "Caskroom", "0.173.0", "codex")}
	if got := automaticToolNow(ctx, notFound, home, constants.ToolCodex, codex); got != "" {
		t.Fatalf("a removed version without a replacement = %q", got)
	}
	writeAutomaticExecutable(t, codex.toolPath)
	if got := automaticToolNow(ctx, notFound, home, constants.ToolCodex, codex); got != codex.toolPath {
		t.Fatalf("the registered path still passes but was not used: %q", got)
	}
	// An update installed a new version behind the stable ~/.local/bin link.
	current := filepath.Join(home, "Caskroom", "0.177.3", "codex")
	writeAutomaticExecutable(t, current)
	mkdirs(t, filepath.Join(home, ".local", "bin"))
	if err := os.Symlink(current, filepath.Join(home, ".local", "bin", "codex")); err != nil {
		t.Fatal(err)
	}
	if got := automaticToolNow(ctx, notFound, home, constants.ToolCodex, codex); got != current {
		t.Fatalf("the found executable did not replace the versioned path: %q", got)
	}
	if err := os.Chmod(current, 0o722); err != nil {
		t.Fatal(err)
	}
	if got := automaticToolNow(ctx, notFound, home, constants.ToolCodex, codex); got != codex.toolPath {
		t.Fatalf("a writable executable passed the trust check: %q", got)
	}
	if err := os.Remove(binding.kae); err != nil {
		t.Fatal(err)
	}
	if got := automaticToolNow(ctx, notFound, home, constants.ToolCodex, codex); got != "" {
		t.Fatalf("a job whose kae is gone still had an executable: %q", got)
	}
}

func TestAutomaticClaudeFindsTheMiseVersionAgain(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	home := app.Env.Home
	mise := filepath.Join(home, ".local", "bin", "mise")
	writeAutomaticExecutable(t, mise)
	shim := filepath.Join(home, ".local", "share", "mise", "shims", "claude")
	mkdirs(t, filepath.Dir(shim))
	if err := os.Symlink(mise, shim); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(home, ".local", "share", "mise", "installs", "claude", "2.1.346", "claude")
	writeAutomaticExecutable(t, current)
	saved := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = saved })
	var calls [][]string
	runner.QueryBounded = func(_ context.Context, _ string, name string, args ...string) (string, int) {
		calls = append(calls, append([]string{name}, args...))
		return current + "\n", 0
	}
	stale := automaticAgentBinding{kae: binding.kae, toolPath: filepath.Join(home, "installs", "claude", "2.1.339", "claude")}
	if got := automaticToolNow(t.Context(), app.Env.LookPath, home, constants.ToolClaude, stale); got != current {
		t.Fatalf("mise's current Claude = %q", got)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{mise, "which", "claude"}) {
		t.Fatalf("unexpected lookup: %q", calls)
	}
	// mise answering with the shim itself is not an executable.
	runner.QueryBounded = func(context.Context, string, string, ...string) (string, int) { return shim + "\n", 0 }
	if got := automaticToolNow(t.Context(), app.Env.LookPath, home, constants.ToolClaude, stale); got != "" {
		t.Fatalf("a shim was accepted: %q", got)
	}
}

func TestClaudeAutomaticPassUsesTheExecutableFoundAgain(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeFile(t, agent.path, string(agent.plist(binding)))
	if err := os.Chmod(agent.path, 0o600); err != nil {
		t.Fatal(err)
	}
	image, err := os.Stat(binding.kae)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(binding.toolPath); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(app.Env.Home, "claude-2.1.346")
	writeAutomaticExecutable(t, current)
	mkdirs(t, filepath.Join(app.Env.Home, ".local", "bin"))
	if err := os.Symlink(current, filepath.Join(app.Env.Home, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	calls := 0
	pass := func(_ context.Context, worker *App, allowed func() bool) error {
		calls++
		if path, err := worker.Env.LookPath("claude"); err != nil || path != current || !allowed() {
			t.Fatalf("the pass did not use the executable found again: %q, %v", path, err)
		}
		return nil
	}
	fake := &runnertest.Fake{Code: 113, Stderr: "Could not find service"}
	runner.With(fake, func() {
		if code := app.runClaudeAutomaticPass(t.Context(), binding, image, pass); code != constants.ExitOK || calls != 1 {
			t.Fatalf("pass after an update: exit %d, calls %d", code, calls)
		}
		report, _ := app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if report.Reason == constants.ReloginAutomaticJobBindingStale {
			t.Fatalf("status called a job with a replacement stale: %+v", report)
		}
	})
	if got := readFile(t, agent.path); got != string(agent.plist(binding)) {
		t.Fatal("the registration changed")
	}
}

func TestClaudeAutomaticEnableKeepsTheRegistrationOfTheSameKae(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\nclaude_ordinary_login_observation = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	mkdirs(t, filepath.Dir(agent.path))
	if err := agent.writePlist(binding, false, false); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(app.Env.Home, "claude-2.1.346")
	writeAutomaticExecutable(t, current)
	app.Env.LookPath = func(string) (string, error) { return current, nil }
	launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, loaded: true, interval: "60 seconds"}
	pass := func(context.Context, *App, func() bool) error { return nil }
	runner.With(launcher, func() {
		report, code := app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
		if code != constants.ExitOK || report.Status != constants.ReloginAutomaticActive || launcher.bootstraps != 0 {
			t.Fatalf("enable refused the registration of the same kae: %+v (exit %d)", report, code)
		}
	})
	if got := readFile(t, agent.path); got != string(agent.plist(binding)) {
		t.Fatal("enable rewrote the registration")
	}
}

// A status read finds the Claude executable once: through a mise shim every
// search runs mise which in the caller's directory.
func TestClaudeAutomaticStatusFindsTheExecutableOnce(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	app.Env.GOOS = "darwin"
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	mkdirs(t, filepath.Dir(agent.path))
	if err := agent.writePlist(binding, false, false); err != nil {
		t.Fatal(err)
	}
	home := app.Env.Home
	mise := filepath.Join(home, ".local", "bin", "mise")
	writeAutomaticExecutable(t, mise)
	shim := filepath.Join(home, ".local", "share", "mise", "shims", "claude")
	mkdirs(t, filepath.Dir(shim))
	if err := os.Symlink(mise, shim); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(home, ".local", "share", "mise", "installs", "claude", "2.1.346", "claude")
	writeAutomaticExecutable(t, current)
	saved := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = saved })
	lookups := 0
	runner.QueryBounded = func(ctx context.Context, dir string, name string, args ...string) (string, int) {
		if name == mise {
			lookups++
			return current + "\n", 0
		}
		return saved(ctx, dir, name, args...)
	}
	launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, loaded: true, interval: "60 seconds"}
	runner.With(launcher, func() {
		pass := func(context.Context, *App, func() bool) error { return nil }
		report, code := app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if code != constants.ExitOK || report.Status != constants.ReloginAutomaticActive || report.toolPath != current {
			t.Fatalf("status = %+v (exit %d)", report, code)
		}
	})
	if lookups != 1 {
		t.Fatalf("status ran mise which %d times, want once", lookups)
	}
}

// launchd starts the Codex worker again only after a failed exit. So the worker
// exits 0 only when its choice is off. It outlasts every cause that can pass,
// and leaves a replaced kae image and a signal to launchd with a failed exit.
func TestCodexAutomaticWorkerOutlastsWhatCanPass(t *testing.T) {
	const on, off = "version = 1\nautomatic_login_maintenance = true\n", "version = 1\nautomatic_login_maintenance = false\n"
	type worker struct {
		*testing.T
		app       *App
		kae       string
		codexGone bool
		stop      context.CancelFunc
		held      *lock.Lock
	}
	config1 := func(content string) func(*worker) {
		return func(w *worker) { writeFile(w.T, w.app.ConfigPath, content) }
	}
	stopped := func(w *worker) constants.ReloginAutomaticStop {
		return w.app.readAutomaticChecks(w.Context(), constants.ToolCodex).JobStoppedReason
	}
	for _, tc := range []struct {
		name string
		// steps run in the worker's goroutine, each before its first look
		// after that many ticks, so every look before and after is ordered.
		steps    map[int]func(*worker)
		wantTick int // the ticks the worker has used when it ends
		wantExit bool
	}{
		{name: "choice turned off", steps: map[int]func(*worker){1: config1(off)}, wantTick: 1, wantExit: true},
		{name: "kae replaced in place", steps: map[int]func(*worker){1: func(w *worker) {
			writeAutomaticExecutable(w.T, w.kae+".next")
			if err := os.Rename(w.kae+".next", w.kae); err != nil {
				w.Fatal(err)
			}
		}}, wantTick: 1},
		{name: "terminated", steps: map[int]func(*worker){1: func(w *worker) { w.stop() }}, wantTick: 1},
		{name: "Codex missing, then back", steps: map[int]func(*worker){
			1: func(w *worker) { w.codexGone = true },
			4: func(w *worker) {
				if stopped(w) != constants.ReloginAutomaticStopBindingStale {
					w.Error("the missing Codex was not recorded")
				}
				w.codexGone = false
			},
			6: func(w *worker) {
				if got := stopped(w); got != "" {
					w.Errorf("the worker did not go on: %q", got)
				}
				config1(off)(w)
			},
		}, wantTick: 6, wantExit: true},
		{name: "Codex missing from the start", steps: map[int]func(*worker){
			0: func(w *worker) { w.codexGone = true }, 3: config1(off),
		}, wantTick: 3, wantExit: true},
		{name: "config unreadable, then off", steps: map[int]func(*worker){1: config1("version = \n"), 4: config1(off)}, wantTick: 4, wantExit: true},
		{name: "kae missing, then installed again", steps: map[int]func(*worker){
			1: func(w *worker) {
				if err := os.Rename(w.kae, w.kae+".old"); err != nil {
					w.Fatal(err)
				}
			},
			3: func(w *worker) { writeAutomaticExecutable(w.T, w.kae) },
		}, wantTick: 3},
		{name: "another watcher holds the lock", steps: map[int]func(*worker){
			0: func(w *worker) {
				held, err := w.app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
				if err != nil {
					w.Fatal(err)
				}
				w.held = held
			},
			2: func(w *worker) { w.held.Release() }, 4: config1(off),
		}, wantTick: 4, wantExit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			writeFile(t, app.ConfigPath, on)
			image, err := os.Stat(binding.kae)
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ticks := make(chan time.Time, 8)
			for range cap(ticks) {
				ticks <- app.Now()
			}
			close(ticks)
			w := &worker{T: t, app: app, kae: binding.kae, stop: stop}
			step := func() {
				used := cap(ticks) - len(ticks)
				if change := tc.steps[used]; change != nil {
					delete(tc.steps, used)
					change(w)
				}
			}
			enabled := func() (bool, error) {
				step()
				cfg, _, err := config.Load(app.ConfigPath)
				return err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance, err
			}
			codexNow := func() string {
				if w.codexGone || !automaticKaeCurrent(binding) {
					return ""
				}
				return binding.toolPath
			}
			var code int
			_, stderr := captureStderr(t, func() int {
				code = app.runCodexAutomaticWatch(ctx, binding.kae, image, ticks, codexNow, enabled)
				return code
			})
			if used := cap(ticks) - len(ticks); used != tc.wantTick || (code == constants.ExitOK) != tc.wantExit {
				t.Fatalf("the worker ended after %d ticks with exit %d, want %d ticks and a successful exit = %t", used, code, tc.wantTick, tc.wantExit)
			}
			if got := strings.Count(stderr, "automatic login maintenance stopped"); got > 1 {
				t.Fatalf("a lasting cause was reported %d times: %q", got, stderr)
			}
		})
	}
}
