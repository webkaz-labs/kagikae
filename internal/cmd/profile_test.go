package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func reloadConfig(t *testing.T, app *App) *config.Config {
	t.Helper()
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	return cfg
}

func TestProfileSaveFromActive(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captureClaude(t, app, "main", mainToken) // claude=main active
	writeConfigFile(t, app, "version = 1\n# my config\n")

	if _, err := buildProfileSave(ctx, app, commonOpts{Format: formatText}, "dev"); err != nil {
		t.Fatalf("save: %v", err)
	}
	cfg := reloadConfig(t, app)
	if cfg.Profiles["dev"].Accounts["claude"] != "main" {
		t.Fatalf("save did not capture active: %+v", cfg.Profiles["dev"])
	}
}

func TestProfileSaveNoActiveFails(t *testing.T) {
	app := testApp(t, nil)
	writeConfigFile(t, app, "version = 1\n")
	if _, err := buildProfileSave(context.Background(), app, commonOpts{Format: formatText}, "dev"); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("expected exit %d, got %v", constants.ExitNotFound, err)
	}
}

func TestProfileSetRequiresCapturedAccount(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	writeConfigFile(t, app, "version = 1\n")
	// Unknown account is rejected.
	if _, err := buildProfileSet(ctx, app, commonOpts{Format: formatText}, "dev", "claude", "ghost"); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("expected exit %d for unknown account, got %v", constants.ExitNotFound, err)
	}
	// Captured account succeeds and creates the profile.
	captureClaude(t, app, "main", mainToken)
	writeConfigFile(t, app, "version = 1\n")
	if _, err := buildProfileSet(ctx, app, commonOpts{Format: formatText}, "dev", "claude", "main"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if reloadConfig(t, app).Profiles["dev"].Accounts["claude"] != "main" {
		t.Fatal("set did not create the mapping")
	}
}

func TestProfileUnsetDropsMappingAndEmptyProfile(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	writeConfigFile(t, app, "version = 1\n[profiles.dev.accounts]\nclaude = \"main\"\ncodex = \"main\"\n")

	if _, err := buildProfileUnset(ctx, app, commonOpts{Format: formatText}, "dev", "codex"); err != nil {
		t.Fatalf("unset: %v", err)
	}
	cfg := reloadConfig(t, app)
	if _, ok := cfg.Profiles["dev"].Accounts["codex"]; ok {
		t.Fatal("codex mapping not dropped")
	}
	if cfg.Profiles["dev"].Accounts["claude"] != "main" {
		t.Fatal("claude mapping lost")
	}

	// Unsetting the last mapping removes the now-empty profile.
	writeConfigFile(t, app, "version = 1\n[profiles.solo.accounts]\nclaude = \"main\"\n")
	if _, err := buildProfileUnset(ctx, app, commonOpts{Format: formatText}, "solo", "claude"); err != nil {
		t.Fatalf("unset last: %v", err)
	}
	if _, ok := reloadConfig(t, app).Profiles["solo"]; ok {
		t.Fatal("empty profile not removed")
	}
}

func TestProfileUnsetLastMappingOfDefaultClearsDefault(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	// The default profile has a single mapping; unsetting it removes the
	// profile and must clear default_profile, or the reload would reject the
	// dangling reference and leave config.toml invalid.
	writeConfigFile(t, app, "version = 1\ndefault_profile = \"dev\"\n[profiles.dev.accounts]\nclaude = \"main\"\n")
	if _, err := buildProfileUnset(ctx, app, commonOpts{Format: formatText}, "dev", "claude"); err != nil {
		t.Fatalf("unset last of default: %v", err)
	}
	cfg := reloadConfig(t, app)
	if _, ok := cfg.Profiles["dev"]; ok {
		t.Fatal("default profile not removed")
	}
	if cfg.DefaultProfile != "" {
		t.Fatalf("default_profile not cleared: %q", cfg.DefaultProfile)
	}
}

