package overview

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner/runnertest"
)

func TestMain(m *testing.M) {
	if os.Getenv("KAE_INERT_OVERVIEW_SOCKET_HELPER") == "1" {
		os.Exit(runOverviewSocketHelper(strings.Join(os.Args[1:], " ")))
	}
	os.Exit(m.Run())
}

func runOverviewSocketHelper(args string) int {
	if os.Getenv("KAE_QUOTA_SWITCH_HANDOFF") != "" {
		return 10
	}
	publicOnly := func() bool { return os.Getenv(runnertest.QuotaSocketEnv) == "" }
	readExpected := func(expected string) bool {
		conn, receipt, err := runnertest.ReadQuotaSocket()
		if conn != nil {
			_ = conn.Close()
		}
		return err == nil && string(receipt) == expected
	}
	const snapshot = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"known","global_isolated":[],"accounts":[{"tool":"codex","account":"side","active":true,"state":"unavailable","forecasts":[]}]}`
	switch args {
	case "ls account --cached-only --json":
		if os.Getenv("KAE_INERT_CLOSED") == "1" {
			if !publicOnly() {
				return 11
			}
		} else if !readExpected(os.Getenv("KAE_INERT_PROJECTION_INPUT")) {
			return 12
		}
		fmt.Println(`{"schema_version":1,"accounts":[{"tool":"codex","account":"side"}]}`)
	case "ls pin --json", "ls kae --json":
		if !publicOnly() {
			return 13
		}
		if args == "ls pin --json" {
			fmt.Println(`{"schema_version":1,"bound_directories":[]}`)
		} else {
			fmt.Println(`{"schema_version":1,"group":"kae","places":[]}`)
		}
	case "quota watch --include-local-usage --json --refresh-stdin", "quota watch --include-local-usage --json":
		if !readExpected(os.Getenv("KAE_INERT_PROJECTION_INPUT")) {
			return 14
		}
		if strings.HasSuffix(args, "--refresh-stdin") {
			if os.Getenv("KAE_INERT_LEGACY_WATCH") == "1" {
				return 64
			}
			fmt.Println(snapshot)
			var refresh [1]byte
			_, _ = io.ReadFull(os.Stdin, refresh[:])
		} else {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			fmt.Println(snapshot)
			<-ctx.Done()
		}
	case "use -s --json --dry-run --no-restart codex side", "use -s --json --no-restart claude side", "use -i --json --no-restart codex side":
		if !publicOnly() {
			return 15
		}
		fmt.Println(os.Getenv("KAE_INERT_APPLY_REPORT"))
	case "use -s --json --no-restart codex side":
		mode := os.Getenv("KAE_INERT_OLD_APPLY")
		if mode == "nested forges" || mode == "reject then connect" {
			child := exec.Command(os.Args[0], "old-descendant")
			// Let the direct fixture peer connect within the socket deadline under -race.
			options := strings.TrimSpace(os.Getenv("GORACE") + " atexit_sleep_ms=0")
			child.Env = append(child.Environ(), "GORACE="+options)
			if err := child.Run(); err != nil {
				return 16
			}
		}
		if mode == "" || mode == "reject then connect" {
			conn, receipt, err := runnertest.ReadQuotaSocket()
			if conn != nil {
				defer conn.Close()
			}
			if err != nil || string(receipt) != os.Getenv("KAE_INERT_APPLY_INPUT") {
				return 17
			}
			if _, err := io.WriteString(conn, os.Getenv("KAE_INERT_APPLY_OUTPUT")); err != nil {
				return 18
			}
		}
		fmt.Println(os.Getenv("KAE_INERT_APPLY_REPORT"))
		if os.Getenv("KAE_INERT_APPLY_EXIT") == "1" {
			return 1
		}
	case "old-descendant":
		conn, receipt, err := runnertest.ReadQuotaSocket()
		if conn == nil {
			return 19
		}
		defer conn.Close()
		if len(receipt) != 0 {
			return 20
		}
		if err == nil {
			_, _ = io.WriteString(conn, "inert-forged")
		}
	default:
		return 21
	}
	return 0
}

func TestAppQuotaHandoffAcrossApplyAndProjections(t *testing.T) {
	a := switchApp(t, runner.SwitchCommand)
	t.Cleanup(a.Close)
	queue := make(chan func(), 32)
	a.Publish = func(fn func()) { queue <- fn }
	handoff := a.QuotaHandoff()
	t.Setenv("KAE_INERT_OVERVIEW_SOCKET_HELPER", "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a.Switcher, err = NewSwitcher(binary, handoff.SwitchCommand)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := NewReader(a.Switcher.binary, handoff.ReadCommand)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	collector, err := NewCollector(a.Switcher.binary, handoff.StartOverviewWatch, runner.ReadCommand)
	if err != nil {
		t.Fatal(err)
	}
	prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
	if err := prefs.Save(false); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(collector, prefs); err != nil {
		t.Fatal(err)
	}

	// Inherited values cannot opt ordinary children in.
	t.Setenv("KAE_QUOTA_SWITCH_HANDOFF", "1")
	t.Setenv(runnertest.QuotaSocketEnv, "/inert/not-a-handoff")
	t.Setenv("KAE_INERT_CLOSED", "0")
	t.Setenv("KAE_INERT_PROJECTION_INPUT", "")
	a.StartOverview()
	receiveUpdate(t, queue)()
	if a.failed || len(a.Accounts) != 1 || a.Accounts[0].key() != "codex/side" {
		t.Fatal("cached-only startup did not receive an empty private input")
	}

	apply := func(input, output, report, exit, old string, confirmed bool) {
		t.Helper()
		t.Setenv("KAE_INERT_APPLY_INPUT", input)
		t.Setenv("KAE_INERT_APPLY_OUTPUT", output)
		t.Setenv("KAE_INERT_APPLY_REPORT", report)
		t.Setenv("KAE_INERT_APPLY_EXIT", exit)
		t.Setenv("KAE_INERT_OLD_APPLY", old)
		expected := input
		if confirmed {
			expected = output
		}
		t.Setenv("KAE_INERT_PROJECTION_INPUT", expected)
		target, ok := a.switchTarget()
		if !ok {
			t.Fatal("missing Apply target")
		}
		a.switchPlan = &switchOutcome{Target: target, Preview: true, Confirmed: true}
		a.applySwitch()
		drainCollection(t, queue, func() bool { return a.switchResult != nil && !a.switchApplying })
		if a.switchResult.Confirmed != confirmed || a.switchResult.Applied != confirmed {
			t.Fatalf("unexpected Apply outcome: %+v", a.switchResult)
		}
		drainCollection(t, queue, func() bool { return !a.loading })
	}
	foreground := func(want string) {
		t.Helper()
		t.Setenv("KAE_INERT_PROJECTION_INPUT", want)
		a.readForeground(true)
		receiveUpdate(t, queue)()
		if a.failed || !a.live {
			t.Fatal("stopped foreground read received the wrong handoff")
		}
	}
	valid := switchJSON(false, false)
	apply("", "inert-first", valid, "0", "", true)
	apply("inert-first", "inert-failed", `{"schema_version":1,"ok":false,"error_code":"lock_busy"}`, "1", "", false)
	if a.switchResult.ErrorCode != "lock_busy" {
		t.Fatal("failed Apply did not receive the previous receipt")
	}
	apply("inert-first", "inert-unconfirmed", switchJSON(true, false), "0", "", false)
	foreground("inert-first")

	t.Setenv("KAE_INERT_APPLY_REPORT", switchJSON(true, false))
	if got := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side"}, true); !got.Confirmed {
		t.Fatal("Codex preview received a private handoff address")
	}
	t.Setenv("KAE_INERT_APPLY_REPORT", switchToolJSON("claude", false, false))
	if got := a.Switcher.execute(context.Background(), switchTarget{Tool: "claude", Account: "side"}, false); !got.Confirmed {
		t.Fatal("Claude Apply received a private handoff address")
	}
	t.Setenv("KAE_INERT_APPLY_REPORT", strings.Replace(isolatedSwitchReportJSON, `"dry_run":true`, `"dry_run":false`, 1))
	if got := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side", Mode: switchIsolated}, false); !got.Confirmed {
		t.Fatal("isolated Apply received a private handoff address")
	}
	if got := reader.management(context.Background(), managementScope{}); got.PinsState != "available" || got.KaeState != "available" {
		t.Fatal("ordinary management reads received a private handoff address")
	}

	for _, old := range []string{"no connection", "nested forges"} {
		apply("inert-first", "", valid, "0", old, true)
		foreground("")
		apply("", "inert-first", valid, "0", "", true)
	}

	t.Setenv("KAE_INERT_PROJECTION_INPUT", "inert-first")
	t.Setenv("KAE_INERT_LEGACY_WATCH", "0")
	a.SetCollectionEnabled(true)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" && !a.collectionBusy })
	t.Setenv("KAE_INERT_PROJECTION_INPUT", "inert-replacement")
	t.Setenv("KAE_INERT_LEGACY_WATCH", "1")
	apply("inert-first", "inert-replacement", valid, "0", "reject then connect", true)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
	if len(a.Accounts) != 1 || !a.Accounts[0].Active {
		t.Fatal("replacement watch and its legacy fallback missed the new receipt")
	}

	a.Close()
	t.Setenv("KAE_INERT_CLOSED", "1")
	if _, err := reader.cachedAccounts(context.Background()); err != nil {
		t.Fatal("closed app's handoff was still active")
	}
}
