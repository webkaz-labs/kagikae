//go:build darwin

package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
)

type currentRefreshFixture struct {
	a       *ActivityPreview
	source  *currentactivity.Source
	path    string
	queue   chan func()
	entered chan chan struct{}
	reads   atomic.Int32
}

func currentRefreshInput(t *testing.T, name string) []byte {
	t.Helper()
	const command = "{\"timestamp\":\"2026-11-17T12:00:00Z\",\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\",\"name\":\"functions.exec_command\",\"call_id\":\"main\",\"arguments\":\"FICTIONAL_UNPROJECTED\"}}\n"
	switch name {
	case "initial":
		return []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"main\",\"cwd\":\"/code/side-project\"}}\n{\"timestamp\":\"2026-11-17T12:00:00Z\",\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\",\"name\":\"functions.exec_command\",\"call_id\":\"main\",\"arguments\":\"FICTIONAL_UNPROJECTED\"}}\n{\"timestamp\":\"2026-11-17T12:00:00Z\",\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\",\"name\":\"functions.apply_patch\",\"call_id\":\"main\",\"arguments\":\"FICTIONAL_UNPROJECTED\"}}\n" + strings.Repeat(command, 497))
	case "append":
		return []byte(command)
	case "disjoint":
		return []byte(strings.Repeat(command, 499))
	case "raw-window-suffix":
		return []byte("{bad}\n{\"type\": \"event_msg\", \"payload\": {\"type\": \"agent_message\", \"message\": \"FICTIONAL_PROGRESS_DO_NOT_SHOW\"}}\n" + "{\"type\": \"response_item\", \"payload\": {\"type\": \"function_call\", \"name\": \"functions.exec_command\", \"arguments\": \"" + strings.Repeat("x", 65536) + "\"}}\n{\"partial\":")
	default:
		t.Fatal("unknown source fixture", name)
		return nil
	}
}

