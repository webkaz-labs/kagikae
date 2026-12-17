package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// これらのテストは runner.With でプロセス全体の runner を差し替えるため
// t.Parallel にしない。

const testBundleID = "com.example.app"

type call struct {
	launch bool
	name   string
	args   []string
}

// fakeApp は状態を持つ偽 runner。quit を受理する前の `is running` は running を、
// 受理した後は stillRunning 回だけ true を返し、その後 false を返す。
type fakeApp struct {
	calls []call

	// runningReply が非 nil なら、quit 前の `is running` にこの stdout / code を返す。
	runningReply *reply
	quit         reply
	// stillRunning は quit 受理後に `is running` が true を返す回数。負なら止まらない。
	stillRunning int
	// pollReply が非 nil なら、quit 後の `is running` は常にこれを返す。
	pollReply *reply
	launch    reply
	launchErr error
	// onQuit は quit を受けたときに呼ばれる（Apple Event にかかった時間を時計に足す等）。
	onQuit func()
	// onStop は quit 後の `is running` が false を返すときに呼ばれる。
	onStop func()

	quitSeen bool
	// dirs は各呼び出しの作業ディレクトリ。
	dirs []string
}

type reply struct {
	stdout, stderr string
	code           int
}

func (f *fakeApp) Run(ctx context.Context, req runner.Request) runner.Result {
	f.dirs = append(f.dirs, req.Dir)
	return runnertest.Answer(ctx, req, f.answer, f.answerInput)
}

func (f *fakeApp) answer(_ context.Context, name string, args ...string) (string, string, int) {
	f.calls = append(f.calls, call{name: name, args: append([]string(nil), args...)})
	if name != "osascript" {
		return "", "unexpected program", 99
	}
	if reflect.DeepEqual(args, runningArgv) {
		if !f.quitSeen {
			if f.runningReply != nil {
				return f.runningReply.stdout, f.runningReply.stderr, f.runningReply.code
			}
			return "true\n", "", 0
		}
		if f.pollReply != nil {
			return f.pollReply.stdout, f.pollReply.stderr, f.pollReply.code
		}
		if f.stillRunning != 0 {
			if f.stillRunning > 0 {
				f.stillRunning--
			}
			return "true\n", "", 0
		}
		if f.onStop != nil {
			f.onStop()
		}
		return "false\n", "", 0
	}
	if reflect.DeepEqual(args, quitArgv) {
		if f.onQuit != nil {
			f.onQuit()
		}
		// -1712 は Apple Event のタイムアウトで、アプリは quit を受けて終了中でありうる。
		f.quitSeen = f.quit.code == 0 || strings.Contains(f.quit.stderr, "(-1712)")
		return f.quit.stdout, f.quit.stderr, f.quit.code
	}
	return "", "unexpected script", 99
}

func (f *fakeApp) answerInput(ctx context.Context, _ string, name string, args ...string) (string, string, int) {
	return f.answer(ctx, name, args...)
}

func (f *fakeApp) Launch(_ context.Context, req runner.Request) (int, error) {
	f.calls = append(f.calls, call{launch: true, name: req.Name, args: append([]string(nil), req.Args...)})
	f.dirs = append(f.dirs, req.Dir)
	return f.launch.code, f.launchErr
}

// fakeClock は Sleep で時刻を進める。
type fakeClock struct {
	t      time.Time
	sleeps []time.Duration
}

func (c *fakeClock) controller() Controller {
	return Controller{
		GOOS:  "darwin",
		Now:   func() time.Time { return c.t },
		Sleep: func(_ context.Context, d time.Duration) { c.sleeps = append(c.sleeps, d); c.t = c.t.Add(d) },
	}
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)} }

// id はリテラルの specifier でなく変数で渡す（リテラルはコンパイル時に解決され、
// アプリが無い Mac では is running すら -1728 で失敗する）。
var runningArgv = []string{
	"-e", `set i to "com.example.app"`,
	"-e", "try",
	"-e", "set r to application id i is running",
	"-e", "on error number -1728",
	"-e", `return "absent"`,
	"-e", "end try",
	"-e", "return r",
}

var quitArgv = []string{
	"-e", `set i to "com.example.app"`,
	"-e", "if application id i is running then",
	"-e", "with timeout of 10 seconds",
	"-e", "tell application id i to quit",
	"-e", "end timeout",
	"-e", "end if",
}

