package cmd

import (
	"bytes"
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

func TestAutomaticReloginAgentDoesNotStartForeignRegistration(t *testing.T) {
	a := newAutomaticReloginAgent(t.TempDir())
	fake := &runnertest.Fake{Stdout: "path = /unrelated/agent.plist\nstate = running\n"}
	saved := runner.Default
	runner.Default = fake
	t.Cleanup(func() { runner.Default = saved })
	if err := a.start(t.Context()); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("foreign registration accepted: %v", err)
	}
	if fake.Name != "/bin/launchctl" || !slices.Equal(fake.Args, []string{"print", a.domain + "/" + automaticReloginLabel}) {
		t.Fatalf("unexpected launchctl command: %s %q", fake.Name, fake.Args)
	}
}
