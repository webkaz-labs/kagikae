package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

const (
	testTMPDIRChildEnv = "KAE_TEST_TMPDIR_CHILD"
	testTMPDIRChildRan = "kae-test-tmpdir-child-ran"
	testGitOverrideEnv = "KAE_TEST_GIT_OVERRIDE"
)

// TestMain closes three process-wide holes that a per-test fixture cannot close:
// t.TempDir must never land inside a repository whose info/exclude a pin can
// append to, every subprocess seam starts fail-loud until a test opts in, and
// HOME and the XDG roots never point at the operator's real state.
// The moved call sites (secret, keychain) reach no guard of runner.Default: an App's
// Env.Proc is a testProc, which refuses every call but the login Keychain check until
// the test installs a double with useProc. testAppAtHome and testNewApp build one.
// osLaunchWithEnv is runner.LaunchWithEnv before TestMain stubs it, for the tests
// that run a stand-in codex or no codex at all through it (standInCodex and
// TestRestartThatCannotStart).
var osLaunchWithEnv = runner.LaunchWithEnv

var osRunInteractive = runner.RunInteractive

// osRunOwnedStdioGroup is the production value of its seam, for a test that starts a
// fake of its own.
var osRunOwnedStdioGroup = runner.RunOwnedStdioGroup

var osQueryBounded = runner.QueryBounded

var osRunLeasedStdioRenewal = runner.RunLeasedStdioRenewal

