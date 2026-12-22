package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// Acceptance rows, verbatim: Code Mode's two caveats are the names of the
// 2026-12-18 approval (docs/ROADMAP.md); the other carried and refused names up
// to cachedGrowthBookFeatures are the examples of the design consultation, and
// claudeInChromeAccepted and one row per later denied word follow the parent's
// reading of decision 1 (no dangerous-mode, billing or data-use consent).
func TestClaudeAcknowledgementName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		carry bool
	}{
		{"codeModeCaveatsAcceptedV1", true},
		{"codeModeAutoModeCaveatAcceptedV1", true},
		{"hasSeenAutoDefaultNotice", true},
		{"fooAcceptedV9", true},
		{"bypassPermissionsModeAccepted", false},
		{"hasAcknowledgedCostThreshold", false},
		{"managedSettingsNoticeSeenOrg", false},
		{"installedPluginsMigrated", false},
		{"hasAvailableSubscription", false},
		{"fable51OrgPickMoveDone", false},
		{"cachedGrowthBookFeatures", false},
		{"claudeInChromeAccepted", false},
		{"hasSeenConsentNotice", false},
		{"trainingNoticeAccepted", false},
		{"uploadAccepted", false},
		{"pricingNoticeSeen", false},
		{"creditsNoticeDismissed", false},
		{"overageNoticeShown", false},
		// The rule's edges: an acronym and Ide are not the denied Id, the word
		// rule ignores case and a plural, onboarding is kae's own record, and a
		// name that is not camelCase ASCII has no shape.
		{"hasIdeOnboardingBeenShown", true},
		{"hasCompletedClaudeInChromeOnboarding", true},
		{"tipDismissedV12", true},
		{"hasSeenUUIDNotice", false},
		{"hasTrustDialogAccepted", false},
		{"dataSharingNoticeAccepted", false},
		{"acceptedPermissionsShown", false},
		{"hasCompletedOnboarding", false},
		{"seen", false},
		{"Accepted", false},
		{"accepted", false},
		{"foo_Accepted", false},
		{"fooAcceptedV", false},
		{"fooAcceptedVx", false},
		{"lastReleaseNotesSeen", true},
	} {
		if got := claudeAcknowledgementName(tc.name); got != tc.carry {
			t.Errorf("claudeAcknowledgementName(%q) = %v, want %v", tc.name, got, tc.carry)
		}
	}
}

// Only a member that is exactly true in the real configuration and absent from
// the private one is a gap; a private value of any kind stays.
func TestClaudeAcknowledgementGaps(t *testing.T) {
	source := `{"codeModeCaveatsAcceptedV1":true,"fooAcceptedV9":true,"hasSeenAutoDefaultNotice":true,
"tipShownV2":"true","barAcceptedV1":false,"codeModeAutoModeCaveatAcceptedV1":true,
"bypassPermissionsModeAccepted":true,"hasCompletedOnboarding":true,"cachedGrowthBookFeatures":{"x":true}}`
	local := `{"fooAcceptedV9":false,"hasSeenAutoDefaultNotice":true}`
	carry, others, err := claudeAcknowledgementGaps([]byte(source), []byte(local))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"codeModeAutoModeCaveatAcceptedV1", "codeModeCaveatsAcceptedV1"}; !slices.Equal(carry, want) {
		t.Fatalf("carry = %q, want %q", carry, want)
	}
	if want := []string{"bypassPermissionsModeAccepted"}; !slices.Equal(others, want) {
		t.Fatalf("others = %q, want %q", others, want)
	}
	updated, err := addClaudeAcknowledgements([]byte(local), carry)
	if err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, string(updated), map[string]string{
		"/codeModeCaveatsAcceptedV1": "true", "/codeModeAutoModeCaveatAcceptedV1": "true",
		"/fooAcceptedV9": "false", "/bypassPermissionsModeAccepted": "",
	})
}

// setRealClaudeConfig sets members of the real home's .claude.json.
func setRealClaudeConfig(t *testing.T, app *App, members map[string]any) {
	t.Helper()
	path := filepath.Join(app.Env.Home, ".claude.json")
	var doc map[string]any
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatal(err)
	}
	for name, value := range members {
		doc[name] = value
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data))
}

