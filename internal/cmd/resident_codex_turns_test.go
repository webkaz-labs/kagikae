package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestUseCodexWaitsForObservedTurnsBeforeSwitch(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		human, long  bool
		japanese     bool
		notes        []string
	}{
		{name: "account", target: constants.ToolCodex},
		{name: "profile", target: "all"},
		{name: "bare profile"},
		{name: "text", target: constants.ToolCodex, human: true, notes: []string{
			"Waiting for active Codex turns to finish before switching.",
		}},
		// The wait can let a Claude conversation open, so the profile counts again.
		{name: "profile text", target: "all", human: true, notes: []string{
			"Waiting for active Codex turns to finish before switching.",
		}},
		{name: "long text", target: constants.ToolCodex, human: true, long: true, notes: []string{
			"Waiting for active Codex turns to finish before switching.",
			"Waiting for active Codex turns (30 seconds elapsed).",
			"Waiting for active Codex turns (65 seconds elapsed).",
		}},
		{name: "long Japanese text", target: constants.ToolCodex, human: true, long: true, japanese: true, notes: []string{
			"アカウントを切り替える前に、実行中の Codex ターンが終わるのを待っています。",
			"実行中の Codex ターンが終わるのを待っています（30 秒経過）。",
			"実行中の Codex ターンが終わるのを待っています（65 秒経過）。",
		}},
		{name: "long JSON", target: constants.ToolCodex, long: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			testUseCodexWaitsForObservedTurns(t, tc.target, tc.human, tc.long, tc.notes)
		})
	}
}

