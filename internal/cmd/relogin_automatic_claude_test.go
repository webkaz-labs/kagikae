package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

func TestClaudeAutomaticStatusAndPendingChoice(t *testing.T) {
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	const codexChoice = "version = 1\nautomatic_login_maintenance = true # Codex only\n"
	writeFile(t, app.ConfigPath, codexChoice)
	pass := func(context.Context, *App, func() bool) error {
		t.Fatal("status or consent action invoked the renewal pass")
		return nil
	}
	fake := &runnertest.Fake{}
	runner.With(fake, func() {
		report, code := app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if code != 0 || report.Status != "unconfigured" || report.Running {
			t.Fatalf("Codex-only consent reported as Claude registration: %+v (exit %d)", report, code)
		}
		report, code = app.claudeAutomaticAction(t.Context(), "enable", "", nil)
		if code != constants.ExitUnsupported || report.Status != "unsupported" || report.Reason != "renewal_route_unavailable" {
			t.Fatalf("enable without a route: %+v (exit %d)", report, code)
		}
		if got := readFile(t, app.ConfigPath); got != codexChoice {
			t.Fatalf("status or unavailable enable changed the choice: %q", got)
		}
		if _, err := os.Stat(app.Paths.LocksDir()); !os.IsNotExist(err) {
			t.Fatalf("status or unavailable enable touched runtime locks: %v", err)
		}
		report, code = app.claudeAutomaticAction(t.Context(), "accept", "", nil)
		if code != 0 || report.Status != "unsupported" || report.Reason != "renewal_route_unavailable" || !app.claudeAutomaticConsented() {
			t.Fatalf("accept failed to record pending choice: %+v (exit %d)", report, code)
		}
		report, code = app.claudeAutomaticAction(t.Context(), "decline", "", nil)
		if code != 0 || report.Status != "unsupported" || !app.claudeAutomaticConsented() {
			t.Fatalf("stale decline revoked saved choice: %+v (exit %d)", report, code)
		}
		if _, err := os.Lstat(newAutomaticClaudeAgent(app.Env.Home).path); !os.IsNotExist(err) {
			t.Fatalf("pending choice wrote a job: %v", err)
		}
	})
	cfg, _, err := config.Load(app.ConfigPath)
	if fake.Name != "" || err != nil || cfg.AutomaticLoginMaintenance == nil || !*cfg.AutomaticLoginMaintenance ||
		!strings.Contains(readFile(t, app.ConfigPath), "# Codex only") {
		t.Fatalf("Claude choice touched launchctl or the legacy setting: %s %q", fake.Name, fake.Args)
	}

	code, output := captureStdout(t, func() int {
		return cmdRelogin(t.Context(), []string{"--automatic", "status", "claude", "--json"}, testNewApp)
	})
	report := decodeReport[claudeAutomaticReport](t, output, "relogin_automatic_claude_report")
	if code != 0 ||
		report.Reason != "unsupported_environment" || report.Running || strings.Contains(output, app.Env.Home) {
		t.Fatalf("isolated CLI status: exit %d, %s", code, output)
	}
	for _, tc := range []struct {
		label string
		args  []string
		exit  int
	}{
		{"native Claude", []string{"claude", "--json"}, constants.ExitUnsupported},
		{"text invocation", []string{"claude"}, constants.ExitUsage},
		{"Codex invocation", []string{"--json"}, constants.ExitUsage},
	} {
		t.Run(tc.label, func(t *testing.T) {
			code, _ := captureStdout(t, func() int {
				return cmdRelogin(t.Context(), append([]string{"--automatic", "enable-first-use"}, tc.args...), testNewApp)
			})
			if code != tc.exit {
				t.Fatalf("initial consent exit = %d, want %d", code, tc.exit)
			}
		})
	}
	t.Setenv("PATH", os.Getenv("PATH"))
	if code := root([]string{automaticClaudeServiceCommand, "/trusted/claude"}, testNewApp); code != constants.ExitOK {
		t.Fatalf("worker outside the login session should exit without an attempt: exit %d", code)
	}
	code, output = captureStdout(t, func() int {
		return cmdRelogin(t.Context(), []string{"--automatic", "status", "--json"}, testNewApp)
	})
	legacy := decodeReport[automaticReloginReport](t, output, "relogin_automatic_report")
	if code != 0 || legacy.Status != "unsupported" || legacy.Running || legacy.PendingBrowserAccounts != nil {
		t.Fatalf("legacy status changed: exit %d, %s", code, output)
	}
	l10ntest.UseJapanese(t)
	var stderr string
	code, output = captureStdout(t, func() int {
		var status int
		status, stderr = captureStderr(t, func() int {
			return cmdRelogin(t.Context(), []string{"--automatic", "enable", "claude"}, testNewApp)
		})
		return status
	})
	if code != constants.ExitUnsupported || output != "" || !strings.Contains(stderr, "macOS のユーザーセッション") {
		t.Fatalf("failed action did not use localized stderr: exit %d, stdout %q, stderr %q", code, output, stderr)
	}
}

