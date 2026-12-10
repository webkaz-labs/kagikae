package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const resumeRecordCanary = "private-record-canary"

// previewResumeRecord runs the JSON resume preview and returns its store and
// record fields. The preview never launches the tool and never prints a path
// or record contents.
func previewResumeRecord(t *testing.T, app *App, args ...string) (store, record string) {
	t.Helper()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("the resume preview launched the tool")
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return CmdRun(t.Context(), append([]string{"--dry-run", "--json"}, args...))
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var preview map[string]any
	if err := json.Unmarshal([]byte(out), &preview); err != nil || stderr != "" {
		t.Fatalf("stdout %s, stderr %s (%v)", out, stderr, err)
	}
	for _, leak := range []string{resumeRecordCanary, app.Env.Home, app.Paths.DataDir, "rollout-", ".jsonl"} {
		if strings.Contains(out, leak) {
			t.Fatalf("the preview printed %q: %s", leak, out)
		}
	}
	store, _ = preview["conversation_store"].(string)
	record, _ = preview["conversation_record"].(string)
	return store, record
}

func writeResumeRecord(t *testing.T, path string) {
	t.Helper()
	writeFile(t, path, resumeRecordCanary)
}

type resumeRecordCase struct {
	name, config, store, record string
	env                         map[string]string
	// prepared: the case itself creates the account's shared-config home.
	prepared bool
	setup    func(t *testing.T, app *App)
}

// resumeRecordApp is an isolated app with a captured side account of tool.
func resumeRecordApp(t *testing.T, tool string, tc resumeRecordCase) *App {
	t.Helper()
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	// CmdRun reads the process environment.
	for name, value := range tc.env {
		t.Setenv(name, value)
	}
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n"+tc.config)
	if tool == constants.ToolClaude {
		captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
		return app
	}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"file\"\n")
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"), codexChatGPTAuth(residentSide, "fixture-side"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, "side"), "")
	return app
}

func mustMkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	mustMkdirAll(t, filepath.Dir(link))
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestRunResumePreviewReportsClaudeRecord(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	project := claude.ProjectDirName(workspace)
	shared := func(app *App) string { return filepath.Join(app.Env.Home, ".claude", "projects") }
	accountHome := func(app *App) string { return app.Paths.ClaudeSharedRunDir("side") }
	const denyProjects = "[tools.claude]\nshared_denylist_extra = [\"projects\"]\n"
	for _, tc := range []resumeRecordCase{
		{
			name: "absent", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(*testing.T, *App) {},
		},
		{
			name: "present", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), project, id+".jsonl"))
			},
		},
		{
			name: "another directory's project", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), "-elsewhere", id+".jsonl"))
			},
		},
		{
			name: "project directory override", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			env: map[string]string{claude.ProjectDirNameEnv: "side-project"},
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), "side-project", id+".jsonl"))
			},
		},
		{
			name: "not a regular file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordUnknown,
			setup: func(t *testing.T, app *App) {
				mustMkdirAll(t, filepath.Join(shared(app), project, id+".jsonl"))
			},
		},
		{
			name: "projects is a file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, shared(app))
			},
		},
		{
			name: "denied history", config: denyProjects, prepared: true,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				// The shared history's copy does not count for a private one.
				writeResumeRecord(t, filepath.Join(shared(app), project, "other.jsonl"))
				writeResumeRecord(t, filepath.Join(accountHome(app), "projects", project, id+".jsonl"))
			},
		},
		{
			name: "denied history behind an earlier link", config: denyProjects, prepared: true,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				// The launch removes the link, so the shared record is not read.
				writeResumeRecord(t, filepath.Join(shared(app), project, id+".jsonl"))
				mustSymlink(t, shared(app), filepath.Join(accountHome(app), "projects"))
			},
		},
		{
			name: "local override", prepared: true,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), project, id+".jsonl"))
				mustMkdirAll(t, filepath.Join(accountHome(app), "projects"))
			},
		},
		{
			name: "linked history", prepared: true,
			store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), project, id+".jsonl"))
				mustSymlink(t, shared(app), filepath.Join(accountHome(app), "projects"))
			},
		},
		{
			name: "selected login home", prepared: true,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				root := filepath.Join(accountHome(app), ".native-login")
				writeResumeRecord(t, filepath.Join(root, fixtureClaudeNativeStoreName, "projects", project, id+".jsonl"))
				writeFile(t, filepath.Join(root, "active"), fixtureClaudeNativeStoreName+"\n")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := resumeRecordApp(t, constants.ToolClaude, tc)
			tc.setup(t, app)
			store, record := previewResumeRecord(t, app, "--no-prompt", "--resume", id, "claude", "side")
			if store != tc.store || record != tc.record {
				t.Fatalf("store %q, record %q; want %q, %q", store, record, tc.store, tc.record)
			}
			if _, err := os.Lstat(accountHome(app)); !tc.prepared && !os.IsNotExist(err) {
				t.Fatalf("the preview prepared the destination home: %v", err)
			}
		})
	}
}

func TestRunResumePreviewReportsCodexRecord(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	rollout := filepath.Join("sessions", "2026", "12", "10", "rollout-2026-12-10T01-02-03-"+thread+".jsonl")
	shared := func(app *App) string { return filepath.Join(app.Env.Home, ".codex") }
	const denySessions = "[tools.codex]\nshared_denylist_extra = [\"sessions\"]\n"
	for _, tc := range []resumeRecordCase{
		{
			name: "absent", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(*testing.T, *App) {},
		},
		{
			name: "present", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), rollout))
			},
		},
		{
			name: "sessions is a file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordUnknown,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), "sessions"))
			},
		},
		{
			name: "denied history", config: denySessions,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				// Only the shared history has it, which a private launch does not read.
				writeResumeRecord(t, filepath.Join(shared(app), rollout))
			},
		},
		{
			name: "denied history behind an earlier link", config: denySessions,
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(shared(app), rollout))
				mustSymlink(t, filepath.Join(shared(app), "sessions"), filepath.Join(app.codexSharedRunHome("side"), "sessions"))
			},
		},
		{
			name: "local override", store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(app.codexSharedRunHome("side"), rollout))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := resumeRecordApp(t, constants.ToolCodex, tc)
			tc.setup(t, app)
			// An uppercase ID is checked as the lowercase one Codex is given.
			store, record := previewResumeRecord(t, app, "--resume", strings.ToUpper(thread), "codex", "side")
			if store != tc.store || record != tc.record {
				t.Fatalf("store %q, record %q; want %q, %q", store, record, tc.store, tc.record)
			}
		})
	}
}

func TestRunResumePreviewTextReportsRecord(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	app := resumeRecordApp(t, constants.ToolClaude, resumeRecordCase{})
	writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects", claude.ProjectDirName(workspace), id+".jsonl"))
	code, out, stderr := captureBoth(t, func() int {
		return CmdRun(t.Context(), []string{"--dry-run", "--resume", id, "claude", "side"})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !strings.Contains(out+stderr, "The destination history has a record of this conversation.") ||
		strings.Contains(out+stderr, resumeRecordCanary) || strings.Contains(out+stderr, app.Env.Home) {
		t.Fatalf("stdout %s, stderr %s", out, stderr)
	}
}