func testUseCodexWaitsForObservedTurns(t *testing.T, target string, human, long bool, wantNotes []string) {
	t.Helper()
	f := newResidentFixture(t)
	f.app.codexTurnPollInterval = time.Nanosecond
	authPath := filepath.Join(f.app.Env.Home, ".codex", "auth.json")
	var reads atomic.Int32
	var earlyWrite atomic.Bool
	activeAt := []int{0}
	if long {
		activeAt = []int{0, 29, 30, 31, -12, 59, 65}
	}
	start := f.app.Now()
	f.app.Now = func() time.Time {
		n := int(reads.Load())
		if n > len(activeAt) {
			return start.Add(100 * time.Second)
		}
		return start.Add(time.Duration(activeAt[max(n-1, 0)]) * time.Second)
	}
	f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
		switch {
		case strings.Contains(msg, `"method":"thread/loaded/list"`):
			// The daemon also holds a conversation that ended in a system error;
			// its newest turn ended, so it must not make the status unavailable.
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":["fixture-thread","broken-thread"]}}`))
		case strings.Contains(msg, `"method":"thread/read"`) && strings.Contains(msg, `"threadId":"broken-thread"`):
			if !strings.Contains(msg, `"threadId":"broken-thread","includeTurns":false`) {
				t.Errorf("unexpected thread/read parameters: %s", msg)
			}
			_ = p.Send(wsrpctest.Text(`{"id":4,"result":{"thread":{"id":"broken-thread","status":{"type":"systemError"}}}}`))
		case strings.Contains(msg, `"method":"thread/turns/list"`):
			// Only the system-error thread's newest turn is read, and it ended.
			if !strings.Contains(msg, `"threadId":"broken-thread"`) || !strings.Contains(msg, `"itemsView":"notLoaded"`) {
				t.Errorf("unexpected thread/turns/list parameters: %s", msg)
			}
			_ = p.Send(wsrpctest.Text(`{"id":6,"result":{"data":[{"status":"failed","completedAt":100}]}}`))
		case strings.Contains(msg, `"method":"thread/read"`):
			if !strings.Contains(msg, `"threadId":"fixture-thread","includeTurns":false`) {
				t.Errorf("unexpected thread/read parameters: %s", msg)
			}
			if current, err := os.ReadFile(authPath); err != nil || !strings.Contains(string(current), residentSide) {
				earlyWrite.Store(true)
			}
			status := `"type":"active","activeFlags":["waitingOnApproval"]`
			if int(reads.Add(1)) > len(activeAt) {
				status = `"type":"idle"`
			}
			_ = p.Send(wsrpctest.Text(fmt.Sprintf(`{"id":3,"result":{"thread":{"id":"fixture-thread","status":{%s},"preview":"CONTENT-CANARY"}}}`, status)))
		default:
			return false
		}
		return true
	})
	f.stubRestart(t, f.restartTo(t))
	openedDuringWait := human && target == "all"
	if openedDuringWait {
		registryReads := 0
		f.app.claudeRegistry = func() claudeadapter.RegistryReading {
			registryReads++
			reading := claudeadapter.RegistryReading{State: constants.SessionAvailable}
			if registryReads > 1 {
				reading.Sessions = []claudeadapter.RegistrySession{{SessionID: "late", PID: 1}}
			}
			return reading
		}
		f.app.processList = func() ([]processEntry, bool) { return nil, true }
	}

	ctx, stages := recordStages(t)
	code, stdout, stderr := captureBoth(t, func() int {
		opts := commonOpts{Format: formatJSON}
		if human {
			opts.Format = formatText
		}
		if target == "" {
			return runUseBare(ctx, f.app, opts, false, "main", false)
		}
		return runSwitch(ctx, f.app, opts, target, "main")
	})
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	if counted := strings.Contains(stderr, "could not tell whether 1 open Claude conversation"); counted != openedDuringWait {
		t.Errorf("a conversation opened during the wait: counted = %t, want %t: %s", counted, openedDuringWait, stderr)
	}
	if !human {
		var results []switchResult
		if target == "" {
			results = decodeReport[bareUseReport](t, stdout, "apply_report").Results
		} else {
			results = decodeReport[switchReport](t, stdout, "switch_report").Results
		}
		adoptionUnverified := false
		for _, result := range results {
			if result.Tool == constants.ToolCodex {
				adoptionUnverified = result.Applied && result.SessionAdoption == constants.SwitchSessionAdoptionUnverified
			}
		}
		if !adoptionUnverified {
			t.Fatal("the Codex restart report did not distinguish the applied default from session adoption")
		}
	}
	if !reflect.DeepEqual(*stages, []operationStage{codexTurnWaiting, codexTurnChecked}) {
		t.Fatalf("operation stages: %v", *stages)
	}
	if earlyWrite.Load() || int(reads.Load()) != len(activeAt)+2 || f.liveAccountID(t) != residentMain || f.restartCount() != 1 {
		t.Fatalf("switch sequence: early write %v, reads %d, restarts %d", earlyWrite.Load(), reads.Load(), f.restartCount())
	}
	var notes []string
	for line := range strings.Lines(stderr) {
		note, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "kae: note: ")
		if ok && (strings.HasPrefix(note, "Waiting for active Codex turns") || strings.Contains(note, "実行中の Codex ターン")) {
			notes = append(notes, note)
		}
	}
	if !slices.Equal(notes, wantNotes) || strings.Contains(stdout+stderr, "CONTENT-CANARY") ||
		strings.Contains(stdout+stderr, "fixture-thread") || strings.Contains(stdout+stderr, "broken-thread") {
		t.Fatalf("unexpected output:\n%s\n%s", stdout, stderr)
	}
}

