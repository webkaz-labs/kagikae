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

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// sharedDatabases is what points a Codex at the databases of the real home.
func sharedDatabases(t *testing.T, app *App) []string {
	t.Helper()
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	return []string{"-c", "sqlite_home = \"" + shared + "\""}
}

func TestRunResumeLaunchesSelectedCodexAccount(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	auth := filepath.Join(app.Env.Home, ".codex", "auth.json")
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"file\"\n")
	writeFile(t, auth, codexChatGPTAuth(residentSide, "fixture-side"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, "side"), "")
	writeFile(t, auth, codexChatGPTAuth(residentMain, "fixture-main"))

	const thread = "12345678-1234-1234-1234-123456789abc"
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("the resume preview launched Codex")
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return cmdRun(t.Context(), []string{"--dry-run", "--json", "--terminal-local", "--resume", strings.ToUpper(thread), "codex", "side"}, testNewApp)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var preview map[string]any
	if err := json.Unmarshal([]byte(out), &preview); err != nil || stderr != "" ||
		preview["route"] != "terminal-local" || preview["conversation_id"] != thread || preview["account"] != "side" {
		t.Fatalf("unexpected preview, stdout %s and stderr %s (%v)", out, stderr, err)
	}
	withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
		home, err := filepath.EvalSymlinks(app.codexSharedRunHome("side"))
		if err != nil {
			t.Fatal(err)
		}
		if name != "codex" || !slices.Equal(args, append(sharedDatabases(t, app), "--no-daemon", "resume", thread)) ||
			!slices.Equal(env, []string{"CODEX_HOME=" + home, "KAE_ACCOUNT=codex/side"}) {
			t.Fatalf("launch = %q %v, environment %v", name, args, env)
		}
		return 7, nil
	})
	code, out, stderr = captureBoth(t, func() int {
		return cmdRun(t.Context(), []string{"--resume", strings.ToUpper(thread), "codex", "side"}, testNewApp)
	})
	mustExit(t, 7, code, out+stderr)

	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("the requested terminal-local resume fell back to a direct launch")
		return 0, nil
	})
	withStdin(t, "", func() {
		code, out := captureStdout(t, func() int {
			return cmdRun(t.Context(), []string{"--json", "--terminal-local", "--resume", thread, "codex", "side"}, testNewApp)
		})
		mustExit(t, constants.ExitUsage, code, out)
		var report errorReport
		if err := json.Unmarshal([]byte(out), &report); err != nil || report.Reason != "terminal_required" {
			t.Fatalf("expected terminal_required, got %s (%v)", out, err)
		}
	})
}

func TestRunResumePreviewSnapshotMetadata(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const metadata = `tool = "codex"
account = "side"
[artifacts.auth]
present = true
kind = "file"
secret_ref = "codex/side/auth"
`
	for _, tc := range []struct {
		name, content, link string
		want                int
	}{
		{name: "malformed", content: `[[private-value-canary`, want: constants.ExitUnsafeRefused},
		{name: "wrong ref", content: strings.ReplaceAll(metadata, "codex/side/auth", "codex/main/auth"), want: constants.ExitUnsafeRefused},
		{name: "metadata symlink", content: metadata, link: "account.toml", want: constants.ExitUnsafeRefused},
		{name: "account symlink", content: metadata, link: "side", want: constants.ExitUnsafeRefused},
		{name: "tool symlink", content: metadata, link: "codex", want: constants.ExitUnsafeRefused},
		{name: "accounts symlink", content: metadata, link: "accounts", want: constants.ExitUnsafeRefused},
		{name: "data root symlink", content: metadata, link: "kagikae", want: constants.ExitOK},
		{name: "missing", want: constants.ExitNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			isolateProcessEnv(t, app)
			writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
			if tc.content != "" {
				meta := filepath.Join(app.Paths.AccountDir("codex", "side"), "account.toml")
				writeFile(t, meta, tc.content)
				if tc.link != "" {
					link := meta
					for filepath.Base(link) != tc.link {
						link = filepath.Dir(link)
					}
					target := filepath.Join(t.TempDir(), tc.link)
					if err := os.Rename(link, target); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, link); err != nil {
						t.Fatal(err)
					}
				}
			}
			code, out, stderr := captureBoth(t, func() int {
				return root([]string{"run", "--dry-run", "--json", "--resume", thread, "codex", "side"}, testNewApp)
			})
			if code != tc.want || stderr != "" ||
				strings.Contains(out, "private-value-canary") || strings.Contains(out, "codex/main/auth") || strings.Contains(out, app.Env.Home) {
				t.Fatalf("exit %d, stdout %s, stderr %s", code, out, stderr)
			}
			if tc.want == constants.ExitOK {
				validateReport(t, out, "run_resume_preview_report")
			} else if report := decodeReport[errorReport](t, out, "error_report"); report.ErrorCode != constants.ErrorCode(tc.want) {
				t.Fatalf("error_code %s, want exit %d", report.ErrorCode, tc.want)
			}
		})
	}
}

