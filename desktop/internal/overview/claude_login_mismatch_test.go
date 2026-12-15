package overview

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestClaudeLoginMismatchDecoding(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      *claudeLoginMismatch
	}{
		{
			"registered", `{"tool":"claude","account":"main","signed_in_as":"side","relogin_command":["kae","relogin","claude","main"]}`,
			&claudeLoginMismatch{account: "main", signedInAs: "side", command: "kae relogin claude main"},
		},
		{
			"another account", `{"tool":"claude","account":"main","relogin_command":["kae","relogin","claude","main"]}`,
			&claudeLoginMismatch{account: "main", command: "kae relogin claude main"},
		},
		{
			"composed scope", `{"tool":"claude","account":"main","relogin_command":["kae","relogin","claude","main","--scope","global"]}`,
			&claudeLoginMismatch{account: "main"},
		},
		{
			"command of another account", `{"tool":"claude","account":"main","relogin_command":["kae","relogin","claude","side"]}`,
			&claudeLoginMismatch{account: "main"},
		},
		{"absent", ``, nil},
		{"null", `null`, nil},
		{"other tool", `{"tool":"codex","account":"main"}`, nil},
		{"path name", `{"tool":"claude","account":"../main"}`, nil},
		{"email as signed-in account", `{"tool":"claude","account":"main","signed_in_as":"you@example.com"}`, nil},
		{"same account", `{"tool":"claude","account":"main","signed_in_as":"main"}`, nil},
		{"email member", `{"tool":"claude","account":"main","email":"you@example.com"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeClaudeLoginMismatch(json.RawMessage(tc.raw))
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatalf("decoded %+v, want %+v", got, tc.want)
			}
		})
	}
	result, err := decodeAccountInventory([]byte(`{"schema_version":1,"accounts":[],"claude_login_mismatch":{"tool":"claude","account":"main","signed_in_as":"side","relogin_command":["kae","relogin","claude","main"]}}`))
	if err != nil || result.claudeLoginMismatch == nil || result.claudeLoginMismatch.signedInAs != "side" {
		t.Fatalf("the account listing dropped claude_login_mismatch: %+v (%v)", result.claudeLoginMismatch, err)
	}
}

// Acceptance 11: after a /login as side, main's row says so and offers the
// re-login as main; nothing names an email.
func TestClaudeLoginMismatchShowsOnRowAndCopiesRelogin(t *testing.T) {
	for _, tc := range []struct {
		name, signedInAs, badge string
	}{
		{"registered", "side", "side でログイン中"},
		{"unregistered", "", "別のアカウントでログイン中"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.live = true
			a.Accounts = []Account{
				{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", ReloginCommand: claudeCommand("main")},
				{Tool: "claude", Name: "side", GlobalMode: "shared", ReloginCommand: claudeCommand("side")},
			}
			a.setClaudeLoginMismatch(&claudeLoginMismatch{account: "main", signedInAs: tc.signedInAs, command: "kae relogin claude main"})
			overview := ui.NewTester(a.View, 450, 600)
			if !overview.HasText(tc.badge) {
				t.Fatalf("main's row lacks %q: %v", tc.badge, overview.Texts())
			}
			// The row keeps its badge, and the band above the list names the account.
			rows := 0
			for _, text := range overview.Texts() {
				if text == tc.badge {
					rows++
				}
			}
			if rows != 1 || !overview.HasText("claude / main: "+tc.badge) {
				t.Fatalf("the badge is not on exactly one row, or the band lacks its line: %v", overview.Texts())
			}
			row := a.Accounts[0]
			detail := ui.NewTester(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 450, 600)
			detail.SetClipboard("existing")
			if err := detail.Click("main で再ログイン"); err != nil || detail.Clipboard() != "kae relogin claude main" {
				t.Fatal("the details did not copy the CLI's re-login command", err, detail.Clipboard(), detail.Texts())
			}
			side := a.Accounts[1]
			if other := ui.NewTester(func(c *ui.Context) { a.detail(c, &side, testNow, true) }, 450, 600); other.HasText(tc.badge) {
				t.Fatal("side's details showed main's finding")
			}
			notices := a.MenuBarNotices()
			if len(notices) != 1 || notices[0] != "claude/main: "+tc.badge+testSeparator(a.Japanese)+"kae relogin claude main" {
				t.Fatalf("menu bar notices = %q", notices)
			}
			for _, text := range append(append(overview.Texts(), detail.Texts()...), notices...) {
				if strings.Contains(text, "@") {
					t.Fatalf("showed an email: %q", text)
				}
			}
			a.setClaudeLoginMismatch(nil)
			overview.Frame()
			if overview.HasText(tc.badge) || len(a.MenuBarNotices()) != 0 {
				t.Fatal("a listing without the finding kept it")
			}
		})
	}
}
