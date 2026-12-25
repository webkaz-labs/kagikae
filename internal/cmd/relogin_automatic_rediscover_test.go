package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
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

// launchd starts the Codex worker again only after a failed exit. So the
// worker exits 0 only when its choice is off or it recorded why it stopped;
// anything else that ends its watch, an in-place kae update included, exits
// nonzero, and the job goes on with the kae and Codex installed then.
func TestCodexAutomaticWorkerExitsZeroOnlyWhenTheJobShouldStayStopped(t *testing.T) {
	const on = "version = 1\nautomatic_login_maintenance = true\n"
	for _, tc := range []struct {
		name string
		// change happens between two passes.
		change func(t *testing.T, app *App, kae string, stop context.CancelFunc)
		// codexGone is how many lookups in a row miss Codex after the change;
		// a negative count never finds it again.
		codexGone  int
		stays      bool
		wantReason constants.ReloginAutomaticStop
	}{
		{name: "kae replaced in place", change: func(t *testing.T, _ *App, kae string, _ context.CancelFunc) {
			writeAutomaticExecutable(t, kae+".next")
			if err := os.Rename(kae+".next", kae); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "Codex missing only while it is updated", codexGone: 1},
		{name: "config unreadable", change: func(t *testing.T, app *App, _ string, _ context.CancelFunc) {
			writeFile(t, app.ConfigPath, "version = \n")
		}},
		{name: "terminated", change: func(_ *testing.T, _ *App, _ string, stop context.CancelFunc) { stop() }},
		{name: "choice turned off", change: func(t *testing.T, app *App, _ string, _ context.CancelFunc) {
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = false\n")
		}, stays: true},
		{name: "Codex removed", codexGone: -1, stays: true, wantReason: constants.ReloginAutomaticStopBindingStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			writeFile(t, app.ConfigPath, on)
			image, err := os.Stat(binding.kae)
			if err != nil {
				t.Fatal(err)
			}
			enabled := func() (bool, error) {
				cfg, _, err := config.Load(app.ConfigPath)
				return err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance, err
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			// The worker's own goroutine makes the change, at the first lookup
			// after a completed pass, so each check before and after it is ordered.
			ticks := make(chan time.Time, 3)
			for range cap(ticks) {
				ticks <- app.Now()
			}
			changed, missing := false, 0
			codexNow := func() string {
				if !changed && len(ticks) < cap(ticks) {
					changed, missing = true, tc.codexGone
					if tc.change != nil {
						tc.change(t, app, binding.kae, stop)
					}
				}
				if missing != 0 {
					missing--
					return ""
				}
				return binding.toolPath
			}
			var code int
			_, _ = captureStderr(t, func() int {
				code = app.runCodexAutomaticWatch(ctx, binding.kae, image, ticks, codexNow, enabled)
				return code
			})
			if !changed {
				t.Fatal("the worker ended before the change")
			}
			if (code == constants.ExitOK) != tc.stays {
				t.Fatalf("exit %d, want the job to stay stopped = %t", code, tc.stays)
			}
			if got := app.readAutomaticChecks(t.Context(), constants.ToolCodex).JobStoppedReason; got != tc.wantReason {
				t.Fatalf("recorded stop = %q, want %q", got, tc.wantReason)
			}
		})
	}
}
