// Package desktopapp asks whether a macOS desktop app is running, opens it, brings
// one of its copies to the front, and quits and relaunches it, through internal/runner. It prompts for nothing
// and decides nothing: the caller (cmd) owns when to act and what to report
// (docs/CLI.md § kae use Semantics, **Resident processes (codex)**), and
// docs/SECURITY.md § Resident processes owns the limits kept here.
//
// It sends no signal, and reads no other process's argv or environment. The one act
// on a process by pid is Front, which only activates it and only as a copy of the
// given bundle id. For the rest it observes an app only through `osascript`
// (`application id "<id>" is running`, and the process ids macOS lists for the
// id), quits it only through an Apple Event wrapped in that test, relaunches it
// only through `open -b <id>` once the quit has been observed, and opens it only
// through `open`. Off darwin every call is a no-op that runs nothing.
//
// The bundle id goes into each script as a variable, never as the literal of an
// `application id "<id>"` specifier: a literal is resolved when osascript
// compiles the script, so on a Mac without the app every script, even the
// `is running` query, failed with -1728 before it ran.
package desktopapp

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// State is what an `is running` query observed. The zero value is StateUnknown,
// on which the caller acts on nothing.
type State int

const (
	// StateUnknown: osascript answered anything but `true` or `false` with exit
	// 0, so kae cannot tell (the `observed: unknown` of a residents entry).
	StateUnknown State = iota
	StateRunning
	// StateNotRunning covers an app that is not installed: osascript cannot
	// resolve its id (-1728), which is known not to be running, not a guess.
	StateNotRunning
)

// String names the constant for diagnostics. It is not a residents token: the
// caller maps to internal/constants.
func (s State) String() string {
	switch s {
	case StateUnknown:
		return "StateUnknown"
	case StateRunning:
		return "StateRunning"
	case StateNotRunning:
		return "StateNotRunning"
	}
	return "State(" + strconv.Itoa(int(s)) + ")"
}

// Outcome is how QuitAndRelaunch ended. Each value maps to one residents
// `outcome` token in internal/constants; the mapping belongs to the caller.
type Outcome int

const (
	// OutcomeRelaunched: the quit was observed, then `open -b` succeeded.
	OutcomeRelaunched Outcome = iota + 1
	// OutcomeRelaunchFailed: the quit was observed and `open -b` failed.
	OutcomeRelaunchFailed
	// OutcomeQuitTimeout: the app was not observed stopped by the deadline. It
	// is left running and not relaunched; the quit is never forced.
	OutcomeQuitTimeout
	// OutcomeQuitDenied: macOS refused permission to send the Apple Event
	// (error -1743, automation not permitted).
	OutcomeQuitDenied
	// OutcomeQuitFailed: the quit request failed for another reason.
	OutcomeQuitFailed
	// OutcomeRelaunchWithheld: the quit was observed and RelaunchAllowed said
	// not to open the app again.
	OutcomeRelaunchWithheld
)

// String names the constant for diagnostics. It is not a residents token: the
// caller maps to internal/constants.
func (o Outcome) String() string {
	switch o {
	case OutcomeRelaunched:
		return "OutcomeRelaunched"
	case OutcomeRelaunchFailed:
		return "OutcomeRelaunchFailed"
	case OutcomeQuitTimeout:
		return "OutcomeQuitTimeout"
	case OutcomeQuitDenied:
		return "OutcomeQuitDenied"
	case OutcomeQuitFailed:
		return "OutcomeQuitFailed"
	case OutcomeRelaunchWithheld:
		return "OutcomeRelaunchWithheld"
	}
	return "Outcome(" + strconv.Itoa(int(o)) + ")"
}

// Wait limits for the quit (docs/CLI.md § kae use Semantics, step 5). The
// deadline counts from before the quit request, so a slow Apple Event eats into
// the wait instead of extending it.
const (
	pollInterval = 250 * time.Millisecond
	quitDeadline = 20 * time.Second
	// quitEventTimeout bounds the quit Apple Event itself (`with timeout`);
	// it stays inside quitDeadline.
	quitEventTimeout = 10 * time.Second
	// maxPolls stops the wait even when only one of Now and Sleep is
	// injected, so a frozen clock or a sleep that does not sleep cannot loop.
	maxPolls = int(quitDeadline/pollInterval) + 1
)

var (
	// ErrInvalidBundleID: the bundle id is not a reverse-DNS name, so it is
	// not placed in an AppleScript source or argv; nothing was run.
	ErrInvalidBundleID = errors.New("desktopapp: invalid bundle id")
	// ErrUnsupported: QuitAndRelaunch, Open, Instances or Front was called off darwin;
	// nothing was run. Running answers StateNotRunning off darwin, so a caller
	// that quits only a running app never reaches this; it is a guard, not a
	// branch to handle.
	ErrUnsupported = errors.New("desktopapp: desktop apps are handled on darwin only")
	// ErrOpenFailed: `open` did not open the app.
	ErrOpenFailed = errors.New("desktopapp: the app could not be opened")
	// ErrInstancesUnknown: macOS did not answer which copies of the app run.
	ErrInstancesUnknown = errors.New("desktopapp: the running copies of the app are unknown")
)

