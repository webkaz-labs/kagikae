package cmd

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

const terminalThread = "77777777-7777-4777-8777-777777777777"

// terminalPaths are the files a codex process with codex home home has open;
// one that holds a conversation also has its rollout, under the real home real.
func terminalPaths(home, real string, holds bool) []string {
	open := []string{"/dev/ttys001", "->0x1234", home + "/tmp/arg0-macos/codex-arg0Ab1/.lock", home + "/logs_2.sqlite-wal"}
	if holds {
		open = append(open, home+"/thread-writer-locks/"+terminalThread+".lock",
			real+"/sessions/2026/12/16/rollout-2026-12-16T10-00-00-"+terminalThread+".jsonl")
	}
	return open
}

// stubTerminals makes the processes and their open files the fixture's.
func stubTerminals(app *App, entries []processEntry, files map[int]codexOpenPaths) {
	app.processList = func() ([]processEntry, bool) { return entries, true }
	app.codexProcessFiles = func(_ context.Context, pids []int) (map[int]codexOpenPaths, bool) {
		read := map[int]codexOpenPaths{}
		for _, pid := range pids {
			if open, ok := files[pid]; ok {
				read[pid] = open
			}
		}
		return read, true
	}
}

func TestObserveCodexTerminals(t *testing.T) {
	const real, run = "/home/u/.codex", "/home/u/.local/share/kagikae/isolation/global/codex/side/.shared-run"
	const copied = "/home/u/.local/share/kagikae/apps/codex-run/side"
	terminal := func(pid int) processEntry {
		return processEntry{PID: pid, Parent: 50, Name: "codex", Terminal: true}
	}
	for _, tc := range []struct {
		name    string
		entries []processEntry
		files   map[int]codexOpenPaths
		want    codexTerminals
	}{
		{
			name:    "a conversation of the real home",
			entries: []processEntry{terminal(1)},
			files:   map[int]codexOpenPaths{1: {paths: terminalPaths(real, real, true)}},
			want:    codexTerminals{Staying: 1},
		},
		{
			// A subagent's rollout is open in the same process.
			name:    "subagents do not add to their terminal",
			entries: []processEntry{terminal(1)},
			files: map[int]codexOpenPaths{1: {paths: append(terminalPaths(real, real, true),
				real+"/sessions/2026/12/16/rollout-2026-12-16T11-00-00-88888888-8888-4888-8888-888888888888.jsonl")}},
			want: codexTerminals{Staying: 1},
		},
		{
			name:    "a terminal without a conversation of its own",
			entries: []processEntry{terminal(1)},
			files:   map[int]codexOpenPaths{1: {paths: terminalPaths(real, real, false)}},
		},
		{
			name:    "kae run keeps its rollouts in the real home",
			entries: []processEntry{terminal(1)},
			files:   map[int]codexOpenPaths{1: {paths: terminalPaths(run, real, true)}},
			want:    codexTerminals{OwnLogin: 1},
		},
		{
			// lsof names the file a link leads to.
			name:    "kae run shares the writer locks of the real home",
			entries: []processEntry{terminal(1)},
			files: map[int]codexOpenPaths{1: {paths: append(terminalPaths(run, real, false),
				real+"/thread-writer-locks/"+terminalThread+".lock", real+"/sessions/2026/12/16/rollout-2026-12-16T10-00-00-"+terminalThread+".jsonl")}},
			want: codexTerminals{OwnLogin: 1},
		},
		{
			name:    "kae run on a login copy, with the writer locks of another home",
			entries: []processEntry{terminal(1)},
			files: map[int]codexOpenPaths{1: {paths: append(terminalPaths(copied, real, false),
				run+"/thread-writer-locks/"+terminalThread+".lock", real+"/sessions/2026/12/16/rollout-2026-12-16T10-00-00-"+terminalThread+".jsonl")}},
			want: codexTerminals{OwnLogin: 1},
		},
		{
			name:    "the real home and another",
			entries: []processEntry{terminal(1)},
			files:   map[int]codexOpenPaths{1: {paths: append(terminalPaths(real, real, true), copied+"/tmp/arg0-macos/codex-arg0Ab1/.lock")}},
			want:    codexTerminals{Unknown: 1},
		},
		{
			name:    "open files that tell no home, or none read",
			entries: []processEntry{terminal(1), terminal(2)},
			files:   map[int]codexOpenPaths{1: {paths: []string{"/dev/ttys001", real + "/sessions/2026/x.jsonl"}}},
			want:    codexTerminals{Unknown: 2},
		},
		{
			// Without an arg0 lock the writer lock names the home.
			name:    "no arg0 lock, a writer lock in the real home and databases elsewhere",
			entries: []processEntry{terminal(1)},
			files: map[int]codexOpenPaths{1: {paths: []string{
				"/dev/ttys001", "/data/state_5.sqlite",
				real + "/thread-writer-locks/" + terminalThread + ".lock", real + "/sessions/2026/12/16/rollout-2026-12-16T10-00-00-" + terminalThread + ".jsonl",
			}}},
			want: codexTerminals{Staying: 1},
		},
		{
			name:    "databases elsewhere do not hide the home",
			entries: []processEntry{terminal(1)},
			files:   map[int]codexOpenPaths{1: {paths: append(terminalPaths(real, real, true), "/data/state_5.sqlite")}},
			want:    codexTerminals{Staying: 1},
		},
		{
			name: "the daemon, the app's server, helpers and other programs",
			entries: []processEntry{
				{PID: 1, Parent: 1, Name: "codex"},
				{PID: 2, Parent: 60, Name: "codex"},
				terminal(3),
				{PID: 4, Parent: 3, Name: "codex", Terminal: true},
				{PID: 5, Parent: 3, Name: "codex-code-mode-", Terminal: true},
			},
			files: map[int]codexOpenPaths{
				1: {paths: terminalPaths(real, real, true)}, 2: {paths: terminalPaths(real, real, true)},
				3: {paths: terminalPaths(real, real, true)}, 4: {paths: terminalPaths(real, real, true)},
				5: {paths: terminalPaths(real, real, true)},
			},
			want: codexTerminals{Staying: 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			stubTerminals(app, tc.entries, tc.files)
			if got, ok := app.observeCodexTerminals(t.Context(), real); !ok || got != tc.want {
				t.Errorf("counts = %+v, %t; want %+v", got, ok, tc.want)
			}
		})
	}
}

