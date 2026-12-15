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
		"claude/side: " + a.text("renewalAttentionApproval") + (a.separator() + "kae relogin claude side"),
		"claude/main2: " + a.text("renewalAttention:relogin_needed") + (a.separator() + "kae relogin claude main2"),
	}
	if got := a.MenuBarNotices(); !slices.Equal(got, want) {
		t.Fatalf("menu bar notices:\n got %q\nwant %q", got, want)
	}
	a.claudeRenewal.report.stopped = true
	if got := a.MenuBarNotices(); !slices.Contains(got, a.text("renewalAttentionStopped:claude")) ||
		!strings.Contains(a.text("renewalAttentionStopped:claude"), "kae relogin --automatic disable claude") {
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