func TestRunningReadsOnlyTrueAndFalseWithExitZero(t *testing.T) {
	cases := []struct {
		name string
		r    reply
		want State
	}{
		{"running", reply{stdout: "true\n"}, StateRunning},
		{"not running", reply{stdout: "false\n"}, StateNotRunning},
		{"not installed", reply{stdout: "absent\n"}, StateNotRunning},
		{"absent with a failing exit", reply{stdout: "absent\n", code: 1}, StateUnknown},
		{"true with a failing exit", reply{stdout: "true\n", code: 1}, StateUnknown},
		{"false with a failing exit", reply{stdout: "false\n", code: 1}, StateUnknown},
		{"error text", reply{stderr: "execution error: (-1728)", code: 1}, StateUnknown},
		{"other stdout", reply{stdout: "missing value\n"}, StateUnknown},
		{"empty stdout", reply{}, StateUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.r
			fake := &fakeApp{runningReply: &r}
			var got State
			var err error
			runner.With(fake, func() { got, err = newClock().controller().Running(context.Background(), testBundleID) })
			if err != nil || got != tc.want {
				t.Fatalf("Running = %v, %v; want %v", got, err, tc.want)
			}
			want := []call{{name: "osascript", args: runningArgv}}
			if !reflect.DeepEqual(fake.calls, want) {
				t.Fatalf("calls = %#v, want %#v", fake.calls, want)
			}
		})
	}
}

func TestQuitObservedThenRelaunched(t *testing.T) {
	fake := &fakeApp{stillRunning: 3}
	clock := newClock()
	var got Outcome
	var err error
	runner.With(fake, func() { got, err = clock.controller().QuitAndRelaunch(context.Background(), testBundleID) })
	if err != nil || got != OutcomeRelaunched {
		t.Fatalf("QuitAndRelaunch = %v, %v; want relaunched", got, err)
	}
	want := []call{
		{name: "osascript", args: quitArgv},
		{name: "osascript", args: runningArgv},
		{name: "osascript", args: runningArgv},
		{name: "osascript", args: runningArgv},
		{name: "osascript", args: runningArgv},
		{launch: true, name: "open", args: []string{"-b", testBundleID}},
	}
	if !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("calls = %#v\nwant %#v", fake.calls, want)
	}
	// osascript と open -b は作業ディレクトリを読まないシステムのツール。
	if len(fake.dirs) != len(want) || slices.ContainsFunc(fake.dirs, func(dir string) bool { return dir != runner.SystemDir }) {
		t.Fatalf("dirs = %q, want %q for every call", fake.dirs, runner.SystemDir)
	}
	// 間隔は契約値（docs/CLI.md § kae use Semantics の手順 5）なので定数でなく値で書く。
	if wantSleeps := []time.Duration{250 * time.Millisecond, 250 * time.Millisecond, 250 * time.Millisecond}; !reflect.DeepEqual(clock.sleeps, wantSleeps) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, wantSleeps)
	}
}

// quit スクリプトは `is running` で包まれていなければならない。包まないと quit の
// ためにアプリを起動してしまう。
func TestQuitScriptIsWrappedInIsRunning(t *testing.T) {
	args := quitArgs(testBundleID)
	script := []string{}
	for i := 0; i < len(args); i += 2 {
		if args[i] != "-e" {
			t.Fatalf("argv %v: every line must follow -e", args)
		}
		script = append(script, args[i+1])
	}
	if script[0] != `set i to "com.example.app"` || script[1] != "if application id i is running then" || script[len(script)-1] != "end if" {
		t.Fatalf("quit script is not wrapped in an is running test:\n%s", strings.Join(script, "\n"))
	}
}

