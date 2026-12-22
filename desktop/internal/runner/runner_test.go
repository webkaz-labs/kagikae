package runner

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCommandBoundaries(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name    string
		wantErr bool
	}{{"small", false}, {"large", true}, {"failure", true}} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out, err := Command(ctx, exe, "-test.run=^TestRunnerProcess$", "--", "quota-runner", scenario.name)
			if scenario.wantErr {
				if err != ErrRead || out != nil {
					t.Fatalf("unsafe error output length=%d error=%v", len(out), err)
				}
			} else if err != nil || string(out) != "safe output" {
				t.Fatalf("unexpected result %q %v", out, err)
			}
		})
	}
}

func TestAccountReadOptsIntoNativeProjections(t *testing.T) {
	t.Setenv("KAE_CLAUDE_LOGIN_OBSERVATION", "1")
	t.Setenv("KAE_CLAUDE_STATUSLINE_LINEAGE", "0")
	t.Setenv("KAE_CLAUDE_PREVIOUS_VERIFIED", "0")
	t.Setenv("KAE_LOCAL_USAGE_RECORDED_AT", "0")
	t.Setenv("KAE_QUOTA_APP_SERVER_RECEIPT", "0")
	t.Setenv("KAE_QUOTA_FRESHNESS", "0")
	t.Setenv("KAE_QUOTA_OVERVIEW_HISTORY", "0")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"cached", "manual", "text"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("KAE_INERT_QUOTA_ACCOUNT_HELPER", mode)
			args := []string{"ls", "account"}
			if mode == "cached" {
				args = append(args, "--cached-only")
			}
			if mode != "text" {
				args = append(args, "--json")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			result, err := ReadCommand(ctx, ReadRequest{Binary: binary, Args: args})
			if err != nil || strings.TrimSpace(string(result.Stdout)) != `{"schema_version":1,"accounts":[]}` {
				t.Fatalf("account read did not request its projections: %+v, %v", result, err)
			}
		})
	}
}

func TestAutomaticStatusOrdinaryDeadlineProjection(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_CLAUDE_ORDINARY_STORE_DEADLINE", "inherited")
	for _, tc := range []struct {
		mode    string
		claude  bool
		include bool
	}{
		{mode: "deadline", claude: true, include: true},
		{mode: "eligibility", claude: true},
		{mode: "codex", include: true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("KAE_INERT_AUTOMATIC_STATUS_HELPER", tc.mode)
			args := []string{"relogin", "--automatic", "status"}
			if tc.claude {
				args = append(args, "claude")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			result, err := ReadCommand(ctx, ReadRequest{
				Binary: binary, Dir: t.TempDir(), Args: append(args, "--json"), IncludeOrdinaryDeadline: tc.include,
			})
			if err != nil || result.ExitCode != 0 || strings.TrimSpace(string(result.Stdout)) != "fixture" {
				t.Fatalf("automatic status argv or deadline opt-in changed: %+v, %v", result, err)
			}
		})
	}
}

