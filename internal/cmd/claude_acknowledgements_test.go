package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The names of the 2026-12-18 approval (docs/ROADMAP.md) are the acceptance
// rows, verbatim: Code Mode's two caveats, a hasSeen notice and an unknown
// future acknowledgement are carried; consents that stay per account, an
// organization's notice, a migration, a subscription, an organization pick and
// a cache are not.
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
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	seedClaude(t, app, mainToken, "main")
	setRealClaudeConfig(t, app, map[string]any{
		"codeModeCaveatsAcceptedV1": true, "codeModeAutoModeCaveatAcceptedV1": true,
		"hasSeenAutoDefaultNotice": true, "fooAcceptedV9": true,
		"bypassPermissionsModeAccepted": true, "hasAcknowledgedCostThreshold": true,
		"managedSettingsNoticeSeenOrg": true, "installedPluginsMigrated": true,
		"hasAvailableSubscription": true, "fable51OrgPickMoveDone": true,
		"cachedGrowthBookFeatures": map[string]any{"gate": true},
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
			"/bypassPermissionsModeAccepted": "", "/hasAcknowledgedCostThreshold": "",
			"/managedSettingsNoticeSeenOrg": "", "/installedPluginsMigrated": "",
			"/hasAvailableSubscription": "", "/fable51OrgPickMoveDone": "",
			"/cachedGrowthBookFeatures": "",
		})
		if records, _ := os.ReadFile(journal); strings.Contains(string(records), "Accepted") || strings.Contains(string(records), "hasSeen") {
			t.Fatalf("acknowledgements recorded as inherited: %s", records)
		}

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
		if !strings.Contains(stderr, "added none of 1 notice acknowledgements") {
			t.Fatalf("stderr = %q, want the warning", stderr)
		}
		assertClaudeRunFields(t, readFile(t, private), map[string]string{"/hasSeenTasksHint": ""})
		if info, err := os.Lstat(lockDir); err != nil || !info.IsDir() {
			t.Fatalf("kae removed Claude's save lock: %v", err)
		}
		checks := app.claudeAcknowledgementChecks(ctx, "")
		var warned bool
		for _, check := range checks {
			if check.Code == constants.CheckClaudeAcknowledgement && check.Status == constants.StatusWarn {
				warned = strings.Contains(check.Message.Error(), "hasSeenTasksHint")
			}
		}
		if !warned {
			t.Fatalf("doctor checks = %+v, want the pending acknowledgement named", checks)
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
