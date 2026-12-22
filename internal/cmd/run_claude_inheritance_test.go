package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestClaudeRunInheritanceKeepsPrivateOverridesAndRetractsRevokedValues(t *testing.T) {
	ctx := context.Background()
	shared := t.TempDir()
	app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
	home := t.TempDir()
	cwd := chdirTo(t, filepath.Join(t.TempDir(), "workspace~name"))
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(shared, ".claude.json")
	target := filepath.Join(home, ".claude.json")
	const initialLocal = `{
  "oauthAccount": { "accountUuid": "side" },
  "localCache": { "keep": true },
  "theme": "light",
  "mcpServers": {"local": {"command":"local-override"}}
}
`
	writeFile(t, target, initialLocal)
	sharedConfig := `{
  "oauthAccount": {"accountUuid":"main"},
  "hasCompletedOnboarding":true,
  "lastOnboardingVersion":"2.1.329",
  "hasAcceptedEula":true,
  "theme":"dark",
  "projects": {` + mustClaudeRunJSON(t, cwd) + `: {
    "hasTrustDialogAccepted":true,
    "allowedTools":["never"],
    "disabledMcpServers":["blocked"],
    "mcpServers":{"project-only":{"command":"never"}}
  }, "/unrelated":{"hasTrustDialogAccepted":true}},
  "mcpServers":{"local":{"command":"shared"},"user~server":{"command":"fixture"},"blocked":{"command":"never"}}
}
`
	writeFile(t, source, sharedConfig)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, target)
	for _, preserved := range []string{
		`"oauthAccount": { "accountUuid": "side" }`,
		`"localCache": { "keep": true }`,
	} {
		if !strings.Contains(got, preserved) {
			t.Errorf("private value changed: %s", preserved)
		}
	}
	trustPath := "/projects/" + claudeRunPointerEscape.Replace(cwd) + "/hasTrustDialogAccepted"
	assertClaudeRunFields(t, got, map[string]string{
		trustPath:                 "true",
		"/hasCompletedOnboarding": "true", "/lastOnboardingVersion": `"2.1.329"`,
		"/theme": `"light"`, "/mcpServers/local/command": `"local-override"`,
		"/mcpServers/user~0server/command": `"fixture"`,
		"/projects/~1unrelated":            "", "/hasAcceptedEula": "", "/mcpServers/project-only": "",
	})
	for _, forbidden := range []string{"allowedTools", "never", "main"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("copied unrelated shared data: %s", forbidden)
		}
	}
	if err := verifyClaudeRunTrust(ctx, home); err != nil {
		t.Fatalf("verify prior acceptance: %v", err)
	}
	if got := readFile(t, source); got != sharedConfig {
		t.Fatal("shared configuration changed")
	}
	for _, name := range []string{".claude.json", ".kae-inherited-settings.json"} {
		info, err := os.Stat(filepath.Join(home, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("private file %s has unexpected permissions: %v, %v", name, info, err)
		}
	}
	if journal := readFile(t, filepath.Join(home, ".kae-inherited-settings.json")); strings.Contains(journal, "fixture") {
		t.Fatal("inheritance metadata contains an MCP definition")
	}

	writeFile(t, source, `{"hasCompletedOnboarding":true,"projects":{`+mustClaudeRunJSON(t, cwd)+
		`:{"disabledMcpServers":["user~server"]}},"mcpServers":{"user~server":{"command":"fixture"}}}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, readFile(t, target), map[string]string{
		trustPath: "", "/mcpServers/user~0server": "", "/mcpServers/local/command": `"local-override"`,
	})
	assertClaudeRunRefusal(t, verifyClaudeRunTrust(ctx, home), constants.RunWorkspaceUntrusted)
}

func TestClaudeRunInheritanceRecognizesOnlyAffirmativeWorkspaceRecords(t *testing.T) {
	ctx := context.Background()
	app := testApp(t, nil)
	chdirTo(t, t.TempDir())
	workspace := claudeRunWorkspaces(ctx)[0]
	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "false", value: "false"},
		{name: "truthy string", value: `"true"`},
		{name: "truthy number", value: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			source := filepath.Join(app.Env.Home, ".claude.json")
			writeFile(t, source, `{"hasCompletedOnboarding":true,"projects":{`+
				mustClaudeRunJSON(t, workspace)+`:{"hasTrustDialogAccepted":`+tc.value+`}}}`)
			if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
				t.Fatal(err)
			}
			if err := verifyClaudeRunTrust(ctx, home); err == nil {
				t.Fatal("accepted non-affirmative trust")
			}
		})
	}
}

func TestClaudeRunKeepsPreviouslyInheritedWorkspaceTrust(t *testing.T) {
	ctx := t.Context()
	app := testApp(t, nil)
	first := chdirTo(t, t.TempDir())
	second := chdirTo(t, t.TempDir())
	first, err := filepath.EvalSymlinks(first)
	if err != nil {
		t.Fatal(err)
	}
	second, err = filepath.EvalSymlinks(second)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	source := filepath.Join(app.Env.Home, ".claude.json")
	accepted := func(dir string) string {
		return mustClaudeRunJSON(t, dir) + `:{"hasTrustDialogAccepted":true}`
	}
	writeFile(t, source, `{"projects":{`+accepted(first)+","+accepted(second)+`}}`)
	for _, dir := range []string{first, second} {
		chdirTo(t, dir)
		if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
			t.Fatal(err)
		}
	}
	chdirTo(t, first)
	if err := app.carryClaudeRunSettings(ctx, "main", home); err != nil {
		t.Fatalf("both previously prepared workspaces should be reusable: %v", err)
	}
	writeFile(t, source, `{"projects":{`+accepted(first)+`}}`)
	if err := app.carryClaudeRunSettings(ctx, "main", home); exitOf(err) != constants.ExitLockBusy {
		t.Fatalf("revoked trust should require exclusive preparation, got %v", err)
	}
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, readFile(t, filepath.Join(home, ".claude.json")), map[string]string{
		claudeRunTrustPointer(first): "true", claudeRunTrustPointer(second): "",
	})
}

func TestClaudeRunInheritanceRefusesLinksAndRedactsMalformedSource(t *testing.T) {
	ctx := context.Background()
	app := testApp(t, nil)
	source := filepath.Join(app.Env.Home, ".claude.json")
	home := t.TempDir()
	target := filepath.Join(home, ".claude.json")
	writeFile(t, source, `{"mcpServers": SENSITIVE}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err == nil || strings.Contains(err.Error(), "SENSITIVE") {
		t.Fatalf("malformed source error: %v", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("malformed source created destination: %v", err)
	}
	const valid = `{"theme":"auto"}`
	writeFile(t, source, valid)
	if err := os.Symlink(source, target); err != nil {
		t.Fatal(err)
	}
	if err := app.inheritClaudeRunSettings(ctx, home); err == nil {
		t.Fatal("accepted symlink destination")
	}
	if got := readFile(t, source); got != valid {
		t.Fatal("shared configuration changed")
	}
}

func TestClaudeRunWorkspacesIncludesVerifiedPrimaryCheckout(t *testing.T) {
	ctx := context.Background()
	fixture := t.TempDir()
	root := chdirTo(t, filepath.Join(fixture, "primary"))
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")
	linked := filepath.Join(fixture, "linked")
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=fixture", "-c", "user.email=you@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "fixture"},
		{"worktree", "add", "--detach", "-q", linked},
	} {
		out, stderr, code := runner.Run(ctx, runner.Command(callerDir(), "git", args...))
		if code != 0 {
			t.Fatalf("git %v failed (%d): %s %s", args, code, out, stderr)
		}
	}
	chdirTo(t, filepath.Join(linked, "subdirectory"))
	app := testApp(t, nil)
	source := filepath.Join(app.Env.Home, ".claude.json")
	home := t.TempDir()
	writeFile(t, source, `{"hasCompletedOnboarding":true,"projects":{`+
		mustClaudeRunJSON(t, root)+`:{"hasTrustDialogAccepted":true}}}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, readFile(t, filepath.Join(home, ".claude.json")), map[string]string{
		"/projects/" + claudeRunPointerEscape.Replace(root) + "/hasTrustDialogAccepted": "true",
		"/projects/" + claudeRunPointerEscape.Replace(linked):                           "",
	})
	if err := verifyClaudeRunTrust(ctx, home); err != nil {
		t.Fatalf("verified primary record was not recognized: %v", err)
	}
}

func TestClaudeRunInheritanceRetriesInterruptedUpdates(t *testing.T) {
	ctx := context.Background()
	app := testApp(t, nil)
	source := filepath.Join(app.Env.Home, ".claude.json")
	home := t.TempDir()
	target := filepath.Join(home, ".claude.json")
	writeFile(t, source, `{"theme":"light"}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		failSync int
		theme    string
		before   string
	}{
		{failSync: 2, theme: "dark", before: "light"},
		{failSync: 3, theme: "auto", before: "auto"},
	} {
		writeFile(t, source, `{"theme":"`+tc.theme+`"}`)
		originalSync := patch.SyncFile
		calls := 0
		patch.SyncFile = func(f *os.File) error {
			calls++
			if calls == tc.failSync {
				return errors.New("simulated interruption")
			}
			return originalSync(f)
		}
		err := app.inheritClaudeRunSettings(ctx, home)
		patch.SyncFile = originalSync
		if err == nil || !strings.Contains(err.Error(), "simulated interruption") {
			t.Fatalf("staging retry fixture: %v", err)
		}
		assertClaudeRunFields(t, readFile(t, target), map[string]string{"/theme": mustClaudeRunJSON(t, tc.before)})
		if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
			t.Fatal(err)
		}
		assertClaudeRunFields(t, readFile(t, target), map[string]string{"/theme": mustClaudeRunJSON(t, tc.theme)})
	}
}

