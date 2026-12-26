package overview

import (
	"slices"
	"strings"
	"testing"
)

// What automatic renewal could not fix goes to the menu bar, one line each,
// with the command that fixes it, naming accounts only.
func TestRenewalAttentionListsWhatNeedsAPerson(t *testing.T) {
	a := testApp()
	a.live = true
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", ReloginCommand: claudeCommand("main")},
		{Tool: "claude", Name: "main2", ReloginCommand: claudeCommand("main2")},
		{Tool: "claude", Name: "side", ReloginCommand: claudeCommand("side")},
		{Tool: "codex", Name: "main"},
	}
	codex, ok := decodeToolAutomaticRenewal(automaticStatusJSON("enabled", "job_binding_stale", automaticStopped,
		strings.Replace(strings.Replace(automaticCheckMain, "not_due", "relogin_needed", 1), `,"login_expires_at":"2026-12-28T03:00:00Z"`, "", 1)), false)
	claude, claudeOK := decodeToolAutomaticRenewal([]byte(`{"schema_version":1,"status":"active","running":false,"pending_browser_accounts":["side"],"last_checks":[`+
		automaticCheckMain+","+automaticCheckMain2+","+strings.Replace(strings.Replace(automaticCheckMain, "main", "side", 1), "not_due", "relogin_needed", 1)+`]}`), true)
	if !ok || !claudeOK {
		t.Fatal("fixture reports did not decode")
	}
	a.automaticRenewal.report, a.claudeRenewal.report = codex, claude
	want := []string{
		a.text("renewalAttentionStopped:codex"),
		"codex/main: " + a.text("renewalAttention:relogin_needed"),
		"claude/side: " + a.text("renewalAttentionApproval") + " · kae relogin claude side",
		"claude/main2: " + a.text("renewalAttention:relogin_needed") + " · kae relogin claude main2",
	}
	if got := a.MenuBarNotices(); !slices.Equal(got, want) {
		t.Fatalf("menu bar notices:\n got %q\nwant %q", got, want)
	}
	a.claudeRenewal.report.stopped = true
	if got := a.MenuBarNotices(); !slices.Contains(got, a.text("renewalAttentionStopped:claude")) ||
		strings.Contains(a.text("renewalAttentionStopped:claude"), "kae relogin") {
		t.Fatalf("a stopped Claude job had no resume line: %q", got)
	}
	a.Accounts[0].ReloginCommand = []string{"kae", "relogin", "claude", "main", "--scope", "global"}
	a.claudeRenewal.report.pendingBrowserAccounts = []string{"main"}
	for _, line := range a.MenuBarNotices() {
		if strings.HasPrefix(line, "claude/main:") && strings.Contains(line, "kae relogin") {
			t.Fatalf("a composed command reached the menu bar: %q", line)
		}
	}
	a.claudeRenewal.failed = true
	a.automaticRenewal.report = automaticRenewalReport{status: "enabled", running: true}
	if got := a.MenuBarNotices(); len(got) != 0 {
		t.Fatalf("an unreadable or healthy status left lines: %q", got)
	}
}

// A Claude account outside automatic renewal and checks that keep failing are explained
// under their rows. Only a lasting failure reaches the menu bar, with the command that
// names its cause, and it does not ask for approval.
func TestRenewalShowsUncoveredAccountsAndLastingFailures(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese, a.live = japanese, true
		a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}, {Tool: "claude", Name: "alt"}}
		row := func(name, fields string) string {
			return `{"account":"` + name + `","checked_at":"2026-12-15T01:00:00Z",` + fields + `}`
		}
		// Between two passes the job is not running.
		raw := automaticStatusJSON("active", "", "",
			row("main", `"result":"not_covered","reason":"managed_login_missing"`),
			row("side", `"result":"unavailable","reason":"store_unverified"`),
			row("alt", `"result":"unavailable","reason":"check_timed_out","failing_since":"2026-12-15T00:00:00Z"`))
		report, ok := decodeToolAutomaticRenewal(raw, true)
		if !ok || len(report.lastChecks) != 3 {
			t.Fatalf("decoded %+v (%v)", report, ok)
		}
		a.claudeRenewal.report = report
		for i, want := range []string{"kae relogin claude main", "kae relogin claude side", "kae relogin claude alt"} {
			text := a.automaticCheckText("claude", report.lastChecks[i], exactForm)
			if !strings.Contains(text, want) || strings.Contains(text, "%!") || !strings.Contains(text, a.text("automaticCheck:"+report.lastChecks[i].Result)) {
				t.Errorf("row %d = %q", i, text)
			}
		}
		if got, want := a.MenuBarNotices(), []string{"claude/alt: " + a.text("renewalAttentionFailing")}; !slices.Equal(got, want) {
			t.Errorf("menu bar notices %q, want %q", got, want)
		}
		if _, attention := renewalAttentionKey(report.lastChecks[2]); attention {
			t.Error("a failed check asks for approval")
		}
	}
}