func TestRunnerProcess(t *testing.T) {
	args := os.Args
	if len(args) < 3 || args[len(args)-2] != "quota-runner" {
		return
	}
	switch args[len(args)-1] {
	case "warning":
		fmt.Fprint(os.Stdout, "safe output")
		fmt.Fprint(os.Stderr, "token=private diagnostic")
	case "cwd":
		dir, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		fmt.Fprint(os.Stdout, dir)
	case "operation-stages":
		if runtime.GOOS != "windows" {
			if os.Getenv("KAE_OPERATION_PROGRESS_FD") != "3" {
				os.Exit(2)
			}
			stage := os.NewFile(3, "stages")
			// Every known byte, then an unknown one that ends the stream.
			_, _ = stage.Write([]byte{1, 2, 3, 4, 5, 6, 9, 1})
			_ = stage.Close()
		}
		fmt.Fprint(os.Stderr, "private diagnostic", string([]byte{1, 2}))
		fmt.Fprint(os.Stdout, `{"ok":true}`)
	case "small":
		fmt.Fprint(os.Stdout, "safe output")
	case "large":
		fmt.Fprint(os.Stdout, strings.Repeat("x", (1<<20)+1))
	case "failure-json":
		fmt.Fprint(os.Stdout, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","message":"private diagnostic"}`)
		fmt.Fprint(os.Stderr, "private diagnostic")
		os.Exit(10)
	case "browser-cancel", "browser-complete":
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		if err := os.WriteFile("ready", nil, 0o600); err != nil {
			os.Exit(2)
		}
		<-stop
		if args[len(args)-1] == "browser-complete" {
			fmt.Fprint(os.Stdout, `{"schema_version":1,"scope":"shared-config"}`)
			os.Exit(0)
		}
		fmt.Fprint(os.Stdout, `{"schema_version":1,"reason":"browser_verification_failed"}`)
		os.Exit(10)
	case "switch-interrupt":
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		if err := os.WriteFile("ready", nil, 0o600); err != nil {
			os.Exit(2)
		}
		<-stop
		fmt.Fprint(os.Stdout, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"codex_turn_wait_canceled"}`)
		os.Exit(10)
	case "failure":
		fmt.Fprint(os.Stderr, "secret diagnostic")
		os.Exit(1)
	}
	os.Exit(0)
}

func TestReadCommandContextAndWarning(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, dir)
	}
	for _, test := range []struct {
		name          string
		warning, fail bool
		code          int
	}{{"warning", true, false, 0}, {"cwd", false, false, 0}, {"failure", true, true, 1}, {"large", false, true, 0}, {"cancel", false, true, -1}} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if test.name == "cancel" {
				cancel()
			}
			result, err := ReadCommand(ctx, ReadRequest{Binary: exe, Dir: dir, Args: []string{"-test.run=^TestRunnerProcess$", "--", "quota-runner", test.name}})
			if (err != nil) != test.fail || result.Warning != test.warning || result.ExitCode != test.code {
				t.Fatalf("unexpected safe result: warning=%v code=%d err=%v", result.Warning, result.ExitCode, err)
			}
			if test.fail {
				if err != ErrRead || result.Stdout != nil {
					t.Fatal("unsafe failure output")
				}
				return
			}
			want := "safe output"
			if test.name == "cwd" {
				want = dir
			}
			if string(result.Stdout) != want {
				t.Fatal("cwd or stdout was not preserved")
			}
		})
	}
}

func TestSwitchCommandRetainsOutcomeWithoutReadCancellation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, dir)
	}
	for _, test := range []struct {
		name string
		code int
		fail bool
	}{{"operation-stages", 0, false}, {"failure-json", 10, false}, {"large", 0, true}, {"cwd", 0, false}, {"cancel", -1, true}} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if test.name == "cancel" {
				cancel()
			}
			var stages []OperationStage
			result, err := SwitchCommand(ctx, ReadRequest{
				Binary: exe, Dir: dir, Args: []string{"-test.run=^TestRunnerProcess$", "--", "quota-runner", test.name},
				OnOperationStage: func(s OperationStage) { stages = append(stages, s) },
			})
			if test.name == "operation-stages" {
				var wantStages []OperationStage
				if runtime.GOOS != "windows" {
					wantStages = []OperationStage{
						CodexTurnWaiting, CodexTurnChecked, OperationChromeApprovalPending, OperationChromeApprovalFinished,
						OperationClaudeLoginRunning, OperationClaudeLoginReturned,
					}
				}
				if !result.Warning || string(result.Stdout) != `{"ok":true}` || !slices.Equal(stages, wantStages) {
					t.Fatalf("stage channel or output separation: stages=%v result=%v", stages, result)
				}
			}
			if (err != nil) != test.fail || result.ExitCode != test.code {
				t.Fatalf("code=%d err=%v", result.ExitCode, err)
			}
			if test.fail && result.Stdout != nil {
				t.Fatal("unsafe transport output retained")
			}
			if test.name == "failure-json" && (!result.Warning || !strings.Contains(string(result.Stdout), `"error_code":"unsafe_refused"`)) {
				t.Fatal("structured nonzero outcome was discarded")
			}
			if test.name == "cwd" && string(result.Stdout) != dir {
				t.Fatal("mutation cwd was not honored")
			}
		})
	}
}

// The Claude statusline read is offline and carries no Codex-only opt-in.
func TestOnlyManagedJSONReadOptsIntoSessionParentMetadata(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_SESSIONS_PARENT_THREAD_ID", "0")
	for _, source := range []string{"managed_server", "herdr", "claude"} {
		t.Run(source, func(t *testing.T) {
			t.Setenv("KAE_INERT_SESSIONS_HELPER", source)
			args := []string{"sessions", "codex", "--json"}
			switch source {
			case "herdr":
				args = []string{"sessions", "codex", "--source", "herdr", "--json"}
			case "claude":
				args = []string{"sessions", "claude", "--json"}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			result, err := ReadCommand(ctx, ReadRequest{Binary: binary, Args: args})
			if err != nil || strings.TrimSpace(string(result.Stdout)) != "fixture" {
				t.Fatalf("session read did not keep argv and source-specific opt-in: %+v, %v", result, err)
			}
		})
	}
}

func TestBrowserReloginCancellationLetsCLIFinish(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("browser relogin is available on macOS")
	}
	for _, tc := range []struct {
		name  string
		exit  int
		field string
	}{
		{"browser-cancel", 10, "browser_verification_failed"},
		{"browser-complete", 0, "shared-config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			done := make(chan bool, 1)
			go func() {
				result, err := SwitchCommand(ctx, ReadRequest{
					Binary: exe, Dir: dir, BrowserRelogin: true,
					Args: []string{"-test.run=^TestRunnerProcess$", "--", "quota-runner", tc.name},
				})
				done <- err == nil && result.ExitCode == tc.exit && strings.Contains(string(result.Stdout), tc.field)
			}()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("CLI fixture did not start")
				case <-tick.C:
				}
			}
			cancel()
			select {
			case ok := <-done:
				if !ok {
					t.Fatal("cancel lost the CLI cleanup result")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("CLI fixture did not handle the interrupt")
			}
		})
	}
}

// An interrupt asks the switch CLI to stop its turn wait. The context stays
// uncancelled, so the CLI is never killed and its refusal report is kept.
func TestSwitchInterruptLetsCLIReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("interrupt forwarding is Unix only")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	interrupt := make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		result, err := SwitchCommand(context.Background(), ReadRequest{
			Binary: exe, Dir: dir, Interrupt: interrupt,
			Args: []string{"-test.run=^TestRunnerProcess$", "--", "quota-runner", "switch-interrupt"},
		})
		done <- err == nil && result.ExitCode == 10 && strings.Contains(string(result.Stdout), "codex_turn_wait_canceled")
	}()
	deadline := time.After(4 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("CLI fixture did not start")
		case <-tick.C:
		}
	}
	close(interrupt)
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("the interrupt lost the CLI's refusal report")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CLI fixture did not receive the interrupt")
	}
}

func TestQuotaPeriodOutputBoundIsScoped(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args   []string
		size   int
		accept bool
	}{
		{[]string{"quota", "history", "--account", "codex/main", "--json"}, 1999146, true},
		{[]string{"quota", "history", "--account", "claude/side", "--json"}, QuotaPeriodOutputLimit + 1, false},
		{[]string{"quota", "history", "--json"}, 1<<20 + 1, false},
		{[]string{"quota", "list", "--account", "codex/main", "--json"}, 1<<20 + 1, false},
	} {
		t.Setenv("KAE_INERT_READ_SIZE", strconv.Itoa(tc.size))
		out, err := ReadCommand(t.Context(), ReadRequest{Binary: binary, Dir: t.TempDir(), Args: tc.args})
		if (err == nil) != tc.accept || tc.accept && len(out.Stdout) != tc.size {
			t.Fatalf("%v returned %d bytes, %v", tc.args, len(out.Stdout), err)
		}
	}
}