func TestClaudeRunWorkspaceDoesNotUseTrustAboveNestedGitMarker(t *testing.T) {
	ctx := context.Background()
	app := testApp(t, nil)
	outer := chdirTo(t, t.TempDir())
	outer, err := filepath.EvalSymlinks(outer)
	if err != nil {
		t.Fatal(err)
	}
	mkdirs(t, filepath.Join(outer, ".git"), filepath.Join(outer, "nested", ".git"))
	chdirTo(t, filepath.Join(outer, "nested", "sub"))
	home := t.TempDir()
	source := filepath.Join(app.Env.Home, ".claude.json")
	writeFile(t, source, `{"hasCompletedOnboarding":true,"projects":{`+
		mustClaudeRunJSON(t, outer)+`:{"hasTrustDialogAccepted":true}}}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	if err := verifyClaudeRunTrust(ctx, home); err == nil {
		t.Fatal("accepted trust above the current workspace boundary")
	}
}

func TestClaudeRunTrustRequiresCompletedOnboarding(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	assertClaudeRunRefusal(t, verifyClaudeRunTrust(ctx, home), constants.RunSetupRequired)
}

func assertClaudeRunRefusal(t *testing.T, err error, want string) {
	t.Helper()
	var refusal *cmdError
	if !errors.As(err, &refusal) || refusal.reason != want || refusal.exit != constants.ExitUnsafeRefused {
		t.Fatalf("Claude preflight = %v, want unsafe refusal with reason %s", err, want)
	}
}

func assertClaudeRunFields(t *testing.T, doc string, fields map[string]string) {
	t.Helper()
	for pointer, want := range fields {
		got, exists, err := patch.GetPointer([]byte(doc), pointer)
		if err != nil || exists != (want != "") || string(got) != want {
			t.Errorf("%s = %s (exists=%v, err=%v), want %s", pointer, got, exists, err, want)
		}
	}
}

func mustClaudeRunJSON(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Account-move approvals of the real home reach a shared-config run member by
// member; the run's own approvals stay, and a reading in an unknown form
// (a false member) is not inherited at all.
func TestClaudeRunInheritsAccountMoveApprovals(t *testing.T) {
	ctx := context.Background()
	shared := t.TempDir()
	app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
	home := t.TempDir()
	chdirTo(t, filepath.Join(t.TempDir(), "workspace"))
	const (
		main  = "11111111-1111-4111-8111-111111111111:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		main2 = "22222222-2222-4222-8222-222222222222:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		side  = "33333333-3333-4333-8333-333333333333:bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	)
	shared2main := "login:" + main2 + ">login:" + main
	main2shared := "login:" + main + ">login:" + main2
	local2side := "login:" + main + ">login:" + side
	source := filepath.Join(shared, ".claude.json")
	target := filepath.Join(home, ".claude.json")
	writeFile(t, target, `{"approvedAccountMoves":{"`+local2side+`":true}}`)
	writeFile(t, source, `{"approvedAccountMoves":{"`+main2shared+`":true,"`+shared2main+`":true}}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	pointer := func(key string) string { return "/approvedAccountMoves/" + key }
	assertClaudeRunFields(t, readFile(t, target), map[string]string{
		pointer(main2shared): "true", pointer(shared2main): "true", pointer(local2side): "true",
	})

	writeFile(t, source, `{"approvedAccountMoves":{"`+main2shared+`":false}}`)
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		t.Fatal(err)
	}
	assertClaudeRunFields(t, readFile(t, target), map[string]string{
		pointer(main2shared): "", pointer(shared2main): "", pointer(local2side): "true",
	})
}

