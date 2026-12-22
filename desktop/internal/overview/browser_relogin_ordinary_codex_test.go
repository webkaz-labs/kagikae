package overview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	ordinaryCodexTarget   = `"schema_version":1,"tool":"codex","account":"main","scope":"global"`
	ordinaryCodexPrepared = "0123456789abcdef0123456789abcdef"
)

var ordinaryCodexArgs = []string{"relogin", "codex", "main", "--json", "--scope", "global"}

func ordinaryCodexPreview() string {
	return `{` + ordinaryCodexTarget + `,"occupancy":"unknown","chrome_profile":{"alias":"work","directory_status":"directory_present"},"chrome_review_id":"` +
		fixtureChromeReview + `"}`
}

func ordinaryCodexReply(exit int, body string) runner.ReadResult {
	return runner.ReadResult{ExitCode: exit, Stdout: []byte(body)}
}

func ordinaryCodexApprovalUntil(deadline time.Time) runner.ReadResult {
	return ordinaryCodexReply(0, `{`+ordinaryCodexTarget+`,"status":"prepared","prepared_id":"`+ordinaryCodexPrepared+
		`","expires_at":"`+deadline.Format(time.RFC3339)+`","ok":true}`)
}

var (
	ordinaryCodexSaved       = ordinaryCodexReply(0, `{`+ordinaryCodexTarget+`,"status":"prepared","prepared_id":"`+ordinaryCodexPrepared+`","ok":true}`)
	ordinaryCodexDiscarded   = ordinaryCodexReply(0, `{`+ordinaryCodexTarget+`,"status":"discarded","ok":true}`)
	ordinaryCodexMissing     = ordinaryCodexReply(7, `{"schema_version":1,"ok":false,"error_code":"not_found","reason":"prepared_login_unavailable"}`)
	ordinaryCodexChanged     = ordinaryCodexReply(10, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"prepared_login_changed"}`)
	ordinaryCodexUnsafe      = ordinaryCodexReply(10, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"prepared_login_unavailable"}`)
	ordinaryCodexCancelled   = ordinaryCodexReply(130, `{"schema_version":1,"ok":false,"error_code":"cancelled"}`)
	ordinaryCodexBusy        = ordinaryCodexReply(4, `{"schema_version":1,"ok":false,"error_code":"lock_busy"}`)
	ordinaryCodexUnconfirmed = ordinaryCodexReply(9, `{"schema_version":1,"ok":false,"error_code":"secret_store","reason":"ordinary_login_preparation_unconfirmed"}`)
	ordinaryCodexLost        = runner.ReadResult{ExitCode: -1}
)

// newOrdinaryCodexJourney drives the Overview panel of the selected global
// Codex account through a fake CLI.
func newOrdinaryCodexJourney(t *testing.T) *globalClaudeJourney {
	t.Helper()
	j := newGlobalClaudeJourney(t)
	j.a.Accounts = []Account{
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared", QuotaGeneration: quotaRecordTime{Time: testNow.Add(-time.Hour)}},
		{Tool: "codex", Name: "side", GlobalMode: "shared"},
	}
	j.view.Frame()
	return j
}

func (j *globalClaudeJourney) openCodex() {
	j.t.Helper()
	if err := j.view.Click(j.a.text("reloginGuide") + testSeparator(j.a.Japanese) + "codex / main"); err != nil {
		j.t.Fatal(err, j.view.Texts())
	}
	j.view.Frame()
}

// reviewCodex opens the panel and completes the explicit global preview.
func (j *globalClaudeJourney) reviewCodex(preview string) {
	j.t.Helper()
	j.openCodex()
	if !j.view.Focused(j.a.text("reloginCommandCopy")) || len(j.requests) != 0 {
		j.t.Fatal("opening the panel started work or did not lead with the terminal command", j.view.Texts())
	}
	j.previews <- preview
	j.view.Key(0, ui.KeyTab)
	if !j.view.Focused(j.a.text("reloginBrowserReview")) {
		j.t.Fatal("the review does not follow the terminal command", j.view.Texts())
	}
	j.view.Key(0, ui.KeyEnter)
	j.expect(false, "", append(slices.Clone(ordinaryCodexArgs), "--dry-run")...)
	j.publish()
}