func TestRunCodexSharedConfigKeepsPrivateAuth(t *testing.T) {
	t.Chdir(t.TempDir())
	env := map[string]string{}
	app := testApp(t, env)
	shared := filepath.Join(app.Env.Home, ".codex")
	liveAuth := filepath.Join(shared, "auth.json")
	owner := workspaceToken(residentSide)
	captured := codexChatGPTLogin("chatgpt", owner, jwtWithExp(app.Now().Add(-time.Hour)), "fixture-saved", residentSide)
	refresh := codexChatGPTLogin("chatgpt", owner, jwtWithExp(app.Now().Add(time.Hour)), "fixture-refreshed", residentSide)
	live := codexChatGPTAuth(residentMain, "fixture-live")
	writeFile(t, liveAuth, captured)
	opts := commonOpts{Format: formatText}
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, opts, constants.ToolCodex, "side"), "")
	writeFile(t, liveAuth, live)
	// An inherited official isolation home must not become the shared source.
	env["CODEX_HOME"] = app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main")
	writeFile(t, filepath.Join(env["CODEX_HOME"], "config.toml"), "cli_auth_credentials_store = \"keyring\"\n")
	writeFile(t, filepath.Join(shared, "config.toml"), "cli_auth_credentials_store = \"file\"\nmodel = \"fixture-model\"\n")
	writeFile(t, filepath.Join(shared, "history.jsonl"), "{}")
	writeFile(t, filepath.Join(shared, "skills", "fixture", "SKILL.md"), "# Fixture")
	generated := filepath.Join(app.Env.Home, ".dotfiles", "tools", "agent-rules", "generated", "codex.md")
	writeFile(t, generated, "# Shared instructions")
	generated, err := filepath.EvalSymlinks(generated)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(generated, filepath.Join(shared, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../.dotfiles/tools/agent-rules/generated/codex.md", filepath.Join(shared, "AGENTS.override.md")); err != nil {
		t.Fatal(err)
	}
	home := app.codexSharedRunHome("side")
	canonicalParent, err := filepath.EvalSymlinks(app.Env.Home)
	if err != nil {
		t.Fatal(err)
	}
	canonicalShared := filepath.Join(canonicalParent, ".codex")
	canonicalHome := filepath.Join(canonicalParent, strings.TrimPrefix(home, app.Env.Home+string(filepath.Separator)))
	auth := filepath.Join(home, "auth.json")
	want := captured
	runs := 0
	child := []string{
		"codex", "-c", "check_for_update_on_startup=false", "exec", "resume", "example",
		"--config=hide_rate_limit_model_nudge=true", `-capproval_policy="on-request"`,
		"-c", `sandbox_workspace_write.writable_roots=["/tmp/report"]`, "--", "-c cli_auth_credentials_store=keyring",
	}
	wantArgs := slices.Clone(child[1:])
	wantArgs[5] = "--config=notice.hide_rate_limit_model_nudge=true"
	wantArgs = slices.Concat(sharedDatabases(t, app), []string{"--no-daemon"}, wantArgs)
	withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
		runs++
		if name != child[0] || !slices.Equal(args, wantArgs) || !slices.Equal(env, []string{"CODEX_HOME=" + canonicalHome, "KAE_ACCOUNT=codex/side"}) {
			t.Fatalf("child = %q %v env %v", name, args, env)
		}
		if got := readFile(t, auth); got != want {
			t.Fatal("child saw the wrong private credential generation")
		}
		info, err := os.Lstat(auth)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("private credential is not a regular mode-0600 file: %v %v", info, err)
		}
		for _, name := range []string{"config.toml", "sessions", "archived_sessions", "skills", "AGENTS.md", "AGENTS.override.md"} {
			link, err := os.Readlink(filepath.Join(home, name))
			if err != nil || link != filepath.Join(canonicalShared, name) {
				t.Fatalf("%s link = %q, %v", name, link, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(home, "history.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("non-allowlisted history was shared: %v", err)
		}
		for _, name := range []string{"AGENTS.md", "AGENTS.override.md"} {
			if got := readFile(t, filepath.Join(home, name)); got != "# Shared instructions" {
				t.Fatalf("%s did not read the generated instructions", name)
			}
		}
		writeFile(t, filepath.Join(home, "sessions", "example.jsonl"), "{}")
		writeFile(t, auth, refresh)
		return 7, nil
	})
	run := func() int {
		return runRun(t.Context(), app, opts, runModeDefault, constants.ToolCodex, "side", child)
	}
	mustExit(t, 7, run(), "")
	want = refresh
	mustExit(t, 7, run(), "")
	if got := readFile(t, liveAuth); got != live {
		t.Fatal("shared live credential changed")
	}
	if got := readFile(t, filepath.Join(shared, "sessions", "example.jsonl")); got != "{}" {
		t.Fatal("the new session was not shared")
	}
	_, data, _, err := app.snapshotCredential(t.Context(), testBackend(t, app), constants.ToolCodex, "side", "auth")
	if err != nil || string(data) != captured {
		t.Fatalf("snapshot changed: %v", err)
	}
	if err := os.Remove(auth); err != nil {
		t.Fatal(err)
	}
	code, stderr := captureStderr(t, run)
	mustExit(t, constants.ExitAuthMissing, code, stderr)
	if runs != 2 {
		t.Fatal("a child started after the private credential was removed")
	}
	if _, err := os.Lstat(auth); !os.IsNotExist(err) {
		t.Fatalf("credential was re-seeded after removal: %v", err)
	}
}

