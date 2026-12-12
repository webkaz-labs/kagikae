package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func TestAutomaticReloginDeclineAndStaleAcceptance(t *testing.T) {
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "version = 1\n# keep this comment\n")
	if err := app.setAutomaticRelogin(t.Context(), "decline"); err != nil {
		t.Fatal(err)
	}
	declined := readFile(t, app.ConfigPath)
	if app.Config.AutomaticLoginMaintenance == nil || *app.Config.AutomaticLoginMaintenance ||
		!strings.Contains(declined, "# keep this comment") {
		t.Fatalf("decline did not save the choice and preserve the comment: %q", declined)
	}
	if err := app.setAutomaticRelogin(t.Context(), "accept"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, app.ConfigPath); got != declined {
		t.Fatalf("stale acceptance changed config: %q", got)
	}
	agent := newAutomaticReloginAgent(app.Env.Home)
	if _, err := os.Lstat(agent.path); !os.IsNotExist(err) {
		t.Fatalf("stale acceptance prepared a job: %v", err)
	}
}

func TestAutomaticReloginServiceRequiresConsentBeforeTakingWatchLock(t *testing.T) {
	app := testApp(t, nil)
	held, err := lock.Acquire(app.Paths.LocksDir(), reloginWatchLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ticks := make(chan time.Time)
	close(ticks)
	if got := runReloginWatchWithConsent(t.Context(), app, commonOpts{}, ticks, func() bool { return false }); got != constants.ExitOK {
		t.Fatalf("service without consent tried to start: exit %d", got)
	}
}

func TestAutomaticReloginAgentAcceptsOnlyItsOwnPlist(t *testing.T) {
	a := newAutomaticReloginAgent(filepath.Join(t.TempDir(), "ampersand & space"))
	binding := automaticAgentBinding{"/trusted path/kae", "/trusted/path/codex"}
	data := a.plist(binding)
	if read, err := a.parse(data); err != nil || read != binding {
		t.Fatalf("could not read generated job: %+v %v", read, err)
	}
	foreign := bytes.Replace(data, []byte(automaticReloginServiceCommand), []byte("relogin"), 1)
	if _, err := a.parse(foreign); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("foreign job accepted: %v", err)
	}
}

func TestAutomaticReloginSkipsClaudeInventory(t *testing.T) {
	app := testApp(t, nil)
	writeFile(t, filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml"), "invalid")
	next := 0
	report, err := app.checkReloginWatchMode(t.Context(), &next, func() bool { return true }, "")
	if err != nil || len(report.Accounts) != 0 {
		t.Fatalf("Codex-only watch read Claude's broken inventory: %+v %v", report.Accounts, err)
	}
}

func TestAutomaticReloginForegroundKeepsCodexRows(t *testing.T) {
	app := testApp(t, nil)
	dir := app.Paths.AccountDir(constants.ToolCodex, "main")
	if err := account.Save(dir, account.Account{Tool: constants.ToolCodex, Name: "main"}); err != nil {
		t.Fatal(err)
	}
	next := 0
	for _, tc := range []struct{ record, status string }{
		{"", constants.ReloginWatchAutomatic},
		{fmt.Sprintf(`{"schema_version":1,"attempted_at":{"main":%q}}`, app.Now().Format(time.RFC3339)), constants.ReloginWatchRetryLater},
		{"invalid", constants.ReloginWatchUnavailable},
	} {
		if tc.record != "" {
			writeFile(t, filepath.Join(app.Paths.StateDir, reloginWatchRetryFile), tc.record)
		}
		report, err := app.checkReloginWatchMode(t.Context(), &next, nil, constants.ReloginWatchAutomatic)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != tc.status {
			t.Fatalf("read-only watch = %+v %v, want %s", report.Accounts, err, tc.status)
		}
	}
}

func TestAutomaticReloginAgentDoesNotStartForeignRegistration(t *testing.T) {
	a := newAutomaticReloginAgent(t.TempDir())
	binding := automaticAgentBinding{"/trusted/kae", "/trusted/codex"}
	fake := &runnertest.Fake{Stdout: fmt.Sprintf("\tpath = %s\n\tprogram = /unrelated/program\n\tstate = running\n\targuments = {\n\t\t%s\n\t\t%s\n\t\t%s\n\t}\n",
		a.path, binding.kae, automaticReloginServiceCommand, binding.toolPath)}
	saved := runner.Default
	runner.Default = fake
	t.Cleanup(func() { runner.Default = saved })
	if err := a.start(t.Context(), binding); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("foreign registration accepted: %v", err)
	}
	if fake.Name != "/bin/launchctl" || !slices.Equal(fake.Args, []string{"print", a.domain + "/" + automaticReloginLabel}) || fake.Dir != runner.SystemDir {
		t.Fatalf("unexpected launchctl command: %s %q in %q", fake.Name, fake.Args, fake.Dir)
	}
}

func TestAutomaticReloginAgentSeparatesMissingAndUnconfirmedRegistration(t *testing.T) {
	binding := automaticAgentBinding{"/trusted/kae", "/trusted/codex"}
	agent := newAutomaticReloginAgent(t.TempDir())
	for _, tc := range []struct {
		name     string
		code     int
		stderr   string
		canceled bool
		missing  bool
	}{
		{"missing service", 113, "Could not find service", false, true},
		{"unavailable domain", 113, "Could not find domain", false, false},
		{"canceled lookup", 113, "Could not find service", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &runnertest.Fake{Code: tc.code, Stderr: tc.stderr}
			runner.With(fake, func() {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.canceled {
					cancel()
				}
				_, err := agent.loaded(ctx, binding)
				if err == nil || errors.Is(err, os.ErrNotExist) != tc.missing {
					t.Fatalf("lookup returned %v, want missing=%v", err, tc.missing)
				}
			})
		})
	}
}
