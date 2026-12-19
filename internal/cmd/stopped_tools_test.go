package cmd

// A tool its adapter refuses as a whole (adapter.WholeToolRefuser: opencode and
// agy while their switching is stopped; cursor off macOS) is dropped from profile-wide
// operations with a warning and refused with exit 5 when named, and neither path
// touches its files. A tool unsupported only by a setting still fails a profile.

import (
	"context"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// refusedTool is one tool the table refuses: its live file and the backup
// record a restore would have written.
type refusedTool struct {
	tool    string
	path    string
	content string
	record  backup.ArtifactRecord
}

func refusedToolFor(tool, home string) refusedTool {
	if tool == constants.ToolAgy {
		path := filepath.Join(home, ".gemini", "antigravity-cli", "credentials.enc")
		return refusedTool{
			tool: tool, path: path, content: "opaque-agy-live",
			record: backup.ArtifactRecord{Tool: tool, Name: "credentials_enc", Kind: constants.KindFile, Target: path},
		}
	}
	if tool == constants.ToolCursor { // refused off macOS: the test App's GOOS is linux
		return refusedTool{
			tool: tool, path: filepath.Join(home, ".config", "cursor", "auth.json"),
			content: `{"accessToken":"a-live"}`,
			record: backup.ArtifactRecord{
				Tool: tool, Name: "access_token", Kind: constants.KindKeychain,
				Target: "cursor-access-token", KeychainAccount: "cursor-user",
			},
		}
	}
	path := filepath.Join(home, ".local", "share", "opencode", "auth.json")
	return refusedTool{
		tool: tool, path: path,
		content: `{"openai":{"type":"oauth","refresh":"r-live","access":"a-live"}}`,
		record: backup.ArtifactRecord{
			Tool: tool, Name: "openai_auth", Kind: constants.KindJSONPointer,
			Target: path, Pointer: "/openai",
		},
	}
}

// switchable is the one tool the cases switch for real: copilot, whose
// credential is a pointer in one file, so its adapter is tier 2 and refuses
// nothing. loginDoc is its config.json for a login.
const switchable = constants.ToolCopilot

func loginDoc(login string) string {
	return `{"lastLoggedInUser":{"host":"h","login":"` + login + `"}}`
}

// stoppedEnv is one case's App: copilot captured as main and side (side live),
// the refused tool's file seeded, profile main over copilot and the tool,
// profile only over the tool.
type stoppedEnv struct {
	app      *App
	refused  refusedTool
	liveFile string
}

// liveLogin is the login the switchable tool's live file names.
func (e stoppedEnv) liveLogin(t *testing.T) string {
	t.Helper()
	got := strings.ReplaceAll(readFile(t, e.liveFile), " ", "")
	for _, login := range []string{"main", "side"} {
		if strings.Contains(got, `"login":"`+login+`"`) {
			return login
		}
	}
	t.Fatalf("the live file names no known login: %s", got)
	return ""
}

func newStoppedEnv(t *testing.T, tool string, envVars map[string]string) stoppedEnv {
	t.Helper()
	app := testApp(t, envVars)
	f := refusedToolFor(tool, app.Env.Home)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	live := filepath.Join(app.Env.Home, ".copilot", "config.json")
	for _, name := range []string{"main", "side"} {
		writeFile(t, live, loginDoc(name))
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, switchable, name) })
		mustExit(t, constants.ExitOK, code, out)
	}
	writeFile(t, f.path, f.content)
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{switchable: "main", tool: "main"}}
	app.Config.Profiles["only"] = config.Profile{Accounts: map[string]string{tool: "main"}}
	return stoppedEnv{app: app, refused: f, liveFile: live}
}

