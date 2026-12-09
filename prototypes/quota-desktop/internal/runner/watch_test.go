package runner

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner/runnertest"
)

func TestMain(m *testing.M) {
	if source := os.Getenv("KAE_INERT_SESSIONS_HELPER"); source != "" {
		args := []string{"sessions", "codex", "--json"}
		want := "0"
		if source == "herdr" {
			args = []string{"sessions", "codex", "--source", "herdr", "--json"}
		} else {
			want = "1"
		}
		if !reflect.DeepEqual(os.Args[1:], args) || os.Getenv("KAE_SESSIONS_PARENT_THREAD_ID") != want {
			os.Exit(3)
		}
		fmt.Println("fixture")
		os.Exit(0)
	}
	if mode := os.Getenv("KAE_INERT_AUTOMATIC_STATUS_HELPER"); mode != "" {
		args := []string{"relogin", "--automatic", "status"}
		want := ""
		if mode != "codex" {
			args = append(args, "claude")
			want = mode
			if os.Getenv("KAE_CLAUDE_ORDINARY_RELOGIN_STATUS") != "3" {
				os.Exit(3)
			}
			if mode == "deadline" {
				want = "2"
			}
		}
		if !slices.Equal(os.Args[1:], append(args, "--json")) || os.Getenv("KAE_CLAUDE_ORDINARY_STORE_DEADLINE") != want {
			os.Exit(3)
		}
		fmt.Println("fixture")
		os.Exit(0)
	}
	if mode := os.Getenv("KAE_INERT_QUOTA_SOCKET_HELPER"); mode != "" {
		os.Exit(runQuotaSocketHelper(mode))
	}
	if mode := os.Getenv("KAE_INERT_QUOTA_ACCOUNT_HELPER"); mode != "" {
		args := []string{"ls", "account"}
		rough := ""
		if mode == "cached" {
			args = append(args, "--cached-only")
			rough = "1"
		}
		if os.Getenv("KAE_QUOTA_ROUGH_FORECAST") != rough {
			os.Exit(3)
		}
		deadlineMode := ""
		if mode != "text" {
			args = append(args, "--json")
			deadlineMode = "2"
		}
		if os.Getenv("KAE_CLAUDE_LOGIN_OBSERVATION") != deadlineMode {
			os.Exit(3)
		}
		if !slices.Equal(os.Args[1:], args) || os.Getenv("KAE_LOCAL_USAGE_RECORDED_AT") != "1" || os.Getenv("KAE_QUOTA_APP_SERVER_RECEIPT") != "1" ||
			os.Getenv("KAE_LS_GLOBAL_SELECTION") != "1" || os.Getenv("KAE_RELOGIN_WARNING_STORE") != "1" || os.Getenv("KAE_QUOTA_OVERVIEW_HISTORY") != "1" ||
			os.Getenv("KAE_QUOTA_PREVIOUS_PROJECTION") != "1" ||
			os.Getenv("KAE_CLAUDE_STATUSLINE_LINEAGE") != "1" || os.Getenv("KAE_CLAUDE_PREVIOUS_VERIFIED") != "1" ||
			os.Getenv("KAE_CLAUDE_STATUSLINE_HISTORY") != "1" {
			os.Exit(3)
		}
		fmt.Println(`{"schema_version":1,"accounts":[]}`)
		os.Exit(0)
	}
	if mode := os.Getenv("KAE_INERT_WATCH_HELPER"); mode != "" {
		args := []string{"quota", "watch", "--json"}
		if mode == "overview" {
			args = []string{"quota", "watch", "--include-local-usage", "--json", "--refresh-stdin"}
		}
		if mode == "legacy-overview" {
			args = []string{"quota", "watch", "--include-local-usage", "--json"}
		}
		if mode == "live-file" || mode == "shared-file" {
			args = []string{"quota", "watch", "--include-local-usage", "--json", "--refresh-stdin"}
			if mode == "live-file" {
				args = append(args, "--codex-live-file")
			} else {
				args = append(args, "--full-inventory", "--codex-shared-file=main")
			}
			if os.Getenv("KAE_QUOTA_LIVE_FILE_STATUS") != "1" || os.Getenv("KAE_QUOTA_LIVE_FILE_USED") != "1" {
				os.Exit(3)
			}
		} else if mode == "overview" {
			if os.Getenv("KAE_QUOTA_LIVE_FILE_STATUS") != "1" || os.Getenv("KAE_QUOTA_LIVE_FILE_USED") != "1" ||
				os.Getenv("KAE_QUOTA_SELECTED_CODEX_FILE") != "1" || os.Getenv("KAE_QUOTA_MANAGED_CODEX_FILE") != "1" || os.Getenv("KAE_QUOTA_MANAGED_CODEX_SERVER") != "1" {
				os.Exit(3)
			}
		} else if os.Getenv("KAE_QUOTA_LIVE_FILE_STATUS") != "" || os.Getenv("KAE_QUOTA_LIVE_FILE_USED") != "" {
			os.Exit(3)
		}
		if mode != "overview" && (os.Getenv("KAE_QUOTA_SELECTED_CODEX_FILE") != "" || os.Getenv("KAE_QUOTA_MANAGED_CODEX_FILE") != "" || os.Getenv("KAE_QUOTA_MANAGED_CODEX_SERVER") != "") {
			os.Exit(3)
		}
		if strings.HasPrefix(mode, "refresh-") {
			args = []string{"quota", "watch", "--local-only", "--json", "--refresh-stdin"}
		}
		projection := ""
		if slices.Contains(args, "--refresh-stdin") {
			projection = "1"
		}
		if os.Getenv("KAE_QUOTA_REFRESH_PROJECTION") != projection {
			os.Exit(3)
		}
		withTrend := slices.Contains(args, "--include-local-usage")
		lineage := ""
		if withTrend || slices.Contains(args, "--local-only") {
			lineage = "1"
		}
		if os.Getenv("KAE_CLAUDE_STATUSLINE_LINEAGE") != lineage || os.Getenv("KAE_CLAUDE_PREVIOUS_VERIFIED") != lineage ||
			os.Getenv("KAE_CLAUDE_STATUSLINE_HISTORY") != lineage {
			os.Exit(3)
		}
		if os.Getenv("KAE_QUOTA_PREVIOUS_PERIODS") != lineage || os.Getenv("KAE_QUOTA_PREVIOUS_PROJECTION") != lineage ||
			os.Getenv("KAE_QUOTA_ROUGH_FORECAST") != lineage || os.Getenv("KAE_RELOGIN_WARNING_STORE") != "1" {
			os.Exit(3)
		}
		gaps := ""
		if withTrend && projection == "1" {
			gaps = "1"
		}
		if os.Getenv("KAE_QUOTA_REFRESH_GAPS") != gaps {
			os.Exit(3)
		}
		deadlineMode, deadlineReason := "", ""
		if mode == "overview" || mode == "legacy-overview" {
			deadlineMode, deadlineReason = "2", "1"
		}
		if os.Getenv("KAE_CLAUDE_LOGIN_OBSERVATION") != deadlineMode || os.Getenv("KAE_CLAUDE_LOGIN_OBSERVATION_REASON") != deadlineReason {
			os.Exit(3)
		}
		savedReadFailure := "1"
		if mode == "shared-file" || slices.Contains(args, "--local-only") {
			savedReadFailure = ""
		}
		if os.Getenv("KAE_QUOTA_CLAUDE_STORE_REASON") != savedReadFailure ||
			os.Getenv("KAE_QUOTA_CLAUDE_REVISION_REASON") != savedReadFailure {
			os.Exit(2)
		}
		if os.Getenv("KAE_QUOTA_SAVED_CREDENTIAL_REASON") != savedReadFailure {
			os.Exit(3)
		}
		trend := os.Getenv("KAE_QUOTA_FORECAST_TREND")
		if withTrend && trend != "1" || !withTrend && trend != "" {
			os.Exit(3)
		}
		if !reflect.DeepEqual(os.Args[1:], args) || os.Getenv("KAE_LOCAL_USAGE_RECORDED_AT") != "1" ||
			(slices.Contains(args, "--local-only") || slices.Contains(args, "--include-local-usage")) != (os.Getenv("KAE_QUOTA_APP_SERVER_RECEIPT") == "1") {
			os.Exit(3)
		}
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		switch mode {
		case "refresh-legacy":
			fmt.Fprintln(os.Stderr, "unknown flag: --refresh-stdin")
			os.Exit(2)
		case "refresh-no-stdin":
			if err := os.Stdin.Close(); err != nil {
				os.Exit(4)
			}
			fmt.Println(`{"synthetic":true}`)
		case "refresh-unresponsive":
			fmt.Println(`{"synthetic":true}`)
			for range signals {
			}
		case "oversize":
			fmt.Println(strings.Repeat("x", WatchLineLimit+1))
		case "warning":
			fmt.Fprintln(os.Stderr, "CANARY")
			fmt.Println(`{"ok":false}`)
			os.Exit(1)
		default:
			fmt.Println(`{"synthetic":true}`)
		}
		<-signals
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runQuotaSocketHelper(mode string) int {
	if mode == "closed before connect" {
		path := os.Getenv(runnertest.QuotaSocketEnv)
		fmt.Println(path)
		var release string
		if _, err := fmt.Fscanln(os.Stdin, &release); err != nil || release != "release" {
			return 3
		}
		if conn, _, err := runnertest.ReadQuotaSocket(); err == nil {
			_ = conn.Close()
			return 4
		}
		return 0
	}
	var args []string
	switch mode {
	case "local":
		args = []string{"quota", "watch", "--local-only", "--json", "--refresh-stdin"}
	case "codex live file":
		args = []string{"quota", "watch", "--include-local-usage", "--json", "--refresh-stdin", "--codex-live-file"}
	default:
		return 5
	}
	if !reflect.DeepEqual(os.Args[1:], args) || os.Getenv("KAE_LOCAL_USAGE_RECORDED_AT") != "1" {
		return 5
	}
	conn, receipt, err := runnertest.ReadQuotaSocket()
	valid := err == nil && string(receipt) == strings.Repeat("a", 4096) && quotaSocketPeerPID(conn) == os.Getppid()
	if conn != nil {
		_ = conn.Close()
	}
	if !valid {
		return 6
	}
	fmt.Println(`{"synthetic":true}`)
	var input [1]byte
	if _, err := io.ReadFull(os.Stdin, input[:]); err != nil || input[0] != '\n' {
		return 7
	}
	fmt.Println(`{"refreshed":true}`)
	return 0
}

func TestOwnedWatchFixedArgsSignalWaitAndCaps(t *testing.T) {
	t.Setenv("KAE_CLAUDE_LOGIN_OBSERVATION", "1")
	t.Setenv("KAE_CLAUDE_LOGIN_OBSERVATION_REASON", "0")
	t.Setenv("KAE_CLAUDE_STATUSLINE_LINEAGE", "0")
	t.Setenv("KAE_CLAUDE_PREVIOUS_VERIFIED", "0")
	t.Setenv("KAE_LOCAL_USAGE_RECORDED_AT", "0")
	t.Setenv("KAE_RELOGIN_WARNING_STORE", "0")
	t.Setenv("KAE_QUOTA_LIVE_FILE_STATUS", "0")
	t.Setenv("KAE_QUOTA_LIVE_FILE_USED", "1")
	t.Setenv("KAE_QUOTA_REFRESH_PROJECTION", "0")
	t.Setenv("KAE_QUOTA_REFRESH_GAPS", "1")
	t.Setenv("KAE_QUOTA_SELECTED_CODEX_FILE", "0")
	t.Setenv("KAE_QUOTA_MANAGED_CODEX_FILE", "1")
	t.Setenv("KAE_QUOTA_MANAGED_CODEX_SERVER", "1")
	t.Setenv("KAE_QUOTA_APP_SERVER_RECEIPT", "1")
	t.Setenv("KAE_QUOTA_PREVIOUS_PERIODS", "inherited")
	t.Setenv("KAE_QUOTA_PREVIOUS_PROJECTION", "inherited")
	t.Setenv("KAE_QUOTA_SAVED_CREDENTIAL_REASON", "inherited")
	t.Setenv("KAE_QUOTA_CLAUDE_STORE_REASON", "inherited")
	t.Setenv("KAE_QUOTA_CLAUDE_REVISION_REASON", "inherited")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"normal", "overview", "legacy-overview", "live-file", "shared-file", "warning", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("KAE_INERT_WATCH_HELPER", mode)
			start := StartWatch
			switch mode {
			case "overview":
				start = (*QuotaHandoff)(nil).StartOverviewWatch
			case "legacy-overview":
				start = (*QuotaHandoff)(nil).StartLegacyOverviewWatch
			case "live-file":
				start = (*QuotaHandoff)(nil).StartCodexLiveFileOverviewWatch
			case "shared-file":
				start = func(binary string) (WatchProcess, error) {
					return (*QuotaHandoff)(nil).StartCodexSharedFileOverviewWatch(binary, "main")
				}
			}
			refreshable := mode == "overview" || mode == "live-file" || mode == "shared-file"
			normal := mode == "normal" || mode == "legacy-overview" || refreshable
			p, err := start(binary)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := p.(RefreshableWatch); ok != refreshable {
				t.Fatalf("stdin refresh capability = %v for mode %s", ok, mode)
			}
			got := make(chan [][]byte, 1)
			go func() {
				var lines [][]byte
				for line := range p.Lines() {
					lines = append(lines, line)
					if normal {
						p.RequestStop()
					}
				}
				got <- lines
			}()
			select {
			case lines := <-got:
				result := p.Wait()
				if normal && (len(lines) != 1 || result.Failed) {
					t.Fatalf("normal: %#v %#v", lines, result)
				}
				if mode == "warning" && (!result.Warning || !result.Failed) {
					t.Fatalf("warning: %#v", result)
				}
				if mode == "oversize" && (len(lines) != 0 || !result.Failed) {
					t.Fatalf("oversize: %#v %#v", lines, result)
				}
			case <-time.After(8 * time.Second):
				p.RequestStop()
				t.Fatal("owned child did not stop")
			}
		})
	}
}

