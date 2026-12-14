package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