func newCurrentRefreshFixture(t *testing.T) *currentRefreshFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "sessions", "2026", "11", "17")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-test-main.jsonl")
	if err = os.WriteFile(path, currentRefreshInput(t, "initial"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &currentRefreshFixture{a: NewCurrentActivityPreview(true), source: currentactivity.New(currentactivity.Config{SessionID: "main", Store: root}), path: path, queue: make(chan func(), 4), entered: make(chan chan struct{}, 1)}
	r.a.Publish = func(fn func()) { r.queue <- fn }
	r.a.StartCurrent(func(ctx context.Context) currentactivity.Result {
		if r.reads.Add(1) > 1 {
			gate := make(chan struct{})
			r.entered <- gate
			select {
			case <-gate:
			case <-ctx.Done():
			}
		}
		return r.source.Read(ctx)
	}, r.source.Close)
	<-r.a.current.done
	(<-r.queue)()
	if len(r.a.projections) != 1 || len(r.a.projections[0].Rows) != 500 || r.a.projections[0].Availability != activity.Partial {
		t.Fatal("initial full actual Source.Read failed", r.a.current.reason)
	}
	t.Cleanup(r.a.Close)
	return r
}

func (r *currentRefreshFixture) append(t *testing.T, name string) {
	t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(currentRefreshInput(t, name))
	c := f.Close()
	if err != nil || c != nil {
		t.Fatal(err, c)
	}
}
func (r *currentRefreshFixture) begin() chan struct{} { r.a.RefreshCurrent(); return <-r.entered }
func currentRefreshRows(a *ActivityPreview) int {
	n := 0
	for _, p := range a.projections {
		n += len(p.Rows)
	}
	return n
}

func currentRefreshUnion(a *ActivityPreview) int {
	keys := map[string]bool{}
	add := func(p activity.Projection) {
		for _, row := range p.Rows {
			for _, e := range row.Events {
				keys[e.ID] = true
			}
		}
	}
	for _, p := range a.projections {
		add(p)
	}
	a.current.mailboxMu.Lock()
	if a.current.mailbox != nil {
		add(*a.current.mailbox)
	}
	a.current.mailboxMu.Unlock()
	return len(keys)
}

func currentRefreshNoLeak(t *testing.T, tt *ui.Tester, a *ActivityPreview) {
	t.Helper()
	text := strings.Join(tt.Texts(), " ")
	for _, node := range tt.AccessAll() {
		text += " " + node.Name + " " + node.Value + " " + node.Description
	}
	for _, bad := range []string{"record-", "coverage-", "FICTIONAL_UNPROJECTED", "FICTIONAL_PROGRESS_DO_NOT_SHOW", "rollout-test", "thread_id", "call_id", "arguments", "session_id"} {
		if strings.Contains(text, bad) {
			t.Fatal("source-private material escaped", bad)
		}
	}
	if a.selected == nil && strings.Contains(text, "/code/") {
		t.Fatal("full directory escaped restricted detail")
	}
	for _, p := range a.projections {
		b, _ := json.Marshal(activityTopicInput(p))
		if string(b) == "" || len(activityTopicInput(p).Events) != 0 {
			t.Fatal("current records reached model descriptor")
		}
	}
}

func TestCurrentRefreshPreservesReadableRecordsAndSelection(t *testing.T) {
	for _, width := range []int{450, 360} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			r := newCurrentRefreshFixture(t)
			a := r.a
			tt := ui.NewTester(a.View, width, 500)
			if err := tt.Click("記録を開く"); err != nil {
				t.Fatal(err)
			}
			editRequest := activityAccessibleName(t, a.Japanese, tt, "編集 / 呼出の記録")
			rect, ok := tt.Find(editRequest)
			if !ok {
				t.Fatal("record absent")
			}
			a.listScroll.Y += rect.Y - 230
			tt.Frame()
			beforeScroll := a.listScroll.Y
			if width == 450 {
				if err := tt.Click(editRequest); err != nil {
					t.Fatal(err)
				}
			}
			oldFirst := activityRowKey(a.projections[0].Session.Ref, a.projections[0].Rows[0])
			survivor := activityRowKey(a.projections[0].Session.Ref, a.projections[0].Rows[1])
			oldClick := a.currentRowClick(oldFirst, oldFirst)
			gate := r.begin()
			tt.Frame()
			if !a.current.loading || currentRefreshRows(a) != 500 || !tt.HasText("前回の記録（再取得中）") || a.listScroll.Y != beforeScroll {
				t.Fatal("previous records not retained and labelled while pending")
			}
			if width == 450 && (a.selected == nil || !tt.HasText("編集 / 呼出の記録")) {
				t.Fatal("chosen detail lost while pending")
			}
			if width == 360 && !tt.HasText("ツールの記録 499 件・不完全な観測") {
				t.Fatal("expanded read lost")
			}
			for i := 0; i < 20; i++ {
				a.RefreshCurrent()
				a.ActivateCurrent()
			}
			if r.reads.Load() != 2 {
				t.Fatal("requests did not coalesce")
			}
			currentRefreshNoLeak(t, tt, a)
			close(gate)
			<-a.current.done
			if got := currentRefreshUnion(a); got != 500 {
				t.Fatal("unchanged identity union", got)
			}
			(<-r.queue)()
			tt.Frame()
			if a.listScroll.Y != beforeScroll {
				t.Fatal("unchanged numeric scroll reset")
			}
			if width == 450 {
				if a.selected == nil || a.selected.CurrentKey != survivor || !tt.HasText("編集 / 呼出の記録") {
					t.Fatal("unchanged chosen key lost")
				}
				tt.Key(0, ui.KeyEscape)
				if !tt.Focused(activityAccessibleName(t, a.Japanese, tt, "編集 / 呼出の記録")) {
					t.Fatal("back focus not restored")
				}
				if err := tt.Click(activityAccessibleName(t, a.Japanese, tt, "編集 / 呼出の記録")); err != nil {
					t.Fatal(err)
				}
			}
			r.append(t, "append")
			gate = r.begin()
			close(gate)
			<-a.current.done
			if got := currentRefreshUnion(a); got != 502 {
				t.Fatal("append identity union", got)
			}
			(<-r.queue)()
			tt.Frame()
			if width == 450 && (a.selected == nil || a.selected.CurrentKey != survivor || !tt.HasText("編集 / 呼出の記録")) {
				t.Fatal("append rebound chosen record to ordinal")
			}
			saved := a.selected
			oldClick()
			if a.selected != saved {
				t.Fatal("expired callback selected reused ordinal")
			}
			a.currentRowClick(survivor, survivor)()
			tt.Frame()
			if err := tt.Click("この記録について"); err != nil || !a.current.contextOpen {
				t.Fatal("open help before replacing the selected record", err)
			}
			r.append(t, "disjoint")
			gate = r.begin()
			close(gate)
			<-a.current.done
			// 更新中だけ最大1000件を許可する: 500 old + 500 incoming distinct identities.
			if got := currentRefreshUnion(a); got != 1000 {
				t.Fatal("disjoint handoff identity union", got)
			}
			(<-r.queue)()
			tt.Frame()
			if currentRefreshRows(a) != 500 || a.current.mailbox != nil {
				t.Fatal("old batch retained after publication")
			}
			if a.selected != nil || a.current.contextOpen || !tt.Focused("再取得") {
				t.Fatal("expired detail did not clear to refresh")
			}
			oldClick()
			if a.selected != nil {
				t.Fatal("old callback selected disjoint reused ordinal")
			}
			currentRefreshNoLeak(t, tt, a)
		})
	}
}