func TestRefreshableLocalWatchSendsLF(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX inert child script")
	}
	binary := filepath.Join(t.TempDir(), "inert-watch")
	script := `#!/bin/sh
[ "$#" -eq 5 ] && [ "$*" = 'quota watch --local-only --json --refresh-stdin' ] || exit 3
printf '%s\n' '{"synthetic":true}'
IFS= read -r request || exit 4
[ -z "$request" ] || exit 5
printf '%s\n' '{"refreshed":true}'
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p := startInertRefreshWatch(t, binary)
	expectInertWatchLine(t, p, `{"synthetic":true}`)
	if !p.RequestRefresh() {
		t.Fatal("running child rejected refresh")
	}
	expectInertWatchLine(t, p, `{"refreshed":true}`)
	if result := waitInertRefreshWatch(t, p); result.Failed || result.Warning {
		t.Fatalf("refresh stream: %#v", result)
	}
	if p.RequestRefresh() {
		t.Fatal("exited child accepted refresh")
	}
}

func TestRefreshableLocalWatchReleasesUnresponsiveChild(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_INERT_WATCH_HELPER", "refresh-unresponsive")
	p := startInertRefreshWatch(t, binary)
	expectInertWatchLine(t, p, `{"synthetic":true}`)
	requestsDone := make(chan struct{})
	go func() {
		defer close(requestsDone)
		for range 100_000 {
			p.RequestRefresh()
		}
	}()
	select {
	case <-requestsDone:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh caller blocked on stdin")
	}
	p.RequestStop()
	if p.RequestRefresh() {
		t.Fatal("stopping child accepted refresh")
	}
	if result := waitInertRefreshWatch(t, p); !result.Failed {
		t.Fatalf("ignoring stop should force owned child exit: %#v", result)
	}
}

func TestRefreshableLocalWatchStartAndLegacyFailure(t *testing.T) {
	if p, err := (*QuotaHandoff)(nil).StartLocalOverviewWatch(filepath.Join(t.TempDir(), "missing")); p != nil || err != ErrRead {
		t.Fatalf("missing binary: process %v, error %v", p, err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_INERT_WATCH_HELPER", "refresh-legacy")
	p := startInertRefreshWatch(t, binary)
	if result := waitInertRefreshWatch(t, p); !result.Failed || !result.Warning || p.RequestRefresh() {
		t.Fatalf("legacy binary should surface an unsupported stream: %#v", result)
	}
}

func TestRefreshableLocalWatchStopsChildThatLosesInput(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_INERT_WATCH_HELPER", "refresh-no-stdin")
	p := startInertRefreshWatch(t, binary)
	expectInertWatchLine(t, p, `{"synthetic":true}`)
	if !p.RequestRefresh() {
		t.Fatal("expected the first write to discover the closed pipe")
	}
	if result := waitInertRefreshWatch(t, p); result.Failed || p.RequestRefresh() {
		t.Fatalf("child should exit cleanly after the write fails: %#v", result)
	}
}

type enteringRefreshWriter struct {
	io.WriteCloser
	entered chan struct{}
}

func (w enteringRefreshWriter) Write(data []byte) (int, error) {
	select {
	case w.entered <- struct{}{}:
	default:
	}
	return w.WriteCloser.Write(data)
}

func TestRefreshWriteCoalescesWhilePending(t *testing.T) {
	read, write := io.Pipe()
	p := &refreshableWatch{
		watchProcess: &watchProcess{stopping: make(chan struct{})},
		requests:     make(chan struct{}, 1),
		finished:     make(chan struct{}),
	}
	entered := make(chan struct{}, 1)
	go p.writeRequests(enteringRefreshWriter{WriteCloser: write, entered: entered})
	t.Cleanup(func() {
		close(p.stopping)
		_ = read.Close()
		select {
		case <-p.finished:
		case <-time.After(5 * time.Second):
			t.Error("refresh writer did not stop")
		}
	})
	if !p.RequestRefresh() {
		t.Fatal("initial refresh was not queued")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh writer did not begin the first write")
	}
	for range 100 {
		if !p.RequestRefresh() {
			t.Fatal("pending refresh should be coalesced")
		}
	}
	if len(p.requests) != 0 {
		t.Fatalf("queued %d additional requests while the first write was blocked", len(p.requests))
	}
	got := make(chan []byte, 1)
	go func() {
		var b [1]byte
		n, _ := io.ReadFull(read, b[:])
		got <- b[:n]
	}()
	select {
	case b := <-got:
		if string(b) != "\n" {
			t.Fatalf("got bytes %q, want one LF", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refresh writer did not send LF")
	}
}

func startInertRefreshWatch(t *testing.T, binary string) RefreshableWatch {
	t.Helper()
	p, err := (*QuotaHandoff)(nil).StartLocalOverviewWatch(binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.RequestStop)
	refresh, ok := p.(RefreshableWatch)
	if !ok {
		t.Fatal("local refresh watch lacks refresh capability")
	}
	return refresh
}

func expectInertWatchLine(t *testing.T, p WatchProcess, want string) {
	t.Helper()
	select {
	case line := <-p.Lines():
		if string(line) != want {
			t.Fatalf("line = %q, want %q", line, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("watch did not emit %q", want)
	}
}

func waitInertRefreshWatch(t *testing.T, p WatchProcess) WatchResult {
	t.Helper()
	select {
	case line, ok := <-p.Lines():
		if ok {
			t.Fatalf("extra watch line: %q", line)
		}
		return p.Wait()
	case <-time.After(8 * time.Second):
		t.Fatal("owned child did not stop")
		return WatchResult{}
	}
}
