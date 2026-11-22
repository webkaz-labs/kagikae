package lunacheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProbeCommandIsolation(t *testing.T) {
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", "/ambient")
	t.Setenv("CODEX_HOME", "/ambient/codex")
	t.Setenv("CODEX_SQLITE_HOME", "/ambient/sqlite")
	t.Setenv("PATH", "/ambient/bin")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("OPENAI_API_KEY", "ambient-api-key")
	t.Setenv("ACCESS_TOKEN", "ambient-plan-token")

	const token = "fictional-plan-token"
	cmd, err := probeCommand(t.Context(), executable, root, token, "http://127.0.0.1:12345/v1")
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + filepath.Join(root, "home"),
		"CODEX_HOME=" + filepath.Join(root, "codex"),
		"CODEX_SQLITE_HOME=" + filepath.Join(root, "sqlite"),
		"TMPDIR=" + filepath.Join(root, "tmp"),
		"ACCESS_TOKEN=" + token,
	}
	if !slices.Equal(cmd.Env, wantEnv) || cmd.Dir != filepath.Join(root, "work") {
		t.Fatal("dedicated command did not use the isolated environment")
	}
	for _, name := range []string{"home", "codex", "sqlite", "work", "tmp"} {
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s is not a private directory: %v", name, err)
		}
		files, err := os.ReadDir(path)
		if err != nil || len(files) != 0 {
			t.Fatalf("%s is not empty: %v", name, err)
		}
	}
	if slices.ContainsFunc(cmd.Args, func(arg string) bool { return strings.Contains(arg, token) }) {
		t.Fatal("grant appeared in the command line")
	}
	for _, setting := range []string{
		`model_provider="openai_chatgpt_plan"`,
		`model_providers.openai_chatgpt_plan.base_url="http://127.0.0.1:12345/v1"`,
		`model_providers.openai_chatgpt_plan.env_key="ACCESS_TOKEN"`,
		"model_providers.openai_chatgpt_plan.request_max_retries=0",
		"model_providers.openai_chatgpt_plan.stream_max_retries=0",
		`cli_auth_credentials_store="file"`,
	} {
		if !slices.Contains(cmd.Args, setting) {
			t.Errorf("missing command setting %s", setting)
		}
	}
}

func TestProbeCommandRejectsNonFixtureProvider(t *testing.T) {
	for _, endpoint := range []string{
		"https://api.openai.com/v1",
		"http://127.0.0.1/v1",
		"http://127.0.0.1:12345/v1?extra=yes",
		"http://127.0.0.1:12345/v2",
	} {
		if _, err := probeCommand(t.Context(), "/bin/sh", t.TempDir(), "fictional-token", endpoint); !errors.Is(err, ErrUnverified) {
			t.Fatalf("unexpected provider allowed: %s", endpoint)
		}
	}
}

func TestProbeWorkspaceIgnoresAmbientTempDirectory(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	root, err := newProbeWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	scratch, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(root) != scratch {
		t.Fatal("temporary workspace was outside the system scratch directory")
	}
}

func TestRunProbeCommandReapsCanceledProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "while read -r line; do :; done")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir}
	catalog := accountCatalog{accessToken: "fictional-token", transport: catalogRoundTrip(func(*http.Request) (*http.Response, error) {
		if cmd.Process == nil {
			t.Fatal("catalog check ran before the test child started")
		}
		cancel()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`,
		))}, nil
	})}
	err := runProbeCommand(ctx, cmd, catalog, []string{scope})
	if !errors.Is(err, ErrUnverified) || cmd.ProcessState == nil {
		t.Fatalf("got error %v with process state %v, want rejection and wait completion", err, cmd.ProcessState)
	}
}