func TestUseCodexTurnObservationRefusesWithoutMutation(t *testing.T) {
	for _, test := range []struct {
		name, reason, list string
		unknownOwner       bool
		cancelOnRead       bool
		profile            bool
		lateStatusFailure  bool
		lateDeadline       bool
		unreadableFor      time.Duration
		noCommand          bool
		socketGone         bool
		otherProcess       bool
		unidentified       bool
		// repeats is whether the final check tries again until its limit.
		repeats bool
		// count is the server's count of running turns, from the final check on
		// when late.
		count             string
		wantScans         int32
		wantStatusQueries int
	}{
		{name: "unmanaged", reason: constants.CodexTurnStatusUnavailable, unknownOwner: true, wantStatusQueries: 2},
		{name: "no codex command", reason: constants.CodexTurnStatusUnavailable, noCommand: true},
		{name: "unreadable", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"error":{"code":-32601,"message":"CONTENT-CANARY"}}`},
		// A list that never ends stays unreadable, so the check repeats it until its limit.
		{name: "truncated", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"result":{"data":[],"nextCursor":"repeated"}}`, unreadableFor: 250 * time.Millisecond},
		// A socket that disappears does not show that its daemon's turn ended.
		{name: "socket gone", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"result":{"data":["fixture-thread"]}}`, unreadableFor: 250 * time.Millisecond, socketGone: true},
		{name: "deadline", reason: constants.CodexTurnWaitTimeout, list: `{"id":2,"result":{"data":["fixture-thread"]}}`},
		{name: "canceled", reason: constants.CodexTurnWaitCanceled, cancelOnRead: true},
		{name: "late active", reason: constants.CodexTurnStarted, list: `{"id":2,"result":{"data":["fixture-thread"]}}`, wantScans: 2, wantStatusQueries: 2},
		{name: "late active profile", reason: constants.CodexTurnStarted, list: `{"id":2,"result":{"data":["fixture-thread"]}}`, profile: true, wantScans: 2, wantStatusQueries: 2},
		{name: "late active among unreadable", reason: constants.CodexTurnStarted, list: `{"id":2,"result":{"data":["bad/id","fixture-thread"]}}`, wantScans: 2, wantStatusQueries: 2},
		{name: "late unreadable", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"error":{"code":-32601,"message":"CONTENT-CANARY"}}`, wantScans: 2, wantStatusQueries: 2},
		{name: "late running count", reason: constants.CodexTurnStarted, count: "1", wantScans: 2, wantStatusQueries: 2},
		{name: "late unmanaged", reason: constants.CodexTurnStatusUnavailable, lateStatusFailure: true, wantScans: 1, wantStatusQueries: 3},
		{name: "late canceled", reason: constants.CodexTurnWaitCanceled, cancelOnRead: true, wantScans: 2, wantStatusQueries: 2},
		{name: "late deadline", reason: constants.CodexTurnStatusUnavailable, lateDeadline: true, wantScans: 1, wantStatusQueries: 2},
		// A connection that reached another process is not read. The daemon is
		// identified again, here as an unmanaged one so that the check ends.
		{name: "late other process", reason: constants.CodexTurnStatusUnavailable, otherProcess: true, wantScans: 1, wantStatusQueries: 4},
		// A daemon that keeps failing to be identified is tried until the limit.
		{name: "late unidentified", reason: constants.CodexTurnStatusUnavailable, unidentified: true, repeats: true, wantScans: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.otherProcess && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
				t.Skip("requires Unix peer PID support")
			}
			f := newResidentFixture(t)
			late := strings.HasPrefix(test.name, "late ")
			var scans atomic.Int32
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.reason == constants.CodexTurnWaitTimeout {
				f.app.codexTurnWaitTimeout = 250 * time.Millisecond
			}
			if test.unreadableFor > 0 {
				f.app.codexTurnUnreadableTimeout = test.unreadableFor
				f.app.codexTurnPollInterval = time.Nanosecond
			}
			if test.repeats || test.unknownOwner || test.lateStatusFailure || test.otherProcess {
				f.app.codexTurnPollInterval = time.Nanosecond
			}
			if test.lateDeadline || test.repeats {
				f.app.codexTurnFinalTimeout = 500 * time.Millisecond
			}
			d := f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
				if strings.Contains(msg, `"method":"thread/loaded/list"`) {
					n := scans.Add(1)
					if late && n == 2 && !lock.ExistingBusy(f.app.Paths.LocksDir(), constants.ToolCodex) {
						t.Error("late turn observation ran without the tool lock")
					}
					if test.cancelOnRead && (!late || n == 2) {
						cancel()
					} else {
						list := test.list
						if list == "" || (late && n == 1) {
							list = `{"id":2,"result":{"data":[]}}`
						}
						var req struct{ ID int }
						if json.Unmarshal([]byte(msg), &req) != nil {
							t.Error("invalid thread listing request")
						}
						reply := strings.Replace(list, `"id":2`, fmt.Sprintf(`"id":%d`, req.ID), 1)
						_ = p.Send(wsrpctest.Text(reply))
					}
					return true
				}
				if strings.Contains(msg, `"method":"thread/read"`) {
					if test.socketGone {
						_ = os.Remove(f.holder.ResidentDaemon(f.app.realHomeEnv()).Socket)
					}
					_ = p.Send(activeThreadReply())
					return true
				}
				if test.count != "" && strings.Contains(msg, `"method":"server/diagnostics"`) && (!late || scans.Load() == 2) {
					_ = p.Send(turnCountReply(msg, test.count))
					return true
				}
				return false
			})
			statusQuery := f.app.daemonStatusQuery
			statusCalls := 0
			otherDials := 0
			var finalDeadline time.Time
			var expiredFinalDial bool
			f.app.daemonStatusQuery = func(ctx context.Context, env []string, name string, args ...string) (string, int) {
				statusCalls++
				if late && statusCalls == 2 && !lock.ExistingBusy(f.app.Paths.LocksDir(), constants.ToolCodex) {
					t.Error("late status query ran without the tool lock")
				}
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 5*time.Second {
					t.Error("status query did not receive its five-second deadline")
				}
				if statusCalls == 2 {
					// With lateDeadline the final check's own limit is the shorter one.
					finalDeadline = deadline
				}
				if test.unknownOwner || (test.lateStatusFailure && statusCalls >= 2) || (test.otherProcess && statusCalls >= 3) {
					return `{"status":"running","backend":null,"socketPath":"/fixture"}`, 0
				}
				if test.unidentified && statusCalls >= 2 {
					return "", 1
				}
				return statusQuery(ctx, env, name, args...)
			}
			lookups := 0
			if test.noCommand {
				f.app.daemonStatusQuery = nil
				f.app.Env.LookPath = func(string) (string, error) {
					lookups++
					return "", errors.New("not found")
				}
			}
			if test.lateDeadline {
				f.app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
					if statusCalls != 2 {
						return (&net.Dialer{}).DialContext(ctx, network, address)
					}
					deadline, ok := ctx.Deadline()
					if !ok || !deadline.Equal(finalDeadline) {
						t.Error("final dial did not inherit the remaining status query budget")
						return nil, context.Canceled
					}
					<-ctx.Done()
					expiredFinalDial = errors.Is(ctx.Err(), context.DeadlineExceeded)
					return nil, ctx.Err()
				}
			}
			backend, err := f.app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			guard := &codexTurnSwitchBackend{Backend: backend}
			f.app.backendForTest = guard
			if test.otherProcess {
				other := startCodexIdlePeer(t)
				f.app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
					if statusCalls < 2 {
						return (&net.Dialer{}).DialContext(ctx, network, address)
					}
					otherDials++
					return dialTransientCodexPeer(t, ctx, network, address, other)
				}
			}
			authPath := filepath.Join(f.app.Env.Home, ".codex", "auth.json")
			authBefore := readFile(t, authPath)
			claudeBefore := claudeCreds(t, f.app)
			stateBefore := readFile(t, f.app.Paths.StateFile())
			backupBefore, backupErr := os.ReadDir(f.app.Paths.BackupsDir())
			if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
				t.Fatal(backupErr)
			}
			code, stdout, stderr := captureBoth(t, func() int {
				target := constants.ToolCodex
				if test.profile {
					target = "all"
				}
				return runSwitch(ctx, f.app, commonOpts{Format: formatJSON}, target, "main")
			})
			var result errorReport
			if json.Unmarshal([]byte(stdout), &result) != nil || result.Reason != test.reason ||
				result.ErrorCode != "unsafe_refused" || code != constants.ExitUnsafeRefused ||
				!strings.Contains(result.Message, "run the same command with --no-restart") ||
				strings.Contains(stdout+stderr, "CONTENT-CANARY") || strings.Contains(stdout+stderr, "fixture-thread") || result.OK {
				t.Fatalf("unexpected result (exit %d) %s %s", code, stdout, stderr)
			}
			backupAfter, afterBackupErr := os.ReadDir(f.app.Paths.BackupsDir())
			if afterBackupErr != nil && !errors.Is(afterBackupErr, os.ErrNotExist) {
				t.Fatal(afterBackupErr)
			}
			if readFile(t, authPath) != authBefore || guard.writes != 0 || f.restartCount() != 0 ||
				claudeCreds(t, f.app) != claudeBefore ||
				readFile(t, f.app.Paths.StateFile()) != stateBefore ||
				(backupErr == nil) != (afterBackupErr == nil) || !reflect.DeepEqual(backupBefore, backupAfter) {
				t.Fatal("the refused switch changed state")
			}
			if (test.unknownOwner || test.noCommand) && d.accepted.Load() != 0 {
				t.Fatal("unmanaged socket was contacted")
			}
			if test.noCommand && lookups != 1 {
				t.Fatalf("looked for the missing codex command %d times, want 1", lookups)
			}
			// One observation of the endless list asks for two pages.
			if test.unreadableFor > 0 && !test.socketGone && scans.Load() <= 2 {
				t.Fatalf("listed threads %d times, want the unreadable observation repeated", scans.Load())
			}
			if late && scans.Load() != test.wantScans {
				t.Fatalf("observed %d turn scans, want %d", scans.Load(), test.wantScans)
			}
			if test.repeats {
				if statusCalls < 3 {
					t.Fatalf("identified the daemon %d times, want the final check repeated", statusCalls)
				}
			} else if (late || test.unknownOwner) && statusCalls != test.wantStatusQueries {
				t.Fatalf("ran %d management status queries, want %d", statusCalls, test.wantStatusQueries)
			}
			if test.lateDeadline && !expiredFinalDial {
				t.Fatal("the shared deadline did not expire in the final dial")
			}
			if test.otherProcess && otherDials != 1 {
				t.Fatalf("reached the other process %d times, want 1", otherDials)
			}
		})
	}
}

