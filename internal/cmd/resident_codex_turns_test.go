package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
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
	if earlyWrite.Load() || reads.Load() != 2 || f.liveAccountID(t) != residentMain || f.restartCount() != 1 {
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
	}{
		{name: "unmanaged", reason: constants.CodexTurnStatusUnavailable, unknownOwner: true},
		{name: "unreadable", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"error":{"code":-32601,"message":"CONTENT-CANARY"}}`},
		{name: "truncated", reason: constants.CodexTurnStatusUnavailable, list: `{"id":2,"result":{"data":[],"nextCursor":"repeated"}}`},
		{name: "deadline", reason: constants.CodexTurnWaitTimeout, list: `{"id":2,"result":{"data":["fixture-thread"]}}`},
		{name: "canceled", reason: constants.CodexTurnWaitCanceled, cancelOnRead: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newResidentFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.reason == constants.CodexTurnWaitTimeout {
				f.app.codexTurnWaitTimeout = 250 * time.Millisecond
			}
			d := f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
				if strings.Contains(msg, `"method":"thread/loaded/list"`) {
					if test.cancelOnRead {
						cancel()
					} else {
						var req struct{ ID int }
						if json.Unmarshal([]byte(msg), &req) != nil {
							t.Error("invalid thread listing request")
						}
						reply := strings.Replace(test.list, `"id":2`, fmt.Sprintf(`"id":%d`, req.ID), 1)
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
			if test.unknownOwner {
				f.app.daemonStatusQuery = func(context.Context, []string, string, ...string) (string, int) {
					return fmt.Sprintf(`{"status":"running","backend":null,"socketPath":%q}`, d.socket), 0
				}
			}
			stateBefore, stateErr := os.ReadFile(f.app.Paths.StateFile())
			backupBefore, backupErr := os.ReadDir(f.app.Paths.BackupsDir())
			code, stdout, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, f.app, commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
			})
			var result errorReport
			if json.Unmarshal([]byte(stdout), &result) != nil || result.Reason != test.reason || code != constants.ExitUnsafeRefused ||
				strings.Contains(stdout+stderr, "CONTENT-CANARY") || result.OK {
				t.Fatalf("unexpected result (exit %d) %s %s", code, stdout, stderr)
			}
			stateAfter, afterStateErr := os.ReadFile(f.app.Paths.StateFile())
			backupAfter, afterBackupErr := os.ReadDir(f.app.Paths.BackupsDir())
			if f.liveAccountID(t) != residentSide || f.restartCount() != 0 || string(stateBefore) != string(stateAfter) ||
				!reflect.DeepEqual(stateErr, afterStateErr) || !reflect.DeepEqual(backupBefore, backupAfter) ||
				!reflect.DeepEqual(backupErr, afterBackupErr) {
				t.Fatal("the refused switch changed state")
			}
			if test.unknownOwner && d.accepted.Load() != 0 {
				t.Fatal("unmanaged socket was contacted")
			}
		})
	}
}