func TestMain(m *testing.M) {
	if code, handled := runner.ExecLockGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	// kae's claude entry runs the test binary as kae (run_claude_entry_test.go).
	if len(os.Args) > 1 && os.Args[1] == claudeRunEntryCommand {
		os.Exit(cmdClaudeRunEntry(os.Args[2:]))
	}
	// These variables select a repository independently of the process cwd. Clear
	// them for the process, not only for the probe below: ensureGitExcluded uses
	// real git during tests and would otherwise mutate the caller-selected repo.
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		if err := os.Unsetenv(key); err != nil {
			fmt.Fprintf(os.Stderr, "kae tests: cannot clear %s: %v\n", key, err)
			os.Exit(1)
		}
	}
	// Assertions on human text assert the English rendering; neither KAE_LANG nor
	// the developer's locale may reach them (docs/VALIDATION.md § Output language
	// in tests). A test that renders Japanese calls l10ntest.UseJapanese.
	if err := l10ntest.PinEnglish(); err != nil {
		fmt.Fprintf(os.Stderr, "kae tests: cannot pin English: %v\n", err)
		os.Exit(1)
	}
	for _, base := range []struct{ name, dir string }{
		{"TMPDIR", os.TempDir()}, {"GOTMPDIR", os.Getenv("GOTMPDIR")},
	} {
		if base.dir == "" {
			continue
		}
		root, inside, err := tempDirGitWorktree(base.dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "kae tests: cannot verify %s isolation: %v\n", base.name, err)
			os.Exit(1)
		}
		if inside {
			fmt.Fprintf(os.Stderr,
				"kae tests: refusing %s %q inside git worktree %q; tests can append to that repository's .git/info/exclude\n",
				base.name, base.dir, root)
			os.Exit(1)
		}
	}

	// HOME starts in a process-wide temp tree and every XDG root is unset, so each
	// root derives from that HOME: a test that sets only some of them (statusline
	// session records resolve StateDir from the environment) cannot reach the
	// operator's real state, and the layout matches CI, which sets no XDG root.
	// A test that needs its own layout still overrides with t.Setenv.
	isolatedRoot := ""
	if !keepsFixtureEnv() {
		root, err := os.MkdirTemp("", "kae-cmd-test-home-")
		if err != nil {
			fmt.Fprintf(os.Stderr, "kae tests: cannot create isolated HOME: %v\n", err)
			os.Exit(1)
		}
		isolatedRoot = root
		if err := os.Setenv("HOME", root); err != nil {
			fmt.Fprintf(os.Stderr, "kae tests: cannot isolate HOME: %v\n", err)
			os.Exit(1)
		}
		for _, key := range xdgRootEnv {
			if err := os.Unsetenv(key); err != nil {
				fmt.Fprintf(os.Stderr, "kae tests: cannot unset %s: %v\n", key, err)
				os.Exit(1)
			}
		}
	}

	// Power-loss durability cannot be observed by a test, and a full fsync costs
	// ~4 ms per credential write on macOS. patch's own tests pin the default
	// SyncFile and its failure path; SyncDir's default opens the directory.
	savedSyncFile, savedSyncDir := patch.SyncFile, patch.SyncDir
	patch.SyncFile = func(*os.File) error { return nil }
	patch.SyncDir = func(string) error { return nil }

	savedDefault := runner.Default
	savedInteractive := runner.RunInteractive
	savedWithEnv := runner.RunWithEnv
	savedLaunchWithEnv := runner.LaunchWithEnv
	savedQueryWithEnv := runner.QueryWithEnv
	savedQueryBounded := runner.QueryBounded
	savedOwnedStdio := runner.RunOwnedStdio
	savedOwnedStdioGroup := runner.RunOwnedStdioGroup
	savedOwnedProtocolPipeGroup := runner.RunOwnedProtocolPipeGroup
	savedLeasedStdio := runner.RunLeasedStdio
	savedLeasedStdioToCompletion := runner.RunLeasedStdioToCompletion
	savedLeasedStdioRenewal := runner.RunLeasedStdioRenewal
	savedChromeForeground := foregroundDedicatedChrome
	foregroundDedicatedChrome = func(context.Context, string, string, func(context.Context) bool) bool {
		return false
	}
	runner.Default = cmdTestRunnerGuard{next: savedDefault}
	runner.RunInteractive = func(_ context.Context, req runner.Request) (int, error) {
		name, args := req.Name, req.Args
		panicUnstubbedRunner("runner.RunInteractive", name, args)
		return 1, nil
	}
	runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
		name, args := req.Name, req.Args
		panicUnstubbedRunner("runner.RunWithEnv", name, args)
		return "", "", 1
	}

	runner.LaunchWithEnv = func(_ context.Context, req runner.Request) (string, int, error) {
		name, args := req.Name, req.Args
		panicUnstubbedRunner("runner.LaunchWithEnv", name, args)
		return "", 1, nil
	}

	runner.QueryWithEnv = func(_ context.Context, req runner.Request) (string, int, error) {
		name, args := req.Name, req.Args
		panicUnstubbedRunner("runner.QueryWithEnv", name, args)
		return "", 1, nil
	}

	runner.QueryBounded = func(_ context.Context, _ string, name string, args ...string) (string, int) {
		panicUnstubbedRunner("runner.QueryBounded", name, args)
		return "", 1
	}
	runner.RunOwnedStdio = func(_ context.Context, name, _ string, _, args []string, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunOwnedStdio", name, args)
		return nil
	}

	runner.RunOwnedStdioGroup = func(_ context.Context, name, _ string, _, args []string, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunOwnedStdioGroup", name, args)
		return nil
	}

	runner.RunOwnedProtocolPipeGroup = func(_ context.Context, name, _ string, _, args []string, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunOwnedProtocolPipeGroup", name, args)
		return nil
	}

	runner.RunLeasedStdio = func(_ context.Context, name, _ string, _, args []string, _ []*lock.Lock, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunLeasedStdio", name, args)
		return nil
	}
	runner.RunLeasedStdioToCompletion = func(_ context.Context, name, _ string, _, args []string, _ []*lock.Lock, _ time.Duration, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunLeasedStdioToCompletion", name, args)
		return nil
	}
	runner.RunLeasedStdioRenewal = func(_ context.Context, name, _ string, _, args []string, _ []*lock.Lock, _, _ time.Duration, _ func(io.WriteCloser, io.Reader) error) error {
		panicUnstubbedRunner("runner.RunLeasedStdioRenewal", name, args)
		return nil
	}

	code := m.Run()
	runner.Default = savedDefault
	runner.RunInteractive = savedInteractive
	runner.RunWithEnv = savedWithEnv
	runner.LaunchWithEnv = savedLaunchWithEnv
	runner.QueryWithEnv = savedQueryWithEnv
	runner.QueryBounded = savedQueryBounded
	runner.RunOwnedStdio = savedOwnedStdio
	runner.RunOwnedStdioGroup = savedOwnedStdioGroup
	runner.RunOwnedProtocolPipeGroup = savedOwnedProtocolPipeGroup
	runner.RunLeasedStdio = savedLeasedStdio
	runner.RunLeasedStdioToCompletion = savedLeasedStdioToCompletion
	runner.RunLeasedStdioRenewal = savedLeasedStdioRenewal
	foregroundDedicatedChrome = savedChromeForeground
	patch.SyncFile, patch.SyncDir = savedSyncFile, savedSyncDir
	if isolatedRoot != "" {
		if err := os.RemoveAll(isolatedRoot); err != nil {
			fmt.Fprintf(os.Stderr, "kae tests: cannot remove %s: %v\n", isolatedRoot, err)
		}
	}
	os.Exit(code)
}