func TestProfileRmGuardsDefault(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	writeConfigFile(t, app, "version = 1\ndefault_profile = \"dev\"\n[profiles.dev.accounts]\nclaude = \"main\"\n")

	// Unknown profile exits not_found.
	if _, err := buildProfileRm(ctx, app, commonOpts{Format: formatText}, "ghost", false); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("expected exit %d, got %v", constants.ExitNotFound, err)
	}
	// Removing the default without --force refuses.
	if _, err := buildProfileRm(ctx, app, commonOpts{Format: formatText}, "dev", false); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("expected exit %d, got %v", constants.ExitUnsafeRefused, err)
	}
	// --force removes it and clears the default.
	if _, err := buildProfileRm(ctx, app, commonOpts{Format: formatText}, "dev", true); err != nil {
		t.Fatalf("rm --force: %v", err)
	}
	cfg := reloadConfig(t, app)
	if _, ok := cfg.Profiles["dev"]; ok {
		t.Fatal("profile not removed")
	}
	if cfg.DefaultProfile != "" {
		t.Fatalf("default not cleared: %q", cfg.DefaultProfile)
	}
}

func TestProfileDefaultSetClearAndUnknown(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	writeConfigFile(t, app, "version = 1\n[profiles.dev.accounts]\nclaude = \"main\"\n")

	// Unknown profile rejected.
	if _, err := buildProfileDefault(ctx, app, commonOpts{Format: formatText}, "ghost", false); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("expected exit %d, got %v", constants.ExitNotFound, err)
	}
	// Set default.
	if _, err := buildProfileDefault(ctx, app, commonOpts{Format: formatText}, "dev", false); err != nil {
		t.Fatalf("default set: %v", err)
	}
	if reloadConfig(t, app).DefaultProfile != "dev" {
		t.Fatal("default not set")
	}
	// Clear default.
	if _, err := buildProfileDefault(ctx, app, commonOpts{Format: formatText}, "", true); err != nil {
		t.Fatalf("default clear: %v", err)
	}
	if reloadConfig(t, app).DefaultProfile != "" {
		t.Fatal("default not cleared")
	}
	// Bare read returns the current value without error.
	report, err := buildProfileDefault(ctx, app, commonOpts{Format: formatText}, "", false)
	if err != nil || report.Action != "default" {
		t.Fatalf("bare default read failed: %v %+v", err, report)
	}
}

func TestProfileUnsetUsesCurrentMappings(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprint(dryRun), func(t *testing.T) {
			app := testApp(t, nil)
			writeConfigFile(t, app, "version = 1\n[profiles.main.accounts]\nclaude = \"main\"\n")
			current := "version = 1\n# preserve this comment\n[profiles.main.accounts]\nclaude = \"main\"\ncodex = \"side\"\n"
			writeFile(t, app.ConfigPath, current)
			if _, err := buildProfileUnset(context.Background(), app, commonOpts{DryRun: dryRun}, "main", "claude"); err != nil {
				t.Fatal(err)
			}
			cfg := reloadConfig(t, app)
			if cfg.Profiles["main"].Accounts["codex"] != "side" {
				t.Fatal("concurrent mapping lost")
			}
			if dryRun {
				if readFile(t, app.ConfigPath) != current {
					t.Fatal("dry-run wrote config")
				}
			} else if _, exists := cfg.Profiles["main"].Accounts["claude"]; exists {
				t.Fatal("requested mapping retained")
			}
			if !strings.Contains(readFile(t, app.ConfigPath), "# preserve this comment") {
				t.Fatal("comment lost")
			}
		})
	}
}

