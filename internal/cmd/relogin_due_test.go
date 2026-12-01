package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

func TestReloginDueReportsSnapshotFreshnessAndScope(t *testing.T) {
	app := overlayTestApp(t)
	now := app.Now().Truncate(time.Millisecond)
	for _, snapshot := range []struct {
		name, token string
		deadline    time.Duration
	}{
		{"main", mainToken, -time.Hour},
		{"side", sideToken, time.Hour},
		{"beta", "long-lived-fixture", 8 * 24 * time.Hour},
	} {
		seedClaudeOAuth(t, app, endOfLifeClaudeCred(now, snapshot.deadline, snapshot.token))
		code, out := captureStdout(t, func() int {
			return runCapture(t.Context(), app, commonOpts{Format: formatText}, "claude", snapshot.name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"claude": "main"},
	})
	t.Chdir(t.TempDir())
	refuseReloginPreviewTestLaunch(t)

	code, out, stderr := captureBoth(t, func() int {
		return runReloginDue(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var report reloginDueReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.SchemaVersion != 1 || len(report.Accounts) != 3 || stderr != "" {
		t.Fatalf("unexpected relogin report: %+v; error: %v", report, err)
	}
	main, side, codex := report.Accounts[0], report.Accounts[1], report.Accounts[2]
	if main.Tool != "claude" || main.Account != "main" || main.Credential != "stale" ||
		main.Scope != "global" || main.ScopeState != "resolved" || main.Occupancy != "unknown" || !main.ReloginBy.Equal(now.Add(-time.Hour)) {
		t.Fatalf("stale global snapshot: %+v", main)
	}
	if side.Account != "side" || side.Credential != "expiring" || side.ScopeState != "absent" || side.Scope != "" ||
		!side.ReloginBy.Equal(now.Add(time.Hour)) {
		t.Fatalf("expiring snapshot without a store: %+v", side)
	}
	if codex.Tool != "codex" || codex.Account != "main" || codex.Credential != "unknown" ||
		!codex.ReloginBy.IsZero() || codex.ScopeState != "absent" {
		t.Fatalf("unknown snapshot: %+v", codex)
	}
	for _, private := range []string{mainToken, sideToken, app.Env.Home, "snapshot_refresh_token"} {
		if strings.Contains(out+stderr, private) {
			t.Fatal("the report leaked credential data or a local path")
		}
	}
}

func TestReloginDueRejectsUnverifiedDirectoryIdentity(t *testing.T) {
	for _, kind := range []string{"name mismatch", "linked metadata", "foreign secret ref"} {
		t.Run(kind, func(t *testing.T) {
			app := overlayTestApp(t)
			const name = "main"
			dir := app.Paths.AccountDir("claude", name)
			acc := account.Account{Tool: "claude", Name: name}
			switch kind {
			case "name mismatch":
				acc.Name = "side"
			case "foreign secret ref":
				acc.Artifacts = map[string]account.Artifact{"oauth": {Present: true, SecretRef: "claude/side/oauth"}}
			}
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			if kind == "linked metadata" {
				meta := filepath.Join(dir, "account.toml")
				other := filepath.Join(t.TempDir(), "linked.toml")
				if err := os.Rename(meta, other); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, meta); err != nil {
					t.Fatal(err)
				}
			}
			code, out, stderr := captureBoth(t, func() int {
				return runReloginDue(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true})
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if strings.Contains(out+stderr, app.Env.Home) || strings.Contains(out, `"accounts"`) {
				t.Fatal("unsafe inventory returned an account report or a private path")
			}
		})
	}
}

func TestReloginDueRequiresDryRunAndNoTargets(t *testing.T) {
	for _, args := range [][]string{
		{"--due", "--json"},
		{"--due", "--dry-run", "--scope", "global", "--json"},
		{"--due", "--dry-run", "--verify-browser", "--json"},
		{"claude", "main", "--due", "--dry-run", "--json"},
	} {
		code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		if !strings.Contains(out, "kae relogin --due --dry-run") {
			t.Fatalf("missing dry-run guidance for %v", args)
		}
	}
}

func TestReloginRejectsFlagsAfterSeparator(t *testing.T) {
	for _, args := range [][]string{
		{"--json", "--", "--due", "--dry-run"},
		{"--json", "--due", "--dry-run", "--", "--scope", "global"},
	} {
		code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		if !strings.Contains(out, "unexpected relogin arguments after --") {
			t.Fatalf("missing separator diagnostic for %v", args)
		}
	}
}

func TestReloginDueTextDistinguishesUnknownUseAndProfileChecks(t *testing.T) {
	l10ntest.UseJapanese(t)
	const alias = "work"
	const directory = "Profile 2"
	report := reloginDueReport{Accounts: []reloginDueRow{
		{
			Tool: "codex", Account: "main", Credential: "unknown", ScopeState: "resolved", Scope: "shared-config",
			Occupancy: "unknown", ChromeProfile: &reloginChromeProfile{Alias: alias, Directory: directory, DirectoryStatus: "directory_missing"},
		},
		{
			Tool: "codex", Account: "side", Credential: "stale", ScopeState: "resolved", Scope: "shared-config",
			Occupancy: "in_use", ChromeProfile: &reloginChromeProfile{Alias: alias, Directory: directory, DirectoryStatus: "unverified"},
		},
		{
			Tool: "claude", Account: "main", Credential: "expiring", ScopeState: "absent",
			ChromeProfile: &reloginChromeProfile{Alias: alias, Directory: directory, DirectoryStatus: "unsupported"},
		},
	}}
	_, out := captureStdout(t, func() int {
		report.print(commonOpts{Format: formatText})
		return constants.ExitOK
	})
	for _, want := range []string{"保存済み認証の期限目安", "使用状況不明", "使用中", "work (Profile 2)", "ディレクトリなし", "ディレクトリ未確認", "ディレクトリの確認は macOS のみ"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q from preview:\n%s", want, out)
		}
	}
}