// An observation that could not be read is made again as a whole, in the wait and
// in the final check. Meanwhile nothing says that a turn is running.
func TestUseCodexRepeatsUnreadableTurnObservation(t *testing.T) {
	const (
		dropped = "dropped"
		idle    = "idle"
		active  = "active"
		// What upstream reports of a server that is not PID-managed.
		unmanaged = `{"status":"running","backend":null,"socketPath":"/fixture"}`
	)
	for _, tc := range []struct {
		name string
		// scans are the results in order; the last one is the final check's.
		scans  []string
		stages []operationStage
		// perScan is how far the clock moves with each scan.
		perScan time.Duration
		// answers replace the first answers of the daemon's status command.
		answers []string
	}{
		{"first read", []string{dropped, idle, idle}, []operationStage{codexTurnChecked}, 0, nil},
		{"final read", []string{idle, dropped, idle}, []operationStage{codexTurnChecked}, 0, nil},
		{"verified read restarts the limit", []string{dropped, active, dropped, idle, idle}, []operationStage{codexTurnWaiting, codexTurnChecked}, 0, nil},
		{"unread for five seconds", []string{dropped, dropped, dropped, idle, idle}, []operationStage{codexTurnChecked}, 3 * time.Second, nil},
		{"unidentified at first", []string{idle, idle}, []operationStage{codexTurnChecked}, 0, []string{unmanaged, "", unmanaged}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			f.app.codexTurnPollInterval = time.Nanosecond
			// Below the observer's own limit, so that a dial's deadline is the
			// unreadable limit's.
			f.app.codexTurnUnreadableTimeout = 2500 * time.Millisecond
			var scans atomic.Int32
			start := f.app.Now()
			f.app.Now = func() time.Time { return start.Add(time.Duration(scans.Load()) * tc.perScan) }
			f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
				switch {
				case strings.Contains(msg, `"method":"thread/loaded/list"`):
					n := int(scans.Add(1))
					if n > len(tc.scans) {
						t.Errorf("unexpected turn scan %d", n)
						return false
					}
					switch tc.scans[n-1] {
					case dropped:
						_ = p.Send([]byte{0x88, 0x00}) // an unmasked close frame
					case active:
						_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":["fixture-thread"]}}`))
					default:
						_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
					}
				case strings.Contains(msg, `"method":"thread/read"`):
					_ = p.Send(activeThreadReply())
				default:
					return false
				}
				return true
			})
			query, answers := f.app.daemonStatusQuery, tc.answers
			f.app.daemonStatusQuery = func(ctx context.Context, env []string, name string, args ...string) (string, int) {
				if len(answers) == 0 {
					return query(ctx, env, name, args...)
				}
				out := answers[0]
				answers = answers[1:]
				if out == "" {
					return "", 1
				}
				return out, 0
			}
			f.stubRestart(t, f.restartTo(t))
			// deadlines are those of the wait's own dials, one per scan.
			var deadlines []time.Time
			ctx, stages := recordStages(t)
			f.app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
				if deadline, ok := ctx.Deadline(); ok && !slices.Contains(*stages, codexTurnChecked) {
					deadlines = append(deadlines, deadline)
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, f.app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
			})
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			if int(scans.Load()) != len(tc.scans) || f.liveAccountID(t) != residentMain {
				t.Fatalf("switched to %s after %d scans, want %d", f.liveAccountID(t), scans.Load(), len(tc.scans))
			}
			if !reflect.DeepEqual(*stages, tc.stages) ||
				strings.Contains(stderr, "Waiting for active Codex turns") != slices.Contains(tc.stages, codexTurnWaiting) {
				t.Fatalf("stages %v, want %v: %s", *stages, tc.stages, stderr)
			}
			wantNotes := 0
			if tc.perScan > 0 {
				wantNotes = 1
			}
			if got := strings.Count(stderr, "Could not verify Codex turn status yet; checking again."); got != wantNotes {
				t.Fatalf("said %d times that the status is checked again, want %d: %s", got, wantNotes, stderr)
			}
			for i := 1; i < len(deadlines); i++ {
				if same := deadlines[i].Equal(deadlines[i-1]); same != (tc.scans[i-1] == dropped) {
					t.Errorf("read %d after a scan %q kept the unreadable limit: %v", i+1, tc.scans[i-1], same)
				}
			}
		})
	}
}

