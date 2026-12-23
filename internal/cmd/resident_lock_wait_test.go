package cmd

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The process a switch or a rollback waited for can have changed the live account or
// restarted the daemon. What kae then does about the resident processes follows what it
// finds once it holds the lock (docs/ARCHITECTURE.md § Locking), and no line is said
// twice.
func TestResidentsArePlannedAgainAfterALockWait(t *testing.T) {
	const observed, unasked = constants.ResidentObservedDiffers, constants.ResidentObservedPresent
	use := func(name string) func(*testing.T, *residentFixture, commonOpts) (int, string, string) {
		return func(t *testing.T, f *residentFixture, opts commonOpts) (int, string, string) {
			return captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, opts, constants.ToolCodex, name)
			})
		}
	}
	rollback := func(t *testing.T, f *residentFixture, opts commonOpts) (int, string, string) {
		return f.rollback(t, opts)
	}
	live := func(id string) func(*testing.T, *residentFixture) {
		return func(t *testing.T, f *residentFixture) {
			writeFile(t, filepath.Join(f.app.Env.Home, ".codex", "auth.json"), codexChatGPTAuth(id, "codex-during-token"))
		}
	}
	daemonNow := func(id string) func(*testing.T, *residentFixture) {
		return func(_ *testing.T, f *residentFixture) { f.daemon.holds(id) }
	}
	for _, tc := range []struct {
		name     string
		rollback bool // to side, with main live; otherwise kae use codex use, with side live
		use      string
		opts     commonOpts
		daemon   string // the account the daemon holds before the wait
		slow     bool   // the daemon has just started (slowDaemon)
		chatGPT  bool
		during   func(*testing.T, *residentFixture)
		want     []residentEntry
		says     []string
		restarts int
	}{
		{
			name: "use, daemon left the target", use: "main", daemon: residentMain, during: daemonNow(residentSide),
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{noticeRestart, warnSession, noteRestarted}, restarts: 1,
		},
		{
			name: "use, daemon reached the target", use: "main", daemon: residentSide, during: daemonNow(residentMain),
			want: []residentEntry{daemonEntry(constants.ResidentObservedMatches, constants.ResidentOutcomeNone), sessionEntry},
			says: []string{noticeRestart, warnSession},
		},
		{
			name: "use, nothing changed", use: "main", daemon: residentSide, during: func(*testing.T, *residentFixture) {},
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{noticeRestart, warnSession, noteRestarted}, restarts: 1,
		},
		{
			name: "use, daemon just started", use: "main", daemon: residentSide, slow: true, during: func(*testing.T, *residentFixture) {},
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{noteDaemonWait, noticeRestart, warnSession, noteRestarted}, restarts: 1,
		},
		{
			name: "rollback, daemon just started", rollback: true, daemon: residentMain, slow: true, during: func(*testing.T, *residentFixture) {},
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{noteDaemonWait, rbNoticeRestart, rbWarnSession, rbNoteRestarted}, restarts: 1,
		},
		{
			name: "use --no-restart, live account changed", use: "side", opts: commonOpts{NoRestart: true}, daemon: residentSide, during: live(residentMain),
			want: []residentEntry{daemonEntry(unasked, constants.ResidentOutcomeOptedOut), sessionEntry},
			says: []string{warnOptedOut, warnSession},
		},
		{
			name: "use, live account changed under the desktop app", use: "side", chatGPT: true, opts: commonOpts{Yes: true}, during: live(residentMain),
			want: []residentEntry{
				daemonEntry(constants.ResidentObservedAbsent, constants.ResidentOutcomeNone),
				appEntry(constants.ResidentObservedRunning, constants.ResidentOutcomeRelaunched), sessionEntry,
			},
			says: []string{appNoticeAheadYes, warnSession, appNoteRelaunched},
		},
		{
			name: "use, live account reached the target under the desktop app", use: "main", chatGPT: true, opts: commonOpts{Yes: true}, during: live(residentMain),
			want: []residentEntry{daemonEntry(constants.ResidentObservedAbsent, constants.ResidentOutcomeNone)},
			says: []string{appNoticeAheadYes, warnSession},
		},
		{
			name: "rollback, daemon left the target", rollback: true, daemon: residentSide, during: daemonNow(residentMain),
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{rbNoticeRestart, rbWarnSession, rbNoteRestarted}, restarts: 1,
		},
		{
			name: "rollback, nothing changed", rollback: true, daemon: residentMain, during: func(*testing.T, *residentFixture) {},
			want: []residentEntry{daemonEntry(observed, constants.ResidentOutcomeRestarted), sessionEntry},
			says: []string{rbNoticeRestart, rbWarnSession, rbNoteRestarted}, restarts: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *residentFixture
			run := use(tc.use)
			if tc.rollback {
				f, run = newRollbackFixture(t), rollback
			} else {
				f = newResidentFixture(t)
			}
			switch {
			case tc.slow:
				f.slowDaemon(t, tc.daemon)
			case tc.daemon != "":
				f.withDaemon(t, tc.daemon)
			}
			var app *fakeChatGPT
			if tc.chatGPT {
				app = f.withChatGPT(t)
			}
			f.stubRestart(t, f.restartTo(t))
			busyLock(t, f.app, constants.ToolCodex, func() { tc.during(t, f) })
			tc.opts.Format = formatJSON
			code, stdout, stderr := run(t, f, tc.opts)
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			var got map[string][]residentEntry
			if tc.rollback {
				got = rollbackResidents(t, stdout)
			} else {
				got = codexResidents(t, stdout, "switch_report")
			}
			if !reflect.DeepEqual(got[constants.ToolCodex], tc.want) {
				t.Errorf("codex residents = %+v, want %+v", got[constants.ToolCodex], tc.want)
			}
			for _, line := range tc.says {
				if n := strings.Count(stderr, line+"\n"); n != 1 {
					t.Errorf("said %q %d times, want once:\n%s", line, n, stderr)
				}
			}
			if f.restartCount() != tc.restarts {
				t.Errorf("restarted %d times, want %d", f.restartCount(), tc.restarts)
			}
			if relaunch := slices.Contains(tc.want, appEntry(constants.ResidentObservedRunning, constants.ResidentOutcomeRelaunched)); app != nil && (app.quits() == 1) != relaunch {
				t.Errorf("the app was quit %d times, want relaunch = %t", app.quits(), relaunch)
			}
			assertNoResidentPII(t, stdout, stderr)
		})
	}
}
