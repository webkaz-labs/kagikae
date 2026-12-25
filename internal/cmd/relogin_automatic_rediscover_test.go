package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// A job finds the version mise selects now, from its own directory and without
// the user's PATH.
func TestAutomaticJobFindsTheMiseVersionAgain(t *testing.T) {
	for _, tool := range []string{constants.ToolCodex, constants.ToolClaude} {
		t.Run(tool, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			home := app.Env.Home
			mise := filepath.Join(home, ".local", "bin", "mise")
			writeAutomaticExecutable(t, mise)
			shim := filepath.Join(home, ".local", "share", "mise", "shims", tool)
			mkdirs(t, filepath.Dir(shim))
			if err := os.Symlink(mise, shim); err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(home, ".local", "share", "mise", "installs", tool, "2.1.346", tool)
			writeAutomaticExecutable(t, current)
			saved := runner.QueryBounded
			t.Cleanup(func() { runner.QueryBounded = saved })
			var calls [][]string
			runner.QueryBounded = func(_ context.Context, dir string, name string, args ...string) (string, int) {
				calls = append(calls, append([]string{dir, name}, args...))
				return current + "\n", 0
			}
			stale := automaticAgentBinding{kae: binding.kae, toolPath: filepath.Join(home, "installs", tool, "2.1.339", tool)}
			if got := automaticJobToolNow(t.Context(), home, tool, stale); got != current {
				t.Fatalf("mise's current version = %q", got)
			}
			if len(calls) != 1 || !slices.Equal(calls[0], []string{home, mise, "which", tool}) {
				t.Fatalf("unexpected lookup: %q", calls)
			}
			// Neither the shim itself nor a registered mise is the tool.
			runner.QueryBounded = func(context.Context, string, string, ...string) (string, int) { return shim + "\n", 0 }
			for _, registered := range []string{stale.toolPath, mise} {
				stale.toolPath = registered
				if got := automaticJobToolNow(t.Context(), home, tool, stale); got != "" {
					t.Fatalf("a job registered with %q got %q", registered, got)
				}
			}
		})
	}
}

func TestClaudeAutomaticPassUsesTheExecutableFoundAgain(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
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
	app.recordAutomaticStop(t.Context(), constants.ToolClaude, constants.ReloginAutomaticStopBindingStale)
	pass := func(_ context.Context, worker *App, allowed func() bool) error {
		calls++
		if got := app.readAutomaticChecks(t.Context(), constants.ToolClaude).JobStoppedReason; got != "" {
			t.Fatalf("a job that found Claude still waits for it: %q", got)
		}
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
	writeAgentPlist(t, agent, binding)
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

// Enable names the way out for a job that misses the Claude it finds, so it
// replaces that registration instead of keeping it.
func TestClaudeAutomaticEnableMovesAJobThatMissesClaude(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
	launchctl := &resumeLaunchctl{t: t, agent: agent, binding: binding, state: "not running", after: "not running"}
	app.recordAutomaticStop(t.Context(), constants.ToolClaude, constants.ReloginAutomaticStopBindingStale)
	if err := os.Remove(binding.toolPath); err != nil {
		t.Fatal(err)
	}
	binding.toolPath = filepath.Join(app.Env.Home, "installs", "claude")
	writeAutomaticExecutable(t, binding.toolPath)
	app.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
	runner.With(launchctl, func() {
		pass := func(context.Context, *App, func() bool) error { return nil }
		report, code := app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
		if code != constants.ExitOK || report.Status != constants.ReloginAutomaticActive || !slices.Equal(launchctl.starts, []string{"bootout", "bootstrap"}) {
			t.Fatalf("enable = %+v (exit %d), launchctl %q", report, code, launchctl.starts)
		}
		if report, _ := app.claudeAutomaticAction(t.Context(), "status", "", pass); report.Status != constants.ReloginAutomaticActive {
			t.Fatalf("status after enable = %+v", report)
		}
	})
	if saved, err := agent.read(); err != nil || saved != binding {
		t.Fatalf("registration = %+v, %v, want %+v", saved, err, binding)
	}
}

// A status read finds the Claude executable once: through a mise shim every
// search runs mise which in the caller's directory.
func TestClaudeAutomaticStatusFindsTheExecutableOnce(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	app.Env.GOOS = "darwin"
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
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
		app  *App
		kae  string
		tool string
		stop context.CancelFunc
		held *lock.Lock
	}
	acquire := func(w *worker) {
		held, err := w.app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
		if err != nil {
			w.Fatal(err)
		}
		w.held = held
	}
	remove := func(w *worker) {
		if err := os.Remove(w.tool); err != nil {
			w.Fatal(err)
		}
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
			1: remove,
			4: func(w *worker) {
				if stopped(w) != constants.ReloginAutomaticStopBindingStale {
					w.Error("the missing Codex was not recorded")
				}
				writeAutomaticExecutable(w.T, w.tool)
			},
			6: func(w *worker) {
				if got := stopped(w); got != "" {
					w.Errorf("the worker did not go on: %q", got)
				}
				config1(off)(w)
			},
		}, wantTick: 6, wantExit: true},
		{name: "Codex back, no pass completes", steps: map[int]func(*worker){
			1: remove,
			2: func(w *worker) {
				acquire(w)
				writeAutomaticExecutable(w.T, w.tool)
			},
			4: func(w *worker) {
				if got := stopped(w); got != "" {
					w.Errorf("a worker that found Codex still waits for it: %q", got)
				}
				w.held.Release()
				config1(off)(w)
			},
		}, wantTick: 4, wantExit: true},
		{name: "Codex missing from the start", steps: map[int]func(*worker){
			0: remove, 3: config1(off),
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
			0: acquire,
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
			w := &worker{T: t, app: app, kae: binding.kae, tool: binding.toolPath, stop: stop}
			step := func() {
				used := cap(ticks) - len(ticks)
				if change := tc.steps[used]; change != nil {
					delete(tc.steps, used)
					change(w)
				}
			}
			enabled := func() (bool, error) {
				step()
				return app.codexWorkerEnabled()
			}
			var code int
			_, stderr := captureStderr(t, func() int {
				code = app.runCodexAutomaticWatch(ctx, binding.kae, image, ticks, app.codexWorkerSearch(ctx, binding), enabled)
				return code
			})
			if used := cap(ticks) - len(ticks); used != tc.wantTick || (code == constants.ExitOK) != tc.wantExit {
				t.Fatalf("the worker ended after %d ticks with exit %d, want %d ticks and a successful exit = %t", used, code, tc.wantTick, tc.wantExit)
			}
			if got := strings.Count(stderr, "automatic login maintenance waits"); got > 1 {
				t.Fatalf("a lasting cause was reported %d times: %q", got, stderr)
			}
		})
	}
}