func TestQuitTimeoutDoesNotRelaunch(t *testing.T) {
	fake := &fakeApp{stillRunning: -1}
	clock := newClock()
	var got Outcome
	runner.With(fake, func() { got, _ = clock.controller().QuitAndRelaunch(context.Background(), testBundleID) })
	if got != OutcomeQuitTimeout {
		t.Fatalf("outcome = %v, want quit_timeout", got)
	}
	for _, c := range fake.calls {
		if c.launch || c.name != "osascript" {
			t.Fatalf("ran %#v after a timeout", c)
		}
	}
	// 待機 80 回 + 最終 poll 1 回（20 秒 / 250ms = 80 回待ち、締切の時点でもう一度問う）。
	if n := len(clock.sleeps); n != 80 {
		t.Fatalf("slept %d times, want 80", n)
	}
	if elapsed := clock.t.Sub(newClock().t); elapsed != 20*time.Second {
		t.Fatalf("waited %v, want 20s", elapsed)
	}
	if polls := len(fake.calls) - 1; polls != 81 {
		t.Fatalf("polled %d times", polls)
	}
}

// 待機中に unknown が返っても終了とは見なさない。
func TestUnknownPollIsNotAStop(t *testing.T) {
	fake := &fakeApp{pollReply: &reply{stderr: "boom", code: 1}}
	var got Outcome
	runner.With(fake, func() { got, _ = newClock().controller().QuitAndRelaunch(context.Background(), testBundleID) })
	if got != OutcomeQuitTimeout {
		t.Fatalf("outcome = %v, want quit_timeout", got)
	}
	for _, c := range fake.calls {
		if c.launch {
			t.Fatalf("relaunched on an unknown poll")
		}
	}
}

func TestCancelledContextStopsWaiting(t *testing.T) {
	fake := &fakeApp{stillRunning: -1}
	ctx, cancel := context.WithCancel(context.Background())
	clock := newClock()
	c := clock.controller()
	c.Sleep = func(_ context.Context, d time.Duration) { cancel(); clock.t = clock.t.Add(d) }
	var got Outcome
	var err error
	runner.With(fake, func() { got, err = c.QuitAndRelaunch(ctx, testBundleID) })
	if !errors.Is(err, context.Canceled) || got != 0 || len(fake.calls) != 2 {
		t.Fatalf("outcome = %v, err = %v after %d calls", got, err, len(fake.calls))
	}
}

// 既に終わった ctx では何も実行しない。
func TestDoneContextRunsNothing(t *testing.T) {
	fake := &fakeApp{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var err error
	runner.With(fake, func() { _, err = newClock().controller().QuitAndRelaunch(ctx, testBundleID) })
	if !errors.Is(err, context.Canceled) || len(fake.calls) != 0 {
		t.Fatalf("err = %v, calls %#v", err, fake.calls)
	}
}

// 終了を観測した直後に ctx が終わったら open しない。
func TestContextDoneBeforeRelaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeApp{onStop: cancel}
	var err error
	runner.With(fake, func() { _, err = newClock().controller().QuitAndRelaunch(ctx, testBundleID) })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	for _, c := range fake.calls {
		if c.launch {
			t.Fatal("relaunched after ctx was done")
		}
	}
}

// quit の実行中に ctx が終わったら（osascript は kill されて失敗する）、失敗の
// outcome でなく ctx のエラーを返す。
func TestContextDoneDuringQuit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeApp{quit: reply{code: 1}, onQuit: cancel}
	var got Outcome
	var err error
	runner.With(fake, func() { got, err = newClock().controller().QuitAndRelaunch(ctx, testBundleID) })
	if !errors.Is(err, context.Canceled) || got != 0 || len(fake.calls) != 1 {
		t.Fatalf("outcome = %v, err = %v, calls %d", got, err, len(fake.calls))
	}
}

// 締切は quit 要求の前から数える。Apple Event に 10 秒かかったら、待機は残り 10 秒。
func TestDeadlineCountsFromBeforeTheQuit(t *testing.T) {
	clock := newClock()
	start := clock.t
	fake := &fakeApp{stillRunning: -1, onQuit: func() { clock.t = clock.t.Add(10 * time.Second) }}
	var got Outcome
	runner.With(fake, func() { got, _ = clock.controller().QuitAndRelaunch(context.Background(), testBundleID) })
	if got != OutcomeQuitTimeout {
		t.Fatalf("outcome = %v", got)
	}
	if elapsed := clock.t.Sub(start); elapsed != 20*time.Second {
		t.Fatalf("waited %v in all, want 20s", elapsed)
	}
}

