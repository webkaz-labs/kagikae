package cmd

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const claudeChromeProfileEnv = "KAE_CLAUDE_CHROME_LOGIN_PROFILE"

func (app *App) claudeLoginBrowserEnv(tool, account string) []string {
	if app.Env.GOOS != "darwin" || tool != constants.ToolClaude {
		return nil
	}
	profile := app.reloginChromeProfile(tool, account)
	if profile == nil {
		return app.clearClaudeLoginBrowserEnv(tool)
	}
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) || strings.Contains(executable, ":") {
		warnf("could not set the Chrome browser for %s/%s", tool, account)
		return app.clearClaudeLoginBrowserEnv(tool)
	}
	if profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		warnf("Chrome profile %s (%s) is unavailable for %s/%s", profile.Alias, profile.Directory, tool, account)
	}
	// Record which opener belongs to the mapping so nested launches can drop it
	// without dropping a user override, even when they use different kae binaries.
	return []string{"BROWSER=" + executable, claudeChromeProfileEnv + "=" + profile.Directory + "\n" + executable}
}

func (app *App) clearClaudeLoginBrowserEnv(tool string) []string {
	if tool != constants.ToolClaude || app.Env.GOOS != "darwin" {
		return nil
	}
	_, opener, ok := strings.Cut(app.Env.Getenv(claudeChromeProfileEnv), "\n")
	if !ok {
		return nil
	}
	if app.Env.Getenv("BROWSER") == opener {
		return []string{claudeChromeProfileEnv, "BROWSER"}
	}
	return []string{claudeChromeProfileEnv}
}

// claudeBrowserRequest handles the one-URL invocation Claude makes through
// BROWSER, including after kae run has replaced itself with the Claude process.
func claudeBrowserRequest(ctx context.Context, args []string) (int, bool) {
	directory, _, mapped := strings.Cut(os.Getenv(claudeChromeProfileEnv), "\n")
	if runtime.GOOS != "darwin" || !mapped || len(args) != 1 ||
		!strings.Contains(args[0], "://") {
		return 0, false
	}
	raw := args[0]
	link, err := url.Parse(raw)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") ||
		link.Hostname() == "" || link.User != nil || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return constants.ExitUsage, true
	}
	if claude.IsBrowserLoginURL(link) {
		home, err := os.UserHomeDir()
		if err != nil || openChromeProfile(ctx, home, directory, raw) != nil {
			warnf("could not open the selected Chrome profile for Claude login")
			return constants.ExitUnsupported, true
		}
		return constants.ExitOK, true
	}
	openCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	_, code := runner.QueryBounded(openCtx, "/usr/bin/open", raw)
	return code, true
}