func TestClaudeAutomaticEnableDisable(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	agent := newAutomaticClaudeAgent(app.Env.Home)
	pass := func(context.Context, *App, func() bool) error {
		t.Fatal("enable or disable ran a pass")
		return nil
	}
	launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, interval: "60 seconds"}
	launcher.beforeBootstrap = func() {
		release, err := installation.Acquire(binding.kae)
		if err == nil {
			defer release()
		}
		if !errors.Is(err, lock.ErrBusy) {
			t.Fatalf("registration did not exclude executable removal: %v", err)
		}
	}
	alias := filepath.Join(app.Env.Home, ".local", "bin", "claude")
	shim := filepath.Join(app.Env.Home, "shims", "claude")
	mise := filepath.Join(app.Env.Home, "mise")
	mkdirs(t, filepath.Dir(alias), filepath.Dir(shim))
	if err := os.Symlink(binding.toolPath, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mise, []byte("shim dispatcher fixture\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(mise, shim); err != nil {
		t.Fatal(err)
	}
	app.Env.LookPath = func(tool string) (string, error) {
		if tool != constants.ToolClaude {
			t.Fatalf("Claude-only registration looked for %q", tool)
		}
		return shim, nil
	}
	runner.With(launcher, func() {
		report, code := app.claudeAutomaticAction(t.Context(), claudeAutomaticFirstEnable, binding.kae, pass)
		if code != 0 || report.Status != "active" || report.Running || !app.claudeOrdinaryObservationConsented() {
			t.Fatalf("enable: %+v (exit %d)", report, code)
		}
		info, err := os.Lstat(agent.path)
		if err != nil || info.Mode() != 0o600 {
			t.Fatalf("job was not private: %v, %v", info, err)
		}
		data := readFile(t, agent.path)
		if !strings.Contains(data, "<key>StartInterval</key><integer>60</integer>") ||
			strings.Contains(data, "KeepAlive") || strings.Contains(data, "RunAtLoad") || strings.Contains(data, alias) {
			t.Fatalf("expected a periodic job with a canonical binding: %s", data)
		}
		if _, err := newAutomaticReloginAgent(app.Env.Home).parse([]byte(data)); err == nil {
			t.Fatal("legacy agent accepted Claude's separate job")
		}
		if err := app.editConfig(func(edit *config.Editor) { edit.SetClaudeOrdinaryLoginObservation(false) }); err != nil {
			t.Fatal(err)
		}
		if app.claudeOrdinaryObservationConsented() || !app.claudeAutomaticConsented() {
			t.Fatal("legacy consent must only enable managed renewal")
		}
		report, code = app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
		if code != 0 || report.Status != "active" || !app.claudeOrdinaryObservationConsented() || launcher.bootstraps != 1 {
			t.Fatalf("explicit re-enable did not enable observation on the existing job: %+v (exit %d)", report, code)
		}
		launcher.interval = "90 seconds"
		report, code = app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if code != 0 || report.Status != "unsupported" || report.Reason != "job_unverified" {
			t.Fatalf("status trusted the wrong cadence: %+v (exit %d)", report, code)
		}
		if err := os.Chmod(agent.path, 0o644); err != nil {
			t.Fatal(err)
		}
		report, code = app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if code != 0 || report.Status != "unsupported" || report.Reason != "job_unverified" {
			t.Fatalf("nonprivate plist was trusted: %+v (exit %d)", report, code)
		}
		if err := os.Chmod(agent.path, 0o600); err != nil {
			t.Fatal(err)
		}
		report, code = app.claudeAutomaticAction(t.Context(), "disable", "", nil)
		if code != 0 || report.Status != "disabled" || app.claudeAutomaticConsented() {
			t.Fatalf("disable without a route: %+v (exit %d)", report, code)
		}
		report, code = app.claudeAutomaticAction(t.Context(), claudeAutomaticFirstEnable, binding.kae, pass)
		if code != 0 || report.Status != "disabled" || app.claudeAutomaticConsented() {
			t.Fatalf("stale first-use approval overrode disable: %+v (exit %d)", report, code)
		}
	})
	if launcher.bootstraps != 1 || launcher.bootouts != 1 || launcher.loaded {
		t.Fatalf("want one registration and retirement, got %+v", launcher)
	}
	if _, err := os.Lstat(agent.path); !os.IsNotExist(err) {
		t.Fatalf("disable left the job behind: %v", err)
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil || cfg.ClaudeAutomaticLoginMaintenance == nil || *cfg.ClaudeAutomaticLoginMaintenance || cfg.AutomaticLoginMaintenance != nil || cfg.ClaudeOrdinaryLoginObservation {
		t.Fatalf("choices did not round-trip independently: %q (%v)", readFile(t, app.ConfigPath), err)
	}
}

func TestClaudeAutomaticEnableRevalidatesExecutable(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	app.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
	agent := newAutomaticClaudeAgent(app.Env.Home)
	pass := func(context.Context, *App, func() bool) error {
		t.Fatal("enable ran a pass")
		return nil
	}
	launcher := &claudeLaunchctlFixture{
		t: t, app: app, agent: agent, binding: binding,
		beforePrint: func() {
			if err := os.Remove(binding.kae); err != nil {
				t.Fatal(err)
			}
		},
	}
	runner.With(launcher, func() {
		report, code := app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
		if code != constants.ExitUnsupported || report.Reason != "executable_untrusted" {
			t.Fatalf("enable accepted a vanished executable: %+v (exit %d)", report, code)
		}
	})
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil || launcher.bootstraps != 0 || app.claudeAutomaticConsented() || cfg.ClaudeOrdinaryLoginObservation {
		t.Fatal("enable registered a job or saved consent for a vanished executable")
	}
	if _, err := os.Lstat(agent.path); !os.IsNotExist(err) {
		t.Fatalf("enable wrote a binding for a vanished executable: %v", err)
	}
}

func TestClaudeAutomaticPlistSize(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int
		reject bool
	}{
		{"pending_at_limit", 4096, false},
		{"pending_over_limit", 4097, true},
		{"confirmed_over_limit", 4096 + len(automaticAgentUnverified) + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			agent := newAutomaticClaudeAgent(app.Env.Home)
			// Widen both paths with XML escapes while keeping individual path
			// components short. Use plain bytes for the remainder.
			extra := tc.size - len(agent.plist(binding)) - len(automaticAgentUnverified) - 4
			paths := []*string{&binding.kae, &binding.toolPath}
			for _, path := range paths {
				escaped := strings.Repeat("&", extra/10)
				name := filepath.Base(*path)
				*path = filepath.Join(app.Env.Home, escaped[:len(escaped)/2], escaped[len(escaped)/2:], name)
			}
			binding.kae += strings.Repeat("a", extra%10)
			for _, path := range paths {
				mkdirs(t, filepath.Dir(*path))
				if err := os.WriteFile(*path, []byte("fixture\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if size := len(agent.plist(binding)) + len(automaticAgentUnverified); size != tc.size {
				t.Fatalf("pending fixture size %d, want %d", size, tc.size)
			}
			app.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
			launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, interval: "60 seconds"}
			pass := func(context.Context, *App, func() bool) error {
				t.Fatal("enable ran a pass")
				return nil
			}
			runner.With(launcher, func() {
				report, code := app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
				if tc.reject {
					if code != constants.ExitUnsafeRefused || report.Reason != "job_unverified" ||
						launcher.bootstraps != 0 || app.claudeAutomaticConsented() {
						t.Fatalf("oversized job changed choice or registration: %+v (exit %d)", report, code)
					}
					if _, err := os.Lstat(agent.path); !os.IsNotExist(err) {
						t.Fatalf("oversized binding was saved: %v", err)
					}
					return
				}
				if code != constants.ExitOK || report.Status != "active" || launcher.bootstraps != 1 {
					t.Fatalf("boundary-sized job was rejected: %+v (exit %d)", report, code)
				}
			})
			if tc.name == "confirmed_over_limit" {
				mkdirs(t, filepath.Dir(agent.path))
				if err := agent.writePlist(binding, false, false); exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("oversized confirmed plist was accepted: %v", err)
				}
			}
		})
	}
}

