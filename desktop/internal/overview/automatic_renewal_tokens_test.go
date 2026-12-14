package overview

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The tokens the app accepts from kae relogin --automatic status are the
// ones the CLI's report schema declares, so a token the CLI adds fails here
// instead of failing the whole status read on a user's machine.
func TestAutomaticRenewalTokensMatchTheCLISchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "reportschema", "kae-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	enum := func(def, property string) []string {
		values := slices.Clone(schema.Defs[def].Properties[property].Enum)
		if len(values) == 0 {
			t.Fatalf("%s.%s has no enum", def, property)
		}
		slices.Sort(values)
		return values
	}
	sorted := func(values []string) []string {
		values = slices.Clone(values)
		slices.Sort(values)
		return values
	}
	if got, want := sorted(automaticCheckResults), enum("relogin_automatic_check", "result"); !slices.Equal(got, want) {
		t.Errorf("check results %q, schema %q", got, want)
	}
	reasons := enum("relogin_automatic_check", "reason")
	if got := sorted(slices.Collect(maps.Keys(automaticCheckReasons))); !slices.Equal(got, reasons) {
		t.Errorf("explained check reasons %q, schema %q", got, reasons)
	}
	for _, report := range []string{"relogin_automatic_report", "relogin_automatic_claude_report"} {
		if got := enum(report, "job_stopped_reason"); !slices.Equal(got, []string{automaticJobBindingStale}) {
			t.Errorf("%s job_stopped_reason %q", report, got)
		}
	}
	tokens := append(enum("relogin_automatic_check", "result"), reasons...)
	for token := range renewalAttentionTokens {
		if !slices.Contains(tokens, token) {
			t.Errorf("menu bar token %q is not a check result or reason", token)
		}
	}
}

// A rejected login is explained in Settings and listed in the menu bar with
// the CLI's re-login; a reason the app does not know keeps its row and only
// drops the explanation.
func TestAutomaticRenewalShowsARejectedLoginAndKeepsUnknownReasons(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		a.live = true
		a.Accounts = []Account{
			{Tool: "claude", Name: "main", ReloginCommand: claudeCommand("main")},
			{Tool: "claude", Name: "side", ReloginCommand: claudeCommand("side")},
		}
		rejected := strings.Replace(automaticCheckMain, `"result":"not_due"`, `"result":"relogin_needed","reason":"login_rejected"`, 1)
		unknown := strings.Replace(strings.Replace(automaticCheckMain, `"main"`, `"side"`, 1), `"result":"not_due"`, `"result":"not_due","reason":"profile_moved"`, 1)
		report, ok := decodeToolAutomaticRenewal(automaticStatusJSON("active", "", "", rejected, unknown), true)
		if !ok || len(report.lastChecks) != 2 {
			t.Fatalf("decoded %+v (%v)", report, ok)
		}
		a.claudeRenewal.report = report
		if got := a.automaticCheckLine("claude", report.lastChecks[0]); !strings.HasSuffix(got, " "+a.text("automaticCheckLoginRejected")) {
			t.Errorf("rejected row %q", got)
		}
		if got := a.automaticCheckLine("claude", report.lastChecks[1]); strings.Contains(got, "profile_moved") ||
			strings.HasSuffix(got, a.text("automaticCheckProfileNotReady")) {
			t.Errorf("unknown reason row %q", got)
		}
		want := "claude/main: " + a.text("renewalAttention:login_rejected") + " · kae relogin claude main"
		if got := a.MenuBarNotices(); !slices.Equal(got, []string{want}) {
			t.Errorf("menu bar notices %q, want %q", got, want)
		}
	}
}
