package overview

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// The CLI confirms that a running Codex server loaded the new login only for
// app_server_reauth. The panel keeps that apart from a saved-store update and
// does not claim adoption by later session requests.
func TestBrowserReloginReportsRunningServerReauthentication(t *testing.T) {
	const target = `{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config"`
	row := Account{Tool: "codex", Name: "side"}
	for _, tc := range []struct {
		name, mode, fields, status string
		runningServer              bool
	}{
		{"running server reauthenticated", "apply", `,"status":"applied","method":"app_server_reauth"`, "reloginBrowserApplied", true},
		{"saved approval applied to the running server", browserApplyPrepared, `,"status":"applied","method":"app_server_reauth"`, "reloginBrowserApplied", true},
		{"store refreshed", "apply", `,"method":"app_server_refresh"`, "reloginBrowserApplied", false},
		{"applied without a method", browserApplyPrepared, `,"status":"applied"`, "reloginBrowserApplied", false},
		{"unknown method", "apply", `,"status":"applied","method":"session_adopted"`, "reloginBrowserApplied", false},
		{"method without applied status", "apply", `,"method":"app_server_reauth"`, "reloginBrowserApplied", false},
		{"approval only saved", "apply", `,"status":"prepared","prepared_id":"0123456789abcdef0123456789abcdef","method":"app_server_reauth"`, "reloginBrowserPrepared", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeBrowserRelogin(row, tc.mode, browserSharedScope, runner.ReadResult{Stdout: []byte(target + tc.fields + "}")}, nil)
			if got.status != tc.status || got.runningServer != tc.runningServer {
				t.Fatalf("status=%s runningServer=%v", got.status, got.runningServer)
			}
			for _, japanese := range []bool{false, true} {
				a := testApp()
				a.Japanese = japanese
				a.browserRelogin = &got
				view := ui.NewTester(func(c *ui.Context) { a.browserReloginView(c, row, false) }, 450, 400)
				view.Frame()
				if !view.HasText(a.text(tc.status)) || view.HasText(a.text("reloginBrowserRunningServer")) != tc.runningServer {
					t.Fatalf("japanese=%v: %v", japanese, view.Texts())
				}
			}
		})
	}
}

// A Claude shared-config update renews the managed launches' login only, so its panel
// says ordinary terminals are not fixed by it, unless the user settings name that
// login and ordinary terminals use it too; a global update and Codex say nothing.
func TestBrowserReloginSharedConfigStatesWhetherOrdinaryTerminalsFollow(t *testing.T) {
	for _, tc := range []struct {
		row   Account
		scope string
		want  string
	}{
		{Account{Tool: "claude", Name: "main"}, browserSharedScope, "reloginClaudeSharedConfigOrdinaryUnchanged"},
		{Account{Tool: "claude", Name: "main", UserSettingsReference: true}, browserSharedScope, "reloginClaudeSharedConfigOrdinaryFollows"},
		{Account{Tool: "claude", Name: "main"}, browserGlobalScope, ""},
		{Account{Tool: "claude", Name: "main", UserSettingsReference: true}, browserGlobalScope, ""},
		{Account{Tool: "codex", Name: "main"}, browserSharedScope, ""},
	} {
		if got := claudeSharedConfigNotice(tc.row, tc.scope); got != tc.want {
			t.Errorf("%s %s reference=%v: notice %q, want %q", tc.row.Tool, tc.scope, tc.row.UserSettingsReference, got, tc.want)
		}
	}
	// An Apply that pointed the real user settings at the new login says ordinary
	// terminals moved and names its backup; a result without the field, as from
	// an older CLI, or a global Apply keeps the earlier note.
	const target = `"schema_version":1,"tool":"claude","account":"main","status":"applied"`
	for _, tc := range []struct {
		name, scope, fields, want, backup string
	}{
		{"no result", browserSharedScope, "", "reloginClaudeSharedConfigOrdinaryUnchanged", ""},
		{"an older CLI", browserSharedScope, `,"scope":"shared-config"`, "reloginClaudeSharedConfigOrdinaryUnchanged", ""},
		{"settings pointed at the login", browserSharedScope, `,"scope":"shared-config","user_settings_reference_written":true,"backup_id":"20261216T010203Z"`, "reloginClaudeSharedConfigOrdinaryMoved", "20261216T010203Z"},
		{"a later backup in the same second", browserSharedScope, `,"scope":"shared-config","user_settings_reference_written":true,"backup_id":"20261216T010203Z-02"`, "reloginClaudeSharedConfigOrdinaryMoved", "20261216T010203Z-02"},
		{"an unreadable backup ID", browserSharedScope, `,"scope":"shared-config","user_settings_reference_written":true,"backup_id":"../x"`, "reloginClaudeSharedConfigOrdinaryMoved", ""},
		{"no reference written", browserSharedScope, `,"scope":"shared-config","user_settings_reference_written":false`, "reloginClaudeSharedConfigOrdinaryUnchanged", ""},
	} {
		for _, japanese := range []bool{false, true} {
			a := testApp()
			a.Japanese = japanese
			row := Account{Tool: "claude", Name: "main"}
			if tc.fields != "" {
				result := decodeBrowserRelogin(row, browserApplyClaude, tc.scope, runner.ReadResult{Stdout: []byte("{" + target + tc.fields + "}")}, nil)
				if result.status != "reloginBrowserClaudeApplied" || result.backupID != tc.backup {
					t.Fatalf("%s: unexpected Apply result %+v", tc.name, result)
				}
				a.browserRelogin = &result
			}
			view := ui.NewTester(func(c *ui.Context) { a.browserReloginView(c, row, false) }, 450, 400)
			view.Frame()
			other := "reloginClaudeSharedConfigOrdinaryMoved"
			if tc.want == other {
				other = "reloginClaudeSharedConfigOrdinaryUnchanged"
			}
			if !view.HasText(a.text(tc.want)) || view.HasText(a.text(other)) {
				t.Fatalf("%s japanese=%v: %v", tc.name, japanese, view.Texts())
			}
			backup := fmt.Sprintf(a.text("reloginClaudeSettingsBackup"), tc.backup)
			if access, ok := view.AccessByRole(ui.RoleText, a.text(tc.want)); tc.backup != "" && (!ok || access.Description != backup) {
				t.Fatalf("%s japanese=%v: the note does not name the backup: %+v", tc.name, japanese, access)
			}
		}
	}
}
