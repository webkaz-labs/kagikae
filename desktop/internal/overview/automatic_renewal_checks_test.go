package overview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	automaticCheckMain  = `{"account":"main","checked_at":"2026-12-15T01:00:00Z","result":"not_due","login_expires_at":"2026-12-28T03:00:00Z"}`
	automaticCheckMain2 = `{"account":"main2","checked_at":"2026-12-15T01:01:00Z","result":"relogin_needed","reason":"browser_profile_not_ready"}`
	automaticStopped    = `,"job_stopped_reason":"job_binding_stale","job_stopped_at":"2026-12-13T09:00:00Z"`
)

func automaticStatusJSON(status, reason, fields string, checks ...string) []byte {
	if reason != "" {
		fields = fmt.Sprintf(`,"reason":%q`, reason) + fields
	}
	if checks != nil {
		fields += `,"last_checks":[` + strings.Join(checks, ",") + "]"
	}
	return fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":false%s}`, status, fields)
}

// A job bound to an executable an update removed reports job_binding_stale.
// The app must read it with the job's last check of each account instead of
// failing the whole status read (acceptance 12a and 12b).
func TestAutomaticRenewalDecodesStoppedJobAndLastChecks(t *testing.T) {
	stoppedAt := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, status, reason string
		claude               bool
		want                 string
	}{
		{"Codex", "enabled", "job_binding_stale", false, "enabled"},
		{"Claude", "unsupported", "job_binding_stale", true, claudeRenewalBindingStaleStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := automaticStatusJSON(tc.status, tc.reason, automaticStopped, automaticCheckMain, automaticCheckMain2)
			report, ok := decodeToolAutomaticRenewal(raw, tc.claude)
			names := []string{}
			for _, check := range report.lastChecks {
				names = append(names, check.Account)
			}
			if !ok || report.status != tc.want || report.running || !report.stopped || !report.stoppedAt.Equal(stoppedAt) ||
				!slices.Equal(names, []string{"main", "main2"}) || report.lastChecks[0].Result != "not_due" ||
				report.lastChecks[1].Reason != automaticCheckProfileNotReady || report.lastChecks[0].LoginExpiresAt.IsZero() {
				t.Fatalf("decoded stopped job = %+v, valid = %v", report, ok)
			}
		})
	}
	// A recorded stop that a later enable cleared from the status keeps the
	// job on; only the status reason marks the job stopped.
	report, ok := decodeToolAutomaticRenewal(automaticStatusJSON("active", "", automaticStopped, automaticCheckMain), true)
	if !ok || report.stopped || !report.stoppedAt.IsZero() || len(report.lastChecks) != 1 {
		t.Fatalf("an active job with an earlier stop decoded as %+v (%v)", report, ok)
	}
}

// A stopped job does not explain why it last checked or renewed no login.
func TestAutomaticRenewalDropsTheBlockedReasonOfAStoppedJob(t *testing.T) {
	for reason, explained := range automaticCheckReasons {
		stopped := reason
		if explained.blocked {
			stopped = ""
		}
		row := strings.Replace(strings.Replace(automaticCheckMain, `"result":"not_due"`, `"result":"unavailable","reason":"`+reason+`","failing_since":"2026-12-14T00:00:00Z"`, 1),
			`,"login_expires_at":"2026-12-28T03:00:00Z"`, "", 1)
		idle := string(automaticStatusJSON("enabled", "", "", row))
		waiting, ok := decodeToolAutomaticRenewal(automaticStatusJSON("unsupported", "job_binding_stale", automaticStopped, row), true)
		if !ok || waiting.lastChecks[0].Reason != stopped || !waiting.lastChecks[0].FailingSince.IsZero() {
			t.Errorf("%s with a Claude job that waits = %+v, valid = %v", reason, waiting, ok)
		}
		for _, tc := range []struct{ name, raw, want string }{
			{"waiting", string(automaticStatusJSON("enabled", "job_binding_stale", automaticStopped, row)), stopped},
			{"not registered", idle, stopped},
			{"running", strings.Replace(idle, `"running":false`, `"running":true`, 1), reason},
		} {
			report, ok := decodeToolAutomaticRenewal([]byte(tc.raw), false)
			if !ok || len(report.lastChecks) != 1 || report.lastChecks[0].Reason != tc.want ||
				report.lastChecks[0].FailingSince.IsZero() != (tc.name != "running") {
				t.Errorf("%s with the job %s = %+v, valid = %v", reason, tc.name, report, ok)
			}
		}
	}
}