// A private configuration whose approvals are not in the observed form gets
// none inherited, keeps its own value and its records, and still launches; one
// without the member gets it created.
func TestClaudeRunInheritanceLeavesUnknownPrivateApprovals(t *testing.T) {
	const key = "login:11111111-1111-4111-8111-111111111111:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" +
		">login:22222222-2222-4222-8222-222222222222:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	for _, tc := range []struct{ name, local, want string }{
		{"a false member", `{"approvedAccountMoves":{"` + key + `":false}}`, "false"},
		{"an array", `{"approvedAccountMoves":[]}`, ""},
		{"no member", `{}`, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shared := t.TempDir()
			app := testApp(t, map[string]string{"CLAUDE_CONFIG_DIR": shared})
			home := t.TempDir()
			chdirTo(t, filepath.Join(t.TempDir(), "workspace"))
			target := filepath.Join(home, ".claude.json")
			writeFile(t, target, tc.local)
			writeFile(t, filepath.Join(shared, ".claude.json"), `{"theme":"dark","approvedAccountMoves":{"`+key+`":true}}`)
			if err := app.inheritClaudeRunSettings(context.Background(), home); err != nil {
				t.Fatal(err)
			}
			got := readFile(t, target)
			assertClaudeRunFields(t, got, map[string]string{"/theme": `"dark"`, "/approvedAccountMoves/" + key: tc.want})
			if tc.name == "an array" && !strings.Contains(got, `"approvedAccountMoves":[]`) {
				t.Errorf("the private value changed: %s", got)
			}
		})
	}
}