// A daemon that replaced the first one, or appeared, is checked from its identity
// on, in the wait and in the final check, and the restart is planned for it.
func TestUseCodexChecksTheDaemonThatTookOver(t *testing.T) {
	for _, tc := range []struct {
		name string
		// takeOverAt is the thread listing of the wait at which the new daemon takes
		// the socket, 0 for just before the final check; absent is whether there
		// was no daemon before.
		takeOverAt int32
		absent     bool
		// counts are the new daemon's counts of running turns in order; the last
		// one repeats.
		counts []string
		stages []operationStage
		reason string
	}{
		{"replaced during the wait", 2, false, []string{"0"}, []operationStage{codexTurnWaiting, codexTurnChecked}, ""},
		{"replaced while idle threads were read", 1, false, []string{"1", "0"}, []operationStage{codexTurnWaiting, codexTurnChecked}, ""},
		{"replaced before the final check", 0, false, []string{"0"}, []operationStage{codexTurnChecked}, ""},
		{"turn started after the restart was planned again", 0, false, []string{"0", "1"}, []operationStage{codexTurnChecked}, constants.CodexTurnStarted},
		{"appeared before the final check", 0, true, []string{"0"}, []operationStage{codexTurnChecked}, ""},
		{"appeared with a running turn", 0, true, []string{"1"}, []operationStage{codexTurnChecked}, constants.CodexTurnStarted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			f.app.codexTurnPollInterval = time.Nanosecond
			takeOver := f.daemonTakeover(t, tc.counts...)
			var scans atomic.Int32
			f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
				switch {
				case strings.Contains(msg, `"method":"thread/loaded/list"`):
					if tc.takeOverAt > 0 && scans.Add(1) == tc.takeOverAt {
						takeOver()
					}
					if tc.takeOverAt == 2 {
						_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":["fixture-thread"]}}`))
					} else {
						_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
					}
				case strings.Contains(msg, `"method":"thread/read"`):
					_ = p.Send(activeThreadReply())
				default:
					return false
				}
				return true
			})
			if tc.absent {
				if err := os.Remove(f.holder.ResidentDaemon(f.app.realHomeEnv()).Socket); err != nil {
					t.Fatal(err)
				}
			}
			if tc.takeOverAt == 0 {
				backend, err := f.app.secretBackend()
				if err != nil {
					t.Fatal(err)
				}
				f.app.backendForTest = &codexTurnSwitchBackend{Backend: backend, beforeGet: takeOver}
			}
			f.stubRestart(t, f.restartTo(t))
			ctx, stages := recordStages(t)
			code, stdout, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, f.app, commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
			})
			if !reflect.DeepEqual(*stages, tc.stages) {
				t.Fatalf("stages %v, want %v", *stages, tc.stages)
			}
			if tc.reason != "" {
				var result errorReport
				if json.Unmarshal([]byte(stdout), &result) != nil || result.Reason != tc.reason || code != constants.ExitUnsafeRefused {
					t.Fatalf("exit %d, want %s: %s%s", code, tc.reason, stdout, stderr)
				}
				if f.liveAccountID(t) != residentSide || f.restartCount() != 0 {
					t.Fatal("the refused switch changed state")
				}
				return
			}
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			// The new daemon holds the outgoing account, so it owes a restart even
			// when none was there to plan one for.
			if f.liveAccountID(t) != residentMain || f.restartCount() != 1 {
				t.Fatalf("live account %s, %d restarts: %s", f.liveAccountID(t), f.restartCount(), stdout)
			}
		})
	}
}