// -1712（quit の Apple Event がタイムアウト）は失敗でなく、待機を続ける。
func TestQuitEventTimeoutKeepsWaiting(t *testing.T) {
	fake := &fakeApp{quit: reply{stderr: "execution error: timed out. (-1712)\n", code: 1}, stillRunning: 2}
	var got Outcome
	var err error
	runner.With(fake, func() { got, err = newClock().controller().QuitAndRelaunch(context.Background(), testBundleID) })
	if err != nil || got != OutcomeRelaunched {
		t.Fatalf("outcome = %v, %v; want relaunched", got, err)
	}
}

// 時計か sleep の片方しか注入されていなくても、poll 回数の上限で止まる。
// ここでは Sleep だけを no-op で注入し、実時計がほぼ進まない状態にする。
func TestPollCountStopsWithoutAMovingClock(t *testing.T) {
	fake := &fakeApp{stillRunning: -1}
	c := Controller{GOOS: "darwin", Sleep: func(context.Context, time.Duration) {}}
	var got Outcome
	runner.With(fake, func() { got, _ = c.QuitAndRelaunch(context.Background(), testBundleID) })
	if got != OutcomeQuitTimeout {
		t.Fatalf("outcome = %v", got)
	}
	// 待機 80 回 + 最終 poll 1 回。
	if polls := len(fake.calls) - 1; polls != 81 {
		t.Fatalf("polled %d times, want 81", polls)
	}
}

func TestStringNamesConstants(t *testing.T) {
	for v, want := range map[fmt.Stringer]string{
		StateUnknown: "StateUnknown", StateRunning: "StateRunning", StateNotRunning: "StateNotRunning", State(9): "State(9)",
		OutcomeRelaunched: "OutcomeRelaunched", OutcomeRelaunchFailed: "OutcomeRelaunchFailed",
		OutcomeQuitTimeout: "OutcomeQuitTimeout", OutcomeQuitDenied: "OutcomeQuitDenied",
		OutcomeQuitFailed: "OutcomeQuitFailed", OutcomeRelaunchWithheld: "OutcomeRelaunchWithheld", Outcome(0): "Outcome(0)",
	} {
		if got := v.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestQuitFailures(t *testing.T) {
	cases := []struct {
		name string
		r    reply
		want Outcome
	}{
		{"automation not permitted", reply{stderr: "35:70: execution error: Nicht berechtigt. (-1743)\n", code: 1}, OutcomeQuitDenied},
		{"other error number", reply{stderr: "execution error: Connection is invalid. (-609)\n", code: 1}, OutcomeQuitFailed},
		{"-1743 without the parentheses is not read", reply{stderr: "error -17430\n", code: 1}, OutcomeQuitFailed},
		{"no output", reply{code: 1}, OutcomeQuitFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeApp{quit: tc.r}
			var got Outcome
			runner.With(fake, func() { got, _ = newClock().controller().QuitAndRelaunch(context.Background(), testBundleID) })
			if got != tc.want {
				t.Fatalf("outcome = %v, want %v", got, tc.want)
			}
			if want := []call{{name: "osascript", args: quitArgv}}; !reflect.DeepEqual(fake.calls, want) {
				t.Fatalf("calls after a failed quit = %#v", fake.calls)
			}
		})
	}
}

func TestRelaunchWithheld(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		fake := &fakeApp{}
		c := newClock().controller()
		c.RelaunchAllowed = func() bool {
			if !fake.quitSeen {
				t.Error("asked before the quit")
			}
			return allowed
		}
		var got Outcome
		runner.With(fake, func() { got, _ = c.QuitAndRelaunch(context.Background(), testBundleID) })
		opened := slices.ContainsFunc(fake.calls, func(c call) bool { return c.launch })
		if want := map[bool]Outcome{false: OutcomeRelaunchWithheld, true: OutcomeRelaunched}[allowed]; got != want || opened != allowed {
			t.Errorf("allowed %v: outcome %v, opened %v", allowed, got, opened)
		}
	}
}