func TestClaudeRunInheritancePointerAcceptsOnlyAccountMoveKeys(t *testing.T) {
	const key = "login:11111111-1111-4111-8111-111111111111:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" +
		">login:22222222-2222-4222-8222-222222222222:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	for pointer, want := range map[string]bool{
		"/approvedAccountMoves/" + key:          true,
		"/approvedAccountMoves":                 false,
		"/approvedAccountMoves/login:x>login:y": false,
		"/approvedAccountMoves/" + key + "/x":   false,
	} {
		if got := isClaudeRunInheritancePointer(pointer); got != want {
			t.Errorf("isClaudeRunInheritancePointer(%q) = %v, want %v", pointer, got, want)
		}
	}
}

// Every setting of doc that kae inherits or carries has a name in claudeRunKindNames: a
// message leaves out a kind without one. Add a setting that kae starts to inherit to doc.
func TestClaudeRunSettingKindsNameEverySetting(t *testing.T) {
	const doc = `{"theme":"dark","hasCompletedOnboarding":true,"lastOnboardingVersion":"2.1.0","mcpServers":{"mcp-one":{"command":"one"}},
		"projects":{"/work":{"hasTrustDialogAccepted":true,"disabledMcpServers":["mcp-two"]}},
		"approvedAccountMoves":{"login:11111111-1111-4111-8111-111111111111:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa>login:22222222-2222-4222-8222-222222222222:aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa":true}}`
	pointers := claudeRunSettings([]byte(doc), []string{"/work"}, nil)
	carried, err := claudeRunCarrySettings([]byte(doc), nil)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(pointers, carried.own)
	for pointer := range pointers {
		if claudeRunSettingKinds([]string{pointer}, 0).Empty() {
			t.Errorf("%s has no name", pointer)
		}
	}
	if len(pointers) != len(claudeRunKindNames) {
		t.Errorf("the document holds %d settings for %d names; give it one of each", len(pointers), len(claudeRunKindNames))
	}
}