func TestClaudeAutomaticDisabledStatusExplainsUnresolvedJob(t *testing.T) {
	for reason, detail := range map[constants.ReloginAutomaticReason]string{
		constants.ReloginAutomaticJobBindingMissing: "Verify ownership",
		constants.ReloginAutomaticJobUnverified:     "Could not verify the scheduled job",
	} {
		t.Run(string(reason), func(t *testing.T) {
			report := claudeAutomaticReport{Status: constants.ReloginAutomaticDisabled, Reason: reason}
			got := report.message().Error()
			if !strings.HasPrefix(got, "Claude automatic login maintenance is off. ") || !strings.Contains(got, detail) {
				t.Fatalf("disabled status must show that maintenance is off and explain the cleanup issue: %q", got)
			}
		})
	}
}

func TestClaudeAutomaticMissingPlist(t *testing.T) {
	for _, loaded := range []bool{false, true} {
		t.Run(fmt.Sprintf("loaded_%t", loaded), func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			app.Env.GOOS = "darwin"
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
			agent := newAutomaticClaudeAgent(app.Env.Home)
			launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, loaded: loaded, interval: "60 seconds"}
			runner.With(launcher, func() {
				pass := func(context.Context, *App, func() bool) error {
					t.Fatal("status ran a pass")
					return nil
				}
				var wantStatusReason, wantReason constants.ReloginAutomaticReason = "job_not_registered", ""
				wantExit := constants.ExitOK
				if loaded {
					wantStatusReason = "job_binding_missing"
					wantExit, wantReason = constants.ExitUnsafeRefused, "job_binding_missing"
				}
				report, code := app.claudeAutomaticAction(t.Context(), "status", "", pass)
				if code != constants.ExitOK || report.Reason != wantStatusReason || report.Running {
					t.Fatalf("status with a missing plist: %+v (exit %d)", report, code)
				}
				report, code = app.claudeAutomaticAction(t.Context(), "disable", "", nil)
				if code != wantExit || report.Reason != wantReason || report.Status != "disabled" || app.claudeAutomaticConsented() {
					t.Fatalf("disable with a missing plist: %+v (exit %d)", report, code)
				}
				report, code = app.claudeAutomaticAction(t.Context(), "status", "", nil)
				if code != constants.ExitOK || report.Status != "disabled" || report.Running || report.Reason != wantReason {
					t.Fatalf("disabled status lost the pending cleanup: %+v (exit %d)", report, code)
				}
				code, output := captureStdout(t, func() int {
					return runUninstall(t.Context(), app, commonOpts{Yes: true, Format: formatJSON}, nil, binding.kae)
				})
				var result struct {
					Integrations string
					Items        []uninstallItem
				}
				if err := json.Unmarshal([]byte(output), &result); err != nil {
					t.Fatal(err)
				}
				if loaded {
					if code != constants.ExitUnsafeRefused || result.Integrations != "incomplete" || !slices.ContainsFunc(result.Items, func(item uninstallItem) bool {
						return item.Path == agent.path && item.Outcome == "unresolved" && item.Reason == string(wantReason)
					}) {
						t.Fatalf("uninstall missed the unresolved binding: %s", output)
					}
				} else if result.Integrations != "complete" {
					t.Fatalf("uninstall treated confirmed absence as unresolved: %s", output)
				}
			})
			if launcher.bootouts != 0 || launcher.loaded != loaded {
				t.Fatal("an unowned label was booted out")
			}
		})
	}
}