// The worker does not start its loop with a choice that is off, another
// registration or another kae image.
func TestCodexAutomaticServiceRefusesAnotherBinding(t *testing.T) {
	const on = "version = 1\nautomatic_login_maintenance = true\n"
	for _, tc := range []struct {
		name, config, tool string
		plist              bool
		want               int
	}{
		{name: "off", config: "version = 1\nautomatic_login_maintenance = false\n", plist: true, want: constants.ExitOK},
		{name: "no plist", config: on, want: constants.ExitOK},
		{name: "another tool path", config: on, plist: true, tool: "/other/codex", want: constants.ExitUnsafeRefused},
		{name: "another kae image", config: on, plist: true, want: constants.ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			writeFile(t, app.ConfigPath, tc.config)
			if tc.plist {
				writeAgentPlist(t, newAutomaticReloginAgent(app.Env.Home), binding)
			}
			if tc.tool == "" {
				tc.tool = binding.toolPath
			}
			if got := app.runCodexAutomaticService(t.Context(), tc.tool, binding.kae); got != tc.want {
				t.Fatalf("exit %d, want %d", got, tc.want)
			}
		})
	}
}

// The worker asks for Codex at each use. It searches again after half a watch
// interval, or once what it found no longer passes.
func TestCodexWorkerSearchKeepsWhatStillPasses(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	now := app.Now()
	app.Now = func() time.Time { return now }
	searches := 0
	app.Env.LookPath = func(name string) (string, error) {
		if name == constants.ToolCodex {
			searches++
		}
		return binding.toolPath, nil
	}
	codexNow := app.codexWorkerSearch(t.Context(), binding)
	check := func(want string, wantSearches int) {
		t.Helper()
		if got := codexNow(); got != want || searches != wantSearches {
			t.Fatalf("got %q after %d searches, want %q after %d", got, searches, want, wantSearches)
		}
	}
	check(binding.toolPath, 1)
	check(binding.toolPath, 1)
	now = now.Add(automaticToolSearchInterval)
	check(binding.toolPath, 2)
	if err := os.Remove(binding.kae); err != nil {
		t.Fatal(err)
	}
	check("", 2)
}