// A launch beside another running Claude of the account applies what the real home
// gained or changed since, and is refused only for a setting it withdrew
// (docs/ADAPTERS.md § Claude shared-config launch).
func TestClaudeSharedConfigLaunchUpdatesSettingsBesideARunningClaude(t *testing.T) {
	server := func(command string) map[string]any { return map[string]any{"command": command} }
	trusted := func(workspace string, project map[string]any) map[string]any {
		project["hasTrustDialogAccepted"] = true
		return map[string]any{workspace: project}
	}
	for _, tc := range []struct {
		name     string
		untrust  bool // the workspace has no trust when the first Claude starts
		change   func(app *App, workspace string) map[string]any
		lockHeld bool
		noPrompt bool
		exit     int
		stderr   string // what stderr must name; empty for no warning about settings
		fields   func(workspace string) map[string]string
	}{
		{
			name:   "theme changed",
			change: func(*App, string) map[string]any { return map[string]any{"theme": "light"} },
			fields: func(string) map[string]string { return map[string]string{"/theme": `"light"`} },
		},
		{
			name: "MCP server added",
			change: func(*App, string) map[string]any {
				return map[string]any{"mcpServers": map[string]any{"mcp-one": server("one"), "mcp-two": server("two")}}
			},
			fields: func(string) map[string]string { return map[string]string{"/mcpServers/mcp-two/command": `"two"`} },
		},
		{
			name: "workspace trust added", untrust: true, noPrompt: true,
			change: func(_ *App, workspace string) map[string]any {
				return map[string]any{"projects": trusted(workspace, map[string]any{})}
			},
			fields: func(workspace string) map[string]string {
				return map[string]string{claudeRunTrustPointer(workspace): "true"}
			},
		},
		{
			name: "MCP server removed", exit: constants.ExitLockBusy, stderr: "settings removed or turned off in your ordinary Claude (MCP servers)",
			change: func(*App, string) map[string]any {
				return map[string]any{"mcpServers": map[string]any{}, "theme": "light"}
			},
			fields: func(string) map[string]string {
				return map[string]string{"/mcpServers/mcp-one/command": `"one"`, "/theme": `"dark"`}
			},
		},
		{
			name: "MCP server disabled", exit: constants.ExitLockBusy, stderr: "settings removed or turned off in your ordinary Claude (MCP servers)",
			change: func(_ *App, workspace string) map[string]any {
				return map[string]any{"projects": trusted(workspace, map[string]any{"disabledMcpServers": []string{"mcp-one"}})}
			},
			fields: func(string) map[string]string { return map[string]string{"/mcpServers/mcp-one/command": `"one"`} },
		},
		{
			name: "save lock held", lockHeld: true, stderr: "(theme, MCP servers (2), notice acknowledgements) to claude/side: Claude's save lock stayed held",
			change: func(*App, string) map[string]any {
				return map[string]any{"theme": "light", "tipDismissedV3": true, "mcpServers": map[string]any{"mcp-one": server("uno"), "mcp-two": server("two")}}
			},
			fields: func(string) map[string]string {
				return map[string]string{"/theme": `"dark"`, "/mcpServers/mcp-two": ""}
			},
		},
		{
			name: "untrusted with --no-prompt", untrust: true, noPrompt: true, exit: constants.ExitUnsafeRefused,
			change: func(*App, string) map[string]any { return map[string]any{"theme": "light"} },
			fields: func(workspace string) map[string]string {
				return map[string]string{"/theme": `"light"`, claudeRunTrustPointer(workspace): ""}
			},
		},
		{
			name: "shared item the directory lacks",
			change: func(app *App, _ string) map[string]any {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", "rules", "style.md"), "rule")
				writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
				return nil
			},
		},
		{
			name: "shared item withdrawn", exit: constants.ExitLockBusy, stderr: "links to Claude's shared items (CLAUDE.md)",
			change: func(app *App, _ string) map[string]any {
				if err := os.Remove(filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
					t.Fatal(err)
				}
				return nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortClaudeConfigLockWait(t)
			ctx, opts := t.Context(), commonOpts{Format: formatText}
			app := claudeSharedConfigRunApp(t)
			chdirTo(t, t.TempDir())
			workspace := claudeRunWorkspaces(ctx)[0]
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "CLAUDE.md"), "shared")
			setRealClaudeConfig(t, app, map[string]any{
				"hasCompletedOnboarding": true, "theme": "dark", "mcpServers": map[string]any{"mcp-one": server("one")},
			})
			if !tc.untrust {
				setRealClaudeConfig(t, app, map[string]any{"projects": trusted(workspace, map[string]any{})})
			}
			home := app.Paths.ClaudeSharedRunDir("side")
			private := filepath.Join(home, claudeRunConfigName)
			starts := 0
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				if starts++; starts > 1 {
					return constants.ExitOK, nil
				}
				if members := tc.change(app, workspace); members != nil {
					setRealClaudeConfig(t, app, members)
				}
				if tc.lockHeld {
					if err := os.Mkdir(private+claudeConfigLockSuffix, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				second := opts
				second.RunNoPrompt = tc.noPrompt
				code, out, stderr := captureBoth(t, func() int {
					return runRun(ctx, app, second, runModeDefault, "claude", "side", nil)
				})
				mustExit(t, tc.exit, code, out+stderr)
				if !strings.Contains(stderr, tc.stderr) || strings.Count(stderr, "warning") > 1 || tc.exit == constants.ExitOK && (tc.stderr == "") != (stderr == "") {
					t.Errorf("stderr = %q, want it to name %q", stderr, tc.stderr)
				}
				for _, secret := range []string{"mcp-one", "mcp-two", workspace} {
					if strings.Contains(stderr, secret) {
						t.Errorf("stderr names %s: %s", secret, stderr)
					}
				}
				if tc.fields != nil {
					assertClaudeRunFields(t, readFile(t, private), tc.fields(workspace))
				}
				return constants.ExitOK, nil
			})
			code, out, _ := captureBoth(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
			mustExit(t, constants.ExitOK, code, out)
			wantStarts := 2
			if tc.exit != constants.ExitOK {
				wantStarts = 1
			}
			if starts != wantStarts {
				t.Errorf("started %d children, want %d", starts, wantStarts)
			}
			if tc.name == "shared item the directory lacks" {
				for _, name := range []string{"rules", "settings.json"} {
					shared, err := filepath.EvalSymlinks(filepath.Join(app.Env.Home, ".claude", name))
					if err != nil {
						t.Fatal(err)
					}
					if target, err := os.Readlink(filepath.Join(home, name)); err != nil || target != shared {
						t.Errorf("link %s = %q, %v", name, target, err)
					}
				}
			}
		})
	}
}