func TestProfileRemoveUsesCurrentDefault(t *testing.T) {
	for _, force := range []bool{false, true} {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("force=%v/dry=%v", force, dryRun), func(t *testing.T) {
				app := testApp(t, nil)
				writeConfigFile(t, app, "version = 1\n[profiles.main.accounts]\nclaude = \"main\"\n")
				current := "version = 1\ndefault_profile = \"main\"\n[profiles.main.accounts]\nclaude = \"main\"\n"
				writeFile(t, app.ConfigPath, current)
				_, err := buildProfileRm(context.Background(), app, commonOpts{DryRun: dryRun}, "main", force)
				if !force {
					if exitOf(err) != constants.ExitUnsafeRefused {
						t.Fatalf("expected refusal: %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if !force || dryRun {
					if readFile(t, app.ConfigPath) != current {
						t.Fatal("refusal/preview wrote config")
					}
				} else {
					cfg := reloadConfig(t, app)
					if cfg.DefaultProfile != "" {
						t.Fatal("dangling default")
					}
					if _, exists := cfg.Profiles["main"]; exists {
						t.Fatal("profile retained")
					}
				}
			})
		}
	}
}

func TestProfileDecisionsRejectConcurrentlyRemovedProfile(t *testing.T) {
	for _, operation := range []string{"unset", "rm", "default"} {
		t.Run(operation, func(t *testing.T) {
			app := testApp(t, nil)
			writeConfigFile(t, app, "version = 1\n[profiles.main.accounts]\nclaude = \"main\"\n")
			current := "version = 1\n# profile removed\n"
			writeFile(t, app.ConfigPath, current)
			var err error
			switch operation {
			case "unset":
				_, err = buildProfileUnset(context.Background(), app, commonOpts{}, "main", "claude")
			case "rm":
				_, err = buildProfileRm(context.Background(), app, commonOpts{}, "main", false)
			case "default":
				_, err = buildProfileDefault(context.Background(), app, commonOpts{}, "main", false)
			}
			if exitOf(err) != constants.ExitNotFound {
				t.Fatalf("expected not found: %v", err)
			}
			if readFile(t, app.ConfigPath) != current {
				t.Fatal("refusal wrote config")
			}
		})
	}
}