// xdgRootEnv are the XDG variables kae reads (internal/paths).
var xdgRootEnv = []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"}

// keepsFixtureEnv reports whether this process is a test binary that a test
// re-executed with an explicit environment, which must keep the fixture layout it
// was given. It is not started by go test (which always passes
// -test.paniconexit0), has a HOME, and none of HOME or the XDG roots is the
// account's real home (from the user database, not the environment) or inside it.
// Everything else is isolated; if the real home cannot be determined the answer
// is false.
func keepsFixtureEnv() bool {
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.paniconexit0") {
			return false
		}
	}
	current, err := user.Current()
	if err != nil || current.HomeDir == "" || os.Getenv("HOME") == "" {
		return false
	}
	realHome := filepath.Clean(current.HomeDir)
	for _, key := range append([]string{"HOME"}, xdgRootEnv...) {
		value := os.Getenv(key)
		if value == "" {
			continue
		}
		if rel, err := filepath.Rel(realHome, filepath.Clean(value)); err == nil && !strings.HasPrefix(rel, "..") {
			return false
		}
	}
	return true
}

func stubChromeForeground(t *testing.T, focus func(context.Context, string, string, func(context.Context) bool) bool) {
	t.Helper()
	saved := foregroundDedicatedChrome
	t.Cleanup(func() { foregroundDedicatedChrome = saved })
	foregroundDedicatedChrome = focus
}

// tempDirGitWorktree asks the same git binary ensureGitExcluded will ask, from
// the directory t.TempDir uses. GIT_DIR and GIT_WORK_TREE are deliberately
// removed: they describe a caller-selected repository, not whether temp itself
// is nested in one. A non-zero git answer is the safe answer for this boundary;
// ensureGitExcluded gets the same non-zero answer and writes nowhere.
func tempDirGitWorktree(dir string) (root string, inside bool, err error) {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.Env = envWithoutGitRepositoryOverrides(os.Environ())
	out, runErr := cmd.Output()
	if runErr == nil {
		root = strings.TrimSpace(string(out))
		if root == "" {
			return "", false, errors.New("git returned an empty worktree root")
		}
		return root, true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) || errors.Is(runErr, exec.ErrNotFound) {
		return "", false, nil
	}
	return "", false, runErr
}

