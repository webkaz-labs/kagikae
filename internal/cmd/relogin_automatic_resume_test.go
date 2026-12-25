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
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// resumeLaunchctl answers launchctl for one job and records what starts or
// ends it. A start leaves the job in after.
type resumeLaunchctl struct {
	runnertest.Fake
	t       *testing.T
	agent   automaticReloginAgent
	binding automaticAgentBinding
	state   string // "" is not registered
	after   string
	broken  bool // print fails
	starts  []string
	onPrint func()
}

func (f *resumeLaunchctl) Run(ctx context.Context, req runner.Request) runner.Result {
	return runnertest.Answer(ctx, req, func(_ context.Context, name string, args ...string) (string, string, int) {
		target := f.agent.domain + "/" + f.agent.label
		switch {
		case name != automaticLaunchctl:
		case slices.Equal(args, []string{"print", target}):
			if f.onPrint != nil {
				f.onPrint()
			}
			if f.broken {
				return "", "", 1
			}
			if f.state == "" {
				return "", "Could not find service", automaticLaunchctlNoService
			}
			return "\tpath = " + f.agent.path + "\n\tprogram = " + f.binding.kae + "\n\tstate = " + f.state +
				"\n\targuments = {\n\t\t" + strings.Join(f.agent.arguments(f.binding), "\n\t\t") + "\n\t}\n\trun interval = 60 seconds\n", "", 0
		case slices.Equal(args, []string{"bootstrap", f.agent.domain, f.agent.path}), slices.Equal(args, []string{"kickstart", target}):
			f.starts = append(f.starts, args[0])
			f.state = f.after
			if f.after == "" {
				return "", "", 5
			}
			return "", "", 0
		}
		f.t.Fatalf("unexpected subprocess: %s %q", name, args)
		return "", "", 1
	}, nil)
}