// TestProfileEditsNameTheBoundDirectoriesTheyLeave: every profile edit, dry-run
// or not, names the bound directories that record the profile and leaves their
// fragment as it is (docs/CLI.md § kae profile Semantics).
func TestProfileEditsNameTheBoundDirectoriesTheyLeave(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	captureClaude(t, app, "side", sideToken)
	writeConfigFile(t, app, "version = 1\ndefault_profile = \"main\"\n"+
		"[profiles.main.accounts]\nclaude = \"main\"\n[profiles.main.companions.git]\nemail = \"you@example.com\"\n"+
		"[profiles.side.accounts]\nclaude = \"side\"\n")
	dir := pinHere(t, app, modeShared)
	other := pinHere(t, app, modeIsolated)
	fragmentPath := filepath.Join(dir, ".config", "mise", "conf.d", "kagikae.toml")
	fragment := readFile(t, fragmentPath)
	dry := commonOpts{Format: formatJSON, DryRun: true}
	real := commonOpts{Format: formatJSON}
	want := []profileBoundDirectory{{Directory: dir, Mode: modeShared}, {Directory: other, Mode: modeIsolated}}
	slices.SortFunc(want, func(a, b profileBoundDirectory) int { return strings.Compare(a.Directory, b.Directory) })

	for _, tc := range []struct {
		name  string
		build func(commonOpts) (*profileReport, error)
	}{
		{"save", func(o commonOpts) (*profileReport, error) { return buildProfileSave(ctx, app, o, "main") }},
		{"set", func(o commonOpts) (*profileReport, error) {
			return buildProfileSet(ctx, app, o, "main", "claude", "side")
		}},
		{"rm", func(o commonOpts) (*profileReport, error) { return buildProfileRm(ctx, app, o, "main", true) }},
	} {
		report, err := tc.build(dry)
		if err != nil {
			t.Fatalf("%s --dry-run: %v", tc.name, err)
		}
		if !slices.Equal(report.BoundDirectories, want) || report.BoundDirectoriesIncomplete {
			t.Fatalf("%s --dry-run named %v (incomplete %v), want %v", tc.name, report.BoundDirectories, report.BoundDirectoriesIncomplete, want)
		}
		removes := tc.name == "rm"
		if report.ClearedDefault != removes || report.RemovedProfile != removes {
			t.Fatalf("%s --dry-run cleared_default = %v, removed_profile = %v", tc.name, report.ClearedDefault, report.RemovedProfile)
		}
		if wantCompanions := map[bool][]string{true: {"git"}}[removes]; !slices.Equal(report.RemovedCompanions, wantCompanions) {
			t.Fatalf("%s --dry-run removed_companions = %v", tc.name, report.RemovedCompanions)
		}
	}
	// The plain kae pin would re-bind the isolated directory shared.
	if got := (profileBoundDirectory{Directory: other, Mode: modeIsolated}).pinAgain("main"); got != "kae pin -i main" {
		t.Fatalf("re-pin command %q", got)
	}
	if report, err := buildProfileSet(ctx, app, dry, "side", "claude", "side"); err != nil || len(report.BoundDirectories) != 0 {
		t.Fatalf("a profile no directory records named %v (%v)", report, err)
	}

	report, err := buildProfileSet(ctx, app, real, "main", "claude", "side")
	if err != nil || !slices.Equal(report.BoundDirectories, want) {
		t.Fatalf("set named %+v (%v), want %v", report, err, want)
	}
	if got := readFile(t, fragmentPath); got != fragment {
		t.Fatalf("a profile edit rewrote the bound directory's fragment:\n%s\nwas\n%s", got, fragment)
	}
	_, warnings := captureStderr(t, func() int {
		report, err = buildProfileRm(ctx, app, real, "main", true)
		return 0
	})
	if err != nil || !report.ClearedDefault || !slices.Equal(report.BoundDirectories, want) {
		t.Fatalf("rm --force reported %+v (%v)", report, err)
	}
	if !strings.Contains(warnings, "cd "+other+" && kae pin -i <profile>") || !strings.Contains(warnings, "cd "+dir+" && kae pin <profile>") {
		t.Fatalf("rm did not warn per directory with its mode:\n%s", warnings)
	}
	if got := readFile(t, fragmentPath); got != fragment {
		t.Fatal("removing the profile rewrote the bound directory's fragment")
	}

	// A breadcrumb directory without its record makes the index incomplete.
	if err := os.MkdirAll(app.Paths.PinDir("alt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if report, err := buildProfileSet(ctx, app, dry, "side", "claude", "side"); err != nil || !report.BoundDirectoriesIncomplete {
		t.Fatalf("an unreadable breadcrumb left the list complete: %+v (%v)", report, err)
	}
}

// TestProfileUnreadableFragmentMarksTheBindingsIncomplete: a bound directory
// whose fragment cannot be read may record the profile, so the list says so.
func TestProfileUnreadableFragmentMarksTheBindingsIncomplete(t *testing.T) {
	app := overlayTestApp(t)
	writeConfigFile(t, app, "version = 1\n[profiles.main.accounts]\nclaude = \"main\"\n")
	dir := pinHere(t, app, modeShared)
	fragmentPath := filepath.Join(dir, ".config", "mise", "conf.d", "kagikae.toml")
	if err := os.Chmod(fragmentPath, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fragmentPath, 0o600) })
	report, err := buildProfileRm(context.Background(), app, commonOpts{Format: formatJSON, DryRun: true}, "main", false)
	if err != nil || !report.BoundDirectoriesIncomplete || len(report.BoundDirectories) != 0 {
		t.Fatalf("an unreadable fragment: %+v (%v)", report, err)
	}
}