func envWithoutGitRepositoryOverrides(env []string) []string {
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, "GIT_DIR=") || strings.HasPrefix(entry, "GIT_WORK_TREE=") {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

// cmdTestRunnerGuard is the package baseline, not a fixture reply. Credential
// programs, and the programs that control a desktop app (osascript, open), panic
// until a test explicitly supplies a runner; other programs delegate because
// ensureGitExcluded deliberately measures a real repository.
type cmdTestRunnerGuard struct {
	next runner.Runner
}

func (g cmdTestRunnerGuard) Run(ctx context.Context, req runner.Request) runner.Result {
	if isCredentialProgram(req.Name) || isDesktopProgram(req.Name) {
		seam := "runner.Default.Run"
		if req.Stdin != nil {
			seam = "runner.Default.Run with stdin"
		}
		panicUnstubbedRunner(seam, req.Name, req.Args)
	}
	return g.next.Run(ctx, req)
}

func isCredentialProgram(name string) bool {
	switch filepath.Base(name) {
	case "security", "secret-tool":
		return true
	default:
		return false
	}
}

// isDesktopProgram names the programs desktopapp runs: a test that reached them
// unstubbed would query, quit or open a real app on the developer's Mac.
func isDesktopProgram(name string) bool {
	switch filepath.Base(name) {
	case "osascript", "open":
		return true
	default:
		return false
	}
}

func panicUnstubbedRunner(seam, name string, args []string) {
	panic(fmt.Sprintf("kae test used %s without a fixture: argv=%s", seam, safeTestArgv(name, args)))
}

// safeTestArgv preserves argument boundaries but never repeats security's -w
// value. That CLI is the one unavoidable production path that receives a
// credential in argv. stdin and extraEnv never enter this function.
func safeTestArgv(name string, args []string) string {
	safe := append([]string(nil), args...)
	if filepath.Base(name) == "security" {
		for i := 0; i+1 < len(safe); i++ {
			if safe[i] == "-w" {
				safe[i+1] = "[redacted]"
				i++
			}
		}
	}
	return fmt.Sprintf("%q", append([]string{name}, safe...))
}

func TestTMPDIRGuardRejectsAWorktreeBeforeTestsRun(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	gitInit(t, repo)
	outDir := t.TempDir()
	for _, tc := range []struct {
		name, tmpdir string
		extra        []string
	}{
		{name: "TMPDIR", tmpdir: repo},
		{name: "GOTMPDIR", tmpdir: outDir, extra: []string{"GOTMPDIR=" + repo}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runTMPDIRChild(t, tc.tmpdir, tc.extra)
			if err == nil || !strings.Contains(out, "refusing "+tc.name) || !strings.Contains(out, repo) {
				t.Fatalf("child did not fail at the %s boundary: %v\n%s", tc.name, err, out)
			}
			if strings.Contains(out, testTMPDIRChildRan) {
				t.Fatalf("child test body ran after the %s refusal:\n%s", tc.name, out)
			}
		})
	}
}