// extendBackup returns the id of a backup of the switch to main that also
// records the refused tool, as a rollback of an older multi-tool backup would see.
func (e stoppedEnv) extendBackup(t *testing.T) string {
	t.Helper()
	code, out := captureStdout(t, func() int {
		return runSwitch(context.Background(), e.app, commonOpts{Format: formatText}, switchable, "main")
	})
	mustExit(t, constants.ExitOK, code, out)
	metas, err := backup.List(e.app.Paths.BackupsDir())
	if err != nil || len(metas) == 0 {
		t.Fatalf("no backup to extend: %v", err)
	}
	meta := metas[0]
	meta.Tools = append(meta.Tools, e.refused.tool)
	meta.Artifacts = append(meta.Artifacts, e.refused.record)
	if err := backup.Save(e.app.Paths.BackupsDir(), meta); err != nil {
		t.Fatal(err)
	}
	return meta.ID
}

func TestWholeToolRefusalInProfilesAndWhenNamed(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	idle := func(t *testing.T) {
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
	}
	type op func(t *testing.T, e stoppedEnv) int
	useProfile := func(profile string) op {
		return func(_ *testing.T, e stoppedEnv) int { return runSwitch(ctx, e.app, opts, "all", profile) }
	}
	bareUse := func(_ *testing.T, e stoppedEnv) int { return runUseBare(ctx, e.app, opts, false, "main", false) }
	autoUse := func(_ *testing.T, e stoppedEnv) int { return runUseAuto(ctx, e.app, opts, "main", false) }
	runShared := func(target, name string) op {
		return func(t *testing.T, e stoppedEnv) int {
			idle(t)
			return runRun(ctx, e.app, opts, runModeShared, target, name, []string{"true"})
		}
	}
	named := func(verb func(e stoppedEnv, tool string) int) op {
		return func(_ *testing.T, e stoppedEnv) int { return verb(e, e.refused.tool) }
	}

	cases := []struct {
		name string
		tool string // the refused tool; opencode when empty (agy rows are generated from opencode's)
		env  map[string]string
		// config seeds a codex or claude setting that makes a tool unsupported by
		// a setting rather than as a whole.
		setup      func(t *testing.T, e stoppedEnv)
		profile    string // replaces profile main's tools when set
		run        op
		wantExit   int
		wantSkip   bool // one "skipping <tool>" warning
		liveSwitch bool // the switchable tool ends on main
	}{
		{name: "opencode use profile", run: useProfile("main"), wantSkip: true, liveSwitch: true},
		{name: "opencode bare use", run: bareUse, wantSkip: true, liveSwitch: true},
		{name: "opencode use --auto", run: autoUse, wantSkip: true, liveSwitch: true},
		{name: "opencode run -s profile", run: runShared("all", "main"), wantSkip: true},
		{name: "opencode use profile of only opencode", run: useProfile("only"), wantSkip: true, wantExit: constants.ExitUnsupported},
		{name: "opencode run -s profile of only opencode", run: runShared("all", "only"), wantSkip: true, wantExit: constants.ExitUnsupported},
		{
			name: "opencode use tool", wantExit: constants.ExitUnsupported,
			run: named(func(e stoppedEnv, tool string) int { return runSwitch(ctx, e.app, opts, tool, "main") }),
		},
		{
			name: "opencode use -i tool", wantExit: constants.ExitUnsupported,
			run: named(func(e stoppedEnv, tool string) int { return runUseIsolated(ctx, e.app, opts, tool, "main") }),
		},
		{
			name: "opencode add --no-login with a name", wantExit: constants.ExitUnsupported,
			run: named(func(e stoppedEnv, tool string) int { return runCapture(ctx, e.app, opts, tool, "main") }),
		},
		{
			name: "opencode run -s tool", wantExit: constants.ExitUnsupported,
			run: func(t *testing.T, e stoppedEnv) int {
				idle(t)
				return runRun(ctx, e.app, opts, runModeShared, e.refused.tool, "main", []string{"true"})
			},
		},
		{
			name: "opencode add --no-login without a name", wantExit: constants.ExitUnsupported,
			run: func(_ *testing.T, e stoppedEnv) int { return runCapture(ctx, e.app, opts, e.refused.tool, "") },
		},
		{
			name: "opencode add with a login", wantExit: constants.ExitUnsupported,
			run: func(_ *testing.T, e stoppedEnv) int { return runLogin(ctx, e.app, opts, e.refused.tool, "main", false) },
		},
		{
			name: "cursor add --no-login without a name", tool: "cursor", wantExit: constants.ExitUnsupported,
			run: func(_ *testing.T, e stoppedEnv) int { return runCapture(ctx, e.app, opts, e.refused.tool, "") },
		},
		{
			// enabled = false is how a profile stops resolving a tool: no warning.
			name: "opencode disabled in the config is not resolved", liveSwitch: true,
			setup: func(_ *testing.T, e stoppedEnv) {
				off := false
				e.app.Config.Tools[e.refused.tool] = config.Tool{Enabled: &off}
			},
			run: useProfile("main"),
		},
		{
			name: "opencode relogin", wantExit: constants.ExitUnsupported,
			run: named(func(e stoppedEnv, tool string) int { return runRelogin(ctx, e.app, opts, tool) }),
		},
		// kae pin never binds a tier-2 or refused tool, so it skips opencode on its own.
		{
			name: "opencode pin profile", wantExit: constants.ExitOK,
			run: func(t *testing.T, e stoppedEnv) int {
				t.Chdir(t.TempDir())
				return runPin(ctx, e.app, opts, "main", "shared", false)
			},
		},
		{name: "cursor use profile", tool: "cursor", run: useProfile("main"), wantSkip: true, liveSwitch: true},
		{
			name: "cursor use tool", tool: "cursor", wantExit: constants.ExitUnsupported,
			run: named(func(e stoppedEnv, tool string) int { return runSwitch(ctx, e.app, opts, tool, "main") }),
		},
		// Unsupported by a setting, not as a whole: the profile still fails with
		// exit 5 and writes nothing.
		{
			name: "codex ephemeral store fails the profile", wantExit: constants.ExitUnsupported,
			setup: func(t *testing.T, e stoppedEnv) {
				seedCodex(t, e.app, "codex-main-token")
				code, out := captureStdout(t, func() int { return runCapture(ctx, e.app, opts, constants.ToolCodex, "main") })
				mustExit(t, constants.ExitOK, code, out)
				writeFile(t, filepath.Join(e.app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"ephemeral\"\n")
				e.app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{switchable: "main", constants.ToolCodex: "main"}}
			},
			run: useProfile("main"),
		},
		{
			name: "invalid claude driver fails the profile", wantExit: constants.ExitUnsupported,
			env: map[string]string{constants.EnvKaeClaudeDriver: "bogus"},
			setup: func(t *testing.T, e stoppedEnv) {
				e.app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{switchable: "main", constants.ToolClaude: "main"}}
			},
			run: useProfile("main"),
		},
	}
	for _, tc := range cases {
		// A row without a tool is every whole-tool refusal that is not a platform
		// check: opencode and agy.
		tools := []string{tc.tool}
		if tc.tool == "" {
			tools = []string{constants.ToolOpencode, constants.ToolAgy}
		}
		for _, tool := range tools {
			if tc.tool == "" {
				tc.name = strings.Replace(tc.name, "opencode", tool, 1)
			}
			t.Run(tc.name, func(t *testing.T) {
				e := newStoppedEnv(t, tool, tc.env)
				if tc.setup != nil {
					tc.setup(t, e)
				}
				code, _, stderr := captureBoth(t, func() int { return tc.run(t, e) })
				if code != tc.wantExit {
					t.Fatalf("exit %d, want %d: %s", code, tc.wantExit, stderr)
				}
				wantWarnings := 0
				if tc.wantSkip {
					wantWarnings = 1
				}
				if n := strings.Count(stderr, "skipping "+tool); n != wantWarnings {
					t.Fatalf("skip warnings for %s = %d, want %d: %s", tool, n, wantWarnings, stderr)
				}
				if tc.wantSkip && !strings.Contains(stderr, "kae profile unset ") {
					t.Fatalf("the warning must name how to silence it: %s", stderr)
				}
				wantLive := "side"
				if tc.liveSwitch {
					wantLive = "main"
				}
				if got := e.liveLogin(t); got != wantLive {
					t.Fatalf("%s is logged in as %q, want %q", switchable, got, wantLive)
				}
				if got := readFile(t, e.refused.path); got != e.refused.content {
					t.Fatalf("%s's file changed: %s", tool, got)
				}
			})
		}
	}

	// kae rollback: a backup that recorded the refused tool restores the others.
	for _, tool := range []string{"opencode", "agy", "cursor"} {
		t.Run(tool+" rollback skips its records", func(t *testing.T) {
			e := newStoppedEnv(t, tool, nil)
			id := e.extendBackup(t)
			code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, e.app, opts, id) })
			if code != constants.ExitOK || !strings.Contains(stderr, "skipping "+tool) {
				t.Fatalf("exit %d, want 0 with a skip warning: %s", code, stderr)
			}
			if got := e.liveLogin(t); got != "side" {
				t.Fatalf("the rest of the backup must be restored, %s is logged in as %q", switchable, got)
			}
			if got := readFile(t, e.refused.path); got != e.refused.content {
				t.Fatalf("%s's file changed: %s", tool, got)
			}
		})
	}
	for _, tool := range []string{"opencode", "agy"} {
		t.Run("rollback of a backup holding only "+tool+" exits 5", func(t *testing.T) {
			e := newStoppedEnv(t, tool, nil)
			meta := backup.Meta{
				SchemaVersion: 1, ID: "20260101T000000Z", Reason: constants.BackupReasonSwitch,
				Tools: []string{tool}, ActiveBefore: map[string]string{},
				Artifacts: []backup.ArtifactRecord{e.refused.record},
			}
			if err := backup.Save(e.app.Paths.BackupsDir(), meta); err != nil {
				t.Fatal(err)
			}
			// With no id, rollback targets the latest backup, which is this one.
			code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, e.app, opts, "") })
			if code != constants.ExitUnsupported {
				t.Fatalf("exit %d, want 5: %s", code, stderr)
			}
			if got := readFile(t, e.refused.path); got != e.refused.content {
				t.Fatalf("%s's file changed: %s", tool, got)
			}
		})
	}
}