func TestCurrentRefreshFailureCancelClose(t *testing.T) {
	for _, kind := range []string{"shrunk", "cancel-blocked-read", "stalled-publication"} {
		t.Run(kind, func(t *testing.T) {
			r := newCurrentRefreshFixture(t)
			a := r.a
			oldKey := activityRowKey(a.projections[0].Session.Ref, a.projections[0].Rows[1])
			oldClick := a.currentRowClick(oldKey, oldKey)
			oldClick()
			a.current.contextOpen = true
			var late func()
			if kind == "shrunk" {
				if err := os.Truncate(r.path, 0); err != nil {
					t.Fatal(err)
				}
				gate := r.begin()
				close(gate)
				<-a.current.done
				if currentRefreshRows(a) != 500 || a.selected == nil || a.currentStatus() != "前回の記録（再取得中）" {
					t.Fatal("pending failure lost previous evidence or freshness label")
				}
				(<-r.queue)()
				if currentRefreshRows(a) != 0 || a.selected != nil || a.current.contextOpen || a.current.workingDirectory != "" || a.projections[0].Availability != activity.Unavailable || a.current.reason != "unsafe_binding" {
					t.Fatal("source binding failure did not fail closed", a.current.reason)
				}
				tt := ui.NewTester(a.View, 450, 500)
				if !tt.HasText("観測できません") || tt.HasText("前回の記録（再取得中）") {
					t.Fatal("failed source relabelled fresh")
				}
				oldClick()
				if a.selected != nil {
					t.Fatal("old callback revived failed source")
				}
			} else if kind == "cancel-blocked-read" {
				_ = r.begin()
				a.Close()
				late = <-r.queue
				// Close cancelled the owned read; completion does not require queued callback execution.
			} else {
				gate := r.begin()
				close(gate)
				<-a.current.done
				late = <-r.queue
				if a.current.mailbox == nil || !a.current.loading {
					t.Fatal("not holding publication")
				}
				a.Close()
			}
			if late != nil {
				late()
				oldClick()
				if !a.closed || currentRefreshRows(a) != 0 || a.selected != nil || a.current.mailbox != nil || a.current.workingDirectory != "" || a.current.read != nil {
					t.Fatal("late callback revived closed data")
				}
			}
			if kind != "shrunk" && r.source.Read(context.Background()).Reason != "closed" {
				t.Fatal("source handle not closed")
			}
			t.Logf("LIFECYCLE %s closed=%t rows=%d selected=%t mailbox=%t", kind, a.closed, currentRefreshRows(a), a.selected != nil, a.current.mailbox != nil)
		})
	}
}

func TestCurrentRefreshCanonicalKeysAndRawWindow(t *testing.T) {
	r := newCurrentRefreshFixture(t)
	result := r.source.Read(context.Background())
	original := result.Batch.Events[0].ID
	for _, id := range []string{"record-01", "record-ABC", "record--1", "record-8000000000000000", "record-xyz", "private-event", "record-", result.Batch.Events[1].ID} {
		result.Batch.Events[0].ID = id
		p, reason := currentActivityProjection(result)
		if p.Availability != activity.Unavailable || reason != "invalid_projection" {
			t.Fatal("arbitrary/noncanonical/duplicate source ID accepted", id)
		}
	}
	result.Batch.Events[0].ID = original
	p, reason := currentActivityProjection(result)
	if p.Availability != activity.Partial || reason != "incomplete_coverage" || p.Rows[0].Events[0].ID != original {
		t.Fatal("canonical offset lost")
	}
	r.append(t, "raw-window-suffix")
	result = r.source.Read(context.Background())
	p, _ = currentActivityProjection(result)
	// 499 complete raw lines includes 3 unsupported/malformed/oversized lines; no refill.
	if len(result.Batch.Events) != 497 || len(p.Rows) != 497 {
		t.Fatal("last-499-raw window was widened", len(result.Batch.Events), len(p.Rows))
	}
	r.a.projections = []activity.Projection{p}
	tt := ui.NewTester(r.a.View, 450, 500)
	currentRefreshNoLeak(t, tt, r.a)
	t.Logf("WINDOW source=%d projected=%d coverage=%s", len(result.Batch.Events), len(p.Rows), result.Batch.Events[len(result.Batch.Events)-1].Kind)
}