func TestRunCodexSharedConfigRefusals(t *testing.T) {
	const confidential = "fixture-config-canary"
	tests := []struct {
		name     string
		env      map[string]string
		config   string
		mutate   func(t *testing.T, app *App, shared string)
		child    []string
		exit     int
		linkPath string
	}{
		{name: "inherited access token", env: map[string]string{"CODEX_ACCESS_TOKEN": confidential}, exit: constants.ExitUnsafeRefused},
		{name: "configured auto store", config: "cli_auth_credentials_store = \"auto\"\n", exit: constants.ExitUnsupported},
		{name: "configured keyring", config: "cli_auth_credentials_store = \"keyring\"\n", exit: constants.ExitUnsupported},
		{name: "configured ephemeral store", config: "cli_auth_credentials_store = \"ephemeral\"\n", exit: constants.ExitUnsupported},
		{name: "configured feature", config: "[features]\nsecret_auth_storage = true\n", exit: constants.ExitUnsupported},
		{name: "profile auth override", config: "[profiles.example]\ncli_auth_credentials_store = \"keyring\"\n", exit: constants.ExitUnsupported},
		{name: "alternate provider", config: "chatgpt_base_url = \"" + confidential + "\"\n", exit: constants.ExitUnsupported},
		{name: "runtime auth override", child: []string{"codex", "-ccli_auth_credentials_store='keyring'"}, exit: constants.ExitUnsupported},
		{name: "runtime dotted auth override", child: []string{"codex", "exec", "--config", "features.secret_auth_storage=true"}, exit: constants.ExitUnsupported},
		{name: "unknown runtime key", child: []string{"codex", "--config=auth_fixture=" + confidential}, exit: constants.ExitUnsupported},
		{name: "runtime option with no value", child: []string{"codex", "-c", "--"}, exit: constants.ExitUsage},
		{name: "runtime override with no value", child: []string{"codex", "-c", "check_for_update_on_startup="}, exit: constants.ExitUsage},
		{name: "alternate runtime provider", child: []string{"codex", "--oss"}, exit: constants.ExitUnsupported},
		{name: "project auth override", mutate: func(t *testing.T, _ *App, _ string) {
			writeFile(t, filepath.Join(".codex", "config.toml"), "cli_auth_credentials_store = \"keyring\"\n")
		}, exit: constants.ExitUnsupported},
		{name: "project settings symlink", mutate: func(t *testing.T, _ *App, shared string) {
			if err := os.Mkdir(".codex", 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(shared, "auth.json"), filepath.Join(".codex", "config.toml")); err != nil {
				t.Fatal(err)
			}
		}, exit: constants.ExitUnsafeRefused, linkPath: "config.toml"},
		{name: "aliased private auth", mutate: func(t *testing.T, app *App, shared string) {
			home := app.codexSharedRunHome("side")
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(shared, "auth.json"), filepath.Join(home, "auth.json")); err != nil {
				t.Fatal(err)
			}
		}, exit: constants.ExitUnsafeRefused},
		{name: "private auth with another link", mutate: func(t *testing.T, app *App, shared string) {
			home := app.codexSharedRunHome("side")
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(shared, "auth.json"), filepath.Join(home, "auth.json")); err != nil {
				t.Fatal(err)
			}
		}, exit: constants.ExitUnsafeRefused},
		{name: "misdirected shared config", mutate: func(t *testing.T, _ *App, shared string) {
			if err := os.Symlink(filepath.Join(shared, "auth.json"), filepath.Join(shared, "config.toml")); err != nil {
				t.Fatal(err)
			}
		}, exit: constants.ExitUnsafeRefused, linkPath: "config.toml"},
		{name: "instructions outside HOME", mutate: func(t *testing.T, _ *App, shared string) {
			target := filepath.Join(t.TempDir(), confidential+".md")
			writeFile(t, target, "private")
			makeCodexInstructionSymlink(t, shared, target)
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "instructions pointing at auth", mutate: func(t *testing.T, _ *App, shared string) {
			makeCodexInstructionSymlink(t, shared, "auth.json")
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "root-like relative instructions", mutate: func(t *testing.T, _ *App, shared string) {
			target := filepath.Join(shared, "instructions.md")
			writeFile(t, target, "private")
			makeCodexInstructionSymlink(t, shared, "./"+target)
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "instructions through a second symlink", mutate: func(t *testing.T, _ *App, shared string) {
			writeFile(t, filepath.Join(shared, "instructions.md"), "private")
			if err := os.Symlink("instructions.md", filepath.Join(shared, "alias.md")); err != nil {
				t.Fatal(err)
			}
			makeCodexInstructionSymlink(t, shared, "alias.md")
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "instructions pointing at a directory", mutate: func(t *testing.T, _ *App, shared string) {
			if err := os.Mkdir(filepath.Join(shared, "directory.md"), 0o700); err != nil {
				t.Fatal(err)
			}
			makeCodexInstructionSymlink(t, shared, "directory.md")
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "dangling instructions", mutate: func(t *testing.T, _ *App, shared string) {
			makeCodexInstructionSymlink(t, shared, "missing.md")
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "instructions in a group-writable directory", mutate: func(t *testing.T, _ *App, shared string) {
			parent := filepath.Join(shared, "untrusted")
			target := filepath.Join(parent, "instructions.md")
			writeFile(t, target, "private")
			if err := os.Chmod(parent, 0o770); err != nil {
				t.Fatal(err)
			}
			makeCodexInstructionSymlink(t, shared, target)
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "instructions in kae data", mutate: func(t *testing.T, app *App, shared string) {
			target := filepath.Join(app.Paths.DataDir, "instructions.md")
			writeFile(t, target, "private")
			target, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal(err)
			}
			makeCodexInstructionSymlink(t, shared, target)
		}, exit: constants.ExitUnsafeRefused, linkPath: "AGENTS.md"},
		{name: "different private owner", mutate: func(t *testing.T, app *App, _ string) {
			writeSnapshotPayload(t, app, constants.ToolCodex, "side",
				codexChatGPTLogin("chatgpt", ownerToken(residentSide, "user-side", ""), "fixture", "fixture-refresh", residentSide))
			writeFile(t, filepath.Join(app.codexSharedRunHome("side"), "auth.json"),
				codexChatGPTLogin("chatgpt", ownerToken(residentSide, "user-main", ""), "fixture", "fixture-refresh", residentSide))
		}, exit: constants.ExitUnsafeRefused},
		{name: "expired without refresh", mutate: func(t *testing.T, app *App, _ string) {
			expired := codexChatGPTLogin("chatgpt", workspaceToken(residentSide), jwtWithExp(app.Now().Add(-time.Hour)), "", residentSide)
			writeSnapshotPayload(t, app, constants.ToolCodex, "side", expired)
		}, exit: constants.ExitAuthMissing},
		{name: "API-key capture", mutate: func(t *testing.T, app *App, _ string) {
			writeSnapshotPayload(t, app, constants.ToolCodex, "side", `{"auth_mode":"apikey","OPENAI_API_KEY":"`+confidential+`"}`)
		}, exit: constants.ExitUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, tt.env)
			shared := filepath.Join(app.Env.Home, ".codex")
			live := codexChatGPTAuth(residentSide, "fixture-captured")
			writeFile(t, filepath.Join(shared, "auth.json"), live)
			shared, err := app.codexSharedSourceHome()
			if err != nil {
				t.Fatal(err)
			}
			opts := commonOpts{Format: formatText}
			mustExit(t, constants.ExitOK, runCapture(t.Context(), app, opts, constants.ToolCodex, "side"), "")
			if tt.config != "" {
				writeFile(t, filepath.Join(shared, "config.toml"), tt.config)
			}
			if tt.mutate != nil {
				tt.mutate(t, app, shared)
			}
			child := tt.child
			if child == nil {
				child = []string{"codex"}
			}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("child started despite refused credentials or settings")
				return constants.ExitOK, nil
			})
			code, stderr := captureStderr(t, func() int {
				return app.runCodexSharedConfig(t.Context(), opts, runTarget{Tool: constants.ToolCodex, Account: "side"}, child)
			})
			mustExit(t, tt.exit, code, stderr)
			if tt.linkPath != "" {
				identifiesSymlink := strings.HasPrefix(stderr, "kae: unsafe Codex shared-config path is a symlink: ") ||
					strings.HasPrefix(stderr, "kae: cannot share Codex instruction symlink ")
				if !identifiesSymlink || !strings.Contains(stderr, "/"+tt.linkPath+`"`) {
					t.Fatalf("refusal did not identify the symlink %s: %s", tt.linkPath, stderr)
				}
			}
			if strings.Contains(stderr, confidential) {
				t.Fatal("error exposed a configured value")
			}
			if got := readFile(t, filepath.Join(shared, "auth.json")); got != live {
				t.Fatal("refusal changed the live credential")
			}
		})
	}
}