// A terminal that exits between the list and the read is not counted, and does
// not cost the others their count: lsof fails for every PID when one is gone.
func TestObserveCodexTerminalsReadsAgainWhenOneExited(t *testing.T) {
	const home = "/home/u/.codex"
	for _, failsWhole := range []bool{true, false} {
		app := testApp(t, nil)
		lists := 0
		app.processList = func() ([]processEntry, bool) {
			lists++
			entries := []processEntry{{PID: 1, Name: "codex", Terminal: true}}
			if lists == 1 {
				entries = append(entries, processEntry{PID: 2, Name: "codex", Terminal: true})
			}
			return entries, true
		}
		app.codexProcessFiles = func(_ context.Context, pids []int) (map[int]codexOpenPaths, bool) {
			return map[int]codexOpenPaths{1: {paths: terminalPaths(home, home, true)}}, len(pids) == 1 || !failsWhole
		}
		if got, ok := app.observeCodexTerminals(t.Context(), home); !ok || got != (codexTerminals{Staying: 1}) || lists != 2 {
			t.Errorf("whole read fails = %t: counts = %+v, %t after %d lists", failsWhole, got, ok, lists)
		}
	}
}

func TestObserveCodexTerminalsReadsAtMostItsLimit(t *testing.T) {
	for _, n := range []int{codexTerminalLimit, codexTerminalLimit + 1} {
		app := testApp(t, nil)
		var entries []processEntry
		files := map[int]codexOpenPaths{}
		for pid := 1; pid <= n; pid++ {
			entries = append(entries, processEntry{PID: pid, Name: "codex", Terminal: true})
			files[pid] = codexOpenPaths{paths: terminalPaths("/home/u/.codex", "/home/u/.codex", true)}
		}
		stubTerminals(app, entries, files)
		if got, ok := app.observeCodexTerminals(t.Context(), "/home/u/.codex"); ok != (n <= codexTerminalLimit) || ok && got.Staying != n {
			t.Errorf("%d terminals: counts = %+v, %t", n, got, ok)
		}
	}
}

// kae add and kae rollback keep the fixed warning and read no process.
func TestOnlyASwitchCountsTerminals(t *testing.T) {
	for _, op := range []residentOp{residentOpLogin, residentOpRollback, residentOpSwitch} {
		f := newResidentFixture(t)
		reads := 0
		f.app.processList = func() ([]processEntry, bool) { reads++; return nil, true }
		f.app.codexProcessFiles = func(context.Context, []int) (map[int]codexOpenPaths, bool) { reads++; return nil, true }
		var slot residentSlot
		changed := func(context.Context) ([]byte, bool) { return nil, false }
		captureBoth(t, func() int {
			f.app.planResidents(t.Context(), constants.ToolCodex, changed, nil, &slot, residentMode{op: op, noRestart: true})
			return constants.ExitOK
		})
		counts := op == residentOpSwitch
		if session := slot.Residents[len(slot.Residents)-1]; session.Kind != constants.ResidentKindSession || (session.Terminals != nil) != counts || (reads > 0) != counts {
			t.Errorf("op %d: session %+v after %d reads", op, session, reads)
		}
	}
}

// A directory bound for codex links the real home's files, so only its working
// directory tells its login apart.
func TestObserveCodexTerminalsInABoundDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testApp(t, nil)
	if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, fragmentRelPath), renderDirFragment("", modeShared,
		[]isolationEntry{{Tool: constants.ToolCodex, Account: "side", EnvVar: isolationEnvVar(constants.ToolCodex), Dir: "/store"}}, nil, nil))
	stubTerminals(app, []processEntry{{PID: 1, Name: "codex", Terminal: true}},
		map[int]codexOpenPaths{1: {cwd: filepath.Join(dir, "sub"), paths: terminalPaths("/home/u/.codex", "/home/u/.codex", true)}})
	if got, ok := app.observeCodexTerminals(t.Context(), "/home/u/.codex"); !ok || got != (codexTerminals{OwnLogin: 1}) {
		t.Fatalf("counts = %+v, %t", got, ok)
	}
}