// A shared-config launch of another account carries the real home's notice
// acknowledgements into its private configuration, keeps a private value, and
// records none of them as inherited, so a relogin and the next launch's check
// never see them. A launch while another of the account runs is not refused for
// a new acknowledgement and adds it under Claude Code's save lock; while a
// Claude save holds that lock, it warns, adds nothing, leaves the lock alone and
// still launches.
func TestClaudeSharedConfigLaunchCarriesAcknowledgements(t *testing.T) {
	shortClaudeConfigLockWait(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	seedClaude(t, app, mainToken, "main")
	setRealClaudeConfig(t, app, map[string]any{
		"codeModeCaveatsAcceptedV1": true, "codeModeAutoModeCaveatAcceptedV1": true,
		"hasSeenAutoDefaultNotice": true, "fooAcceptedV9": true,
		"bypassPermissionsModeAccepted": true,
	})
	private := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), ".claude.json")
	journal := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), ".kae-inherited-settings.json")
	lockDir := private + claudeConfigLockSuffix
	run := func() (int, string, string) {
		return captureBoth(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
	}
	starts := 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		starts++
		if starts > 1 {
			return constants.ExitOK, nil
		}
		got := readFile(t, private)
		assertClaudeRunFields(t, got, map[string]string{
			"/codeModeCaveatsAcceptedV1": "true", "/codeModeAutoModeCaveatAcceptedV1": "true",
			"/hasSeenAutoDefaultNotice": "true", "/fooAcceptedV9": "true",
			"/bypassPermissionsModeAccepted": "",
		})
		assertNoClaudeRunRecords(t, journal, "codeModeCaveatsAcceptedV1", "codeModeAutoModeCaveatAcceptedV1",
			"hasSeenAutoDefaultNotice", "fooAcceptedV9")

		// Under the shared lease: a new acknowledgement does not refuse the
		// launch and reaches the private configuration.
		setRealClaudeConfig(t, app, map[string]any{"tipDismissedV3": true})
		code, out, stderr := run()
		mustExit(t, constants.ExitOK, code, out)
		if strings.Contains(stderr, "acknowledgement") {
			t.Fatalf("unexpected warning: %s", stderr)
		}
		assertClaudeRunFields(t, readFile(t, private), map[string]string{"/tipDismissedV3": "true"})
		if _, err := os.Lstat(lockDir); !os.IsNotExist(err) {
			t.Fatalf("kae left its save lock behind: %v", err)
		}

		// A Claude save in progress holds the lock: the launch goes on with
		// a warning, adds nothing, and the lock stays Claude's.
		if err := os.Mkdir(lockDir, 0o700); err != nil {
			t.Fatal(err)
		}
		setRealClaudeConfig(t, app, map[string]any{"hasSeenTasksHint": true})
		code, out, stderr = run()
		mustExit(t, constants.ExitOK, code, out)
		if !strings.Contains(stderr, "(notice acknowledgements) to claude/side: Claude's save lock stayed held") {
			t.Fatalf("stderr = %q, want the warning", stderr)
		}
		assertClaudeRunFields(t, readFile(t, private), map[string]string{"/hasSeenTasksHint": ""})
		if info, err := os.Lstat(lockDir); err != nil || !info.IsDir() {
			t.Fatalf("kae removed Claude's save lock: %v", err)
		}
		checks := app.claudeAcknowledgementChecks(ctx, "")
		var warned, listed bool
		for _, check := range checks {
			if check.Code != constants.CheckClaudeAcknowledgement {
				continue
			}
			switch check.Status {
			case constants.StatusWarn:
				warned = strings.Contains(check.Message.Error(), "hasSeenTasksHint")
			case constants.StatusOK:
				listed = strings.Contains(check.Message.Error(), "bypassPermissionsModeAccepted")
			}
		}
		if !warned || !listed {
			t.Fatalf("doctor checks = %+v, want the pending acknowledgement and the uncarried member named", checks)
		}
		if err := os.Remove(lockDir); err != nil {
			t.Fatal(err)
		}
		return constants.ExitOK, nil
	})
	code, out, _ := run()
	mustExit(t, constants.ExitOK, code, out)
	if starts != 3 {
		t.Fatalf("started %d children, want 3", starts)
	}
}

// shortClaudeConfigLockWait keeps a test from waiting out the full wait for
// Claude's save lock.
func shortClaudeConfigLockWait(t *testing.T) {
	t.Helper()
	previous := claudeConfigLockWait
	claudeConfigLockWait = 30 * time.Millisecond
	t.Cleanup(func() { claudeConfigLockWait = previous })
}

// assertNoClaudeRunRecords fails when the inheritance records at path cover any
// of names as a top-level member.
func assertNoClaudeRunRecords(t *testing.T, path string, names ...string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var records map[string][]string
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, found := records["/"+name]; found {
			t.Fatalf("acknowledgement %s recorded as inherited: %s", name, data)
		}
	}
}