func TestAutomaticRenewalRejectsInvalidChecks(t *testing.T) {
	check := func(field string) string {
		return strings.Replace(automaticCheckMain, `"result":"not_due"`, field, 1)
	}
	for _, tc := range []struct {
		name   string
		raw    []byte
		claude bool
	}{
		{"Codex reason other than a stopped job", automaticStatusJSON("enabled", "executable_untrusted", ""), false},
		{"Codex stopped job while disabled", automaticStatusJSON("disabled", "job_binding_stale", ""), false},
		{"Codex stopped job reported running", []byte(`{"schema_version":1,"status":"enabled","running":true,"reason":"job_binding_stale"}`), false},
		{"Claude stopped job while active", automaticStatusJSON("active", "job_binding_stale", ""), true},
		{"unknown result", automaticStatusJSON("active", "", "", check(`"result":"fixed"`)), true},
		{"path name", automaticStatusJSON("active", "", "", strings.Replace(automaticCheckMain, `"main"`, `"../main"`, 1)), true},
		{"flag name", automaticStatusJSON("active", "", "", strings.Replace(automaticCheckMain, `"main"`, `"--main"`, 1)), true},
		{"email as name", automaticStatusJSON("enabled", "", "", strings.Replace(automaticCheckMain, `"main"`, `"you@example.com"`, 1)), false},
		{"repeated account", automaticStatusJSON("active", "", "", automaticCheckMain, automaticCheckMain), true},
		{"missing check time", automaticStatusJSON("active", "", "", strings.Replace(automaticCheckMain, `"checked_at":"2026-12-15T01:00:00Z",`, "", 1)), true},
		{"unknown check member", automaticStatusJSON("active", "", "", check(`"result":"not_due","email":"you@example.com"`)), true},
		{"stop without time", automaticStatusJSON("active", "", `,"job_stopped_reason":"job_binding_stale"`), true},
		{"time without stop", automaticStatusJSON("active", "", `,"job_stopped_at":"2026-12-13T09:00:00Z"`), true},
		{"unknown stop", automaticStatusJSON("enabled", "", `,"job_stopped_reason":"crashed","job_stopped_at":"2026-12-13T09:00:00Z"`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if report, ok := decodeToolAutomaticRenewal(tc.raw, tc.claude); ok {
				t.Fatalf("accepted %s as %+v", tc.raw, report)
			}
		})
	}
}

