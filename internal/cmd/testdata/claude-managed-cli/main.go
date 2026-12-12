package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/cmd"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const authorizeURL = "https://claude.ai/oauth/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A43123%2Fcallback"

func main() {
	if status, ok := runner.ExecLockGuard(os.Args[1:]); ok {
		os.Exit(status)
	}
	apply := []string{"relogin", "claude", "main", "--json", "--scope", "shared-config"}
	launch := []string{"run", "--no-prompt", "--json", "claude", "main", "--", "claude", "fixture-launch"}
	isLaunch := slices.Equal(os.Args[1:], launch)
	home := os.Getenv("HOME")
	temp := os.Getenv("TMPDIR")
	binary, err := os.Executable()
	// Smoke runner puts the binary and the provider fixture in HOME/tmp.
	if err != nil || !filepath.IsAbs(home) || temp != filepath.Join(home, "tmp") ||
		filepath.Dir(binary) != temp {
		os.Exit(64)
	}
	if !isLaunch && !slices.Equal(os.Args[1:], apply) {
		os.Exit(64)
	}
	runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
		name, args, env := req.Name, req.Args, req.Env
		if req.Dir == runner.SystemDir && name == "/usr/bin/security" && len(args) == 5 && args[0] == "find-generic-password" &&
			args[1] == "-s" && strings.HasPrefix(args[2], "Claude Code-credentials-") &&
			len(args[2]) == len("Claude Code-credentials-")+8 && args[3] == "-a" && args[4] == "main" &&
			slices.Contains(env, "HOME="+home) {
			return "", keychain.NotFoundMarker, 44
		}
		return "", "unexpected fixture command", 1
	}
	runner.QueryBounded = func(_ context.Context, dir, name string, args ...string) (string, int) {
		want := []string{"-n", "-a", "/Applications/Google Chrome.app", "--args",
			"--user-data-dir=" + filepath.Join(home, "Library/Application Support/Google/Chrome"),
			"--profile-directory=Profile 2", authorizeURL}
		if isLaunch || dir != runner.SystemDir || name != "/usr/bin/open" || !slices.Equal(args, want) {
			return "", 1
		}
		return "", 0
	}
	os.Exit(cmd.Root(os.Args[1:]))
}