func TestClaudeAutomaticEnableRequiresRegistrationReadback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice *bool
	}{{"unset", nil}, {"disabled", new(false)}, {"accepted", new(true)}} {
		t.Run(tc.name, func(t *testing.T) {
			app, binding := automaticClaudeFixture(t)
			if tc.choice != nil {
				writeFile(t, app.ConfigPath, fmt.Sprintf("version = 1\nclaude_automatic_login_maintenance = %t\n", *tc.choice))
			}
			app.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
			agent := newAutomaticClaudeAgent(app.Env.Home)
			launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, interval: "60 seconds", missingAfterBootstrap: true}
			pass := func(context.Context, *App, func() bool) error {
				t.Fatal("unverified registration ran a pass")
				return nil
			}
			runner.With(launcher, func() {
				report, code := app.claudeAutomaticAction(t.Context(), "enable", binding.kae, pass)
				if code != constants.ExitError || report.Status != "unsupported" || report.Reason != "job_not_registered" || launcher.bootstraps != 1 {
					t.Fatalf("enable claimed success after missing registration readback: %+v (exit %d)", report, code)
				}
			})
			cfg, _, err := config.Load(app.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			choice := cfg.ClaudeAutomaticLoginMaintenance
			if cfg.ClaudeOrdinaryLoginObservation || (choice == nil) != (tc.choice == nil) || choice != nil && *choice != *tc.choice {
				t.Fatalf("failed enable did not restore the prior choice: %s", readFile(t, app.ConfigPath))
			}
			if saved, verified, err := agent.readBinding(); err != nil || saved != binding || verified {
				t.Fatalf("failed enable did not retain an inactive binding for cleanup: %+v, %v, %v", saved, verified, err)
			}
			image, err := os.Stat(binding.kae)
			if err != nil {
				t.Fatal(err)
			}
			if code := app.runClaudeAutomaticPass(t.Context(), binding, image, pass); code != 0 {
				t.Fatalf("unverified worker did not exit quietly: %d", code)
			}
			launcher.missingAfterBootstrap = false
			runner.With(launcher, func() {
				report, code := app.claudeAutomaticAction(t.Context(), "disable", "", nil)
				if code != 0 || report.Status != "disabled" || launcher.loaded || launcher.bootouts != 1 {
					t.Fatalf("disable could not recover the leftover registration: %+v (exit %d)", report, code)
				}
			})
			if _, err := os.Lstat(agent.path); !os.IsNotExist(err) {
				t.Fatalf("disable left the inactive binding behind: %v", err)
			}
		})
	}
}

