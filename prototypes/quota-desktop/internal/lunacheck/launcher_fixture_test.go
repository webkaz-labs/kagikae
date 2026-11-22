package lunacheck

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const planTokenEnv = "ACCESS_TOKEN"

func newProbeWorkspace() (string, error) {
	// A caller-controlled TMPDIR could place the disposable workdir inside an
	// existing repository, where Codex can discover ancestor instructions.
	scratch, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		return "", ErrUnverified
	}
	return os.MkdirTemp(scratch, "kae-luna-check-")
}

func absoluteBinaryPath(binary string) bool {
	return filepath.IsAbs(binary) && filepath.Clean(binary) == binary
}

// probeCommand prepares a disposable installed-CLI test. The fixture supplies
// the trusted executable, a fictional grant and OS confinement.
func probeCommand(ctx context.Context, binary, root, token, providerURL string) (*exec.Cmd, error) {
	if ctx.Err() != nil || !absoluteBinaryPath(binary) || !filepath.IsAbs(root) || !validPlanToken(token) || !loopbackProvider(providerURL) {
		return nil, ErrUnverified
	}

	home := filepath.Join(root, "home")
	codexHome := filepath.Join(root, "codex")
	sqliteHome := filepath.Join(root, "sqlite")
	workdir := filepath.Join(root, "work")
	temp := filepath.Join(root, "tmp")
	for _, dir := range []string{home, codexHome, sqliteHome, workdir, temp} {
		if os.Mkdir(dir, 0o700) != nil {
			return nil, ErrUnverified
		}
	}

	provider := "model_providers." + planProvider + "."
	cmd := exec.CommandContext(
		ctx, binary, "app-server", "--listen", "stdio://",
		"-c", "model_provider="+strconv.Quote(planProvider),
		"-c", provider+`name="ChatGPT plan"`,
		"-c", provider+"base_url="+strconv.Quote(providerURL),
		"-c", provider+"env_key="+strconv.Quote(planTokenEnv),
		"-c", provider+`wire_api="responses"`,
		"-c", provider+"requires_openai_auth=false",
		"-c", provider+"supports_websockets=false",
		"-c", provider+"request_max_retries=0",
		"-c", provider+"stream_max_retries=0",
		"-c", `cli_auth_credentials_store="file"`,
		"-c", `mcp_oauth_credentials_store="file"`,
		"-c", "analytics.enabled=false",
		"-c", "project_doc_max_bytes=0",
		"-c", "skills.include_instructions=false",
		"-c", "features.hooks=false",
		"-c", "features.apps=false",
		"-c", "features.plugins=false",
		"-c", "features.multi_agent=false",
		"-c", `otel.exporter="none"`,
		"-c", `otel.metrics_exporter="none"`,
		"-c", `otel.trace_exporter="none"`,
	)
	cmd.Dir = workdir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + home,
		"CODEX_HOME=" + codexHome,
		"CODEX_SQLITE_HOME=" + sqliteHome,
		"TMPDIR=" + temp,
		planTokenEnv + "=" + token,
	}
	return cmd, nil
}

func runProbeCommand(ctx context.Context, cmd *exec.Cmd, catalog accountCatalog, scopes []string) (result error) {
	childInput, stdin, err := os.Pipe()
	if err != nil {
		return ErrUnverified
	}
	defer stdin.Close()
	defer childInput.Close()
	stdout, childOutput, err := os.Pipe()
	if err != nil {
		return ErrUnverified
	}
	defer stdout.Close()
	defer childOutput.Close()
	cmd.Stdin, cmd.Stdout = childInput, childOutput
	// With no stderr writer, os/exec sends stderr directly to the null device.
	if cmd.Start() != nil {
		return ErrUnverified
	}
	defer func() {
		// The app server can remain waiting for work after a completed turn.
		killErr := cmd.Process.Kill()
		_ = cmd.Wait()
		if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) || ctx.Err() != nil {
			result = ErrUnverified
		}
	}()
	_ = childInput.Close()
	_ = childOutput.Close()
	return checkDedicatedStdio(ctx, catalog, scopes, stdin, stdout)
}

func loopbackProvider(raw string) bool {
	base, err := url.Parse(raw)
	if err != nil || base.Scheme != "http" || base.User != nil || base.Hostname() != "127.0.0.1" ||
		base.EscapedPath() != "/v1" || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return false
	}
	port, err := strconv.ParseUint(base.Port(), 10, 16)
	return err == nil && port > 0
}

func validPlanToken(token string) bool {
	return token != "" && !strings.ContainsFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	})
}
