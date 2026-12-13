package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestCurrentRunAccount(t *testing.T) {
	env := map[string]string{}
	app := testApp(t, env)
	root := app.Env.Home
	outer := filepath.Join(root, "project")
	inner := filepath.Join(outer, "nested")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(inner)
	ctx := t.Context()
	check := func(tool, want string, code int) {
		t.Helper()
		got, err := app.currentRunAccount(ctx, tool)
		if got != want || exitOf(err) != code {
			t.Fatalf("%s: account = %q, error = %v, want %q with exit %d", tool, got, err, want, code)
		}
	}
	check("claude", "", constants.ExitOK)
	check("codex", "", constants.ExitOK)
	st := &state.State{Active: map[string]string{"claude": "main", "codex": "main"}}
	save := func() {
		t.Helper()
		if err := state.Save(app.Paths.StateFile(), st); err != nil {
			t.Fatal(err)
		}
	}
	save()
	check("claude", "main", constants.ExitOK)
	check("codex", "main", constants.ExitOK)
	st.Active["codex"] = "side"
	save()
	check("codex", "side", constants.ExitOK)

	claudeHome := filepath.Join(root, "bound-claude")
	fragment := renderDirFragment("", constants.ModeIsolated, []isolationEntry{
		{Tool: "claude", Account: "side", Dir: claudeHome, EnvVar: "CLAUDE_CONFIG_DIR"},
	}, nil, nil)
	writeFile(t, filepath.Join(outer, fragmentRelPath), fragment)
	check("claude", "", constants.ExitUnsafeRefused)
	check("codex", "side", constants.ExitOK)

	env["CLAUDE_CONFIG_DIR"] = claudeHome
	check("claude", "", constants.ExitOK)
	st.Synced = map[string]string{"codex": "side"}
	save()
	check("codex", "", constants.ExitUnsafeRefused)
	env["CODEX_HOME"] = filepath.Join(root, "custom-codex")
	check("codex", "", constants.ExitOK)

	managedClaude := app.Paths.ClaudeSharedRunDir("main")
	if err := os.MkdirAll(managedClaude, 0o700); err != nil {
		t.Fatal(err)
	}
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(root, "alias")
	if err := os.Symlink(managedClaude, env["CLAUDE_CONFIG_DIR"]); err != nil {
		t.Fatal(err)
	}
	check("claude", "", constants.ExitUnsafeRefused)
	delete(env, "CLAUDE_CONFIG_DIR")
	env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = managedClaude
	check("claude", "", constants.ExitUnsafeRefused)
	delete(env, "CLAUDE_SECURESTORAGE_CONFIG_DIR")
	alternate := filepath.Join(filepath.Dir(managedClaude), strings.ToUpper(filepath.Base(managedClaude)))
	if samePath(managedClaude, alternate) {
		env["CLAUDE_CONFIG_DIR"] = alternate
		check("claude", "", constants.ExitUnsafeRefused)
	}
	managedCodex := app.codexSharedRunHome("main")
	if err := os.MkdirAll(managedCodex, 0o700); err != nil {
		t.Fatal(err)
	}
	env["CODEX_HOME"] = managedCodex
	env[constants.EnvKaeAccount] = "codex/main"
	check("codex", "", constants.ExitUnsafeRefused)
}

