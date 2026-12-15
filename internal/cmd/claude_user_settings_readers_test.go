package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// kae uninstall removes the reference kae wrote, and only the entry; a value
// the user wrote is not kae's and is not reported.
func TestUninstallRemovesTheUserSettingsRef(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kaeRef  bool
		planned bool
	}{
		{"a reference kae wrote", true, true},
		{"a value the user wrote", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, path := userSettingsApp(t, "{\n  // keep me\n  \"model\": \"opus\"\n}\n")
			dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
			if tc.kaeRef {
				if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, path, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/own"}}`)
			}
			before := readFile(t, path)
			plan := app.planUninstall(t.Context(), commonOpts{DryRun: true}, nil, filepath.Join(app.Env.Home, "kae"))
			var op *uninstallOperation
			for i := range plan.operations {
				if plan.operations[i].item.Kind == constants.UninstallClaudeSettings {
					op = &plan.operations[i]
				}
			}
			if (op != nil) != tc.planned {
				t.Fatalf("planned = %v, want %v", op != nil, tc.planned)
			}
			if op == nil {
				if readFile(t, path) != before {
					t.Fatal("the preview changed the settings")
				}
				return
			}
			if op.item.Action != constants.UninstallEdit {
				t.Fatalf("action = %s, want edit", op.item.Action)
			}
			if err := app.applyUninstall(*op); err != nil {
				t.Fatal(err)
			}
			got := readFile(t, path)
			if strings.Contains(got, "SECURESTORAGE") || !strings.Contains(got, "// keep me") || !strings.Contains(got, "opus") {
				t.Fatalf("settings after uninstall = %s", got)
			}
		})
	}
}

// kae doctor reports a reference that no longer names the selected
// generation, with the command that points it again.
func TestDoctorReportsAStaleUserSettingsRef(t *testing.T) {
	app, _ := userSettingsApp(t, "{}")
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", first); err != nil {
		t.Fatal(err)
	}
	if checks := app.realHomeRefChecks(t.Context()); len(checks) != 0 {
		t.Fatalf("checks = %+v, want none on the selected generation", checks)
	}
	// The selected generation under another spelling of the data directory.
	alias := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(app.Paths.DataDir, alias); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(app.Paths.DataDir, first)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.writeClaudeUserSettingsRef("main", filepath.Join(alias, rel)); err != nil {
		t.Fatal(err)
	}
	if checks := app.realHomeRefChecks(t.Context()); len(checks) != 0 {
		t.Fatalf("checks = %+v, want none on the selected generation under another spelling", checks)
	}
	seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	checks := app.realHomeRefChecks(t.Context())
	if len(checks) != 1 || checks[0].Code != constants.CheckManagedBinding || !strings.Contains(checks[0].Message.Error(), "kae use claude main") {
		t.Fatalf("checks = %+v", checks)
	}
}

// The statusline of an ordinary Claude that follows kae's reference is the
// global Claude, not a bound directory on a managed login.
func TestStatuslineTakesTheUserSettingsRefAsTheGlobalClaude(t *testing.T) {
	app, _ := userSettingsApp(t, "{}")
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	envOf := func(vars map[string]string) adapter.Env {
		return adapter.Env{Home: app.Env.Home, Getenv: func(key string) string { return vars[key] }}
	}
	credVar := credentialEnvVar(constants.ToolClaude)
	if _, scope := claudeScopedStatuslineAccount(app.Paths, envOf(map[string]string{credVar: dir})); scope != constants.ClaudeLaunchScopeDirectShared {
		t.Fatalf("scope = %s, want the global Claude", scope)
	}
	bound := map[string]string{credVar: dir, isolationEnvVar(constants.ToolClaude): app.Paths.SharedDir("pin-a", "claude")}
	if _, scope := claudeScopedStatuslineAccount(app.Paths, envOf(bound)); scope != constants.ClaudeLaunchScopeManagedLogin {
		t.Fatalf("scope = %s, want a bound directory's managed login", scope)
	}
	// A running Claude keeps the replaced value until its next turn.
	next := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if err := app.writeClaudeUserSettingsRef("main", next); err != nil {
		t.Fatal(err)
	}
	if _, scope := claudeScopedStatuslineAccount(app.Paths, envOf(map[string]string{credVar: dir})); scope != constants.ClaudeLaunchScopeDirectShared {
		t.Fatalf("scope = %s, want the global Claude on the replaced value", scope)
	}
}

