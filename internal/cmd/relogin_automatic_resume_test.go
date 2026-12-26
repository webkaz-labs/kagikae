package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// automaticRegistration is what launchctl prints for the job of binding.
func automaticRegistration(agent automaticReloginAgent, binding automaticAgentBinding, state, interval string) string {
	return "\tpath = " + agent.path + "\n\tprogram = " + binding.kae + "\n\tstate = " + state +
		"\n\targuments = {\n\t\t" + strings.Join(agent.arguments(binding), "\n\t\t") + "\n\t}\n\trun interval = " + interval + "\n"
}

// resumeLaunchctl answers launchctl for one job and records what starts or
// ends it. A bootstrap loads the plist. A start leaves the job in after.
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
			return automaticRegistration(f.agent, f.binding, f.state, "60 seconds"), "", 0
		case slices.Equal(args, []string{"bootout", target}):
			f.starts = append(f.starts, args[0])
			f.state = ""
			return "", "", 0
		case slices.Equal(args, []string{"bootstrap", f.agent.domain, f.agent.path}), slices.Equal(args, []string{"kickstart", target}):
			f.starts = append(f.starts, args[0])
			f.state = f.after
			if f.after == "" {
				return "", "", 5
			}
			if binding, _, err := f.agent.readBinding(); err == nil && args[0] == "bootstrap" {
				f.binding = binding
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
	// elsewhere puts the tool where only the caller's PATH leads.
	elsewhere := func(f *fixture) string {
		path := filepath.Join(f.app.Env.Home, "installs", "2", "tool")
		writeAutomaticExecutable(f.T, path)
		f.app.Env.LookPath = func(string) (string, error) { return path, nil }
		return path
	}
	updated := func(f *fixture) {
		remove(f, f.binding.toolPath)
		elsewhere(f)
	}
	missedOnce := func(f *fixture) {
		elsewhere(f)
		f.app.recordAutomaticStop(f.Context(), constants.ToolCodex, constants.ReloginAutomaticStopBindingStale)
	}
	// staged leaves the plist as an interrupted registration does.
	staged := func(f *fixture) {
		if err := f.launchctl.agent.writePlist(f.binding, true, true); err != nil {
			f.Fatal(err)
		}
	}
	acquire := func(f *fixture, name string) {
		held, err := f.app.acquireNamedLock(name, reloginWatchBusy)
		if err != nil {
			f.Fatal(err)
		}
		f.Cleanup(held.Release)
	}
	for _, tc := range []struct {
		name   string
		tool   string
		config string
		state  string
		change func(*fixture)
		// terminal: a bare kae asks, not the other job.
		terminal bool
		want     []string
		moved    bool // to the tool found on the caller's PATH
		tried    bool // a start was counted, though none happened
		// confirmed: launchd has the job, and only its plist was marked verified.
		confirmed bool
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
		{name: "an uninstall holds the installation", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) {
			release, err := installation.Acquire(f.binding.kae)
			if err != nil {
				f.Fatal(err)
			}
			f.Cleanup(func() { _ = release() })
		}},
		{name: "another kae registers another tool while kae looks", tool: "codex", config: codexOn, change: func(f *fixture) {
			other := automaticAgentBinding{kae: f.binding.kae, toolPath: filepath.Join(f.app.Env.Home, "other", "codex")}
			writeAutomaticExecutable(f.T, other.toolPath)
			next, after := other, f.binding
			f.launchctl.onPrint = func() {
				writeAgentPlist(f.T, f.launchctl.agent, next)
				next, after = after, next
			}
		}},
		{name: "starts cannot be counted", tool: "codex", config: codexOn, state: "not running", change: func(f *fixture) {
			mkdirs(f.T, filepath.Join(f.app.Paths.StateDir, automaticCheckFile(constants.ToolCodex)))
		}},
		{name: "codex moved, worker waits", tool: "codex", config: codexOn, state: "running", change: updated, terminal: true, want: []string{"bootout", "bootstrap"}, moved: true},
		{name: "codex moved, worker ended", tool: "codex", config: codexOn, change: updated, terminal: true, want: []string{"bootstrap"}, moved: true},
		{name: "codex moved, another job asks", tool: "codex", config: codexOn, state: "running", change: updated},
		{name: "codex moved, off", tool: "codex", config: "version = 1\nautomatic_login_maintenance = false\n", state: "running", change: updated, terminal: true},
		{name: "codex moved to an untrusted place", tool: "codex", config: codexOn, state: "running", terminal: true, change: func(f *fixture) {
			remove(f, f.binding.toolPath)
			if err := os.Chmod(elsewhere(f), 0o722); err != nil {
				f.Fatal(err)
			}
		}},
		{name: "codex moved, kae missing", tool: "codex", config: codexOn, state: "running", terminal: true, change: func(f *fixture) { updated(f); remove(f, f.binding.kae) }},
		{name: "codex moved, a pass runs", tool: "codex", config: codexOn, state: "running", terminal: true, tried: true, change: func(f *fixture) {
			updated(f)
			acquire(f, reloginWatchLock)
		}},
		{name: "worker recorded that it misses codex", tool: "codex", config: codexOn, state: "running", change: missedOnce, terminal: true, want: []string{"bootout", "bootstrap"}, moved: true},
		{name: "worker finds codex, terminal another", tool: "codex", config: codexOn, state: "running", change: func(f *fixture) { elsewhere(f) }, terminal: true},
		{name: "claude moved between passes", tool: "claude", config: claudeOn, state: "not running", change: updated, terminal: true, want: []string{"bootout", "bootstrap"}, moved: true},
		{name: "claude loaded, registration not confirmed", tool: "claude", config: claudeOn, state: "not running", change: staged, confirmed: true},
		{name: "claude loaded, registration not confirmed, terminal", tool: "claude", config: claudeOn, state: "not running", change: staged, terminal: true, confirmed: true},
		{name: "claude loaded, registration not confirmed, kae missing", tool: "claude", config: claudeOn, state: "not running", change: func(f *fixture) { staged(f); remove(f, f.binding.kae) }},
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
				app.resumeAutomaticJob(t.Context(), tc.tool, binding.kae, tc.terminal)
				app.resumeAutomaticJob(t.Context(), tc.tool, binding.kae, tc.terminal)
			})
			if !slices.Equal(launchctl.starts, tc.want) {
				t.Fatalf("launchctl started the job with %q, want %q", launchctl.starts, tc.want)
			}
			record := app.readAutomaticChecks(t.Context(), tc.tool)
			if record.JobResumedAt.IsZero() != (tc.want == nil && !tc.tried && !tc.confirmed) {
				t.Fatalf("recorded start = %+v", record)
			}
			// The next pass ends the count, and status names a start only if there was one.
			app.recordAutomaticChecks(t.Context(), tc.tool, nil, nil)
			var report automaticReloginReport
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), tc.tool), app.Now())
			started := tc.want != nil || tc.confirmed
			if _, text := captureStdout(t, func() int { report.printResumed(); return 0 }); (text != "") != started {
				t.Fatalf("status after the next pass = %q", text)
			}
			if tc.moved {
				binding.toolPath = filepath.Join(app.Env.Home, "installs", "2", "tool")
			}
			if !started {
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
				looked := false
				launchctl.onPrint = func() { looked = true }
				for minute := range 240 {
					if minute == 200 {
						app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: now})
					}
					count := len(launchctl.starts)
					looked = false
					app.resumeAutomaticJob(t.Context(), constants.ToolCodex, binding.kae, false)
					if len(launchctl.starts) != count {
						minutes = append(minutes, minute)
					} else if looked {
						t.Fatalf("launchctl was asked at minute %d, while the next start waits", minute)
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

// Each background job asks for the other one's resume, and a bare kae in a
// terminal for both, the only caller that sees the user's PATH.
func TestJobsAndABareKaeAskForAResume(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *App, automaticAgentBinding)
		want []string
	}{
		{name: "codex pass", want: []string{"claude terminal=false"}, run: func(t *testing.T, app *App, _ automaticAgentBinding) {
			ticks := make(chan time.Time)
			close(ticks)
			captureStdout(t, func() int {
				return runReloginWatchWithConsent(t.Context(), app, commonOpts{}, ticks, func() bool { return true })
			})
		}},
		{name: "codex worker without Codex", want: []string{"claude terminal=false"}, run: func(t *testing.T, app *App, binding automaticAgentBinding) {
			image, err := os.Stat(binding.kae)
			if err != nil {
				t.Fatal(err)
			}
			ticks := make(chan time.Time)
			close(ticks)
			app.runCodexAutomaticWatch(t.Context(), binding.kae, image, ticks, func() string { return "" }, app.codexWorkerEnabled)
		}},
		{name: "claude pass", want: []string{"codex terminal=false"}, run: func(t *testing.T, app *App, binding automaticAgentBinding) {
			image, err := os.Stat(binding.kae)
			if err != nil {
				t.Fatal(err)
			}
			app.runClaudeAutomaticPass(t.Context(), binding, image, func(context.Context, *App, func() bool) error { return nil })
		}},
		{name: "bare kae", want: []string{"codex terminal=true", "claude terminal=true"}, run: func(t *testing.T, app *App, _ automaticAgentBinding) {
			_, terminal := openTestTerminal(t)
			stdout := os.Stdout
			os.Stdout = terminal
			defer func() { os.Stdout = stdout }()
			app.Env.GOOS = "darwin"
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
			app.offerAutomaticRelogin(t.Context(), commonOpts{Format: formatText})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\nclaude_automatic_login_maintenance = true\n")
			writeAgentPlist(t, newAutomaticClaudeAgent(app.Env.Home), binding)
			var asked []string
			saved := resumeStoppedAutomaticJob
			t.Cleanup(func() { resumeStoppedAutomaticJob = saved })
			resumeStoppedAutomaticJob = func(_ *App, _ context.Context, tool string, terminal bool) {
				asked = append(asked, fmt.Sprintf("%s terminal=%t", tool, terminal))
			}
			tc.run(t, app, binding)
			if !slices.Equal(asked, tc.want) {
				t.Fatalf("asked for %q, want %q", asked, tc.want)
			}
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