func TestParseLsofFields(t *testing.T) {
	got := parseLsofFields("p12\nfcwd\nn/code/side-project\nf3\nn/home/u/.codex/logs_2.sqlite\np13\nf4\nn->0x1\n")
	if got[12].cwd != "/code/side-project" || strings.Join(got[12].paths, ",") != "/home/u/.codex/logs_2.sqlite" || strings.Join(got[13].paths, ",") != "->0x1" {
		t.Fatalf("parsed %+v", got)
	}
}

// The switch goes on with the counts in place of the fixed warning, and with
// that warning when kae could not count. No path, PID or thread is printed.
func TestUseCodexReportsTheTerminalsItLeaves(t *testing.T) {
	for _, tc := range []struct {
		name       string
		opts       commonOpts
		unread     bool
		none       bool
		japanese   bool
		want       []string // stderr
		wantsFixed bool
		entry      residentEntry
	}{
		{name: "counted", want: []string{
			"kae: warning: codex: 2 open terminals outside the managed daemon keep the account they started with", "codex --no-daemon resume <session-id>",
			"kae: warning: codex: could not tell whether 1 open terminal", "kae: note: codex: 1 open terminal has a login of its own",
		}, entry: residentEntry{Kind: "session", Observed: "present", Outcome: "warned", Terminals: &codexTerminals{Staying: 2, OwnLogin: 1, Unknown: 1}}},
		{
			name: "dry run", opts: commonOpts{DryRun: true}, want: []string{"codex: 2 open terminals outside the managed daemon"},
			entry: residentEntry{Kind: "session", Observed: "present", Outcome: "warned", Terminals: &codexTerminals{Staying: 2, OwnLogin: 1, Unknown: 1}},
		},
		{name: "no terminal", none: true, entry: residentEntry{Kind: "session", Observed: "absent", Outcome: "none", Terminals: &codexTerminals{}}},
		{name: "unreadable", unread: true, wantsFixed: true, entry: sessionEntry},
		{
			name: "Japanese", japanese: true, want: []string{"起動中の端末 2 件は、起動時のアカウントのままです"},
			entry: residentEntry{Kind: "session", Observed: "present", Outcome: "warned", Terminals: &codexTerminals{Staying: 2, OwnLogin: 1, Unknown: 1}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			f := newResidentFixture(t)
			home, err := filepath.EvalSymlinks(filepath.Join(f.app.Env.Home, ".codex"))
			if err != nil {
				t.Fatal(err)
			}
			files := map[int]codexOpenPaths{
				4001: {cwd: "/code/side-project", paths: terminalPaths(home, home, true)},
				4002: {cwd: "/code/side-project", paths: terminalPaths(home, home, true)},
				4003: {paths: terminalPaths("/elsewhere/.codex", home, true)},
				4004: {paths: []string{"/dev/ttys001"}},
			}
			var entries []processEntry
			if !tc.none {
				for pid := range files {
					entries = append(entries, processEntry{PID: pid, Parent: 50, Name: "codex", Terminal: true})
				}
			}
			stubTerminals(f.app, entries, files)
			if tc.unread {
				f.app.codexProcessFiles = func(context.Context, []int) (map[int]codexOpenPaths, bool) { return nil, false }
			}
			authPath := filepath.Join(f.app.Env.Home, ".codex", "auth.json")
			before := readFile(t, authPath)
			tc.opts.Format = formatJSON
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(t.Context(), f.app, tc.opts, constants.ToolCodex, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			validateReport(t, out, "switch_report")
			assertNoResidentPII(t, out, stderr)
			for _, private := range []string{terminalThread, "/code/side-project", "rollout-", "4001", "/elsewhere", "thread-writer-locks"} {
				if strings.Contains(out+stderr, private) {
					t.Errorf("output names %q: %s%s", private, out, stderr)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q: %s", want, stderr)
				}
			}
			if fixed := strings.Contains(stderr, warnSession) && strings.Contains(stderr, warnRoutes); fixed != tc.wantsFixed {
				t.Errorf("fixed warning = %t, want %t: %s", fixed, tc.wantsFixed, stderr)
			}
			if tc.none && strings.Contains(stderr, "terminal") {
				t.Errorf("nothing to say, but: %s", stderr)
			}
			if wrote := readFile(t, authPath) != before; wrote == tc.opts.DryRun {
				t.Errorf("wrote = %t under dry run %t", wrote, tc.opts.DryRun)
			}
			var report struct {
				Results []struct {
					Residents []residentEntry `json:"residents"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			residents := report.Results[0].Residents
			got, _ := json.Marshal(residents[len(residents)-1])
			want, _ := json.Marshal(tc.entry)
			if string(got) != string(want) {
				t.Errorf("session entry = %s, want %s", got, want)
			}
		})
	}
}