// The ordinary Claude's statusline carries the reference in its environment
// while kae use records the shared selection from a shell without it; both are
// the global Claude, so a Claude started after the switch records its usage.
func TestStatuslineRecordsAnOrdinaryClaudeThatFollowsTheUserSettingsRef(t *testing.T) {
	app, _ := userSettingsApp(t, "{}")
	const tool = constants.ToolClaude
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
		t.Fatal(err)
	}
	credVar := credentialEnvVar(tool)
	envOf := func(vars map[string]string) adapter.Env {
		return adapter.Env{Home: app.Env.Home, Getenv: func(key string) string { return vars[key] }}
	}
	record := func(env adapter.Env) time.Time {
		t.Helper()
		app.Env = env
		if err := app.saveActive(map[string]string{tool: "main"}, ""); err != nil {
			t.Fatal(err)
		}
		st, err := app.loadState()
		if err != nil || st.ClaudeSharedSelection == nil {
			t.Fatalf("no shared selection recorded from %v: %v", env, err)
		}
		return st.ClaudeSharedSelection.At
	}
	lookup := func(start time.Time, env adapter.Env) string {
		t.Helper()
		name, reader, _ := claudeDirectStatuslineAccount(t.Context(), app.Paths, env, 42, app.Now().Add(time.Second),
			func(context.Context, int) claudeLaunchTime { return claudeLaunchTime{earliest: start} }, nil)
		defer reader.Release()
		return name
	}
	// The lookup reads the lock file kae creates on its first mutation.
	held, err := lock.Acquire(app.Paths.LocksDir(), tool)
	if err != nil {
		t.Fatal(err)
	}
	held.Release()
	ordinary := envOf(map[string]string{credVar: dir})
	for _, tc := range []struct {
		test     string
		recorder adapter.Env
	}{
		{"recorded from a shell", envOf(nil)},
		{"recorded inside an ordinary Claude", ordinary},
	} {
		t.Run(tc.test, func(t *testing.T) {
			at := record(tc.recorder)
			if got := lookup(at.Add(time.Nanosecond), ordinary); got != "main" {
				t.Fatalf("ordinary Claude started after the switch recorded to %q, want main", got)
			}
			if got := lookup(at.Add(-time.Second), ordinary); got != "" {
				t.Fatalf("Claude started before the switch recorded to %q", got)
			}
			bound := envOf(map[string]string{credVar: dir, isolationEnvVar(tool): app.Paths.SharedDir("pin-a", "claude")})
			if got := lookup(at.Add(time.Nanosecond), bound); got != "" {
				t.Fatalf("a bound directory took the global selection as %q", got)
			}
			other := envOf(map[string]string{credVar: app.Paths.CredStoreDir(tool, "side")})
			if got := lookup(at.Add(time.Nanosecond), other); got != "" {
				t.Fatalf("a credential directory the reference does not name took the global selection as %q", got)
			}
		})
	}
	// A running Claude keeps the replaced reference until its next turn.
	next := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if err := app.writeClaudeUserSettingsRef("main", next); err != nil {
		t.Fatal(err)
	}
	at := record(envOf(nil))
	if got := lookup(at.Add(time.Nanosecond), ordinary); got != "main" {
		t.Fatalf("Claude on the replaced reference recorded to %q, want main", got)
	}
}

// Removing the account the reference names would leave the ordinary Claude on
// a login of a name nobody holds; --force does not bypass that.
func TestAccountRmRefusesTheUserSettingsRefAccount(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captureClaude(t, app, "main", mainToken)
	captureClaude(t, app, "side", sideToken)
	if _, err := app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome, state.ClaudeManagedBinding{Account: "side", LoginDir: "/fixture/store-1"})
	}); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []commonOpts{{Format: formatText, DryRun: true}, {Format: formatText}} {
		if _, err := buildAccountRm(ctx, app, opts, "claude", "side", true); exitOf(err) != constants.ExitUnsafeRefused ||
			!strings.Contains(err.Error(), "switch the global login") {
			t.Fatalf("dry-run=%v: err = %v, want the user settings refusal", opts.DryRun, err)
		}
	}
	if _, err := os.Stat(app.Paths.AccountDir("claude", "side")); err != nil {
		t.Fatalf("refused removal removed the account: %v", err)
	}
}

// Settings kae cannot read name no account: they do not stop a removal with
// the reference refusal.
func TestAccountRmIgnoresUnreadableUserSettings(t *testing.T) {
	app := testApp(t, nil)
	captureClaude(t, app, "side", sideToken)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"env":`)
	_, err := buildAccountRm(context.Background(), app, commonOpts{Format: formatText, DryRun: true}, "claude", "side", true)
	if err != nil {
		t.Fatalf("err = %v; unreadable settings must not refuse the removal", err)
	}
}

// The record of login item revisions holds digests and times only, adds an
// entry only when an item changed, and keeps the latest entries per place.
func TestLoginRevisionLedgerRecordsNoSecret(t *testing.T) {
	app, _ := userSettingsApp(t, "{}")
	dir := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	base := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	revision := func(i int) keychain.LoginItemRevision {
		return keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: base.Add(time.Duration(i) * time.Minute)}
	}
	app.noteClaudeManagedRevision("main", dir, constants.ClaudeRevisionObserverLaunch, revision(0))
	app.noteClaudeManagedRevision("main", dir, constants.ClaudeRevisionObserverWatch, revision(0)) // unchanged: no entry
	for i := 1; i <= claudeLoginRevisionsPerPlace+2; i++ {
		app.noteClaudeManagedRevision("main", dir, constants.ClaudeRevisionObserverLaunch, revision(i))
	}
	path := filepath.Join(app.Paths.DataDir, claudeLoginRevisionsFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("ledger = %v, %v; want a private file", info, err)
	}
	raw := readFile(t, path)
	for _, secret := range []string{dir, app.Env.Home, "Claude Code-credentials", "Claude Code-credentials-"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("ledger names %q: %s", secret, raw)
		}
	}
	var ledger claudeLoginRevisions
	if err := json.Unmarshal([]byte(raw), &ledger); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range ledger.Revisions {
		counts[r.Place]++
		if len(r.Service) != 64 {
			t.Fatalf("service = %q, want a digest", r.Service)
		}
	}
	managed := claudeManagedRevisionPlace("main", dir)
	if counts[managed] != claudeLoginRevisionsPerPlace || len(counts) != 1 {
		t.Fatalf("counts = %v", counts)
	}
	latest := ledger.Revisions[len(ledger.Revisions)-1]
	if latest.Place != managed || !latest.Modified.Equal(revision(claudeLoginRevisionsPerPlace+2).Modified) {
		t.Fatalf("latest managed entry = %+v", latest)
	}
}