// prepareCodex starts the reviewed approval from the focused Save action.
func (j *globalClaudeJourney) prepareCodex() runner.ReadRequest {
	j.t.Helper()
	if !j.view.Focused(j.a.text("reloginOrdinaryCodexSave")) || !j.view.HasText(j.a.text("reloginOrdinaryCodexBeforeSave")) ||
		j.view.HasText(j.a.text("reloginBrowserStart")) {
		j.t.Fatal("the review did not stop at the explicit approval decision", j.view.Texts())
	}
	j.view.Key(0, ui.KeyEnter)
	req := j.expect(true, fixtureChromeReview, append(slices.Clone(ordinaryCodexArgs), "--browser-login", "prepare")...)
	if !j.view.Focused(j.a.text("reloginBrowserCancel")) || !j.view.HasText(j.a.text("reloginOrdinaryCodexSaving")) || j.a.CanQuit() {
		j.t.Fatal("saving the approval did not keep its progress and Cancel", j.view.Texts())
	}
	return req
}

// saveCodex completes a successful approval and checks the saved state.
func (j *globalClaudeJourney) saveCodex() {
	j.t.Helper()
	j.reviewCodex(ordinaryCodexPreview())
	req := j.prepareCodex()
	j.stage(req, runner.OperationChromeApprovalPending)
	if !j.view.HasText(j.a.text("reloginBrowserWaiting")) {
		j.t.Fatal("the approval did not show the Chrome handoff", j.view.Texts())
	}
	j.applies <- ordinaryCodexSaved
	j.publish()
	j.expectSaved()
}

func (j *globalClaudeJourney) expectSaved() {
	j.t.Helper()
	saved := j.a.ordinaryCodexApproval("codex/main")
	if saved == nil || saved.preparedID != ordinaryCodexPrepared || !j.view.HasText(j.a.text("reloginOrdinaryCodexPendingNote")) ||
		!j.view.HasText(j.a.text("reloginOrdinaryCodexDiscard")) || !j.a.CanQuit() {
		j.t.Fatal("the saved approval was not shown with its explicit discard", j.view.Texts())
	}
	// Application is pending: no update or apply action claims readiness.
	for _, key := range []string{"reloginBrowserStart", "reloginBrowserApplySaved", "reloginBrowserContinueChrome", "reloginOrdinaryCodexSave"} {
		if j.view.HasText(j.a.text(key)) {
			j.t.Fatal("a saved ordinary approval offered", key, j.view.Texts())
		}
	}
}

func (j *globalClaudeJourney) discardCodex() {
	j.t.Helper()
	if err := j.view.Click(j.a.text("reloginOrdinaryCodexDiscard")); err != nil {
		j.t.Fatal(err, j.view.Texts())
	}
	j.expect(true, "", append(slices.Clone(ordinaryCodexArgs), "--browser-login", "discard:"+ordinaryCodexPrepared)...)
}

// Contract: before any approval the panel leads with the terminal command that
// renews this login now and says that this version cannot apply an approval; the
// saved state repeats the limit instead of claiming a pending application.
func TestOrdinaryCodexLeadsWithTheTerminalCommand(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprintf("Japanese=%t", japanese), func(t *testing.T) {
			limit, saved := "An approval in Chrome can only be saved. This version cannot apply it to this login yet.",
				"Approval saved. This version cannot apply it to the ordinary Codex login yet."
			if japanese {
				limit, saved = "Chrome での承認は保存だけできます。この版ではまだこの認証に反映できません。",
					"承認を保存しました。この版ではまだ通常起動の Codex 認証に反映できません。"
			}
			j := newOrdinaryCodexJourney(t)
			j.a.Japanese = japanese
			j.view.Frame()
			j.openCodex()
			command, found := j.view.Find("kae relogin codex")
			note, noted := j.view.Find(limit)
			review, _ := j.view.Access(j.a.text("reloginBrowserReview"))
			if !found || !noted || command.Y >= note.Y || note.Y >= review.Bounds.Y {
				t.Fatal("the panel does not lead with the terminal command and the limit", j.view.Texts())
			}
			if !j.view.Focused(j.a.text("reloginCommandCopy")) {
				t.Fatal("the terminal command is not the first action", j.view.Texts())
			}
			j.view.Key(0, ui.KeyEnter)
			j.view.Frame()
			if j.view.Clipboard() != "kae relogin codex" || !j.view.HasText(j.a.text("commandCopied")) || len(j.requests) != 0 {
				t.Fatal("the main action did not copy the command alone", j.view.Clipboard(), j.view.Texts())
			}
			j.view.Key(0, ui.KeyEscape)
			j.saveCodex()
			if !j.view.HasText(saved) || !j.view.HasText("kae relogin codex") {
				t.Fatal("the saved approval hides that it cannot be applied", j.view.Texts())
			}
		})
	}
}