// TestProfileUnsetOfTheLastMappingIsReportedAsARemoval: the profile goes with
// its companion settings, and its bound directories are named as rm names them.
func TestProfileUnsetOfTheLastMappingIsReportedAsARemoval(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	writeConfigFile(t, app, "version = 1\n[profiles.main.accounts]\nclaude = \"main\"\n"+
		"[profiles.main.companions.git]\nemail = \"you@example.com\"\n")
	dir := pinHere(t, app, modeShared)
	report, err := buildProfileUnset(ctx, app, commonOpts{Format: formatJSON, DryRun: true}, "main", "claude")
	if err != nil || !report.RemovedProfile || !slices.Equal(report.RemovedCompanions, []string{"git"}) {
		t.Fatalf("dry-run unset of the last mapping reported %+v (%v)", report, err)
	}
	_, out := captureStdout(t, func() int { printProfileUnset(report); return 0 })
	for _, want := range []string{
		dir + " would stay bound to the removed profile; to re-bind it, run there: kae pin <profile>",
		"its companion settings would be removed too: git",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("dry-run output omits %q:\n%s", want, out)
		}
	}
	_, warnings := captureStderr(t, func() int {
		report, err = buildProfileUnset(ctx, app, commonOpts{Format: formatJSON}, "main", "claude")
		return 0
	})
	if err != nil || !strings.Contains(warnings, "cd "+dir+" && kae pin <profile>") {
		t.Fatalf("unset of the last mapping did not warn for the bound directory (%v):\n%s", err, warnings)
	}
	if _, ok := reloadConfig(t, app).Profiles["main"]; ok {
		t.Fatal("the profile survived")
	}
}

func TestProfileUnsetOfTheDefaultsLastMappingReportsTheClearedDefault(t *testing.T) {
	app := testApp(t, nil)
	writeConfigFile(t, app, "version = 1\ndefault_profile = \"dev\"\n[profiles.dev.accounts]\nclaude = \"main\"\ncodex = \"main\"\n")
	ctx := context.Background()
	if report, err := buildProfileUnset(ctx, app, commonOpts{Format: formatJSON}, "dev", "codex"); err != nil || report.ClearedDefault {
		t.Fatalf("unset of one of two mappings reported %+v (%v)", report, err)
	}
	if report, err := buildProfileUnset(ctx, app, commonOpts{Format: formatJSON}, "dev", "claude"); err != nil || !report.ClearedDefault || !report.RemovedProfile {
		t.Fatalf("unset of the last mapping did not report the removed profile and cleared default: %+v (%v)", report, err)
	}
	if reloadConfig(t, app).DefaultProfile != "" {
		t.Fatal("default_profile survived")
	}
}

func TestProfileListReportsEveryProfileAndTheDefault(t *testing.T) {
	app := testApp(t, nil)
	writeConfigFile(t, app, "version = 1\ndefault_profile = \"side\"\n"+
		"[profiles.side]\nlabel = \"Side\"\n[profiles.side.accounts]\nclaude = \"side\"\n"+
		"[profiles.main.accounts]\nclaude = \"main\"\ncodex = \"main\"\n")
	code, out := captureStdout(t, func() int {
		return cmdProfileList(context.Background(), []string{"--json"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[profileListReport](t, out, "profile_list_report")
	want := profileListReport{SchemaVersion: constants.SchemaVersion, DefaultProfile: "side", Profiles: []profileListItem{
		{Name: "main", Accounts: map[string]string{"claude": "main", "codex": "main"}},
		{Name: "side", Label: "Side", Accounts: map[string]string{"claude": "side"}, Default: true},
	}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v\nwant %+v", report, want)
	}
	code, out = captureStdout(t, func() int {
		return cmdProfileList(context.Background(), []string{"--no-color"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "side (default)") || !strings.Contains(out, "claude=main, codex=main") {
		t.Fatalf("text listing: %s", out)
	}
	if code := cmdProfileList(context.Background(), []string{"--dry-run"}, func(string) *App { return app }); code != constants.ExitUsage {
		t.Fatalf("profile list --dry-run exited %d", code)
	}
}