func TestCodexSharedInstructionLinkRecheckedForRunningServer(t *testing.T) {
	app := testApp(t, nil)
	home := app.codexSharedRunHome("side")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "instructions.md"), "# Fixture")
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	makeCodexInstructionSymlink(t, shared, "instructions.md")
	homeRoot, err := openCodexRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer homeRoot.Close()
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		t.Fatal(err)
	}
	defer sharedRoot.Close()
	if err := app.linkCodexSharedItems(t.Context(), homeRoot, home, sharedRoot, shared); err != nil {
		t.Fatal(err)
	}
	if err := app.checkLinkedCodexSharedInstructions(home); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(shared, "AGENTS.md")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	makeCodexInstructionSymlink(t, shared, "missing.md")
	err = app.checkLinkedCodexSharedInstructions(home)
	if exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("joining a server did not refuse a retargeted symlink: %v", err)
	}
	if got, err := os.Readlink(filepath.Join(home, "AGENTS.md")); err != nil || got != source {
		t.Fatalf("join changed a shared instruction link: %q %v", got, err)
	}
}

func makeCodexInstructionSymlink(t *testing.T, shared, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(shared, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapCodexSharedAuthDoesNotReplaceExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	const current = "fixture-current"
	writeFile(t, path, current)
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	err = bootstrapCodexSharedAuth(root, path, []byte("fixture-older"))
	if exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("unexpected bootstrap error: %v", err)
	}
	if got := readFile(t, path); got != current {
		t.Fatal("bootstrap replaced the existing credential")
	}
}