func TestTMPDIRGuardIgnoresInheritedGitRepositoryOverrides(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	gitInit(t, repo)
	outside := t.TempDir()
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	before, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatalf("read foreign exclude before child: %v", err)
	}

	extra := []string{
		"GIT_DIR=" + filepath.Join(repo, ".git"),
		"GIT_WORK_TREE=" + repo,
		testGitOverrideEnv + "=1",
	}
	out, err := runTMPDIRChild(t, outside, extra)
	if err != nil {
		t.Fatalf("git overrides made an outside TMPDIR look nested: %v\n%s", err, out)
	}
	if !strings.Contains(out, testTMPDIRChildRan) {
		t.Fatalf("positive-control child did not run:\n%s", out)
	}
	after, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatalf("read foreign exclude after child: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("inherited git overrides let the child mutate a foreign exclude:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "init", "-q")
	cmd.Env = envWithoutGitRepositoryOverrides(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

func runTMPDIRChild(t *testing.T, tempDir string, extraEnv []string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTMPDIRGuardChild$")
	cmd.Dir = tempDir
	env := envWithoutGitRepositoryOverrides(os.Environ())
	env = append(env, "TMPDIR="+tempDir, testTMPDIRChildEnv+"=1")
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestTMPDIRGuardChild(t *testing.T) {
	if os.Getenv(testTMPDIRChildEnv) == "" {
		t.Skip("helper process only")
	}
	if os.Getenv(testGitOverrideEnv) != "" {
		if got := ensureGitExcluded(context.Background(), callerDir(), ".config/mise/conf.d/kagikae.toml"); got != "" {
			t.Fatalf("outside cwd unexpectedly resolved a git exclude: %s", got)
		}
	}
	fmt.Fprintln(os.Stdout, testTMPDIRChildRan)
}

func TestRunnerGuardRefusesCredentialProgramsWithoutLeakingPayloads(t *testing.T) {
	const secretValue = "fixture-secret-must-not-appear"
	cases := []struct {
		name     string
		run      func()
		wantSeam string
		wantArg  string
	}{
		{
			name: "default",
			run: func() {
				runner.Run(context.Background(), runner.Command(runner.SystemDir, "security", "add-generic-password", "-s", "svc", "-w", secretValue))
			},
			wantSeam: "runner.Default.Run",
			wantArg:  "add-generic-password",
		},
		{
			name: "default input",
			run: func() {
				req := runner.Command(runner.SystemDir, "secret-tool", "store", "key", "value")
				req.Stdin = strings.NewReader(secretValue)
				runner.Run(context.Background(), req)
			},
			wantSeam: "runner.Default.Run with stdin",
			wantArg:  "store",
		},
		{
			name: "interactive",
			run: func() {
				runner.RunInteractive(context.Background(), runner.Request{Name: "claude", Args: []string{"login"}, Dir: callerDir(), Env: runner.Environ("TOKEN=" + secretValue)})
			},
			wantSeam: "runner.RunInteractive",
			wantArg:  "login",
		},
		{
			name: "with env",
			run: func() {
				runner.RunWithEnv(context.Background(), runner.Request{Name: "gh", Args: []string{"api", "user"}, Dir: callerDir(), Env: runner.Environ("TOKEN=" + secretValue)})
			},
			wantSeam: "runner.RunWithEnv",
			wantArg:  "user",
		},
		{
			name: "query bounded",
			run: func() {
				runner.QueryBounded(context.Background(), callerDir(), "herdr", "pane", "current", "--current")
			},
			wantSeam: "runner.QueryBounded",
			wantArg:  "current",
		},
		{
			name: "query with env",
			run: func() {
				runner.QueryWithEnv(context.Background(), runner.Request{Name: "codex", Args: []string{"app-server", "daemon", "version"}, Dir: callerDir(), Env: runner.Environ("TOKEN=" + secretValue)})
			},
			wantSeam: "runner.QueryWithEnv",
			wantArg:  "version",
		},
		{
			name: "owned stdio",
			run: func() {
				_ = runner.RunOwnedStdio(context.Background(), "codex", "/tmp", []string{"TOKEN=" + secretValue}, []string{"app-server"}, nil)
			},
			wantSeam: "runner.RunOwnedStdio",
			wantArg:  "app-server",
		},
		{
			name: "owned stdio group",
			run: func() {
				_ = runner.RunOwnedStdioGroup(context.Background(), "claude", "/tmp", []string{"TOKEN=" + secretValue}, []string{"auth", "login"}, nil)
			},
			wantSeam: "runner.RunOwnedStdioGroup",
			wantArg:  "login",
		},
		{
			name: "owned protocol pipe group",
			run: func() {
				_ = runner.RunOwnedProtocolPipeGroup(context.Background(), "/browser", "/tmp", []string{"TOKEN=" + secretValue}, []string{"--headless"}, nil)
			},
			wantSeam: "runner.RunOwnedProtocolPipeGroup",
			wantArg:  "--headless",
		},
		{
			name: "leased stdio",
			run: func() {
				_ = runner.RunLeasedStdio(context.Background(), "codex", "/tmp", []string{"TOKEN=" + secretValue}, []string{"app-server"}, nil, nil)
			},
			wantSeam: "runner.RunLeasedStdio",
			wantArg:  "app-server",
		},
		{
			name: "leased stdio renewal",
			run: func() {
				_ = runner.RunLeasedStdioRenewal(context.Background(), "codex", "/tmp", []string{"TOKEN=" + secretValue}, []string{"app-server"}, nil, 0, 0, nil)
			},
			wantSeam: "runner.RunLeasedStdioRenewal",
			wantArg:  "app-server",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := recoveredPanic(t, tc.run)
			if !strings.Contains(got, tc.wantSeam) || !strings.Contains(got, "argv=") ||
				!strings.Contains(got, tc.wantArg) {
				t.Fatalf("panic does not identify the seam and argv: %q", got)
			}
			if strings.Contains(got, secretValue) {
				t.Fatalf("panic leaked stdin, extraEnv, or a security -w value: %q", got)
			}
			if tc.name == "default" && !strings.Contains(got, "[redacted]") {
				t.Fatalf("security -w value was removed without a visible redaction marker: %q", got)
			}
		})
	}
}

// An App's Env.Proc refuses a call no test installed a double for, as the
// runner.Default guard does, and never prints a security -w value; only the
// login Keychain check is answered without a double.
func TestTestProcRefusesAnUnansweredCallWithoutLeakingPayloads(t *testing.T) {
	const secretValue = "fixture-secret-must-not-appear"
	app := testApp(t, nil)
	got := recoveredPanic(t, func() {
		app.Env.Proc.Run(context.Background(), runner.ProcCommand(runner.SystemDir, "security",
			"add-generic-password", "-s", "svc", "-w", secretValue))
	})
	if !strings.Contains(got, "Env.Proc") || !strings.Contains(got, "add-generic-password") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("panic does not identify the seam, argv and the redaction: %q", got)
	}
	if strings.Contains(got, secretValue) {
		t.Fatalf("panic leaked a security -w value: %q", got)
	}
	if res := app.Env.Proc.Run(context.Background(), runner.ProcCommand(runner.SystemDir, "security", "show-keychain-info")); res.Code != 0 || res.NotStarted {
		t.Fatalf("the login Keychain check must be answered without a double: %+v", res)
	}
}