// daemonTakeover starts another daemon on the outgoing account, without threads and
// with counts as its counts of running turns in order, the last one repeating. It
// returns what puts that daemon behind the declared socket.
func (f *residentFixture) daemonTakeover(t *testing.T, counts ...string) func() {
	t.Helper()
	var asked atomic.Int32
	next := startFakeDaemonWithTurns(t, accountReadReply(residentSide), func(p *wsrpctest.Peer, msg string) bool {
		switch {
		case strings.Contains(msg, `"name":"kagikae_session_observer"`):
			_ = p.Send(wsrpctest.Text(`{"id":1,"result":{}}`))
		case strings.Contains(msg, `"method":"thread/loaded/list"`):
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
		case strings.Contains(msg, `"method":"server/diagnostics"`):
			_ = p.Send(turnCountReply(msg, counts[min(int(asked.Add(1)), len(counts))-1]))
		default:
			return false
		}
		return true
	})
	declared := f.holder.ResidentDaemon(f.app.realHomeEnv()).Socket
	return func() {
		if err := os.Remove(declared); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
		}
		if err := os.Symlink(next.socket, declared); err != nil {
			t.Error(err)
		}
	}
}

// A login that a daemon refreshes in the keyring during the final check is the one
// the switch replaces, so it must reach the outgoing account's snapshot.
func TestUseCodexKeepsALoginRefreshedDuringTheFinalCheck(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replaced bool
	}{
		{"same daemon", false},
		{"replaced daemon", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			f.app.codexTurnPollInterval = time.Nanosecond
			f.app.Env.GOOS = "darwin"
			writeFile(t, filepath.Join(f.app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"keyring\"\n")
			sim := &keychainSim{present: true}
			useProc(f.app, sim)
			opts := commonOpts{Format: formatText}
			for _, acct := range []struct{ name, id string }{{"main", residentMain}, {"side", residentSide}} {
				sim.payload = codexChatGPTAuth(acct.id, "codex-"+acct.name+"-keyring")
				code, out := captureStdout(t, func() int {
					return runCapture(t.Context(), f.app, opts, constants.ToolCodex, acct.name)
				})
				mustExit(t, constants.ExitOK, code, out)
			}
			f.withDaemon(t, residentSide)
			takeOver := f.daemonTakeover(t, "0")
			refreshed := codexChatGPTAuth(residentSide, "codex-side-refreshed")
			query, queries := f.app.daemonStatusQuery, 0
			f.app.daemonStatusQuery = func(ctx context.Context, env []string, name string, args ...string) (string, int) {
				// The second query is the final check's first.
				if queries++; queries == 2 {
					if tc.replaced {
						takeOver()
					}
					sim.payload = refreshed
				}
				return query(ctx, env, name, args...)
			}
			f.stubRestart(t, func(*restartCall) int { return 0 })
			f.use(t, t.Context(), opts, constants.ToolCodex, "main")
			be, err := f.app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			kept, _, err := be.Get(t.Context(), account.SecretRef(constants.ToolCodex, "side", credentialArtifactName(constants.ToolCodex)))
			if err != nil {
				t.Fatal(err)
			}
			if queries < 2 || !strings.Contains(sim.payload, residentMain) || !strings.Contains(string(kept), "codex-side-refreshed") {
				t.Fatalf("after %d daemon queries the switch lost the refreshed login of side", queries)
			}
		})
	}
}