func TestRunCodexSharedConfigDetectsSupersededCapturedRefresh(t *testing.T) {
	for _, tc := range []struct {
		name                                                   string
		private, newer, otherWorkspace, otherUser, sameRefresh bool
		linux, mixedClaims, independent, accessFresh           bool
		wantConflict                                           bool
	}{
		{name: "existing copy of captured login", private: true, newer: true, wantConflict: true},
		{name: "first launch with obsolete capture", newer: true, wantConflict: true},
		{name: "linux recovery guidance", private: true, newer: true, linux: true, wantConflict: true},
		{name: "independent private refresh", private: true, newer: true, independent: true},
		{name: "global token users disagree", private: true, newer: true, mixedClaims: true},
		{name: "global login belongs to another workspace", private: true, newer: true, otherWorkspace: true},
		{name: "another user in the same workspace", private: true, newer: true, otherUser: true},
		{name: "shared access token is current", private: true, newer: true, accessFresh: true},
		{name: "global login does not show newer expiry", private: true},
		{name: "global refresh is unchanged", private: true, newer: true, sameRefresh: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			app.Env.GOOS = "darwin"
			if tc.linux {
				app.Env.GOOS = "linux"
			}
			shared := filepath.Join(app.Env.Home, ".codex")
			global := filepath.Join(shared, "auth.json")
			home := app.codexSharedRunHome("side")
			auth := filepath.Join(home, "auth.json")
			writeFile(t, filepath.Join(shared, "config.toml"), "cli_auth_credentials_store = \"file\"\n")
			expired := app.Now().Add(-time.Hour)
			credential := func(owner, workspace, refresh string, expiry time.Time) string {
				bearer := owner
				if tc.mixedClaims && refresh == "fixture-renewed-refresh" {
					bearer = conflictUser(residentMain)
				}
				payload, _ := quotaLiveLogin(owner, bearer, workspace, expiry)
				return strings.TrimSuffix(string(payload), "}}") + `,"refresh_token":"` + refresh + `"}}`
			}
			captureExpiry := expired
			if tc.accessFresh {
				captureExpiry = app.Now().Add(time.Minute)
			}
			sideUser := conflictUser(residentSide)
			captured := credential(sideUser, residentSide, "fixture-captured-refresh", captureExpiry)
			writeFile(t, global, captured)
			opts := commonOpts{Format: formatJSON}
			mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, "side"), "")
			owner, workspace, globalRefresh, globalExpiry := sideUser, residentSide, "fixture-renewed-refresh", expired
			if tc.newer {
				globalExpiry = app.Now().Add(time.Hour)
			}
			if tc.otherWorkspace {
				workspace = residentMain
			}
			if tc.otherUser {
				owner = conflictUser(residentMain)
			}
			if tc.sameRefresh {
				globalRefresh = "fixture-captured-refresh"
			}
			live := credential(owner, workspace, globalRefresh, globalExpiry)
			writeFile(t, global, live)
			private := captured + "\n"
			if tc.private {
				if tc.independent {
					private = credential(sideUser, residentSide, "fixture-private-refresh", expired)
				}
				if err := os.MkdirAll(home, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, auth, private)
			}
			var ran bool
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				ran = true
				return constants.ExitOK, nil
			})
			code, out := captureStdout(t, func() int {
				return runRun(t.Context(), app, opts, runModeDefault, constants.ToolCodex, "side", []string{"codex", "exec", "fixture"})
			})
			if !tc.wantConflict {
				if code != constants.ExitOK || !ran {
					t.Fatalf("usable or inconclusive login was blocked: exit %d, %s", code, out)
				}
				return
			}
			recovery := "kae relogin codex side"
			if code != constants.ExitAuthMissing || ran || !strings.Contains(out, constants.RunReasonCodexSharedRefreshConflict) || !strings.Contains(out, recovery) {
				t.Fatalf("obsolete captured login was not handled before launch: exit %d, %s", code, out)
			}
			assertNoConflictPII(t, out)
			if strings.Contains(out, "fixture-captured-refresh") || strings.Contains(out, "fixture-renewed-refresh") {
				t.Fatal("diagnostic exposed a refresh token")
			}
			if tc.private {
				if got := readFile(t, auth); got != private {
					t.Fatal("refusal rewrote the managed credential")
				}
			} else if _, err := os.Lstat(auth); !os.IsNotExist(err) {
				t.Fatalf("refusal wrote an obsolete captured credential: %v", err)
			}
			if _, err := os.Stat(filepath.Join(home, codexSharedSeededFile)); err != nil {
				t.Fatalf("refusal did not leave the managed scope ready for relogin: %v", err)
			}
			if got := readFile(t, global); got != live {
				t.Fatal("refusal rewrote the global credential")
			}
			if !tc.private && !tc.linux {
				configureBrowserVerificationFixture(t, app)
				app.Config.Browser.Accounts[constants.ToolCodex]["side"] = "work"
				writeFile(t, app.ConfigPath, fixtureMappedChromeConfig+"side = \"work\"\n")
				next := []byte(credential(sideUser, residentSide, "fixture-independent-login", app.Now().Add(2*time.Hour)))
				report, err := app.reloginManagedCodex(t.Context(), "side",
					func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
						data := filepath.Join(temp, "codex", "auth.json")
						if err := os.WriteFile(data, next, 0o600); err != nil {
							return codex.OfficialQuotaPrincipal{}, err
						}
						principal, _ := (codex.Codex{}).CapturedQuotaPrincipal(next)
						return principal, nil
					})
				if err != nil || report.PreservationID != "" || readFile(t, auth) != string(next) {
					t.Fatalf("scoped login did not initialize the missing managed credential: %v", err)
				}
				if got := readFile(t, global); got != live {
					t.Fatal("scoped login rewrote the global credential")
				}
			}
		})
	}
}