func TestRunnerGuardDelegatesNonCredentialCommands(t *testing.T) {
	fake := &runnertest.Fake{Stdout: "ok", Code: 0}
	guard := cmdTestRunnerGuard{next: fake}
	res := guard.Run(context.Background(), runner.Command(callerDir(), "git", "rev-parse", "--show-toplevel"))
	if out, code := res.Stdout, res.Code; out != "ok" || code != 0 || fake.Name != "git" {
		t.Fatalf("non-credential command was not delegated: out=%q code=%d call=%s %v", out, code, fake.Name, fake.Args)
	}

	input := runner.Command(callerDir(), "cat")
	input.Stdin = strings.NewReader("input")
	guard.Run(context.Background(), input)
	if fake.Name != "cat" || fake.Stdin != "input" {
		t.Fatalf("non-credential run with stdin lost its invocation: call=%s %v stdin=%q", fake.Name, fake.Args, fake.Stdin)
	}
}

func recoveredPanic(t *testing.T, fn func()) (message string) {
	t.Helper()
	defer func() {
		value := recover()
		if value == nil {
			t.Fatal("call did not panic")
		}
		message = fmt.Sprint(value)
	}()
	fn()
	return ""
}

// claudeGuardedFake is a fake for runner.RunLeasedStdioToCompletion that
// checks that a Claude process that can renew runs without leases under a
// guard that lets it run for Claude Code's one-minute lock age, then hands the
// call to run.
func claudeGuardedFake(t *testing.T, run func(ctx context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error,
) func(context.Context, string, string, []string, []string, []*lock.Lock, time.Duration, func(io.WriteCloser, io.Reader) error) error {
	t.Helper()
	return func(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock, limit time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
		if limit != time.Minute || len(leases) != 0 {
			t.Fatalf("guarded Claude process %v may stop after %s with %d leases", args, limit, len(leases))
		}
		return run(ctx, binary, dir, env, args, exchange)
	}
}