// bundleIDPattern admits reverse-DNS names only. The id is interpolated into an
// AppleScript string literal, so a quote, backslash, space or newline must never
// pass.
var bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

const maxBundleIDLen = 255

// Apple Events error numbers read from osascript's stderr. The message text is
// localized, so the parenthesized number is the only thing read from it:
// -1743 is automation not permitted, -1712 is an Apple Event that timed out (the
// app did not answer the quit within quitEventTimeout; it may still be quitting).
const (
	deniedMarker   = "(-1743)"
	timedOutMarker = "(-1712)"
)

// absentReply is what runningScript prints when the id resolves to no app.
const absentReply = "absent"

// Controller holds the seams. The zero value runs on the real clock and
// runtime.GOOS; subprocesses always go through runner.Run and runner.Launch.
type Controller struct {
	// GOOS overrides runtime.GOOS (tests).
	GOOS string
	// Now is the wait's clock (cmd passes App.Now).
	Now func() time.Time
	// Sleep waits between polls and returns early when ctx is done.
	Sleep func(ctx context.Context, d time.Duration)
	// RelaunchAllowed is asked once the quit has been observed, just before
	// `open -b`; false leaves the app closed. Nil allows it.
	RelaunchAllowed func() bool
}

func (c Controller) darwin() bool {
	goos := c.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	return goos == "darwin"
}