// Settings shows a stopped job as stopped, with the CLI's reason and resume
// commands, and one line per account naming only the account.
func TestAutomaticRenewalSettingsShowStoppedJobAndLastChecks(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprint("japanese=", japanese), func(t *testing.T) {
			a := testApp()
			a.Japanese = japanese
			codex, ok := decodeToolAutomaticRenewal(automaticStatusJSON("enabled", "job_binding_stale", automaticStopped,
				strings.Replace(automaticCheckMain, `,"login_expires_at":"2026-12-28T03:00:00Z"`, "", 1)), false)
			claude, claudeOK := decodeToolAutomaticRenewal(automaticStatusJSON("unsupported", "job_binding_stale", automaticStopped,
				automaticCheckMain, automaticCheckMain2, strings.Replace(automaticCheckMain, `"main"`, `"side"`, 1)), true)
			if !ok || !claudeOK {
				t.Fatal("fixture reports did not decode")
			}
			a.automaticRenewal.report, a.claudeRenewal.report = codex, claude
			view := ui.NewTester(func(c *ui.Context) { a.renewalSettings(c, false) }, 820, 900)
			local := func(at, layout string) string {
				parsed, _ := time.Parse(time.RFC3339, at)
				return parsed.Local().Format(layout)
			}
			const short, exact = "01/02 15:04", "2006-01-02 15:04"
			checked, ends := local("2026-12-15T01:00:00Z", exact), local("2026-12-28T03:00:00Z", exact)
			stoppedAt := fmt.Sprintf(a.text("automaticRenewalStoppedAt"), local("2026-12-13T09:00:00Z", exact))
			// The short stopped line shows with the full statement as its
			// description; each account's row reads as its whole check.
			brief := fmt.Sprintf(a.text("automaticRenewalStoppedBrief"), local("2026-12-13T09:00:00Z", short))
			var described []string
			for _, info := range view.AccessAll() {
				if info.Role == ui.RoleText && info.Name == brief {
					described = append(described, info.Description)
				}
			}
			if !slices.Equal(described, []string{
				a.text("automaticRenewalStopped:codex") + " " + stoppedAt,
				a.text("automaticRenewalStopped:claude") + " " + stoppedAt,
			}) {
				t.Fatalf("stopped lines %q, want the brief with each full statement", described)
			}
			want := []string{
				a.text("automaticRenewalResume:codex"), a.text("automaticRenewalResume:claude"),
				fmt.Sprintf(a.text("automaticRenewalLastCheck"), "codex", "main", checked, a.text("automaticCheck:not_due")),
				fmt.Sprintf(a.text("automaticRenewalLastCheckDeadline"), "claude", "main", checked, a.text("automaticCheck:not_due"), ends),
				fmt.Sprintf(a.text("automaticRenewalLastCheckDeadline"), "claude", "side", checked, a.text("automaticCheck:not_due"), ends),
				fmt.Sprintf(a.text("automaticRenewalLastCheck"), "claude", "main2", local("2026-12-15T01:01:00Z", exact), a.text("automaticCheck:relogin_needed")) +
					" " + a.text("automaticCheckProfileNotReady"),
			}
			for _, text := range want {
				if !view.HasText(text) {
					t.Fatalf("settings lack %q: %v", text, view.Texts())
				}
			}
			// The table shows each account's cells in one row, the note under it.
			row, _ := view.AccessByRole(ui.RoleText, want[len(want)-1])
			name := row.Bounds
			result, _ := view.Find(a.text("automaticCheck:relogin_needed"))
			note, _ := view.Find(a.text("automaticCheckProfileNotReady"))
			if name.Y != result.Y || result.X <= name.X || note.Y <= name.Y {
				t.Fatalf("check cells are not one row with the note below: name=%+v result=%+v note=%+v", name, result, note)
			}
			for _, text := range []string{"kae relogin --automatic enable", "kae relogin --automatic disable claude", "kae relogin --automatic enable claude"} {
				if !strings.Contains(strings.Join(view.Texts(), "\n"), text) {
					t.Fatalf("settings lack the resume command %q", text)
				}
			}
			if _, ok := view.AccessByRole(ui.RoleAlert, a.text("claudeRenewalStopped")); !ok {
				t.Fatalf("the stopped Claude job was not shown as stopped: %v", view.Texts())
			}
			if view.HasText(a.text("automaticRenewalJob:claude")) || view.HasText(a.text("claudeRenewalScheduled")) {
				t.Fatal("a stopped Claude job was shown as scheduled")
			}
			if _, ok := view.AccessByRole(ui.RoleButton, fmt.Sprintf(a.text("automaticRenewalActionName"), "Claude", a.text("claudeRenewalResumeAction"))); !ok {
				t.Fatalf("a stopped Claude job offered no resume button: %v", view.Texts())
			}
			if err := view.Click(fmt.Sprintf(a.text("automaticRenewalActionName"), "Claude", a.text("automaticRenewalDisable"))); err != nil {
				t.Fatal("a stopped Claude job offered no way to turn it off", err)
			}
			for _, text := range view.Texts() {
				if strings.Contains(text, "@") || strings.Contains(text, "/Users/") {
					t.Fatalf("settings showed an email or path: %q", text)
				}
			}
		})
	}
}

// While a job is on and not stopped, Settings states what it does in the
// scope of the CLI's text status.
func TestAutomaticRenewalSettingsStateWhatEachJobDoes(t *testing.T) {
	a := testApp()
	a.automaticRenewal.report = automaticRenewalReport{status: "enabled", running: true}
	a.claudeRenewal.report = automaticRenewalReport{status: "active"}
	view := ui.NewTester(func(c *ui.Context) { a.renewalSettings(c, false) }, 820, 700)
	for _, tool := range []string{"codex", "claude"} {
		brief, full := a.text("settingsRenewalJob:"+tool), a.text("automaticRenewalJob:"+tool)
		info, ok := view.AccessByRole(ui.RoleText, brief)
		if !ok || info.Description != full {
			t.Fatalf("settings lack the %s job line with its full statement: %+v %v", tool, info, view.Texts())
		}
		line := info.Bounds
		view.Move(line.X+line.W/2, line.Y+line.H/2)
		view.Advance(time.Second)
		if _, shown := view.AccessByRole(ui.RoleTooltip, full); !shown {
			t.Fatalf("hovering the %s job line did not reveal its full statement", tool)
		}
		view.Move(0, 0)
		view.Advance(time.Second)
	}
	a.automaticRenewal.report, a.claudeRenewal.report = automaticRenewalReport{status: "disabled"}, automaticRenewalReport{status: "disabled"}
	view.Frame()
	if view.HasText(a.text("automaticRenewalJob:codex")) || view.HasText(a.text("automaticRenewalJob:claude")) {
		t.Fatal("settings described a job that is off")
	}
}