func TestClaudeAutomaticPassIsBoundedExclusiveAndRevocable(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	ctx := t.Context()
	info, err := os.Stat(binding.kae)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeFile(t, agent.path, string(agent.plist(binding)))
	writer := testAppAtHome(app.Env.Home, nil)
	writer.Env.LookPath = func(string) (string, error) { return binding.toolPath, nil }
	newBinary := filepath.Join(app.Env.Home, "kae-new")
	if err := os.WriteFile(newBinary, []byte("new executable fixture\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &runnertest.Fake{}
	app.openTerminal = func() (*textui.Terminal, bool) {
		t.Fatal("scheduled worker tried to prompt")
		return nil, false
	}
	pass := func(passCtx context.Context, worker *App, allowed func() bool) error {
		calls++
		deadline, ok := passCtx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 45*time.Second || !allowed() {
			t.Fatalf("missing pass budget or consent: %v", deadline)
		}
		if _, ok := worker.terminal(); ok {
			t.Fatal("one-shot worker has an interactive terminal")
		}
		if path, err := worker.Env.LookPath("claude"); err != nil || path != binding.toolPath {
			t.Fatalf("worker did not use the bound binary: %q, %v", path, err)
		}
		another := func(context.Context, *App, func() bool) error {
			t.Fatal("overlapping pass ran")
			return nil
		}
		if got := app.runClaudeAutomaticPass(ctx, binding, info, another); got != 0 {
			t.Fatalf("overlap should be a no-op: exit %d", got)
		}
		runner.With(fake, func() {
			report, code := writer.claudeAutomaticAction(ctx, "disable", "", nil)
			if code != constants.ExitLockBusy || report.Status != "disabled" || allowed() ||
				worker.Config.ClaudeAutomaticLoginMaintenance == nil || !*worker.Config.ClaudeAutomaticLoginMaintenance {
				t.Fatalf("exchange still allowed after on-disk revocation: %+v (exit %d)", report, code)
			}
			report, code = writer.claudeAutomaticAction(ctx, "enable", newBinary, another)
			if code != constants.ExitLockBusy || report.Status != "unsupported" || allowed() {
				t.Fatalf("failed re-enable rearmed the old pass: %+v (exit %d)", report, code)
			}
		})
		return nil
	}
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	if got := app.runClaudeAutomaticPass(ctx, binding, info, pass); got != 0 || calls != 0 {
		t.Fatalf("Codex-only consent ran a Claude pass: exit %d, calls %d", got, calls)
	}
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	app.Config, _, err = config.Load(app.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, agent.path, string(agent.plist(automaticAgentBinding{kae: newBinary, toolPath: binding.toolPath})))
	if got := app.runClaudeAutomaticPass(ctx, binding, info, pass); got != 0 || calls != 0 {
		t.Fatalf("a stale binding ran with the new job's consent: exit %d, calls %d", got, calls)
	}
	writeFile(t, agent.path, string(agent.plist(binding)))
	if got := app.runClaudeAutomaticPass(ctx, binding, info, pass); got != 0 || calls != 1 {
		t.Fatalf("expected exactly one pass: exit %d, calls %d", got, calls)
	}
	if fake.Name != "" {
		t.Fatalf("actions contacted launchctl while the pass held the lease: %s %q", fake.Name, fake.Args)
	}
	if got := app.runClaudeAutomaticPass(ctx, binding, info, pass); got != 0 || calls != 1 {
		t.Fatalf("revoked consent ran another pass: exit %d, calls %d", got, calls)
	}
	held, err := lock.Acquire(app.Paths.LocksDir(), automaticClaudeWatchLock)
	if err != nil {
		t.Fatalf("one-shot worker left its lock held: %v", err)
	}
	held.Release()
}

func automaticClaudeFixture(t *testing.T) (*App, automaticAgentBinding) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !trustedAutomaticDirectory(home, false) {
		t.Skip("secure automatic job paths require a trusted temporary directory")
	}
	app := testAppAtHome(home, nil)
	// Keep executable discovery inside the fixture home.
	app.Env.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	saved := automaticToolSystemDirs
	automaticToolSystemDirs = nil
	t.Cleanup(func() { automaticToolSystemDirs = saved })
	writeFile(t, app.ConfigPath, "version = 1\n")
	mkdirs(t, filepath.Join(home, "Library"))
	binding := automaticAgentBinding{kae: filepath.Join(home, "kae"), toolPath: filepath.Join(home, "claude")}
	for _, path := range []string{binding.kae, binding.toolPath} {
		if err := os.WriteFile(path, []byte("fixture\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return app, binding
}

type claudeLaunchctlFixture struct {
	runnertest.Fake
	t                     *testing.T
	app                   *App
	agent                 automaticReloginAgent
	binding               automaticAgentBinding
	loaded                bool
	bootstraps, bootouts  int
	interval              string
	missingAfterBootstrap bool
	beforePrint           func()
	beforeBootstrap       func()
}

func (f *claudeLaunchctlFixture) Run(ctx context.Context, req runner.Request) runner.Result {
	return runnertest.Answer(ctx, req, f.answer, nil)
}

func (f *claudeLaunchctlFixture) answer(_ context.Context, name string, args ...string) (string, string, int) {
	f.t.Helper()
	label := f.agent.domain + "/com.webkaz-labs.kagikae.login-maintenance.claude"
	if name != "/bin/launchctl" {
		f.t.Fatalf("unexpected subprocess: %s %q", name, args)
	}
	switch {
	case slices.Equal(args, []string{"print", label}):
		if f.beforePrint != nil {
			f.beforePrint()
		}
		if !f.loaded || f.missingAfterBootstrap {
			return "", "Could not find service", 113
		}
		return fmt.Sprintf("\tpath = %s\n\tprogram = %s\n\tstate = not running\n\targuments = {\n\t\t%s\n\t\t__relogin-automatic-claude-pass\n\t\t%s\n\t}\n\trun interval = %s\n",
			f.agent.path, f.binding.kae, f.binding.kae, f.binding.toolPath, f.interval), "", 0
	case slices.Equal(args, []string{"bootstrap", f.agent.domain, f.agent.path}):
		if f.beforeBootstrap != nil {
			f.beforeBootstrap()
		}
		if !f.app.claudeAutomaticConsented() {
			f.t.Fatal("bootstrap before consent was persisted")
		}
		if saved, verified, err := f.agent.readBinding(); err != nil || saved != f.binding || verified {
			f.t.Fatalf("bootstrap did not use the inactive binding: %+v, %v, %v", saved, verified, err)
		}
		f.bootstraps++
		f.loaded = true
	case slices.Equal(args, []string{"bootout", label}):
		if f.app.claudeAutomaticConsented() {
			f.t.Fatal("bootout before revocation was persisted")
		}
		f.bootouts++
		f.loaded = false
	default:
		f.t.Fatalf("unexpected launchctl argv: %q", args)
	}
	return "", "", 0
}