func TestOpenArguments(t *testing.T) {
	for _, tc := range []struct {
		name   string
		launch Launch
		want   []string
	}{
		{"show or start", Launch{}, []string{"-b", testBundleID}},
		{"another copy", Launch{New: true}, []string{"-n", "-b", testBundleID}},
		{
			"another copy on its own data",
			Launch{New: true, Env: []string{"A=1", "B=2"}, Args: []string{"--user-data-dir=/x y"}},
			[]string{"-n", "-b", testBundleID, "--env", "A=1", "--env", "B=2", "--args", "--user-data-dir=/x y"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeApp{}
			runner.With(fake, func() {
				if err := newClock().controller().Open(context.Background(), testBundleID, tc.launch); err != nil {
					t.Fatal(err)
				}
			})
			if want := []call{{launch: true, name: "open", args: tc.want}}; !reflect.DeepEqual(fake.calls, want) {
				t.Errorf("calls = %#v", fake.calls)
			}
		})
	}
	for _, fake := range []*fakeApp{{launch: reply{code: 1}}, {launchErr: errors.New("exec: not found")}} {
		runner.With(fake, func() {
			if err := newClock().controller().Open(context.Background(), testBundleID, Launch{}); !errors.Is(err, ErrOpenFailed) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestInstancesReadsOnlyAWholeList(t *testing.T) {
	for _, tc := range []struct {
		reply reply
		want  []int
		ok    bool
	}{
		{reply{stdout: "pids\n"}, []int{}, true},
		{reply{stdout: "pids 12 345\n"}, []int{12, 345}, true},
		{reply{stdout: "pids 12", code: 1}, nil, false},
		{reply{stdout: ""}, nil, false},
		{reply{stdout: "12 345\n"}, nil, false},
		{reply{stdout: "pids 12 x\n"}, nil, false},
		{reply{stdout: "pids -1\n"}, nil, false},
	} {
		fake := &runnertest.Fake{Stdout: tc.reply.stdout, Code: tc.reply.code}
		runner.With(fake, func() {
			got, err := newClock().controller().Instances(context.Background(), testBundleID)
			if !reflect.DeepEqual(got, tc.want) || (err == nil) != tc.ok || err != nil && !errors.Is(err, ErrInstancesUnknown) {
				t.Errorf("%+v: %v, %v", tc.reply, got, err)
			}
			if fake.Name != "osascript" || len(fake.Args) == 0 || fake.Args[len(fake.Args)-1] != testBundleID {
				t.Errorf("ran %s %q", fake.Name, fake.Args)
			}
		})
	}
}

func TestFrontReportsOnlyWhatMacOSConfirms(t *testing.T) {
	for _, tc := range []struct {
		pid   int
		reply reply
		want  bool
		runs  bool
	}{
		{4242, reply{stdout: "front\n"}, true, true},
		{4242, reply{stdout: "behind\n"}, false, true},
		{4242, reply{stdout: "other\n"}, false, true},
		{4242, reply{stdout: "front\n", code: 1}, false, true},
		{4242, reply{}, false, true},
		{0, reply{stdout: "front\n"}, false, false},
	} {
		fake := &runnertest.Fake{Stdout: tc.reply.stdout, Code: tc.reply.code}
		runner.With(fake, func() {
			got, err := newClock().controller().Front(context.Background(), testBundleID, tc.pid)
			if got != tc.want || err != nil {
				t.Errorf("%+v: %t, %v", tc, got, err)
			}
			if (fake.Name != "") != tc.runs || tc.runs && (fake.Name != "osascript" || !slices.Equal(fake.Args[len(fake.Args)-2:], []string{testBundleID, "4242"})) {
				t.Errorf("%+v ran %s %q", tc, fake.Name, fake.Args)
			}
		})
	}
}

func TestRelaunchFailure(t *testing.T) {
	cases := []struct {
		name string
		code int
		err  error
	}{
		{"open exits non-zero", 1, nil},
		// 起動できない場合はエラーだけで失敗と判定する（exit code に頼らない）。
		{"open cannot start", 0, errors.New("exec: not found")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeApp{launch: reply{code: tc.code}, launchErr: tc.err}
			var got Outcome
			runner.With(fake, func() { got, _ = newClock().controller().QuitAndRelaunch(context.Background(), testBundleID) })
			if got != OutcomeRelaunchFailed {
				t.Fatalf("outcome = %v, want relaunch_failed", got)
			}
		})
	}
}

func TestOffDarwinRunsNothing(t *testing.T) {
	fake := &fakeApp{}
	c := Controller{GOOS: "linux"}
	var state State
	var stateErr, quitErr error
	runner.With(fake, func() {
		state, stateErr = c.Running(context.Background(), testBundleID)
		_, quitErr = c.QuitAndRelaunch(context.Background(), testBundleID)
		if err := c.Open(context.Background(), testBundleID, Launch{}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Open err = %v", err)
		}
		if _, err := c.Instances(context.Background(), testBundleID); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Instances err = %v", err)
		}
		if _, err := c.Front(context.Background(), testBundleID, 4242); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Front err = %v", err)
		}
	})
	if state != StateNotRunning || stateErr != nil || !errors.Is(quitErr, ErrUnsupported) {
		t.Fatalf("Running = %v, %v; QuitAndRelaunch err = %v", state, stateErr, quitErr)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("ran %#v off darwin", fake.calls)
	}
}

func TestInvalidBundleIDRunsNothing(t *testing.T) {
	for _, id := range []string{
		"",
		"codex",
		`com.example" to quit`,
		"com.example.app\nend if",
		`com.example\app`,
		"com.example app",
		"com..example",
		".com.example",
		strings.Repeat("a.", 128) + "b",
	} {
		fake := &fakeApp{}
		c := newClock().controller()
		var runErr, quitErr error
		runner.With(fake, func() {
			_, runErr = c.Running(context.Background(), id)
			_, quitErr = c.QuitAndRelaunch(context.Background(), id)
			if err := c.Open(context.Background(), id, Launch{}); !errors.Is(err, ErrInvalidBundleID) {
				t.Errorf("%q: Open err = %v", id, err)
			}
			if _, err := c.Instances(context.Background(), id); !errors.Is(err, ErrInvalidBundleID) {
				t.Errorf("%q: Instances err = %v", id, err)
			}
			if _, err := c.Front(context.Background(), id, 4242); !errors.Is(err, ErrInvalidBundleID) {
				t.Errorf("%q: Front err = %v", id, err)
			}
		})
		if !errors.Is(runErr, ErrInvalidBundleID) || !errors.Is(quitErr, ErrInvalidBundleID) {
			t.Fatalf("%q: errors %v, %v", id, runErr, quitErr)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("%q: ran %#v", id, fake.calls)
		}
	}
	// 実際に使う bundle id は通る。
	if !validBundleID("com.openai.codex") {
		t.Fatal("com.openai.codex rejected")
	}
}

// 実 osascript で、存在しない id のスクリプトが実行時まで進むことを確かめる
// （リテラル specifier だとコンパイル時に -1728 で落ち、StateUnknown になった）。
// 存在しない id なのでアプリを起動も終了もしない。
func TestRealOsascriptResolvesTheIDAtRunTime(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin only")
	}
	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("no osascript")
	}
	const missing = "com.example.kae-not-installed"
	runner.With(runner.Local{}, func() {
		state, err := Controller{}.Running(context.Background(), missing)
		if err != nil || state != StateNotRunning {
			t.Fatalf("Running(%s) = %v, %v; want StateNotRunning", missing, state, err)
		}
		// quit スクリプトもコンパイルを通り、is running の評価で -1728 になる
		// （構文エラーなら -2740 / -2741）。
		_, stderr, code := runner.Run(context.Background(), runner.Command(runner.SystemDir, "osascript", quitArgs(missing)...))
		if code == 0 || !strings.Contains(stderr, "(-1728)") {
			t.Fatalf("quit script on a missing id: code %d, stderr %q", code, stderr)
		}
		// 前面に出す script も、bundle id が違うアプリには何もしない。相手は今の最前面の
		// アプリなので、照合が壊れていても画面は変わらない。
		const frontmost = `ObjC.import("AppKit"); String($.NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier)`
		pid, _, code := runner.Run(context.Background(), runner.Command(runner.SystemDir, "osascript", "-l", "JavaScript", "-e", frontmost))
		pid = strings.TrimSpace(pid)
		if _, err := strconv.Atoi(pid); code != 0 || err != nil {
			t.Skip("no frontmost app")
		}
		stdout, stderr, code := runner.Run(context.Background(), runner.Command(runner.SystemDir, "osascript", "-l", "JavaScript", "-e", frontScript, missing, pid))
		if code != 0 || strings.TrimSpace(stdout) != "other" {
			t.Fatalf("front script on another app: code %d, %q, %q", code, stdout, stderr)
		}
	})
}