func TestPreparedCodexReloginAppliesAtNextInteractiveLaunch(t *testing.T) {
	for _, replacement := range []string{
		"unchanged store",
		"data root replaced during preservation",
		"payload parent replaced during ready publication",
		"inventory replaced during ready publication",
		"inventory replaced during credential write",
		"inventory replaced by final approval clock",
		"approval expired during final backup read",
		"cancelled cleanup failure",
		"managed home replaced during final backup read",
		"ready record no longer visible during credential write",
	} {
		t.Run(replacement, func(t *testing.T) {
			testPreparedCodexReloginAtLaunch(t, replacement)
		})
	}
}

func testPreparedCodexReloginAtLaunch(t *testing.T, replacement string) {
	t.Helper()
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	if strings.HasPrefix(replacement, "inventory replaced") {
		app.Paths.StateDir = filepath.Join(app.Paths.DataDir, "nested-state")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	configureBrowserVerificationFixture(t, app)
	writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	old := app.sharedCodexCapture(ctx, "main")
	shared := filepath.Join(app.Env.Home, ".codex")
	writeFile(t, filepath.Join(shared, codexSharedConfigFile), "cli_auth_credentials_store = \"file\"\n")
	home := app.codexSharedRunHome("main")
	auth := filepath.Join(home, codexSharedAuthFile)
	writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
	writeFile(t, auth, string(old))
	newGrant := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "new-grant", "fixture-new-token")
	browserCalls := 0
	browser := func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
		browserCalls++
		if err := os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), newGrant, 0o600); err != nil {
			return codex.OfficialQuotaPrincipal{}, err
		}
		principal, _ := (codex.Codex{}).CapturedQuotaPrincipal(newGrant)
		return principal, nil
	}
	if _, err := app.preparedCodexRelogin(ctx, "main", constants.ReloginPrepare, browser); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, auth); got != string(old) {
		t.Fatal("prepare changed the managed store")
	}

	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLocks(lifecycle)
	lease, err := app.acquireNamedLock(codexSharedRunLockName("main"), "fixture lock")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if replacement != "unchanged store" {
		source, err := app.codexSharedSourceHome()
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, codexSharedSourceFile), source)
		data, inventory := app.Paths.DataDir, app.Paths.PreservationsDir()
		backend, err := app.secretBackend()
		if err != nil {
			t.Fatal(err)
		}
		store := app.preservationStore(backend)
		var prior []preservation.Record
		if replacement == "inventory replaced during credential write" {
			origin, _, err := app.codexSharedStoreOrigin(ctx, "main")
			if err != nil {
				t.Fatal(err)
			}
			for _, payload := range []string{"fixture-first", "fixture-second", "fixture-third"} {
				saved, err := store.Save(ctx, origin, []byte(payload), "")
				if err != nil {
					t.Fatal(err)
				}
				prior = append([]preservation.Record{saved.Record}, prior...)
			}
		}
		displaced := inventory
		switch replacement {
		case "data root replaced during preservation":
			displaced = data
		case "managed home replaced during final backup read":
			displaced = home
		}
		sync := patch.SyncFile
		t.Cleanup(func() { patch.SyncFile = sync })
		replaced := false
		moveDirectory := func() {
			if err := os.Rename(displaced, displaced+"-original"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(displaced, "fixture"), "keep")
			replaced = true
		}
		atFinalWrite := func() bool {
			_, err := os.Stat(filepath.Join(home, "auth.lock"))
			return !replaced && err == nil
		}
		switch replacement {
		case "inventory replaced by final approval clock":
			now := app.Now
			app.Now = func() time.Time {
				if atFinalWrite() {
					moveDirectory()
				}
				return now()
			}
		case "managed home replaced during final backup read":
			app.backendForTest = preservationReadHook{Backend: backend, beforeRead: func() {
				if atFinalWrite() {
					moveDirectory()
				}
			}}
		case "approval expired during final backup read", "cancelled cleanup failure":
			hook := preservationReadHook{Backend: backend, beforeRead: func() {
				if atFinalWrite() {
					future := app.Now().Add(time.Hour)
					app.Now = func() time.Time { return future }
					replaced = true
				}
			}}
			if replacement == "cancelled cleanup failure" {
				hook.delete = func() error {
					cancel()
					return os.ErrPermission
				}
			}
			app.backendForTest = hook
		}
		patch.SyncFile = func(f *os.File) error {
			if replaced {
				return sync(f)
			}
			switch replacement {
			case "inventory replaced during ready publication", "payload parent replaced during ready publication":
				if filepath.Base(filepath.Dir(f.Name())) != filepath.Base(inventory) {
					return sync(f)
				}
				var record preservation.Record
				if err := json.Unmarshal([]byte(readFile(t, f.Name())), &record); err != nil {
					t.Fatal(err)
				}
				if record.State != constants.PreservationStateReady {
					return sync(f)
				}
				if replacement == "payload parent replaced during ready publication" {
					var ok bool
					displaced, ok = secret.FileBackendParent(backend, secret.NSPreservation+"/"+record.ID+"/payload")
					if !ok {
						t.Fatal("expected file-backed preservation payload")
					}
				}
			case "inventory replaced during credential write", "ready record no longer visible during credential write":
				if !strings.HasPrefix(filepath.Base(f.Name()), ".kae-auth-") {
					return sync(f)
				}
			case "inventory replaced by final approval clock", "managed home replaced during final backup read", "approval expired during final backup read", "cancelled cleanup failure":
				return sync(f)
			}
			if replacement == "ready record no longer visible during credential write" {
				records, err := preservation.ListRecords(inventory)
				if err != nil || len(records) != 1 || records[0].State != constants.PreservationStateReady {
					t.Fatalf("expected one published record: %v, %v", records, err)
				}
				if err := os.Rename(filepath.Join(inventory, records[0].ID+".json"), displaced+"-original.json"); err != nil {
					t.Fatal(err)
				}
				replaced = true
			} else {
				moveDirectory()
			}
			return sync(f)
		}
		if replacement == "data root replaced during preservation" {
			_, err = prepareCodexSharedRunFixture(t, app, "main", codexTUILaunch{browserLogin: browser})
		} else {
			fence, lockErr := app.lockCodexStoreFence(ctx, "main")
			if lockErr != nil {
				t.Fatal(lockErr)
			}
			defer fence.lease.Release()
			defer fence.close()
			report, applied, applyErr := app.applyPendingManagedCodexLoginUnderLease(ctx, "main", fence)
			keepID := replacement == "managed home replaced during final backup read"
			if applied || (report.PreservationID != "") != keepID {
				t.Fatalf("reported an applied approval or a displaced copy: %+v", report)
			}
			if keepID {
				if _, payload, err := store.Load(ctx, report.PreservationID); err != nil || string(payload) != string(old) {
					t.Fatalf("backup became unavailable after home displacement: %v", err)
				}
			}
			err = applyErr
		}
		patch.SyncFile = sync
		if replacement == "cancelled cleanup failure" {
			records, inventoryErr := preservation.ListRecords(inventory)
			if !replaced || ctx.Err() == nil || err == nil || !strings.Contains(err.Error(), "preservation inventory is incomplete") ||
				readFile(t, auth) != string(old) || inventoryErr != nil || len(records) != 1 || records[0].State != constants.PreservationStateDeleting {
				t.Fatalf("cancelled cleanup did not report the incomplete inventory: %v, %v", err, inventoryErr)
			}
			return
		}
		if replacement == "approval expired during final backup read" {
			records, inventoryErr := preservation.ListRecords(inventory)
			if !replaced || err != nil || browserCalls != 1 || readFile(t, auth) != string(old) ||
				inventoryErr != nil || len(records) != 0 {
				t.Fatalf("expired approval changed the live credential or inventory: %v, %v", err, inventoryErr)
			}
			return
		}
		original := displaced + "-original"
		if !replaced || exitOf(err) != constants.ExitUnsafeRefused || browserCalls != 1 {
			t.Fatalf("replaced root was not refused during startup: %v (browser calls: %d)", err, browserCalls)
		}
		if replacement != "ready record no longer visible during credential write" {
			entries, err := os.ReadDir(displaced)
			if err != nil || len(entries) != 1 || entries[0].Name() != "fixture" ||
				readFile(t, filepath.Join(displaced, "fixture")) != "keep" {
				t.Fatalf("replacement directory entries = %v, %v", entries, err)
			}
		}
		switch displaced {
		case data:
			auth = app.codexSharedPathAt(original, auth)
		case home:
			auth = filepath.Join(original, codexSharedAuthFile)
		}
		if got := readFile(t, auth); got != string(old) {
			t.Fatal("startup applied an approval after its preservation became unavailable")
		}
		payloadMoved := replacement == "payload parent replaced during ready publication"
		if displaced == data || payloadMoved || strings.HasPrefix(replacement, "inventory replaced") {
			metadata := inventory
			if displaced == inventory {
				metadata = original
			}
			records, err := preservation.ListRecords(metadata)
			if err != nil || !slices.Equal(records, prior) {
				t.Fatalf("displaced save changed the prior inventory: %v, %v", records, err)
			}
		}
		if displaced == data || payloadMoved {
			if payloadMoved {
				entries, err := os.ReadDir(original)
				if err != nil || len(entries) != 0 {
					t.Fatalf("displaced payload was left behind: %v, %v", entries, err)
				}
			}
			origin := preservation.Origin{
				Directory: app.Env.Home, Tool: constants.ToolCodex, BoundAccount: "side",
				Mode: constants.ReloginScopeSharedRun, ConfigDir: app.Env.Home,
				Locator: preservation.Locator{Name: "credential", Kind: constants.KindFile, Target: auth},
			}
			if _, err := app.preservationStore(backend).Save(ctx, origin, []byte("fixture-other"), ""); err != nil {
				t.Fatalf("displaced save blocked the next origin: %v", err)
			}
		}
		return
	}
	if _, err := prepareCodexSharedRunFixture(t, app, "main", codexTUILaunch{browserLogin: browser}); err != nil {
		t.Fatal(err)
	}
	if browserCalls != 1 || readFile(t, auth) != string(newGrant) {
		t.Fatalf("startup failed to apply the approval without reopening the browser, calls = %d", browserCalls)
	}
}

type preservationReadHook struct {
	secret.Backend
	beforeRead func()
	delete     func() error
}

func (b preservationReadHook) Delete(ctx context.Context, key string) error {
	if b.delete != nil && strings.HasPrefix(key, secret.NSPreservation+"/") {
		return b.delete()
	}
	return b.Backend.Delete(ctx, key)
}

func (b preservationReadHook) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if strings.HasPrefix(key, secret.NSPreservation+"/") {
		b.beforeRead()
	}
	return b.Backend.Get(ctx, key)
}