// claudeSharedConfigRunApp is an App whose saved claude/side can run in the shared-config
// mode, with no user settings.
func claudeSharedConfigRunApp(t *testing.T) *App {
	t.Helper()
	app := testApp(t, nil)
	seedClaude(t, app, sideToken, "side")
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), claudeOAuthPayload(sideToken, app.Now().Add(12*time.Hour)))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, "claude", "side"), "")
	seedClaude(t, app, mainToken, "main")
	if err := os.Remove(filepath.Join(app.Env.Home, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	return app
}

// An MCP server one workspace turns off stays out of the configuration a running Claude
// uses there, whichever workspace the later launches start from, and stops none of them.
func TestClaudeSharedConfigLaunchLeavesOutAServerAnotherWorkspaceTurnsOff(t *testing.T) {
	app := claudeSharedConfigRunApp(t)
	first, other := t.TempDir(), t.TempDir()
	chdirTo(t, first)
	setRealClaudeConfig(t, app, map[string]any{
		"theme": "dark", "mcpServers": map[string]any{"mcp-one": map[string]any{"command": "one"}},
		"projects": map[string]any{claudeRunWorkspaces(t.Context())[0]: map[string]any{"disabledMcpServers": []string{"mcp-one"}}},
	})
	private := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), claudeRunConfigName)
	launch := func(workspace, warning string) {
		t.Helper()
		chdirTo(t, workspace)
		code, out, stderr := captureBoth(t, func() int {
			return runRun(t.Context(), app, commonOpts{Format: formatText}, runModeDefault, "claude", "side", nil)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if (warning == "") != (stderr == "") || !strings.Contains(stderr, warning) || strings.Contains(stderr, "mcp-one") || strings.Contains(stderr, first) {
			t.Errorf("stderr = %q, want %q", stderr, warning)
		}
		assertClaudeRunFields(t, readFile(t, private), map[string]string{"/theme": `"dark"`, "/mcpServers/mcp-one": ""})
	}
	starts := 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		if starts++; starts == 1 {
			launch(other, "turns off in another workspace (MCP servers) to claude/side")
			launch(first, "")
		}
		return constants.ExitOK, nil
	})
	launch(first, "")
	if starts != 3 {
		t.Errorf("started %d children, want 3", starts)
	}
}