// countingProc counts the programs a command starts through Env.Proc.
type countingProc struct{ calls int }

func (c *countingProc) Run(context.Context, proc.Request) proc.Result {
	c.calls++
	return proc.Result{Code: 44}
}

// Dropping a refused tool asks the adapter, not Artifacts. On macOS codex's
// Artifacts looks its credential store up through `security` (store "auto"), so
// a resolver that probed it would start a program the same profile without the
// refused tool does not. The no-op path of `use --auto` is the measured case.
func TestRefusedToolDropStartsNoExtraProcess(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	count := func(accounts map[string]string) int {
		app := testApp(t, nil)
		app.Env.GOOS = "darwin"
		writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"auto\"\n")
		app.Config.Profiles["main"] = config.Profile{Accounts: accounts}
		counter := &countingProc{}
		useProc(app, counter)
		if _, err := app.mutateState(func(st *state.State) {
			st.Active[constants.ToolClaude], st.Active[constants.ToolCodex] = "main", "main"
		}); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := captureBoth(t, func() int { return runUseAuto(ctx, app, opts, "main", true) })
		if code != constants.ExitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return counter.calls
	}
	base := map[string]string{constants.ToolClaude: "main", constants.ToolCodex: "main"}
	for _, tool := range []string{constants.ToolOpencode, constants.ToolAgy} {
		with := maps.Clone(base)
		with[tool] = "main"
		// The no-op path starts no program at all without the refused tool, so
		// none may start with it.
		if without, got := count(base), count(with); without != 0 || got != 0 {
			t.Fatalf("the no-op path started %d programs with %s in the profile and %d without it, want 0", got, tool, without)
		}
	}
}