func TestResumeAutomaticJobStartsOnlyAStoppedJobThatIsOn(t *testing.T) {
	codexOn, claudeOn := "version = 1\nautomatic_login_maintenance = true\n", "version = 1\nclaude_automatic_login_maintenance = true\n"
	type fixture struct {
		*testing.T
		app       *App
		binding   automaticAgentBinding
		launchctl *resumeLaunchctl
	}
	remove := func(f *fixture, path string) {
		if err := os.Remove(path); err != nil {
			f.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		tool   string
		config string
		state  string
		change func(*fixture)
		want   []string
	}{
		{name: "codex exited", tool: "codex", config: codexOn, state: "not running", want: []string{"kickstart"}},
		{name: "codex not registered", tool: "codex", config: codexOn, want: []string{"bootstrap"}},
		{name: "codex plist missing", tool: "codex", config: codexOn, change: func(f *fixture) { remove(f, f.launchctl.agent.path) }, want: []string{"bootstrap"}},
		{name: "codex running", tool: "codex", config: codexOn, state: "running"},
		{name: "codex about to be started by launchd", tool: "codex", config: codexOn, state: "spawn scheduled"},
		{name: "codex off", tool: "codex", config: "version = 1\nautomatic_login_maintenance = false\n", state: "not running"},
		{name: "codex never set up", tool: "codex", config: claudeOn, state: "not running"},
		{name: "codex config unreadable", tool: "codex", config: "version = \n", state: "not running"},
		{name: "codex unread", tool: "codex", config: codexOn, change: func(f *fixture) { f.launchctl.broken = true }},
		{name: "codex loaded without its plist", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) { remove(f, f.launchctl.agent.path) }},
		{name: "codex executable untrusted", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) {
			if err := os.Chmod(f.binding.toolPath, 0o722); err != nil {
				f.Fatal(err)
			}
		}},
		{name: "kae missing", tool: "codex", config: codexOn, change: func(f *fixture) { remove(f, f.binding.kae) }},
		{name: "turned off while kae looks", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) {
			f.launchctl.onPrint = func() {
				writeFile(f.T, f.app.ConfigPath, "version = 1\nautomatic_login_maintenance = false\n")
			}
		}},
		{name: "another kae changes the choice", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) {
			held, err := f.app.acquireConfigLock()
			if err != nil {
				f.Fatal(err)
			}
			f.Cleanup(held.Release)
		}},
		{name: "claude not registered", tool: "claude", config: claudeOn, want: []string{"bootstrap"}},
		{name: "claude plist missing", tool: "claude", config: claudeOn, change: func(f *fixture) { remove(f, f.launchctl.agent.path) }, want: []string{"bootstrap"}},
		{name: "claude between passes", tool: "claude", config: claudeOn, state: "not running"},
		{name: "claude off", tool: "claude", config: codexOn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			agent := app.automaticJob(tc.tool).agent
			if tc.tool == constants.ToolCodex {
				binding.toolPath = filepath.Join(app.Env.Home, ".local", "bin", "codex")
				writeAutomaticExecutable(t, binding.toolPath)
			} else {
				app.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
			}
			writeFile(t, app.ConfigPath, tc.config)
			writeAgentPlist(t, agent, binding)
			launchctl := &resumeLaunchctl{t: t, agent: agent, binding: binding, state: tc.state, after: "running"}
			if tc.change != nil {
				tc.change(&fixture{t, app, binding, launchctl})
			}
			before := readFile(t, app.ConfigPath)
			runner.With(launchctl, func() {
				app.resumeAutomaticJob(t.Context(), tc.tool, binding.kae)
				app.resumeAutomaticJob(t.Context(), tc.tool, binding.kae)
			})
			if !slices.Equal(launchctl.starts, tc.want) {
				t.Fatalf("launchctl started the job with %q, want %q", launchctl.starts, tc.want)
			}
			record := app.readAutomaticChecks(t.Context(), tc.tool)
			if record.JobResumedAt.IsZero() != (tc.want == nil) {
				t.Fatalf("recorded start = %+v", record)
			}
			if tc.want == nil {
				return
			}
			if saved, verified, err := agent.readBinding(); err != nil || !verified || saved != binding {
				t.Fatalf("registration after the start: %+v, %t, %v", saved, verified, err)
			}
			if after := readFile(t, app.ConfigPath); after != before {
				t.Fatalf("the start changed the config: %q", after)
			}
		})
	}
}

// A job that ends again before a completed pass, and one that launchd does not
// start, are started at growing intervals. A completed pass ends the count.
func TestResumeAutomaticJobSpacesOutFailedStarts(t *testing.T) {
	for _, after := range []string{"not running", ""} {
		t.Run("state after a start: "+after, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			now := app.Now()
			app.Now = func() time.Time { return now }
			binding.toolPath = filepath.Join(app.Env.Home, ".local", "bin", "codex")
			writeAutomaticExecutable(t, binding.toolPath)
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			agent := newAutomaticReloginAgent(app.Env.Home)
			writeAgentPlist(t, agent, binding)
			launchctl := &resumeLaunchctl{t: t, agent: agent, binding: binding, after: after}
			runner.With(launchctl, func() {
				var minutes []int
				for minute := range 240 {
					if minute == 200 {
						app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: now})
					}
					count := len(launchctl.starts)
					app.resumeAutomaticJob(t.Context(), constants.ToolCodex, binding.kae)
					if len(launchctl.starts) != count {
						minutes = append(minutes, minute)
					}
					now = now.Add(time.Minute)
				}
				if want := []int{0, 2, 6, 14, 30, 62, 122, 182, 200, 202, 206, 214, 230}; !slices.Equal(minutes, want) {
					t.Fatalf("starts at minutes %v, want %v", minutes, want)
				}
			})
		})
	}
}

func writeAgentPlist(t *testing.T, agent automaticReloginAgent, binding automaticAgentBinding) {
	t.Helper()
	mkdirs(t, filepath.Dir(agent.path))
	if err := os.WriteFile(agent.path, agent.plist(binding), 0o600); err != nil {
		t.Fatal(err)
	}
}
