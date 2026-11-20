package overview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestAppQuotaHandoffAcrossApplyAndProjections(t *testing.T) {
	a := switchApp(t, runner.SwitchCommand)
	t.Cleanup(a.Close)
	queue := make(chan func(), 32)
	a.Publish = func(fn func()) { queue <- fn }
	handoff := a.QuotaHandoff()
	var err error
	a.Switcher, err = NewSwitcher(a.Switcher.binary, handoff.SwitchCommand)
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

	script := `#!/bin/sh
acknowledge() {
  pid_bytes=$(printf '\\0%03o' "$(( ($$ >> 24) & 255 ))" "$(( ($$ >> 16) & 255 ))" "$(( ($$ >> 8) & 255 ))" "$(( $$ & 255 ))")
  printf '\001\000\000\000\000%b' "$pid_bytes" >&5 || exit 18
  exec 5>&-
}
private_input() {
  [ "${KAE_QUOTA_SWITCH_HANDOFF-}" = 1 ] || exit 10
  acknowledge
  receipt=$(/bin/cat <&3) || exit 11
  [ "$receipt" = "$1" ] || exit 12
}
no_output_pipe() {
  if ( : >&4 ) 2>/dev/null; then exit 13; fi
}
public_only() {
  [ "${KAE_QUOTA_SWITCH_HANDOFF+present}" != present ] || exit 14
  if ( : <&3 ) 2>/dev/null; then exit 15; fi
  if ( : >&5 ) 2>/dev/null; then exit 19; fi
  no_output_pipe
}
snapshot() {
  printf '%s\n' '{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"known","global_isolated":[],"accounts":[{"tool":"codex","account":"side","active":true,"state":"unavailable","forecasts":[]}]}'
}
case "$*" in
  'ls account --cached-only --json')
    if [ "$KAE_INERT_CLOSED" = 1 ]; then public_only
    else private_input "$KAE_INERT_PROJECTION_INPUT"; no_output_pipe
    fi
    printf '%s\n' '{"schema_version":1,"accounts":[{"tool":"codex","account":"side"}]}' ;;
  'ls pin --json')
    public_only
    printf '%s\n' '{"schema_version":1,"bound_directories":[]}' ;;
  'ls kae --json')
    public_only
    printf '%s\n' '{"schema_version":1,"group":"kae","places":[]}' ;;
  'quota watch --include-local-usage --json --refresh-stdin')
    private_input "$KAE_INERT_PROJECTION_INPUT"
    no_output_pipe
    if [ "$KAE_INERT_LEGACY_WATCH" = 1 ]; then exit 64; fi
    snapshot
    IFS= read -r refresh ;;
  'quota watch --include-local-usage --json')
    private_input "$KAE_INERT_PROJECTION_INPUT"
    no_output_pipe
    snapshot ;;
  'use -s --json --dry-run --no-restart codex side'|'use -s --json --no-restart claude side'|'use -i --json --no-restart codex side')
    public_only
    printf '%s\n' "$KAE_INERT_APPLY_REPORT" ;;
  'use -s --json --no-restart codex side')
    if [ -z "$KAE_INERT_OLD_APPLY" ]; then
      private_input "$KAE_INERT_APPLY_INPUT"
      printf '%s' "$KAE_INERT_APPLY_OUTPUT" >&4 || exit 16
    else
      "$0" old-descendant &
      child=$!
      exec 5>&-
      wait "$child" || exit 20
    fi
    printf '%s\n' "$KAE_INERT_APPLY_REPORT"
    exit "$KAE_INERT_APPLY_EXIT" ;;
  'old-descendant')
    printf 'inert-forged' >&4 || exit 21
    if [ "$KAE_INERT_OLD_APPLY" = 'nested ack' ]; then acknowledge; fi
    receipt=$(/bin/cat <&3) || exit 22
    [ -z "$receipt" ] || exit 23 ;;
  *) exit 17 ;;
esac
`
	if err := os.WriteFile(a.Switcher.binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// A marker in the app's environment cannot opt ordinary children in.
	t.Setenv("KAE_QUOTA_SWITCH_HANDOFF", "1")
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
		t.Fatal("Codex preview received private descriptors")
	}
	t.Setenv("KAE_INERT_APPLY_REPORT", switchToolJSON("claude", false, false))
	if got := a.Switcher.execute(context.Background(), switchTarget{Tool: "claude", Account: "side"}, false); !got.Confirmed {
		t.Fatal("Claude Apply received private descriptors")
	}
	t.Setenv("KAE_INERT_APPLY_REPORT", strings.Replace(isolatedSwitchReportJSON, `"dry_run":true`, `"dry_run":false`, 1))
	if got := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side", Mode: switchIsolated}, false); !got.Confirmed {
		t.Fatal("isolated Apply received private descriptors")
	}
	if got := reader.management(context.Background(), managementScope{}); got.PinsState != "available" || got.KaeState != "available" {
		t.Fatal("ordinary management reads received private descriptors")
	}

	for _, old := range []string{"no ack", "nested ack"} {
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
	apply("inert-first", "inert-replacement", valid, "0", "", true)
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