// A Claude save that lands between kae's first read and its taking of the save
// lock is kept: kae reads the file again under the lock and adds to that.
func TestClaudeAcknowledgementsRereadUnderLock(t *testing.T) {
	shared := t.TempDir()
	app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
	home := t.TempDir()
	writeFile(t, filepath.Join(shared, ".claude.json"), `{"codeModeCaveatsAcceptedV1":true}`)
	target := filepath.Join(home, ".claude.json")
	writeFile(t, target, `{"theme":"dark"}`)
	previous := claudeConfigLockHeld
	t.Cleanup(func() { claudeConfigLockHeld = previous })
	claudeConfigLockHeld = func(path string) {
		if path != target {
			t.Fatalf("lock taken for %s", path)
		}
		writeFile(t, target, `{"theme":"dark","claudeWrote":true}`)
	}
	if err := app.carryClaudeRunSettings(context.Background(), "main", home); err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, readFile(t, target), map[string]string{
		"/claudeWrote": "true", "/codeModeCaveatsAcceptedV1": "true", "/theme": `"dark"`,
	})
	if _, err := os.Lstat(target + claudeConfigLockSuffix); !os.IsNotExist(err) {
		t.Fatalf("lock left behind: %v", err)
	}
}

// Claude saves without its lock when another holder keeps it too long, so kae asks Git
// for the workspaces before it takes the lock.
func TestClaudeRunSettingsStartNoProcessUnderLock(t *testing.T) {
	shared := t.TempDir()
	app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
	home := t.TempDir()
	workspace := chdirTo(t, t.TempDir())
	writeFile(t, filepath.Join(workspace, ".git"), "gitdir: /fixture/worktree")
	writeFile(t, filepath.Join(shared, ".claude.json"), `{"theme":"dark"}`)
	target := filepath.Join(home, ".claude.json")
	writeFile(t, target, `{}`)
	git := &runnertest.Fake{Code: 1}
	before := ""
	previous := claudeConfigLockHeld
	t.Cleanup(func() { claudeConfigLockHeld = previous })
	claudeConfigLockHeld = func(string) { before, git.Name = git.Name, "" }
	runner.With(git, func() {
		if err := app.carryClaudeRunSettings(t.Context(), "main", home); err != nil {
			t.Fatal(err)
		}
	})
	if before != "git" || git.Name != "" {
		t.Fatalf("ran %q before the lock and %q under it", before, git.Name)
	}
	assertClaudeRunFields(t, readFile(t, target), map[string]string{"/theme": `"dark"`})
}

// kae removes Claude's save lock only while it is the directory kae made: one a
// Claude made after a stale-lock takeover stays.
func TestClaudeAcknowledgementsKeepAnotherHoldersLock(t *testing.T) {
	shared := t.TempDir()
	app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
	home := t.TempDir()
	writeFile(t, filepath.Join(shared, ".claude.json"), `{"codeModeCaveatsAcceptedV1":true}`)
	target := filepath.Join(home, ".claude.json")
	writeFile(t, target, `{}`)
	lockDir := target + claudeConfigLockSuffix
	previous := claudeConfigLockHeld
	t.Cleanup(func() { claudeConfigLockHeld = previous })
	claudeConfigLockHeld = func(string) {
		if err := os.Remove(lockDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(lockDir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.carryClaudeRunSettings(context.Background(), "main", home); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(lockDir); err != nil || !info.IsDir() {
		t.Fatalf("another holder's lock removed: %v", err)
	}
}

// With several accounts, the uncarried names every account lacks share one ok
// line and each account's own names get theirs; one account's names name it.
func TestClaudeAcknowledgementChecksGroupUncarriedNames(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, mainToken, "main")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "main"), "")
	setRealClaudeConfig(t, app, map[string]any{"bypassPermissionsModeAccepted": true, "autoUpdates": true})
	writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), ".claude.json"), `{}`)
	oks := func() []string {
		t.Helper()
		var lines []string
		for _, check := range app.claudeAcknowledgementChecks(ctx, "") {
			if check.Code == constants.CheckClaudeAcknowledgement && check.Status == constants.StatusOK {
				lines = append(lines, check.Message.Error())
			}
		}
		return lines
	}
	if got := oks(); len(got) != 1 || !strings.Contains(got[0], "claude/main") ||
		!strings.Contains(got[0], "autoUpdates") || !strings.Contains(got[0], "bypassPermissionsModeAccepted") {
		t.Fatalf("one account's ok lines = %q", got)
	}

	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	setRealClaudeConfig(t, app, map[string]any{"bypassPermissionsModeAccepted": true, "autoUpdates": true})
	writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("side"), ".claude.json"), `{"autoUpdates":false}`)
	got := oks()
	if len(got) != 2 {
		t.Fatalf("two accounts' ok lines = %q", got)
	}
	common, own := got[0], got[1]
	if strings.Contains(common, "claude/") || !strings.Contains(common, "bypassPermissionsModeAccepted") || strings.Contains(common, "autoUpdates") ||
		!strings.Contains(own, "claude/main") || !strings.Contains(own, "autoUpdates") || strings.Contains(own, "bypassPermissionsModeAccepted") {
		t.Fatalf("two accounts' ok lines = %q; want the shared name once and main's own name on its line", got)
	}
}
