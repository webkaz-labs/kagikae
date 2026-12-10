package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// codexSwitchRow decodes the single codex result of a switch report: whether the
// switch applied, what it says about open sessions, and its residents.
func codexSwitchRow(t *testing.T, out string) (applied bool, adoption string, hasAdoption bool, residents []residentEntry) {
	t.Helper()
	var report struct {
		Results []map[string]json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Results) != 1 {
		t.Fatalf("invalid report: %v: %s", err, out)
	}
	row := report.Results[0]
	if err := json.Unmarshal(row["applied"], &applied); err != nil {
		t.Fatalf("applied: %v: %s", err, out)
	}
	if raw, ok := row["session_adoption"]; ok {
		hasAdoption = true
		if err := json.Unmarshal(raw, &adoption); err != nil {
			t.Fatalf("session_adoption: %v: %s", err, out)
		}
	}
	if err := json.Unmarshal(row["residents"], &residents); err != nil {
		t.Fatalf("residents: %v: %s", err, out)
	}
	return applied, adoption, hasAdoption, residents
}

// After a shared codex switch the report keeps the three routes apart: the
// daemon entry describes only the official managed daemon of the real home, the
// session entry stands for terminals outside it (a direct codex --no-daemon
// terminal among them), and no daemon outcome, a completed restart included,
// turns the open sessions' adoption into anything but unverified. A preview
// claims nothing about adoption.
func TestCodexSwitchRoutesNeverClaimSessionAdoption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		daemon string // account the fake daemon holds; "" for none
		opts   commonOpts
		stub   bool
		want   residentEntry
	}{
		{"restarted", residentSide, commonOpts{}, true, daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted)},
		{"matches", residentMain, commonOpts{}, false, daemonEntry(constants.ResidentObservedMatches, constants.ResidentOutcomeNone)},
		{"absent", "", commonOpts{}, false, daemonEntry(constants.ResidentObservedAbsent, constants.ResidentOutcomeNone)},
		{"opted_out", residentSide, commonOpts{NoRestart: true}, false, daemonEntry(constants.ResidentObservedPresent, constants.ResidentOutcomeOptedOut)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			if tc.daemon != "" {
				f.withDaemon(t, tc.daemon)
			}
			if tc.stub {
				f.stubRestart(t, f.restartTo(t))
			}
			opts := tc.opts
			opts.Format = formatJSON
			stdout, _ := f.use(t, context.Background(), opts, constants.ToolCodex, "main")
			applied, adoption, has, residents := codexSwitchRow(t, stdout)
			if !applied || !has || adoption != constants.SwitchSessionAdoptionUnverified {
				t.Errorf("applied=%v session_adoption=%q (present %v), want applied with %q: %s",
					applied, adoption, has, constants.SwitchSessionAdoptionUnverified, stdout)
			}
			if want := []residentEntry{tc.want, sessionEntry}; len(residents) != 2 || residents[0] != want[0] || residents[1] != want[1] {
				t.Errorf("residents = %+v, want %+v", residents, want)
			}

			// The text report states the same caveat under the switched line.
			f2 := newResidentFixture(t)
			if tc.daemon != "" {
				f2.withDaemon(t, tc.daemon)
			}
			if tc.stub {
				f2.stubRestart(t, f2.restartTo(t))
			}
			text, _ := f2.use(t, context.Background(), tc.opts, constants.ToolCodex, "main")
			if !strings.Contains(text, "Switched codex -> main\n") || !strings.Contains(text, "  New login in open sessions unverified\n") {
				t.Errorf("text report lacks the unverified adoption line:\n%s", text)
			}
		})
	}
	t.Run("dry-run", func(t *testing.T) {
		f := newResidentFixture(t)
		f.withDaemon(t, residentSide)
		stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON, DryRun: true}, constants.ToolCodex, "main")
		applied, _, has, residents := codexSwitchRow(t, stdout)
		if applied || has {
			t.Errorf("a preview reports applied=%v or session_adoption: %s", applied, stdout)
		}
		if len(residents) == 0 || residents[0].Kind != constants.ResidentKindDaemon || residents[len(residents)-1] != sessionEntry {
			t.Errorf("preview residents = %+v, want the daemon entry first and the session entry last", residents)
		}
	})
}

// The account-scoped home that kae run codex prepares for its own App Server is
// not the official managed daemon's home. A shell inside such a launch exports
// that home, and a server answering there already holds the target; a switch
// still probes and restarts only the real home's daemon and never connects to
// the kae run server.
func TestCodexSwitchIgnoresTheKaeRunServerHome(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	realSpec := f.holder.ResidentDaemon(f.app.Env)
	runHome := f.app.codexSharedRunHome("main")
	if err := os.MkdirAll(runHome, 0o700); err != nil {
		t.Fatal(err)
	}
	inner, innerLookup := f.app.Env.Getenv, f.app.Env.LookupEnv
	f.app.Env.Getenv = func(key string) string {
		if key == "CODEX_HOME" {
			return runHome
		}
		return inner(key)
	}
	f.app.Env.LookupEnv = func(key string) (string, bool) {
		if key == "CODEX_HOME" {
			return runHome, true
		}
		return innerLookup(key)
	}
	runServer := startFakeDaemon(t, accountReadReply(residentMain))
	linkSocket(t, f.app, f.holder, runServer.socket)
	canonical, err := filepath.EvalSymlinks(runHome)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.holder.ResidentDaemon(f.app.Env).Socket; !strings.HasPrefix(got, canonical) {
		t.Fatalf("fixture: run-home socket %s is not under %s", got, canonical)
	}

	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	if n := runServer.accepted.Load(); n != 0 {
		t.Errorf("the kae run server home was probed %d times", n)
	}
	wantCodexResidents(t, stdout, daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
	if f.restartCount() != 1 {
		t.Fatalf("restarted %d times, want once", f.restartCount())
	}
	if want := strings.TrimPrefix(realSpec.Env[0], "CODEX_HOME="); f.restarts[0].codexHome != want {
		t.Errorf("the restart sees CODEX_HOME=%s, want the real home %s", f.restarts[0].codexHome, want)
	}
}