// A failed write names the system's reason and no path.
func TestClaudeSharedConfigLaunchNamesWhyItCouldNotWrite(t *testing.T) {
	app := testApp(t, nil)
	writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"theme":"dark","tipDismissedV3":true}`)
	home := filepath.Join(t.TempDir(), "missing")
	_, stderr := captureStderr(t, func() int {
		if err := app.carryClaudeRunSettings(t.Context(), "side", home); err != nil {
			t.Error(err)
		}
		return constants.ExitOK
	})
	const want = "(theme, notice acknowledgements) to claude/side: no such file or directory; "
	if !strings.Contains(stderr, want) || strings.Count(stderr, "warning") != 1 || strings.Contains(stderr, home) {
		t.Errorf("stderr = %q, want one warning with %q", stderr, want)
	}
}

// When only the closing record of a launch fails, the settings are in place, so it does
// not warn; the next launch beside a running Claude closes the record, and a trust
// removed after that stays removed.
func TestClaudeSharedConfigLaunchClosesARecordAnEarlierOneLeftOpen(t *testing.T) {
	app := testApp(t, nil)
	chdirTo(t, t.TempDir())
	workspace := claudeRunWorkspaces(t.Context())[0]
	trust := claudeRunTrustPointer(workspace)
	writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"projects":{`+mustClaudeRunJSON(t, workspace)+`:{"hasTrustDialogAccepted":true}}}`)
	home := t.TempDir()
	private := filepath.Join(home, claudeRunConfigName)
	launch := func() {
		t.Helper()
		_, stderr := captureStderr(t, func() int {
			if err := app.carryClaudeRunSettings(t.Context(), "side", home); err != nil {
				t.Error(err)
			}
			return constants.ExitOK
		})
		if stderr != "" {
			t.Errorf("stderr = %q, want none", stderr)
		}
	}
	record, writes := writeClaudeRunInheritance, 0
	t.Cleanup(func() { writeClaudeRunInheritance = record })
	writeClaudeRunInheritance = func(path string, previous, next claudeRunInheritance) error {
		if writes++; writes == 2 {
			return os.ErrPermission
		}
		return record(path, previous, next)
	}
	launch()
	assertClaudeRunFields(t, readFile(t, private), map[string]string{trust: "true"})
	launch()
	if writes != 3 {
		t.Errorf("record writes = %d, want the closing one tried again", writes)
	}
	writeFile(t, private, "{}")
	launch()
	assertClaudeRunFields(t, readFile(t, private), map[string]string{trust: ""})
}

