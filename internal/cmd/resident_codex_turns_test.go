package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestUseCodexWaitsForObservedTurnsBeforeSwitch(t *testing.T) {
	f := newResidentFixture(t)
	f.app.codexTurnPollInterval = time.Millisecond
	authPath := filepath.Join(f.app.Env.Home, ".codex", "auth.json")
	var reads atomic.Int32
	var earlyWrite atomic.Bool
	f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
		switch {
		case strings.Contains(msg, `"method":"thread/loaded/list"`):
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":["fixture-thread"]}}`))
		case strings.Contains(msg, `"method":"thread/read"`):
			if !strings.Contains(msg, `"threadId":"fixture-thread","includeTurns":false`) {
				t.Errorf("unexpected thread/read parameters: %s", msg)
			}
			if current, err := os.ReadFile(authPath); err != nil || !strings.Contains(string(current), residentSide) {
				earlyWrite.Store(true)
			}
			status := `"type":"active","activeFlags":["waitingOnApproval"]`
			if reads.Add(1) > 1 {
				status = `"type":"idle"`
			}
			_ = p.Send(wsrpctest.Text(fmt.Sprintf(`{"id":3,"result":{"thread":{"id":"fixture-thread","status":{%s},"preview":"CONTENT-CANARY"}}}`, status)))
		default:
			return false
		}
		return true
	})
	f.stubRestart(t, f.restartTo(t))

	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	if earlyWrite.Load() || reads.Load() != 3 || f.liveAccountID(t) != residentMain || f.restartCount() != 1 {
		t.Fatalf("switch sequence: early write %v, reads %d, restarts %d", earlyWrite.Load(), reads.Load(), f.restartCount())
	}
	if strings.Count(stderr, "Waiting for active Codex turns") != 1 || strings.Contains(stdout+stderr, "CONTENT-CANARY") ||
		strings.Contains(stdout+stderr, "fixture-thread") {
		t.Fatalf("unexpected output:\n%s\n%s", stdout, stderr)
	}
}

func TestUseCodexTurnObservationRefusesWithoutMutation(t *testing.T) {
	for _, test := range []struct {
		name, reason, list string
		unknownOwner       bool
		cancelOnRead       bool
		lateStatusFailure  bool
		socketChange       string
		wantScans          int32
		wantStatusQueries  int
	}{
		{name: "unmanaged", reason: constants.CodexTurnStatusUnavailable, unknownOwner: true},
		{name: "unreadable", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"error":{"code":-32601,"message":"CONTENT-CANARY"}}`},
		{name: "truncated", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"result":{"data":[],"nextCursor":"repeated"}}`},
		{name: "deadline", reason: constants.CodexTurnWaitTimeout, list: `{"id":2,"result":{"data":["fixture-thread"]}}`},
		{name: "canceled", reason: constants.CodexTurnWaitCanceled, cancelOnRead: true},
		{name: "late active", reason: constants.CodexTurnStarted, list: `{"id":2,"result":{"data":["fixture-thread"]}}`, wantScans: 2, wantStatusQueries: 2},
		{name: "late unreadable", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"error":{"code":-32601,"message":"CONTENT-CANARY"}}`, wantScans: 2, wantStatusQueries: 2},
		{name: "late unmanaged", reason: constants.CodexTurnStatusUnavailable, lateStatusFailure: true, wantScans: 1, wantStatusQueries: 2},
		{name: "late canceled", reason: constants.CodexTurnWaitCanceled, cancelOnRead: true, wantScans: 2, wantStatusQueries: 2},
		{name: "late replacement", reason: constants.CodexTurnStatusUnavailable, socketChange: "replaced", wantScans: 1, wantStatusQueries: 1},
		{name: "late appearance", reason: constants.CodexTurnStatusUnavailable, socketChange: "appeared"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newResidentFixture(t)
			late := strings.HasPrefix(test.name, "late ")
			var scans atomic.Int32
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.reason == constants.CodexTurnWaitTimeout {
				f.app.codexTurnWaitTimeout = 250 * time.Millisecond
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
					_ = p.Send(wsrpctest.Text(`{"id":3,"result":{"thread":{"id":"fixture-thread","status":{"type":"active","activeFlags":[]}}}}`))
					return true
				}
				return false
			})
			statusQuery := f.app.daemonStatusQuery
			statusCalls := 0
			f.app.daemonStatusQuery = func(ctx context.Context, env []string, name string, args ...string) (string, int) {
				statusCalls++
				if statusCalls == 2 && !lock.ExistingBusy(f.app.Paths.LocksDir(), constants.ToolCodex) {
					t.Error("late status query ran without the tool lock")
				}
				if test.unknownOwner || (test.lateStatusFailure && statusCalls == 2) {
					return `{"status":"running","backend":null,"socketPath":"/fixture"}`, 0
				}
				return statusQuery(ctx, env, name, args...)
			}
			backend, err := f.app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			guard := &codexTurnSwitchBackend{Backend: backend}
			f.app.backendForTest = guard
			if test.socketChange != "" {
				declared := f.holder.ResidentDaemon(f.app.realHomeEnv()).Socket
				if test.socketChange == "appeared" {
					if err := os.Remove(declared); err != nil {
						t.Fatal(err)
					}
					guard.beforeGet = func() {
						linkSocket(t, f.app, f.holder, d.socket)
					}
				} else {
					replacement := startFakeDaemon(t, accountReadReply(residentSide))
					guard.beforeGet = func() {
						if err := os.Rename(replacement.socket, d.socket); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			authPath := filepath.Join(f.app.Env.Home, ".codex", "auth.json")
			authBefore := readFile(t, authPath)
			stateBefore := readFile(t, f.app.Paths.StateFile())
			backupBefore, backupErr := os.ReadDir(f.app.Paths.BackupsDir())
			if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
				t.Fatal(backupErr)
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, f.app, commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
			})
			var result errorReport
			if json.Unmarshal([]byte(stdout), &result) != nil || result.Reason != test.reason ||
				result.ErrorCode != "unsafe_refused" || code != constants.ExitUnsafeRefused ||
				strings.Contains(stdout+stderr, "CONTENT-CANARY") || strings.Contains(stdout+stderr, "fixture-thread") || result.OK {
				t.Fatalf("unexpected result (exit %d) %s %s", code, stdout, stderr)
			}
			backupAfter, afterBackupErr := os.ReadDir(f.app.Paths.BackupsDir())
			if afterBackupErr != nil && !errors.Is(afterBackupErr, os.ErrNotExist) {
				t.Fatal(afterBackupErr)
			}
			if readFile(t, authPath) != authBefore || guard.writes != 0 || f.restartCount() != 0 ||
				readFile(t, f.app.Paths.StateFile()) != stateBefore ||
				(backupErr == nil) != (afterBackupErr == nil) || !reflect.DeepEqual(backupBefore, backupAfter) {
				t.Fatal("the refused switch changed state")
			}
			if test.unknownOwner && d.accepted.Load() != 0 {
				t.Fatal("unmanaged socket was contacted")
			}
			if late && scans.Load() != test.wantScans {
				t.Fatalf("observed %d turn scans, want %d", scans.Load(), test.wantScans)
			}
			if late && statusCalls != test.wantStatusQueries {
				t.Fatalf("ran %d management status queries, want %d", statusCalls, test.wantStatusQueries)
			}
		})
	}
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
