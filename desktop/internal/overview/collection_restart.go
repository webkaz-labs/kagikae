package overview

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// The app restarts an owned watch that ended without being asked to
// (desktop/DESIGN.md). Everything here runs on the Publish thread.

// watchStopReason is why the watch ended; it names the i18n key
// "watchStop_<reason>".
type watchStopReason string

const (
	watchStopBusy        watchStopReason = "busy"
	watchStopUsage       watchStopReason = "usage"
	watchStopConfig      watchStopReason = "config"
	watchStopUnsupported watchStopReason = "unsupported"
	watchStopOutput      watchStopReason = "output"
	watchStopStart       watchStopReason = "start"
	watchStopExit        watchStopReason = "exit"
)

// The exit codes and error_code tokens of docs/CLI.md § Exit Codes.
var (
	watchExitReasons = map[int]watchStopReason{2: watchStopConfig, 4: watchStopBusy, 5: watchStopUnsupported, 64: watchStopUsage}
	watchCodeReasons = map[string]watchStopReason{"invalid_config": watchStopConfig, "lock_busy": watchStopBusy, "unsupported": watchStopUnsupported, "usage": watchStopUsage}
)

// watchErrorCode reads the error_code of a JSON error report, or "".
func watchErrorCode(raw []byte) string {
	var report struct {
		Schema  int    `json:"schema_version"`
		OK      *bool  `json:"ok"`
		Code    string `json:"error_code"`
		Message string `json:"message"`
	}
	if !strictJSON(raw, &report) || report.Schema != 1 || report.OK == nil || *report.OK {
		return ""
	}
	return report.Code
}

// classifyWatchStop prefers the error report: the app stops a child that printed
// a line it cannot use, which can replace the child's own exit code.
func classifyWatchStop(errorCode string, exitCode int, invalid bool) watchStopReason {
	if reason, ok := watchCodeReasons[errorCode]; ok {
		return reason
	}
	if reason, ok := watchExitReasons[exitCode]; ok {
		return reason
	}
	if invalid && errorCode == "" {
		return watchStopOutput
	}
	return watchStopExit
}

// restartable reports whether another run can end differently.
func (r watchStopReason) restartable() bool {
	return r != watchStopUsage && r != watchStopConfig && r != watchStopUnsupported
}

// watchRestartDelays are the waits before the first restarts; the last repeats.
var watchRestartDelays = [...]time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}

const (
	// watchStableAfter is how long a watch reports before its next stop starts
	// the delays again.
	watchStableAfter = 5 * time.Minute
	// watchAttentionStops is the stop count that follows three failed restarts.
	watchAttentionStops = 4
	restartWatchKey     = "collection-restart"
)

type watchRestart struct {
	// reason is set while the last watch is stopped or its successor has yet
	// to report.
	reason watchStopReason
	// stops counts the stops since the last stable run.
	stops        int
	healthySince time.Time
	// cancel ends the pending timer.
	cancel func()
}

func (a *App) stopWatchRestartTimer() {
	if a.watchRestart.cancel != nil {
		a.watchRestart.cancel()
		a.watchRestart.cancel = nil
	}
}

// cancelWatchRestart drops a pending restart and its message.
func (a *App) cancelWatchRestart() {
	a.stopWatchRestartTimer()
	a.watchRestart.reason = ""
	a.watchRestart.healthySince = time.Time{}
}

// noteWatchReport records that the current watch reports.
func (a *App) noteWatchReport() {
	a.watchRestart.reason = ""
	if a.watchRestart.healthySince.IsZero() {
		a.watchRestart.healthySince = a.Now()
	}
}

// noteWatchStop counts an unwanted stop and schedules the next watch.
func (a *App) noteWatchStop(reason watchStopReason) {
	healthy := a.watchRestart.healthySince
	a.cancelWatchRestart()
	if !healthy.IsZero() && a.Now().Sub(healthy) >= watchStableAfter {
		a.watchRestart.stops = 0
	}
	a.watchRestart.reason = reason
	a.watchRestart.stops++
	if reason.restartable() {
		a.scheduleWatchRestart()
	}
}

func (a *App) scheduleWatchRestart() {
	delay := watchRestartDelays[min(a.watchRestart.stops, len(watchRestartDelays))-1]
	wait := a.watchRestartTimer
	if wait == nil {
		wait = realWatchRefreshTimer
	}
	fired, stop := wait(delay)
	done := make(chan struct{})
	a.watchRestart.cancel = func() {
		stop()
		close(done)
	}
	generation, publish := a.collectionGeneration, a.Publish
	go func() {
		select {
		case <-done:
		case <-fired:
			publish(func() {
				// A canceled timer can have fired before its cancel ran.
				select {
				case <-done:
					return
				default:
				}
				if a.closed || generation != a.collectionGeneration {
					return
				}
				if a.mutationRunning() || a.collectionBusy {
					a.watchRestart.cancel()
					a.scheduleWatchRestart()
					return
				}
				a.restartWatch()
			})
		}
	}()
}

func (a *App) canRestartWatch() bool {
	return !a.closed && a.Collector != nil && a.collectionEnabled && a.collectionState == "unavailable" &&
		!a.collectionBusy && !a.mutationRunning() && a.Publish != nil
}

// restartWatch starts the successor of a stopped watch in the same generation.
// Unlike startCollection it leaves the open panels and running reads alone.
func (a *App) restartWatch() {
	if !a.canRestartWatch() {
		return
	}
	a.stopWatchRestartTimer()
	a.collectionState = "starting"
	a.watchMarksRefresh = false
	a.notifyMenuBarQuotaChanged()
	a.runWatch(a.collectionGeneration)
}

// watchStoppedText is the message of a stopped watch, or "".
func (a *App) watchStoppedText() string {
	reason := a.watchRestart.reason
	if reason == "" || !a.collectionEnabled {
		return ""
	}
	key := "watchStopped"
	if reason.restartable() {
		key = "watchStoppedRetrying"
	}
	return fmt.Sprintf(a.text(key), a.text("watchStop_"+string(reason)))
}

func (a *App) watchStoppedNotice(c *ui.Context) (notice, bool) {
	label := a.watchStoppedText()
	if label == "" {
		return notice{}, false
	}
	return notice{text: label, level: noticeWarning, key: "collection-stopped", help: label, trailing: func() {
		ui.Button(c.Key(restartWatchKey), a.text("watchRestartNow")).FontSize(c.Theme().Rem(.8)).Shrink(0).
			Disabled(!a.canRestartWatch()).OnClick(a.restartWatch)
	}}, true
}

// watchAttention is the menu bar line of a watch that restarts keep failing to
// bring back.
func (a *App) watchAttention() string {
	if a.watchRestart.reason == "" || a.watchRestart.stops < watchAttentionStops || !a.collectionEnabled {
		return ""
	}
	return a.text("watchAttention")
}