// Contract: the selected global Codex account previews the ordinary route,
// saves an approval through the reviewed profile, shows it as pending
// application across panel reopening and discards exactly that approval.
func TestOrdinaryCodexApprovalInOverview(t *testing.T) {
	j := newOrdinaryCodexJourney(t)
	j.saveCodex()
	if !j.view.Focused(j.a.text("reloginOrdinaryCodexPrepared")) {
		t.Fatal("focus moved from the saved status to an action", j.view.Texts())
	}
	// Enter on the focused status cannot discard the approval.
	j.view.Key(0, ui.KeyEnter)
	j.view.Frame()
	if len(j.requests) != 0 {
		t.Fatal("a key press on the status started work")
	}
	j.view.Key(0, ui.KeyEscape)
	j.openCodex()
	j.expectSaved()
	j.discardCodex()
	j.applies <- ordinaryCodexDiscarded
	j.publish()
	if !j.view.HasText(j.a.text("reloginOrdinaryCodexDiscarded")) || j.a.savedOrdinaryCodexApproval != nil ||
		j.view.HasText(j.a.text("reloginOrdinaryCodexDiscard")) || !j.view.Focused(j.a.text("reloginBrowserReview")) || len(j.requests) != 0 {
		t.Fatal("the discard did not return to a fresh review", j.view.Texts())
	}
}

// Contract: a freshly launched app whose prepare finds the approval saved
// earlier shows it as saved with its original deadline, without Chrome, and
// offers only its discard.
func TestOrdinaryCodexRetainedApprovalAfterRelaunch(t *testing.T) {
	j := newOrdinaryCodexJourney(t)
	deadline := testNow.Add(12 * time.Minute)
	j.reviewCodex(ordinaryCodexPreview())
	j.prepareCodex()
	j.applies <- ordinaryCodexApprovalUntil(deadline)
	j.publish()
	until := fmt.Sprintf(j.a.text("reloginOrdinaryCodexPendingUntil"), deadline.Local().Format("01/02 15:04"))
	saved := j.a.ordinaryCodexApproval("codex/main")
	if saved == nil || saved.preparedID != ordinaryCodexPrepared || !saved.approvalExpiresAt.Equal(deadline) ||
		!j.view.HasText(until) || j.view.HasText(j.a.text("reloginOrdinaryCodexPendingNote")) ||
		j.view.HasText(j.a.text("reloginBrowserWaiting")) || !j.view.HasText(j.a.text("reloginOrdinaryCodexDiscard")) {
		t.Fatal("the retained approval was not shown with its original deadline", j.view.Texts())
	}
	j.view.Key(0, ui.KeyEscape)
	j.openCodex()
	if !j.view.HasText(until) {
		t.Fatal("reopening the panel lost the approval deadline", j.view.Texts())
	}
}