// activeThreadReply answers the first thread/read of a connection with a thread
// that runs a turn.
func activeThreadReply() []byte {
	return wsrpctest.Text(`{"id":3,"result":{"thread":{"id":"fixture-thread","status":{"type":"active","activeFlags":[]}}}}`)
}

// recordStages returns a context whose switch reports its stages to the slice.
func recordStages(t *testing.T) (context.Context, *[]operationStage) {
	stages := &[]operationStage{}
	return context.WithValue(t.Context(), operationStageKey{}, func(stage operationStage) {
		*stages = append(*stages, stage)
	}), stages
}

// turnCountReply answers the server/diagnostics request msg with value as the count
// of running turns, or without one when value is "".
func turnCountReply(msg, value string) []byte {
	var req struct{ ID int }
	_ = json.Unmarshal([]byte(msg), &req)
	gauge := ""
	if value != "" {
		gauge = `{"name":"core.turns.active","value":` + value + `}`
	}
	return wsrpctest.Text(fmt.Sprintf(`{"id":%d,"result":{"process":{"id":1},"gauges":[%s]}}`, req.ID, gauge))
}

func dialTransientCodexPeer(t *testing.T, ctx context.Context, network, address, replacement string) (net.Conn, error) {
	t.Helper()
	original := address + ".saved"
	if err := os.Rename(address, original); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(original, address); err != nil {
			t.Fatal(err)
		}
	}()
	if err := os.Symlink(replacement, address); err != nil {
		t.Fatal(err)
	}
	return (&net.Dialer{}).DialContext(ctx, network, address)
}

