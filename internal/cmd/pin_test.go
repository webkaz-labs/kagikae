package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

func overlayTestApp(t *testing.T) *App {
	t.Helper()
	app := testApp(t, nil)
	app.Config.Profiles = map[string]config.Profile{
		"main": {Accounts: map[string]string{
			constants.ToolClaude: "main",
			constants.ToolAgy:    "main",
		}},
	}
	// Shared items must exist in the real home to be linked.
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"theme":"dark"}`)
	if err := os.MkdirAll(filepath.Join(app.Env.Home, ".claude", "skills", "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	return app
}

// A bind that writes the account's credential store stops while a conversation uses
// it, and so does one under the file driver on macOS, where a conversation holds the
// account alone.
func TestPinBusyClaudePreservesLinksAndBinding(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, app *App){
		"no managed login": func(t *testing.T, app *App) { dropClaudeManagedLogins(t, app, "main") },
		"macOS file driver": func(_ *testing.T, app *App) {
			getenv := app.Env.Getenv
			app.Env.GOOS = "darwin"
			app.Env.Getenv = func(key string) string {
				if key == constants.EnvKaeClaudeDriver {
					return constants.DriverValueFile
				}
				return getenv(key)
			}
		},
	} {
		t.Run(name, func(t *testing.T) { testPinBusyClaude(t, prepare) })
	}
}

func testPinBusyClaude(t *testing.T, prepare func(t *testing.T, app *App)) {
	t.Helper()
	app := overlayTestApp(t)
	app.Config.Profiles["side"] = config.Profile{Accounts: map[string]string{"claude": "side"}}
	captureClaude(t, app, "main", mainToken)
	captureClaude(t, app, "side", sideToken)
	chdirTemp(t)
	ctx := t.Context()
	opts := commonOpts{Format: formatJSON}
	code, out := captureStdout(t, func() int { return runPin(ctx, app, opts, "side", modeShared, true) })
	mustExit(t, constants.ExitOK, code, out)
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	fragment := readFile(t, fragmentRelPath)
	link := filepath.Join(app.Paths.SharedDir(paths.PinID(dir), "claude"), "settings.json")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	const oldTarget = "old-settings.json"
	if err := os.Symlink(oldTarget, link); err != nil {
		t.Fatal(err)
	}
	prepare(t, app)
	plan, err := app.planRebind(t.Context(), "claude", "main")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := lock.AcquireShared(app.Paths.LocksDir(), "claude-shared-run-main")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	for _, tc := range []struct {
		name string
		run  func() int
	}{
		{"profile", func() int { return runPin(ctx, app, opts, "main", modeShared, true) }},
		{"rebind", func() int { return runRebind(ctx, app, opts, "claude", "main", true) }},
		{"guarded", func() int {
			return runGuardedRebind(ctx, func() *App { return app }, "claude", "main", plan.Report.ReviewDigest)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureStdout(t, tc.run)
			mustExit(t, constants.ExitLockBusy, code, out)
			if target, err := os.Readlink(link); err != nil || target != oldTarget || readFile(t, fragmentRelPath) != fragment {
				t.Fatalf("refused pin changed its existing binding or link: %q, %v", target, err)
			}
			if tc.name == "guarded" && !strings.Contains(out, `"outcome": "refused"`) {
				t.Fatalf("guarded pin did not report a pre-mutation refusal: %s", out)
			}
		})
	}
}

func TestRemoveLegacyMiseBlockKeepsTheRest(t *testing.T) {
	chdirTemp(t)
	writeFile(t, ".mise.toml",
		"[tasks.custom]\nrun = \"echo hi\"\n"+miseBlockStart+"\n[env]\nKAE_PROFILE = \"main\"\n"+miseBlockEnd+"\ntail = 1\n")
	removed, err := removeLegacyMiseBlock(".mise.toml")
	if err != nil || !removed {
		t.Fatalf("removeLegacyMiseBlock: removed=%v err=%v", removed, err)
	}
	rest := readFile(t, ".mise.toml")
	if strings.Contains(rest, miseBlockStart) || strings.Contains(rest, "KAE_PROFILE") {
		t.Fatalf("block not removed: %s", rest)
	}
	if !strings.Contains(rest, "tasks.custom") || !strings.Contains(rest, "tail = 1") {
		t.Fatalf("must keep everything else: %s", rest)
	}

	// Without a block (or file) it is a no-op, not an error (the fragment is
	// now the primary binding).
	if removed, err := removeLegacyMiseBlock(".mise.toml"); err != nil || removed {
		t.Fatalf("absent block must be a no-op: removed=%v err=%v", removed, err)
	}
	if err := os.Remove(".mise.toml"); err != nil {
		t.Fatal(err)
	}
	if removed, err := removeLegacyMiseBlock(".mise.toml"); err != nil || removed {
		t.Fatalf("missing file must be a no-op: removed=%v err=%v", removed, err)
	}
}

// TestRealToolHomeIgnoresKaeManagedEnv reproduces the v0.5.0 acceptance bug:
// inside a bound directory the isolation env var points into kae's own store,
// and treating it as the real home would create self-referential symlinks
// (ELOOP). realToolHome must ignore a kae-managed isolation env value.
func TestRealToolHomeIgnoresKaeManagedEnv(t *testing.T) {
	app := testApp(t, nil)
	sharedDir := app.Paths.SharedDir("abcdef0123456789", constants.ToolClaude)
	app.Env.Getenv = func(key string) string {
		if key == "CLAUDE_CONFIG_DIR" {
			return sharedDir
		}
		return ""
	}
	if home := app.realToolHome(constants.ToolClaude); home != filepath.Join(app.Env.Home, ".claude") {
		t.Fatalf("kae-managed env dir must be ignored as the real home, got %q", home)
	}

	// A genuinely user-set custom home (outside kae's store) is honored.
	custom := filepath.Join(app.Env.Home, "custom-claude")
	app.Env.Getenv = func(key string) string {
		if key == "CLAUDE_CONFIG_DIR" {
			return custom
		}
		return ""
	}
	if home := app.realToolHome(constants.ToolClaude); home != custom {
		t.Fatalf("user-set custom home must be honored, got %q", home)
	}
}

func TestPreparePinConfigSharesOptInItems(t *testing.T) {
	app := testApp(t, nil)
	app.Config.Tools[constants.ToolClaude] = config.Tool{IsolatedSharedItems: []string{"output-styles"}}
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "output-styles", "x.json"), "{}")
	pinID := "abcdef0123456789"

	captureClaude(t, app, "main", mainToken)
	if _, err := app.preparePinConfig(context.Background(), testBackend(t, app),
		constants.ToolClaude, "main", pinID, false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(app.Paths.IsolatedConfigDir(pinID, constants.ToolClaude, "main"), "output-styles")
	if link, err := os.Readlink(target); err != nil || link != filepath.Join(app.Env.Home, ".claude", "output-styles") {
		t.Fatalf("opt-in shared item not linked: %q %v", link, err)
	}
}

// The isolated bind had no retraction at all: removing an item from
// isolated_shared_items left its link in place, so a directory kept sharing what
// the config no longer said to share. Here the configured list is the statement of
// intent, so dropping an entry from it is what retracts the link — while an entry
// still in the list keeps its link even when the source is missing, because the
// linking loop already treats a missing source as transient.
func TestPreparePinConfigRetractsLinkDroppedFromConfig(t *testing.T) {
	app := testApp(t, nil)
	app.Config.Tools[constants.ToolClaude] = config.Tool{
		IsolatedSharedItems: []string{"output-styles", "agents"},
	}
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "output-styles", "x.json"), "{}")
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "agents", "y.json"), "{}")
	pinID := "abcdef0123456789"
	captureClaude(t, app, "main", mainToken)
	be := testBackend(t, app)

	configDir, err := app.preparePinConfig(context.Background(), be, constants.ToolClaude, "main", pinID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"output-styles", "agents"} {
		if _, err := os.Readlink(filepath.Join(configDir, item)); err != nil {
			t.Fatalf("opt-in item %s not linked: %v", item, err)
		}
	}
	// A private override, which the reconcile must never remove.
	writeFile(t, filepath.Join(configDir, "settings.json"), `{"theme":"dark"}`)

	// The user drops one item and the source of the other disappears.
	app.Config.Tools[constants.ToolClaude] = config.Tool{IsolatedSharedItems: []string{"agents"}}
	if err := os.RemoveAll(filepath.Join(app.Env.Home, ".claude", "agents")); err != nil {
		t.Fatal(err)
	}
	if _, err := app.preparePinConfig(context.Background(), be, constants.ToolClaude, "main", pinID, false); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(filepath.Join(configDir, "output-styles")); !os.IsNotExist(err) {
		t.Fatalf("an item dropped from the config must be retracted, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(configDir, "agents")); err != nil {
		t.Fatalf("an item still configured keeps its link even with the source gone: %v", err)
	}
	if got := readFile(t, filepath.Join(configDir, "settings.json")); got != `{"theme":"dark"}` {
		t.Fatalf("a real file must never be retracted: %q", got)
	}
}

func TestPinAndUnpinUsage(t *testing.T) {
	// Two positionals = re-bind <tool> <account>; an unknown tool is a usage
	// error, validated before any environment access. ("zz" matches no tool
	// prefix, so it stays unknown.)
	if code := cmdPin(context.Background(), []string{"zz", "b"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("pin with an unknown tool must be a usage error, got %d", code)
	}
	// --shared and --isolated are mutually exclusive.
	if code := cmdPin(context.Background(), []string{"-s", "-i"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("pin -s -i must be a usage error, got %d", code)
	}
	// Scope flags cannot be honored on a re-bind (mechanism is the directory's);
	// they are rejected, not silently dropped — checked before any env access.
	if code := cmdPin(context.Background(), []string{"-i", "claude", "main"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("pin -i <tool> <account> must be a usage error, got %d", code)
	}
	if code := cmdUnpin(context.Background(), []string{"x"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("unpin with a positional must be a usage error, got %d", code)
	}
}

func TestUseFlagValidation(t *testing.T) {
	ctx := context.Background()
	// --shared and --isolated are mutually exclusive (checked before env access).
	if code := cmdUse(ctx, []string{"-s", "-i", "main"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("use -s -i must be a usage error, got %d", code)
	}
	// More than two positionals is a usage error (checked before env access).
	// Bare use (zero positionals) is now valid — it folds apply — so it is
	// exercised in usebare_test.go against a temp HOME, not here.
	if code := cmdUse(ctx, []string{"a", "b", "c"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("use with three positionals must be a usage error, got %d", code)
	}
}

func TestRemovedCommandsPointAtReplacements(t *testing.T) {
	// bond/as folded into the pin surface in v0.7.2; the older removals stay.
	// `s` is no longer here — it is the status alias since v0.7.2.
	for _, name := range []string{"bond", "as", "switch", "login", "capture", "current"} {
		if code := root([]string{name}, testNewApp); code != constants.ExitUsage {
			t.Fatalf("removed command %s must exit %d", name, constants.ExitUsage)
		}
	}
}

func TestAddFlagValidation(t *testing.T) {
	ctx := context.Background()
	// One positional (kae add <tool>) is now valid: the account name is
	// auto-detected. No positional and three positionals
	// stay usage errors.
	if code := cmdAdd(ctx, nil, testNewApp); code != constants.ExitUsage {
		t.Fatalf("add with no positional must be a usage error, got %d", code)
	}
	if code := cmdAdd(ctx, []string{"claude", "main", "extra"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("add with three positionals must be a usage error, got %d", code)
	}
	if code := cmdAdd(ctx, []string{"--no-login", "--restore", "claude", "main"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("--no-login with --restore must be a usage error, got %d", code)
	}
	if code := cmdAdd(ctx, []string{"--dry-run", "claude", "main"}, testNewApp); code != constants.ExitUsage {
		t.Fatalf("--dry-run without --no-login must be a usage error, got %d", code)
	}
}
