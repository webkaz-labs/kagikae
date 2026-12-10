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

func TestRunResumePreviewReportsClaudeRecord(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	for _, tc := range []struct {
		name, config, store, record string
		setup                       func(t *testing.T, app *App, project string)
	}{
		{
			name: "absent", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(*testing.T, *App, string) {},
		},
		{
			name: "present", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App, project string) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects", project, id+".jsonl"))
			},
		},
		{
			name: "another directory's project", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App, _ string) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects", "-elsewhere", id+".jsonl"))
			},
		},
		{
			name: "not a regular file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordUnknown,
			setup: func(t *testing.T, app *App, project string) {
				if err := os.MkdirAll(filepath.Join(app.Env.Home, ".claude", "projects", project, id+".jsonl"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "projects is a file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App, _ string) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects"))
			},
		},
		{
			name: "private history", config: "[tools.claude]\nshared_denylist_extra = [\"projects\"]\n",
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App, project string) {
				// The shared history's copy does not count for a private one.
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects", project, "other.jsonl"))
				writeResumeRecord(t, filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "projects", project, id+".jsonl"))
			},
		},
		{
			name: "local override", store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App, project string) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".claude", "projects", project, id+".jsonl"))
				if err := os.MkdirAll(filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "projects"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "linked history", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App, project string) {
				shared := filepath.Join(app.Env.Home, ".claude", "projects")
				writeResumeRecord(t, filepath.Join(shared, project, id+".jsonl"))
				if err := os.MkdirAll(app.Paths.ClaudeSharedRunDir("side"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(shared, filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "projects")); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(workspace)
			app := testApp(t, nil)
			isolateProcessEnv(t, app)
			writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n"+tc.config)
			captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
			project := claude.ProjectDirName(workspace)
			tc.setup(t, app, project)
			store, record := previewResumeRecord(t, app, "--no-prompt", "--resume", id, "claude", "side")
			if store != tc.store || record != tc.record {
				t.Fatalf("store %q, record %q; want %q, %q", store, record, tc.store, tc.record)
			}
			if _, err := os.Lstat(app.Paths.ClaudeSharedRunDir("side")); tc.store == constants.RunConversationStoreShared &&
				tc.name != "linked history" && !os.IsNotExist(err) {
				t.Fatalf("the preview prepared the destination home: %v", err)
			}
		})
	}
}

func TestRunResumePreviewReportsCodexRecord(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	rollout := filepath.Join("sessions", "2026", "12", "10", "rollout-2026-12-10T01-02-03-"+thread+".jsonl")
	for _, tc := range []struct {
		name, config, store, record string
		setup                       func(t *testing.T, app *App)
	}{
		{
			name: "absent", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordAbsent,
			setup: func(*testing.T, *App) {},
		},
		{
			name: "present", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordPresent,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".codex", rollout))
			},
		},
		{
			name: "sessions is a file", store: constants.RunConversationStoreShared, record: constants.RunConversationRecordUnknown,
			setup: func(t *testing.T, app *App) {
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".codex", "sessions"))
			},
		},
		{
			name: "private history", config: "[tools.codex]\nshared_denylist_extra = [\"sessions\"]\n",
			store: constants.RunConversationStoreAccount, record: constants.RunConversationRecordAbsent,
			setup: func(t *testing.T, app *App) {
				// Only the shared history has it, which a private launch does not read.
				writeResumeRecord(t, filepath.Join(app.Env.Home, ".codex", rollout))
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
			app := testApp(t, nil)
			isolateProcessEnv(t, app)
			writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n"+tc.config)
			auth := filepath.Join(app.Env.Home, ".codex", "auth.json")
			writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"file\"\n")
			writeFile(t, auth, codexChatGPTAuth(residentSide, "fixture-side"))
			mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, "side"), "")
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
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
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