func (c Controller) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c Controller) sleep(ctx context.Context, d time.Duration) {
	if c.Sleep != nil {
		c.Sleep(ctx, d)
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func validBundleID(id string) bool {
	return len(id) <= maxBundleIDLen && bundleIDPattern.MatchString(id)
}

// Running asks whether the app is running. Off darwin it answers
// StateNotRunning without running anything: there is no app to handle. The only
// error is ErrInvalidBundleID, returned before anything runs.
func (c Controller) Running(ctx context.Context, bundleID string) (State, error) {
	if !validBundleID(bundleID) {
		return StateUnknown, ErrInvalidBundleID
	}
	if !c.darwin() {
		return StateNotRunning, nil
	}
	return running(ctx, bundleID), nil
}

// runningArgs is the osascript argv of the `is running` query. It prints `true`
// or `false`, or `absent` when the id resolves to no app (-1728 only; any other
// error still fails the script).
func runningArgs(bundleID string) []string {
	return []string{
		"-e", `set i to "` + bundleID + `"`,
		"-e", "try",
		"-e", "set r to application id i is running",
		"-e", "on error number -1728",
		"-e", `return "` + absentReply + `"`,
		"-e", "end try",
		"-e", "return r",
	}
}

func running(ctx context.Context, bundleID string) State {
	stdout, _, code := runner.Run(ctx, runner.Command(runner.SystemDir, "osascript", runningArgs(bundleID)...))
	if code != 0 {
		return StateUnknown
	}
	switch strings.TrimSpace(stdout) {
	case "true":
		return StateRunning
	case "false", absentReply:
		return StateNotRunning
	}
	return StateUnknown
}

// instancesScript prints "pids" and the process id of every running copy of the
// app whose bundle id is its argument. AppleScript's `is running` answers for
// the id as a whole, which cannot tell two copies of one app apart.
const instancesScript = `ObjC.import("AppKit");
function run(argv) {
  const apps = $.NSRunningApplication.runningApplicationsWithBundleIdentifier(argv[0]);
  const pids = ["pids"];
  for (let i = 0; i < apps.count; i++) pids.push(apps.objectAtIndex(i).processIdentifier);
  return pids.join(" ");
}`

// Instances lists the process ids of the running copies of the app.
func (c Controller) Instances(ctx context.Context, bundleID string) ([]int, error) {
	if !validBundleID(bundleID) {
		return nil, ErrInvalidBundleID
	}
	if !c.darwin() {
		return nil, ErrUnsupported
	}
	stdout, _, code := runner.Run(ctx, runner.Command(runner.SystemDir, "osascript", "-l", "JavaScript", "-e", instancesScript, bundleID))
	fields := strings.Fields(stdout)
	if code != 0 || ctx.Err() != nil || len(fields) == 0 || fields[0] != "pids" {
		return nil, ErrInstancesUnknown
	}
	pids := make([]int, 0, len(fields)-1)
	for _, field := range fields[1:] {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 0 {
			return nil, ErrInstancesUnknown
		}
		pids = append(pids, pid)
	}
	return pids, nil
}

// frontScript activates the copy of the app whose bundle id and process id are its
// arguments, and prints "front" once macOS names that process as the frontmost app.
// The running application is taken once, and its bundle id is compared on that
// object, so a process that took the id from another program is left alone. It needs
// no Accessibility or Automation permission.
const frontScript = `ObjC.import("AppKit");
function run(argv) {
  const pid = Number(argv[1]);
  const app = $.NSRunningApplication.runningApplicationWithProcessIdentifier(pid);
  if (app.isNil() || ObjC.unwrap(app.bundleIdentifier) !== argv[0]) return "other";
  app.activateWithOptions($.NSApplicationActivateIgnoringOtherApps);
  for (let i = 0; i < 40; i++) {
    $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(0.05));
    if ($.NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier === pid) return "front";
  }
  return "behind";
}`

// Front brings the copy of the app with process id pid to the front and reports
// whether macOS then names it as the frontmost app. It activates and does nothing
// else. The caller makes sure that pid is still the copy it means.
func (c Controller) Front(ctx context.Context, bundleID string, pid int) (bool, error) {
	if !validBundleID(bundleID) {
		return false, ErrInvalidBundleID
	}
	if !c.darwin() {
		return false, ErrUnsupported
	}
	if pid <= 1 {
		return false, nil
	}
	stdout, _, code := runner.Run(ctx, runner.Command(runner.SystemDir, "osascript", "-l", "JavaScript", "-e", frontScript, bundleID, strconv.Itoa(pid)))
	return code == 0 && ctx.Err() == nil && strings.TrimSpace(stdout) == "front", nil
}

// Launch is how Open opens the app. The zero value is `open -b <id>`, which
// shows the copy that runs or starts one.
type Launch struct {
	// New starts another copy (`open -n`).
	New bool
	// Env is KEY=VALUE for the app (`open --env`).
	Env []string
	// Unset names variables of kae's own environment kept from `open`, which
	// may hand its environment to the app.
	Unset []string
	// Args is the app's own arguments.
	Args []string
}

// Open opens the app and returns once `open` has exited, which is before the
// app has finished starting.
func (c Controller) Open(ctx context.Context, bundleID string, launch Launch) error {
	if !validBundleID(bundleID) {
		return ErrInvalidBundleID
	}
	if !c.darwin() {
		return ErrUnsupported
	}
	var args []string
	if launch.New {
		args = append(args, "-n")
	}
	args = append(args, "-b", bundleID)
	for _, env := range launch.Env {
		args = append(args, "--env", env)
	}
	if len(launch.Args) > 0 {
		args = append(append(args, "--args"), launch.Args...)
	}
	request := runner.Command(runner.SystemDir, "open", args...)
	if len(launch.Unset) > 0 {
		request.Env = runner.Environ(launch.Unset...)
	}
	if code, err := runner.Launch(ctx, request); err != nil || code != 0 {
		return ErrOpenFailed
	}
	return nil
}

// quitArgs is the osascript argv of the quit. The `is running` test keeps the
// request from launching an app that is not running, which `tell` alone does.
func quitArgs(bundleID string) []string {
	return []string{
		"-e", `set i to "` + bundleID + `"`,
		"-e", "if application id i is running then",
		"-e", "with timeout of " + strconv.Itoa(int(quitEventTimeout/time.Second)) + " seconds",
		"-e", "tell application id i to quit",
		"-e", "end timeout",
		"-e", "end if",
	}
}

// QuitAndRelaunch asks the app to quit, polls `is running` every pollInterval
// until quitDeadline after the request was sent, and runs `open -b <id>` only
// once the app has been observed stopped. A poll that reads StateUnknown is not
// a stop. A quit whose Apple Event timed out (-1712) is not a failure: the app
// may still be quitting, so the wait goes on. It never forces the quit. The
// caller has already established that the app is running and that the user
// consented.
//
// It returns an error and no Outcome in three cases: ErrInvalidBundleID and
// ErrUnsupported, before anything runs, and ctx.Err() once ctx is done, after
// which nothing further is run and the app is not relaunched. Mapping a ctx
// error to a report is the caller's.
func (c Controller) QuitAndRelaunch(ctx context.Context, bundleID string) (Outcome, error) {
	if !validBundleID(bundleID) {
		return 0, ErrInvalidBundleID
	}
	if !c.darwin() {
		return 0, ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	deadline := c.now().Add(quitDeadline)
	if _, stderr, code := runner.Run(ctx, runner.Command(runner.SystemDir, "osascript", quitArgs(bundleID)...)); code != 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		switch {
		case strings.Contains(stderr, deniedMarker):
			return OutcomeQuitDenied, nil
		case !strings.Contains(stderr, timedOutMarker):
			return OutcomeQuitFailed, nil
		}
	}
	for polls := 1; ; polls++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if running(ctx, bundleID) == StateNotRunning {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if c.RelaunchAllowed != nil && !c.RelaunchAllowed() {
				return OutcomeRelaunchWithheld, nil
			}
			if c.Open(ctx, bundleID, Launch{}) != nil {
				return OutcomeRelaunchFailed, nil
			}
			return OutcomeRelaunched, nil
		}
		if polls >= maxPolls || !c.now().Before(deadline) {
			return OutcomeQuitTimeout, nil
		}
		c.sleep(ctx, pollInterval)
	}
}
