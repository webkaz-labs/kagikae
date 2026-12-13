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
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	claudeChromeProfileEnv      = "KAE_CLAUDE_CHROME_LOGIN_PROFILE"
	claudeChromeFocusEnv        = "KAE_CLAUDE_CHROME_FOCUS_CONFIG"
	claudeDedicatedChromePrefix = "dedicated:"
	// claudeChromeReviewTargetEnv names the account and configuration that the
	// opener rechecks for a reviewed Overview login.
	claudeChromeReviewTargetEnv = "KAE_CLAUDE_CHROME_REVIEW_TARGET"
)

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
	selector := claudeChromeSelector(profile, account)
	var configPath string
	if profile.Dedicated {
		configPath, _ = filepath.Abs(app.ConfigPath)
		if profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
			warnf("Dedicated Chrome profile is unavailable. Run kae relogin %s %s --setup-browser.", tool, account)
		}
	} else if profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		warnf("Chrome profile %s (%s) is unavailable for %s/%s", profile.Alias, profile.Directory, tool, account)
	}
	// Record which opener belongs to the mapping so nested launches can drop it
	// without dropping a user override, even when they use different kae binaries.
	metadata := selector + "\n" + executable
	env := []string{"BROWSER=" + executable, claudeChromeProfileEnv + "=" + metadata}
	if configPath != "" {
		env = append(env, claudeChromeFocusEnv+"="+metadata+"\n"+configPath)
	} else if app.Env.Getenv(claudeChromeFocusEnv) != "" {
		env = append(env, claudeChromeFocusEnv)
	}
	return env
}

func claudeChromeSelector(profile *reloginChromeProfile, account string) string {
	if profile.Dedicated {
		return claudeDedicatedChromePrefix + account + ":" + profile.dedicatedID
	}
	return profile.Directory
}

// reviewedClaudeBrowserSelection rechecks a reviewed global Overview login at
// the opener: the configuration must still match the review and select the
// Chrome profile that the login was given. Launches without the target pass.
func reviewedClaudeBrowserSelection(ctx context.Context, getenv func(string) string, selector string, newApp func(string) *App) bool {
	target := getenv(claudeChromeReviewTargetEnv)
	if target == "" {
		return true
	}
	name, configPath, ok := strings.Cut(target, "\n")
	if !ok || name == "" || !filepath.IsAbs(configPath) {
		return false
	}
	current, ok := newApp(configPath).reviewedChromeSelection(withOrdinaryClaudeReview(ctx), constants.ToolClaude, name, getenv(reviewedChromeProfileEnv))
	if !ok {
		return false
	}
	profile := current.reloginChromeProfile(constants.ToolClaude, name)
	return profile != nil && profile.DirectoryStatus == constants.ReloginChromeDirectoryPresent &&
		claudeChromeSelector(profile, name) == selector
}

func (app *App) clearClaudeLoginBrowserEnv(tool string) []string {
	if tool != constants.ToolClaude || app.Env.GOOS != "darwin" {
		return nil
	}
	var env []string
	if app.Env.Getenv(claudeChromeFocusEnv) != "" {
		env = append(env, claudeChromeFocusEnv)
	}
	if app.Env.Getenv(claudeChromeReviewTargetEnv) != "" {
		env = append(env, claudeChromeReviewTargetEnv)
	}
	_, opener, ok := strings.Cut(app.Env.Getenv(claudeChromeProfileEnv), "\n")
	if !ok {
		return env
	}
	env = append(env, claudeChromeProfileEnv)
	if app.Env.Getenv("BROWSER") == opener {
		env = append(env, "BROWSER")
	}
	return env
}

// claudeBrowserRequest handles the one-URL invocation Claude makes through
// BROWSER, including after kae run has replaced itself with the Claude process.
func claudeBrowserRequest(ctx context.Context, args []string, newApp func(string) *App) (int, bool) {
	metadata := os.Getenv(claudeChromeProfileEnv)
	directory, _, mapped := strings.Cut(metadata, "\n")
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
		configPath, matched := strings.CutPrefix(os.Getenv(claudeChromeFocusEnv), metadata+"\n")
		if !matched {
			configPath = ""
		}
		if err != nil || !reviewedClaudeBrowserSelection(ctx, os.Getenv, directory, newApp) ||
			openClaudeLoginProfile(ctx, home, directory, raw, configPath) != nil {
			warnf("could not open the selected Chrome profile for Claude login")
			return constants.ExitUnsupported, true
		}
		return constants.ExitOK, true
	}
	if os.Getenv(claudeChromeReviewTargetEnv) != "" {
		// A reviewed login opens only the recognized approval page, in its profile.
		warnf("could not open the selected Chrome profile for Claude login")
		return constants.ExitUnsupported, true
	}
	openCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	_, code := runner.QueryBounded(openCtx, runner.SystemDir, "/usr/bin/open", raw)
	return code, true
}

func openClaudeLoginProfile(ctx context.Context, home, selector, url, configPath string) error {
	if dedicated, ok := strings.CutPrefix(selector, claudeDedicatedChromePrefix); ok {
		name, id, ok := strings.Cut(dedicated, ":")
		if !ok || !validDedicatedChromeHex(id, dedicatedChromeProfileIDSize) {
			return os.ErrInvalid
		}
		return openDedicatedChromeProfile(ctx, paths.Resolve(os.Getenv, home), constants.ToolClaude, name, id, url, configPath)
	}
	return openChromeProfile(ctx, home, selector, url)
}
