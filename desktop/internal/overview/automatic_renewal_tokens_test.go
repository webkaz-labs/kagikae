package overview

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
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

// Every member the app reads from kae relogin --automatic status claude is a
// property of the CLI's report schema, so a field the CLI renames or drops
// fails here instead of on a user's machine.
func TestClaudeAutomaticRenewalWireMatchesTheCLISchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "reportschema", "kae-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	properties := schema.Defs["relogin_automatic_claude_report"].Properties
	var walk func(reflect.Type) []string
	walk = func(typ reflect.Type) []string {
		var names []string
		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.Anonymous {
				names = append(names, walk(field.Type)...)
				continue
			}
			names = append(names, strings.Split(field.Tag.Get("json"), ",")[0])
		}
		return names
	}
	names := walk(reflect.TypeFor[claudeAutomaticRenewalWire]())
	if !slices.Contains(names, "ordinary_relogin_command") {
		t.Fatalf("the reader lacks ordinary_relogin_command: %q", names)
	}
	for _, name := range names {
		if _, ok := properties[name]; !ok {
			t.Errorf("the app reads %q, which relogin_automatic_claude_report does not declare", name)
		}
	}
	if got := string(properties["ordinary_relogin_command"]); !strings.Contains(got, "#/$defs/relogin_command") {
		t.Errorf("ordinary_relogin_command is not a relogin_command: %s", got)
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
			{Tool: "claude", Name: "alt", ReloginCommand: claudeCommand("alt")},
		}
		rejected := strings.Replace(automaticCheckMain, `"result":"not_due"`, `"result":"relogin_needed","reason":"login_rejected"`, 1)
		unknown := strings.Replace(strings.Replace(automaticCheckMain, `"main"`, `"side"`, 1), `"result":"not_due"`, `"result":"not_due","reason":"profile_moved"`, 1)
		signedOut := strings.Replace(strings.Replace(automaticCheckMain, `"main"`, `"alt"`, 1), `"result":"not_due"`, `"result":"unavailable","reason":"signed_out_unverified"`, 1)
		report, ok := decodeToolAutomaticRenewal(automaticStatusJSON("active", "", "", rejected, unknown, signedOut), true)
		if !ok || len(report.lastChecks) != 3 {
			t.Fatalf("decoded %+v (%v)", report, ok)
		}
		a.claudeRenewal.report = report
		if got := a.automaticCheckText("claude", report.lastChecks[0], exactForm); !strings.HasSuffix(got, " "+a.text("automaticCheckLoginRejected")) {
			t.Errorf("rejected row %q", got)
		}
		if got := a.automaticCheckText("claude", report.lastChecks[1], exactForm); strings.Contains(got, "profile_moved") ||
			strings.HasSuffix(got, a.text("automaticCheckProfileNotReady")) {
			t.Errorf("unknown reason row %q", got)
		}
		want := []string{
			"claude/main: " + a.text("renewalAttention:login_rejected") + testSeparator(a.Japanese) + "kae relogin claude main",
			"claude/alt: " + a.text("renewalAttention:signed_out_unverified") + testSeparator(a.Japanese) + "kae relogin claude alt",
		}
		if got := a.MenuBarNotices(); !slices.Equal(got, want) {
			t.Errorf("menu bar notices %q, want %q", got, want)
		}
	}
}