const testCodexIdlePeer = "KAE_TEST_CODEX_IDLE_PEER"

func startCodexIdlePeer(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCodexIdlePeerProcess$")
	child.Env = append(os.Environ(), testCodexIdlePeer+"=1")
	child.Stderr = os.Stderr
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if err := child.Wait(); err != nil {
			t.Errorf("idle peer: %v", err)
		}
	})
	socket, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(socket)
}

func TestCodexIdlePeerProcess(t *testing.T) {
	if os.Getenv(testCodexIdlePeer) != "1" {
		return
	}
	d := startFakeDaemonWithTurns(t, "", func(p *wsrpctest.Peer, msg string) bool {
		switch {
		case strings.Contains(msg, `"method":"initialize"`):
			_ = p.Send(wsrpctest.Text(`{"id":1,"result":{}}`))
		case strings.Contains(msg, `"method":"thread/loaded/list"`):
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
		default:
			return false
		}
		return true
	})
	fmt.Println(d.socket)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

type codexTurnSwitchBackend struct {
	secret.Backend
	beforeGet func()
	writes    int
}

func (b *codexTurnSwitchBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if before := b.beforeGet; before != nil {
		b.beforeGet = nil
		before()
	}
	return b.Backend.Get(ctx, key)
}

func (b *codexTurnSwitchBackend) Set(ctx context.Context, key string, value []byte) error {
	b.writes++
	return b.Backend.Set(ctx, key, value)
}