func TestOrdinaryAndManagedCodexApprovalsCanCoexist(t *testing.T) {
	j := newOrdinaryCodexJourney(t)
	j.saveCodex()
	j.view.Key(0, ui.KeyEscape)
	main := j.a.Accounts[0]
	j.a.enterReloginGuide(main.key(), reloginFromOverview)
	management := ui.NewTester(func(c *ui.Context) { j.a.managementReloginView(c, main) }, 450, 650)
	click := func(label string) {
		t.Helper()
		if err := management.Click(j.a.text(label)); err != nil {
			t.Fatal(err, management.Texts())
		}
		management.Frame()
	}
	sharedArgs := slices.Clone(ordinaryCodexArgs)
	sharedArgs[len(sharedArgs)-1] = browserSharedScope
	j.previews <- strings.Replace(ordinaryCodexPreview(), `"global"`, `"shared-config"`, 1)
	click("reloginBrowserReview")
	j.expect(false, "", append(slices.Clone(sharedArgs), "--dry-run")...)
	j.publish()
	management.Frame()
	click("reloginBrowserStart")
	j.expect(true, fixtureChromeReview, sharedArgs...)
	j.applies <- ordinaryCodexReply(10, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"browser_verification_failed"}`)
	j.publish()
	j.openCodex()
	j.expectSaved()
}

// A stale or lost discard never removes another approval: the CLI binds the
// discard to the saved ID, and only an unconfirmed result keeps it for retry.
func TestOrdinaryCodexDiscardReconcilesThroughID(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reply  runner.ReadResult
		status string
		retry  bool
	}{
		{"different approval saved", ordinaryCodexChanged, "reloginOrdinaryCodexDiscardChanged", false},
		{"unreadable approval", ordinaryCodexUnsafe, "reloginOrdinaryCodexDiscardUnknown", true},
		{"approval store busy", ordinaryCodexBusy, "reloginOrdinaryCodexDiscardBusy", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newOrdinaryCodexJourney(t)
			deadline := testNow.Add(12 * time.Minute)
			j.reviewCodex(ordinaryCodexPreview())
			j.prepareCodex()
			j.applies <- ordinaryCodexApprovalUntil(deadline)
			j.publish()
			j.discardCodex()
			j.applies <- tc.reply
			j.publish()
			if !j.view.HasText(j.a.text(tc.status)) || (j.a.savedOrdinaryCodexApproval != nil) != tc.retry ||
				j.view.HasText(j.a.text("reloginOrdinaryCodexDiscard")) != tc.retry {
				t.Fatal("unexpected discard outcome", j.view.Texts())
			}
			if !tc.retry {
				return
			}
			until := fmt.Sprintf(j.a.text("reloginOrdinaryCodexPendingUntil"), deadline.Local().Format("01/02 15:04"))
			if !j.a.savedOrdinaryCodexApproval.approvalExpiresAt.Equal(deadline) || !j.view.HasText(until) {
				t.Fatal("discard retry lost the known approval deadline", j.view.Texts())
			}
			// The retry reuses the same ID; the CLI reports a removal that
			// already happened as missing.
			j.discardCodex()
			j.applies <- ordinaryCodexMissing
			j.publish()
			if !j.view.HasText(j.a.text("reloginOrdinaryCodexDiscardMissing")) || j.a.savedOrdinaryCodexApproval != nil {
				t.Fatal("the retried discard did not reconcile the saved approval", j.view.Texts())
			}
		})
	}
}

func TestOrdinaryCodexApprovalUnsavedOutcomes(t *testing.T) {
	command := "kae relogin codex main --scope global --browser-login discard"
	for _, tc := range []struct {
		name    string
		reply   runner.ReadResult
		status  string
		command bool
		next    string
	}{
		{"cancelled", ordinaryCodexCancelled, "reloginOrdinaryCodexStopped", false, "reloginBrowserReviewAgain"},
		{"unconfirmed write", ordinaryCodexUnconfirmed, "reloginOrdinaryCodexPrepareUnconfirmed", true, "reloginBrowserReviewAgain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newOrdinaryCodexJourney(t)
			j.reviewCodex(ordinaryCodexPreview())
			j.prepareCodex()
			if tc.reply.ExitCode == 130 {
				j.cancelled = &tc.reply
				j.view.Key(0, ui.KeyEnter)
				j.view.Frame()
				if !j.view.HasText(j.a.text("reloginBrowserStopping")) {
					t.Fatal("Cancel did not signal the CLI", j.view.Texts())
				}
			} else {
				j.applies <- tc.reply
			}
			j.publish()
			if !j.view.HasText(j.a.text(tc.status)) || j.view.HasText(command) != tc.command ||
				j.a.savedOrdinaryCodexApproval != nil || j.view.HasText(j.a.text("reloginOrdinaryCodexDiscard")) ||
				!j.view.Focused(j.a.text(tc.next)) || !j.a.CanQuit() {
				t.Fatal("an unsaved or unconfirmed approval offered a discard without its ID", j.view.Texts())
			}
		})
	}
}

// The review and the saved approval bind to the reviewed registration and
// Codex selection.
func TestOrdinaryCodexApprovalBindsRegistration(t *testing.T) {
	recaptured := func(a *App) {
		rows := slices.Clone(a.Accounts)
		rows[0].QuotaGeneration = quotaRecordTime{Time: testNow}
		a.replaceOverviewRows(rows)
	}
	awayAndBack := func(a *App) {
		back := slices.Clone(a.Accounts)
		away := slices.Clone(a.Accounts)
		away[0].Active, away[1].Active = false, true
		a.replaceOverviewRows(away)
		a.replaceOverviewRows(back)
	}
	for _, tc := range []struct {
		name   string
		change func(*App)
		keep   bool
	}{
		{"unchanged refresh", func(a *App) { a.replaceOverviewRows(slices.Clone(a.Accounts)) }, true},
		{"recapture", recaptured, false},
		{"selection away and back", awayAndBack, false},
	} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/saved=%v", tc.name, saved), func(t *testing.T) {
				j := newOrdinaryCodexJourney(t)
				action := "reloginOrdinaryCodexSave"
				if saved {
					j.saveCodex()
					action = "reloginOrdinaryCodexDiscard"
				} else {
					j.reviewCodex(ordinaryCodexPreview())
				}
				tc.change(j.a)
				j.view.Frame()
				main := accountRegistration(j.a.Accounts, "codex", "main")
				mode := j.a.browserReloginApplyMode(main, true)
				if (mode != "") != tc.keep || j.view.HasText(j.a.text(action)) != tc.keep {
					t.Fatal("unexpected binding", mode, j.view.Texts())
				}
				if !tc.keep && saved {
					if j.view.HasText(j.a.text("reloginOrdinaryCodexPrepared")) {
						t.Fatal("a stale approval still showed as saved", j.view.Texts())
					}
					header := ui.NewTester(j.a.browserReloginHeader, 450, 100)
					if header.HasText("codex/main · " + j.a.text("reloginOrdinaryCodexPrepared")) {
						t.Fatal("Management showed a stale approval as saved", header.Texts())
					}
					j.a.runBrowserRelogin(main, browserDiscardOrdinary, browserGlobalScope, false, true)
					if len(j.requests) != 0 {
						t.Fatal("a stale approval started a discard")
					}
				}
			})
		}
	}
}

func TestOrdinaryCodexReviewScope(t *testing.T) {
	a := globalClaudeApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("the scope check invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { fn() }
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared", QuotaGeneration: quotaRecordTime{Time: testNow}},
		{Tool: "codex", Name: "side", GlobalMode: "shared"},
	}
	main := a.Accounts[0]
	if !a.canBrowserRelogin(main) {
		t.Skip("the CLI browser login requires macOS")
	}
	if a.browserReloginScope(main, true) != browserGlobalScope || a.browserReloginScope(main, false) != browserSharedScope ||
		a.browserReloginScope(a.Accounts[1], true) != browserSharedScope {
		t.Fatal("only the Overview panel of the selected global Codex account reviews the ordinary login")
	}
	a.failed = true
	if a.browserReloginScope(main, true) != browserGlobalScope {
		t.Fatal("a failed refresh hid the ordinary login of the selected account")
	}
	a.failed = false
	a.automaticRenewal.report.pendingBrowserAccounts = []string{"main"}
	if a.browserReloginScope(main, true) != browserSharedScope {
		t.Fatal("the ordinary review took over a pending managed approval")
	}
	a.automaticRenewal.report.pendingBrowserAccounts = nil
	a.Accounts[0].GlobalMode, a.Accounts[1].GlobalMode = "isolated", "isolated"
	if a.browserReloginScope(a.Accounts[0], true) != browserSharedScope {
		t.Fatal("an isolated selection reviewed the ordinary login")
	}
}

func TestOrdinaryCodexApprovalDecode(t *testing.T) {
	codex := Account{Tool: "codex", Name: "main"}
	for _, tc := range []struct {
		name, mode, scope string
		reply             runner.ReadResult
		status, prepared  string
	}{
		{"saved", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexSaved, "reloginOrdinaryCodexPrepared", ordinaryCodexPrepared},
		{"saved with an unreadable deadline", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), `"ok"`, `"expires_at":"soon","ok"`, 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"saved for another account", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), `"main"`, `"side"`, 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"saved without a valid ID", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), ordinaryCodexPrepared, "XYZ", 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"saved with ok false", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), `"ok":true`, `"ok":false`, 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"applied is not saved", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), "prepared\"", "applied\"", 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"prepare without a result", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexLost, "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"prepare with a shared-config receipt", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexSaved.Stdout), "global", "shared-config", 1)), "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"prepare after the target changed", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexUnsafe, "reloginBrowserProfileChanged", ""},
		{"prepare for the wrong account", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexReply(10, `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"ownership_mismatch"}`), "reloginBrowserWrongAccount", ""},
		{"managed receipt for a shared-config scope request", browserPrepareOrdinary, browserSharedScope, ordinaryCodexSaved, "reloginOrdinaryCodexPrepareUnconfirmed", ""},
		{"discarded", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexDiscarded, "reloginOrdinaryCodexDiscarded", ""},
		{"discard of a missing approval", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexMissing, "reloginOrdinaryCodexDiscardMissing", ""},
		{"discard of a replaced approval", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexChanged, "reloginOrdinaryCodexDiscardChanged", ""},
		{"discard without a result", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexLost, "reloginOrdinaryCodexDiscardUnknown", ""},
		{"discard while the store is busy", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexBusy, "reloginOrdinaryCodexDiscardBusy", ""},
		{"discard with a shared-config receipt", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexReply(0, strings.Replace(string(ordinaryCodexDiscarded.Stdout), "global", "shared-config", 1)), "reloginOrdinaryCodexDiscardUnknown", ""},
		{"invalid ok token in a missing result", browserDiscardOrdinary, browserGlobalScope, ordinaryCodexReply(7, strings.Replace(string(ordinaryCodexMissing.Stdout), `"ok":false`, `"ok":null`, 1)), "reloginOrdinaryCodexDiscardUnknown", ""},
		{"Claude cannot save an ordinary Codex approval", browserPrepareOrdinary, browserGlobalScope, ordinaryCodexSaved, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := codex
			if strings.HasPrefix(tc.name, "Claude") {
				row = Account{Tool: "claude", Name: "main"}
			}
			got := decodeBrowserRelogin(row, tc.mode, tc.scope, tc.reply, nil)
			if tc.status != "" && got.status != tc.status || tc.status == "" && got.status == "reloginOrdinaryCodexPrepared" || got.preparedID != tc.prepared {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
	// The global preview offers only the separate approval; the managed update
	// stays on shared-config.
	preview := decodeBrowserRelogin(codex, "preview", browserGlobalScope, ordinaryCodexReply(0, ordinaryCodexPreview()), nil)
	if preview.applyMode() != browserPrepareOrdinary {
		t.Fatalf("global preview mode = %q", preview.applyMode())
	}
	withoutReview := strings.Replace(ordinaryCodexPreview(), `,"chrome_review_id":"`+fixtureChromeReview+`"`, "", 1)
	if got := decodeBrowserRelogin(codex, "preview", browserGlobalScope, ordinaryCodexReply(0, withoutReview), nil); got.applyMode() != "" {
		t.Fatalf("a preview without a review offered approval: %+v", got)
	}
	shared := strings.Replace(ordinaryCodexPreview(), "global", "shared-config", 1)
	if got := decodeBrowserRelogin(codex, "preview", browserSharedScope, ordinaryCodexReply(0, shared), nil); got.applyMode() != "apply" {
		t.Fatalf("shared-config preview mode = %q", got.applyMode())
	}
	if got := decodeBrowserRelogin(codex, "preview", browserGlobalScope, ordinaryCodexReply(0, shared), nil); got.applyMode() != "" {
		t.Fatalf("a shared-config preview answered a global review: %+v", got)
	}
}