func TestCurrentCodexLaunchUsesPrivateLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	base := filepath.Join(app.Env.Home, ".codex")
	writeFile(t, filepath.Join(base, "config.toml"), "cli_auth_credentials_store = \"file\"\n")
	now := time.Now()
	global := string(runningCodexLoginFixture(now, now.Add(time.Hour), "fixture-global", "fixture-refresh-global"))
	ctx := t.Context()
	writeFile(t, filepath.Join(base, "auth.json"), global)
	mustExit(t, constants.ExitOK, runCapture(ctx, app, commonOpts{Format: formatText}, "codex", "main"), "")
	writeSnapshotPayload(t, app, "codex", "main", codexChatGPTAuth(residentMain, "unverified-owner"))
	launches := 0
	withInteractive(t, func(_ context.Context, env []string, binary string, args ...string) (int, error) {
		launches++
		home, err := filepath.EvalSymlinks(app.codexSharedRunHome("main"))
		if err != nil {
			t.Fatal(err)
		}
		if binary != "codex" || !slices.Equal(args, []string{"--no-daemon", "prompt with spaces"}) ||
			!slices.Equal(env, []string{"CODEX_HOME=" + home, "KAE_ACCOUNT=codex/main"}) {
			t.Fatalf("launch = %q %v with %v", binary, args, env)
		}
		return 37, nil
	})
	run := func(args ...string) (int, string) {
		code := 0
		var out, stderr string
		withStdin(t, "", func() {
			code, out, stderr = captureBoth(t, func() int { return cmdRun(ctx, args, testNewApp) })
		})
		return code, out + stderr
	}
	home := app.codexSharedRunHome("main")
	privateFile := filepath.Join(home, "auth.json")
	marker := filepath.Join(home, codexSharedSeededFile)
	code, out := run("--current", "codex")
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unverified owner initialized the private login store: %v", err)
	}
	writeSnapshotPayload(t, app, "codex", "main", global)
	authLock := filepath.Join(home, "auth.lock")
	if err := os.MkdirAll(authLock, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out = run("--current", "codex")
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused launch initialized the private login store: %v", err)
	}
	if err := os.Remove(authLock); err != nil {
		t.Fatal(err)
	}
	code, out = run("--current", "codex", "--", "--no-daemon", "prompt with spaces")
	mustExit(t, constants.ExitAuthMissing, code, out)
	if !strings.Contains(out, "kae relogin codex main --scope shared-config") {
		t.Fatalf("missing recovery guidance: %s", out)
	}
	if _, err := os.Stat(privateFile); !errors.Is(err, fs.ErrNotExist) || launches != 0 {
		t.Fatalf("unprepared launch seeded auth or ran Codex: %v, launches = %d", err, launches)
	}
	target, err := app.reloginCodexSharedTarget(ctx, "main")
	if err != nil || target.scope != constants.ReloginScopeSharedRun {
		t.Fatalf("missing private login cannot be initialized through relogin: %v, %v", target.scope, err)
	}

	private := string(runningCodexLoginFixture(now, now.Add(time.Hour), "fixture-private", "fixture-refresh-private"))
	writeFile(t, privateFile, private)
	code, out = run("--current", "codex", "--", "--no-daemon", "prompt with spaces")
	mustExit(t, 37, code, out)
	code, out = run("--shared-config", "codex", "main", "--", "codex", "--no-daemon", "prompt with spaces")
	mustExit(t, 37, code, out)
	if launches != 2 || readFile(t, privateFile) != private || readFile(t, filepath.Join(base, "auth.json")) != global {
		t.Fatal("the two launches did not share the same private login or a credential changed during launch")
	}
}

func TestSharedLoginShellForwardsArgumentsAndExit(t *testing.T) {
	dir := t.TempDir()
	kae := filepath.Join(dir, "kae")
	if err := os.WriteFile(kae, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\nexit 37\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " is unavailable")
			}
			code, script := captureStdout(t, func() int {
				return cmdCompletion(t.Context(), []string{shell, "--shared-login"}, testNewApp)
			})
			mustExit(t, constants.ExitOK, code, script)
			if shell == "zsh" {
				script = "function compdef { :; }\n" + script
			}
			script += "claude 'with spaces' '' '*' -- '--literal'\n"
			if shell == "fish" {
				script += "if test $status -ne 37; exit 1; end\n"
			} else {
				script += "if [ \"$?\" -ne 37 ]; then exit 1; fi\n"
			}
			script += "codex 'with spaces' '' '*' -- '--literal'\n"
			command := exec.CommandContext(t.Context(), path, "-c", script)
			command.Dir = dir
			command.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir}
			out, err := command.Output()
			if command.ProcessState == nil || command.ProcessState.ExitCode() != 37 {
				t.Fatalf("exit=%v: %v", command.ProcessState, err)
			}
			const arguments = ">\n<-->\n<with spaces>\n<>\n<*>\n<-->\n<--literal>\n"
			want := "<run>\n<--current>\n<claude" + arguments + "<run>\n<--current>\n<codex" + arguments
			if string(out) != want {
				t.Fatalf("argv = %q, want %q", out, want)
			}
		})
	}
}