// A value set again or replaced in the private configuration and then removed there does
// not come back beside a running Claude.
func TestClaudeSharedConfigLaunchKeepsALaterRemoval(t *testing.T) {
	app := testApp(t, nil)
	chdirTo(t, t.TempDir())
	workspace := claudeRunWorkspaces(t.Context())[0]
	trusted := `{"projects":{` + mustClaudeRunJSON(t, workspace) + `:{"hasTrustDialogAccepted":true}}}`
	for _, tc := range []struct {
		name, shared, pointer string
		private               []string // what the private configuration holds before each later launch
	}{
		{"trust given again", trusted, claudeRunTrustPointer(workspace), []string{"{}", trusted, "{}"}},
		{"server replaced", `{"mcpServers":{"mcp-one":{"command":"one"}}}`, "/mcpServers/mcp-one", []string{`{"mcpServers":{"mcp-one":{"command":"own"}}}`, "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), tc.shared)
			home := t.TempDir()
			private := filepath.Join(home, claudeRunConfigName)
			for _, doc := range append([]string{""}, tc.private...) {
				if doc != "" {
					writeFile(t, private, doc)
				}
				if err := app.carryClaudeRunSettings(t.Context(), "side", home); err != nil {
					t.Fatal(err)
				}
			}
			assertClaudeRunFields(t, readFile(t, private), map[string]string{tc.pointer: ""})
		})
	}
}

// addClaudeSharedLink leaves an entry that another launch made first, and a canceled
// launch stops waiting for the user settings' writers.
func TestAddClaudeSharedLinkKeepsAnExistingEntry(t *testing.T) {
	app := testApp(t, nil)
	source, home := t.TempDir(), t.TempDir()
	for _, name := range []string{"rules", claudeUserSettingsName} {
		entry := filepath.Join(home, name)
		if err := os.Symlink("/fixture/"+name, entry); err != nil {
			t.Fatal(err)
		}
		if err := app.addClaudeSharedLink(t.Context(), filepath.Join(source, name), entry); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if target, err := os.Readlink(entry); err != nil || target != "/fixture/"+name {
			t.Errorf("%s = %q, %v; want the entry that was there", name, target, err)
		}
	}
	held, err := lock.Acquire(app.Paths.LocksDir(), lockNameClaudeUserSettings)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := app.addClaudeSharedLink(ctx, source, filepath.Join(t.TempDir(), claudeUserSettingsName)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled wait = %v", err)
	}
}

// Launches that start together beside a running Claude all go on, and leave the values
// and the inheritance records a single launch would.
func TestClaudeSharedConfigLaunchesUpdateSettingsTogether(t *testing.T) {
	app := testApp(t, nil)
	source := filepath.Join(app.Env.Home, claudeRunConfigName)
	home := app.Paths.ClaudeSharedRunDir("side")
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "CLAUDE.md"), "shared")
	writeFile(t, source, `{"theme":"dark"}`)
	if _, err := app.prepareClaudeSharedSettings(t.Context(), home, "", prepareClaudeLinks); err != nil {
		t.Fatal(err)
	}
	if err := app.inheritClaudeRunSettings(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	const changed = `{"theme":"light","mcpServers":{"mcp-one":{"command":"one"}}}`
	writeFile(t, source, changed)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "rules", "style.md"), "rule")

	errs := make(chan error, 8)
	for range cap(errs) {
		go func() {
			_, err := app.prepareClaudeSharedSettings(t.Context(), home, "", checkClaudeLinks)
			if err == nil {
				err = app.carryClaudeRunSettings(context.Background(), "side", home)
			}
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	assertClaudeRunFields(t, readFile(t, filepath.Join(home, claudeRunConfigName)), map[string]string{
		"/theme": `"light"`, "/mcpServers/mcp-one/command": `"one"`,
	})
	journal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
	if err != nil {
		t.Fatal(err)
	}
	for pointer, value := range claudeRunSettings([]byte(changed), nil, nil) {
		if !slices.Equal(journal[pointer], []string{claudeRunValueDigest(value)}) {
			t.Errorf("record of %s = %v", pointer, journal[pointer])
		}
	}
}
