package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const reloginChromeDataRoot = "Library/Application Support/Google/Chrome"

type reloginChromeProfile struct {
	Alias                      string `json:"alias"`
	Directory                  string `json:"directory"`
	DirectoryStatus            string `json:"directory_status"`
	Dedicated                  bool   `json:"dedicated,omitempty"`
	PrepareOnRelogin           bool   `json:"prepare_on_relogin,omitempty"`
	ApprovalPending            bool   `json:"approval_pending,omitempty"`
	tool, account, dedicatedID string
}

const reviewedChromeProfileEnv = "KAE_RELOGIN_REVIEWED_CHROME_PROFILE"

func (app *App) reloginReviewTarget(ctx context.Context, tool, name string) string {
	return reloginReviewTargetID(app.reloginReviewTargetParts(ctx, tool, name))
}

func reloginReviewTargetID(target, selector string) string {
	if target == "" || selector == "" {
		return target
	}
	return reloginReviewDigest(target, selector)
}

func (app *App) reloginReviewTargetParts(ctx context.Context, tool, name string) (target, selector string) {
	if ordinary, ok := ctx.Value(ordinaryCodexReloginTargetKey{}).(ordinaryCodexReloginReview); ok && tool == constants.ToolCodex {
		if name == ordinary.name && ordinary.current(ctx) {
			return ordinary.reviewID(), ""
		}
		return "", ""
	}
	dataDir, err := app.claudeNativeDataDir()
	if err != nil || ctx.Err() != nil {
		return "", ""
	}
	roots := app.Paths
	roots.DataDir = dataDir
	source := quotaSourceFile{root: app.claudeNativeData, allowMissingParent: true}
	metadata, err := source.read(ctx, filepath.Join(roots.AccountDir(tool, name), "account.toml"), true)
	if err != nil {
		return "", ""
	}
	store := ""
	switch tool {
	case constants.ToolCodex:
		store = app.codexSharedPathAt(dataDir, app.codexSharedRunHome(name))
	case constants.ToolClaude:
		if ordinaryClaudeReviewed(ctx) {
			// The ordinary login has no kae-owned store directory to observe, so
			// the review covers the registration. The login flow rechecks the
			// global selection under its locks.
			selector = constants.ReloginScopeGlobal
			break
		}
		// The selector reviewed is the one the login publishes into, under the
		// account's own name; the store is the login it replaces, which a
		// rename can leave under an earlier name.
		ownSelection, err := app.claudeNativeSelection(app.Paths.ClaudeSharedRunDir(name))
		if err != nil {
			return "", ""
		}
		loginHome, err := app.claudeLoginHome(name)
		if err != nil {
			return "", ""
		}
		loginSelection, err := app.claudeNativeSelection(loginHome)
		if err != nil {
			return "", ""
		}
		selector, store = ownSelection.reviewID, loginSelection.generation.path
	}
	directory := reloginReviewedDirectory(dataDir)
	if directory == "" {
		return "", ""
	}
	if store != "" {
		storeID := reloginReviewedDirectory(store)
		if storeID == "" {
			return "", ""
		}
		directory += "\x00" + storeID
	}
	if !source.current(ctx) {
		return "", ""
	}
	observation := fmt.Sprintf("%d:%d:%x", source.file.Dev, source.file.Ino, sha256.Sum256(metadata))
	return reloginReviewDigest(directory, observation), selector
}

func claudeReloginSelectorID(root *os.File, path string) (string, error) {
	var st unix.Stat_t
	if !statPrivateClaudeNativeDir(root, &st) {
		return "", os.ErrInvalid
	}
	return fmt.Sprintf("%s:%d:%d", path, st.Dev, st.Ino), nil
}

func reloginReviewedDirectory(path string) string {
	var info unix.Stat_t
	if unix.Lstat(path, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", path, info.Dev, info.Ino)
}

func reloginReviewDigest(parts ...string) string {
	hash := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(hash[:])
}

func (app *App) chromeProfileReview(ctx context.Context, profile *reloginChromeProfile) string {
	if profile == nil {
		return ""
	}
	var directory string
	if profile.DirectoryStatus == constants.ReloginChromeDirectoryPresent {
		path := filepath.Join(app.Env.Home, reloginChromeDataRoot, profile.Directory)
		if profile.Dedicated {
			var err error
			path, err = verifiedDedicatedChromeRoot(ctx, app.Paths, profile.tool, profile.account, profile.dedicatedID)
			if err != nil {
				return ""
			}
		}
		directory = reloginReviewedDirectory(path)
		if directory == "" {
			return ""
		}
		if profile.Dedicated {
			actual := filepath.Join(path, "Default")
			if child := reloginReviewedDirectory(actual); child != "" {
				directory += "\x00" + child
			} else if _, err := os.Lstat(actual); !errors.Is(err, fs.ErrNotExist) {
				return ""
			}
		}
	}
	return chromeProfileReviewDigest(profile, directory)
}

func chromeProfileReviewDigest(profile *reloginChromeProfile, directory string) string {
	return reloginReviewDigest(profile.tool, profile.account, profile.Alias, profile.Directory, profile.DirectoryStatus, profile.dedicatedID, directory)
}

func (app *App) chromeReviewID(ctx context.Context, profile *reloginChromeProfile) string {
	chrome := app.chromeProfileReview(ctx, profile)
	if chrome == "" {
		return ""
	}
	target := app.reloginReviewTarget(ctx, profile.tool, profile.account)
	if target == "" {
		return ""
	}
	return reloginReviewDigest(target, chrome)
}

func (app *App) checkReviewedChromeProfile(ctx context.Context, tool, name string) error {
	expected := app.Env.Getenv(reviewedChromeProfileEnv)
	if expected == "" || app.matchesChromeReview(ctx, tool, name, expected) {
		return nil
	}
	return errReviewedChromeProfileChanged()
}

func (app *App) matchesChromeReview(ctx context.Context, tool, name, expected string) bool {
	_, ok := app.reviewedChromeSelection(ctx, tool, name, expected)
	return ok
}

// reviewedChromeSelection loads the current configuration once and returns the
// App holding it when it still matches the review.
func (app *App) reviewedChromeSelection(ctx context.Context, tool, name, expected string) (*App, bool) {
	if !validDedicatedChromeHex(expected, sha256.Size) {
		return nil, false
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil || ctx.Err() != nil {
		return nil, false
	}
	current := *app
	current.Config = cfg
	return &current, current.chromeReviewID(ctx, current.previewReloginChromeProfile(ctx, tool, name)) == expected
}

func errReviewedChromeProfileChanged() *cmdError {
	return errf(constants.ExitUnsafeRefused, "The account, login store, or Chrome profile changed. Review the re-login again.").
		withReason(constants.ReloginReasonBrowserProfileChanged)
}

func (app *App) configuredChromeAlias(tool, name string) string {
	if app.Config.Browser == nil {
		return ""
	}
	return app.Config.Browser.Accounts[tool][name]
}

func (app *App) reloginChromeProfile(tool, account string) *reloginChromeProfile {
	alias := app.configuredChromeAlias(tool, account)
	if alias == "" {
		if app.Env.GOOS == "darwin" {
			return dedicatedChromeProfile(context.Background(), app.Paths, tool, account)
		}
		return nil
	}
	browser := app.Config.Browser
	profile := &reloginChromeProfile{
		Alias: alias, Directory: browser.Profiles[alias].Directory,
		DirectoryStatus: constants.ReloginChromeUnsupported, tool: tool, account: account,
	}
	if app.Env.GOOS == "darwin" {
		profile.DirectoryStatus = chromeDirectoryStatus(app.Env.Home, profile.Directory)
	}
	return profile
}

func (app *App) previewReloginChromeProfile(ctx context.Context, tool, name string) *reloginChromeProfile {
	profile := app.reloginChromeProfile(tool, name)
	if profile != nil || app.Env.GOOS != "darwin" || !dedicatedChromeAccount(tool, name) {
		return profile
	}
	if _, err := dedicatedChromeOwner(ctx, app.Paths, tool, name); err != nil {
		return nil
	}
	marker := filepath.Join(app.Paths.AccountDir(tool, name), dedicatedChromeMarker)
	if _, _, err := readDedicatedChromeMarker(ctx, marker); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return &reloginChromeProfile{
		Directory: "Default", DirectoryStatus: constants.ReloginChromeDirectoryMissing,
		Dedicated: true, tool: tool, account: name,
	}
}

func reloginChromeProfileUnavailable(tool, name string, profile *reloginChromeProfile) *cmdError {
	if profile != nil && !profile.Dedicated {
		return errf(constants.ExitUnsafeRefused, "Check the Chrome profile for %s/%s with kae edit.", tool, name).
			withReason(constants.ReloginReasonBrowserProfileUnavailable)
	}
	// The same sentence as dedicatedChromeProfileUnavailable: an error's
	// format must be a catalog literal.
	return errf(constants.ExitUnsafeRefused, "Dedicated Chrome profile is unavailable. Run kae relogin %s %s --setup-browser.", tool, name).
		withReason(constants.ReloginReasonBrowserProfileUnavailable)
}

// dedicatedChromeProfileUnavailable is the one sentence for an account whose
// dedicated Chrome profile is not ready, naming the setup that prepares it.
func dedicatedChromeProfileUnavailable(tool, account string) message {
	return msgf("Dedicated Chrome profile is unavailable. Run kae relogin %s %s --setup-browser.", tool, account)
}

func chromeDirectoryStatus(home, directory string) string {
	if !filepath.IsAbs(home) || !config.ValidChromeDirectory(directory) {
		return constants.ReloginChromeUnverified
	}
	fd, err := openChromeDataDirectory(home)
	if errors.Is(err, fs.ErrNotExist) {
		return constants.ReloginChromeDirectoryMissing
	}
	if err != nil {
		return constants.ReloginChromeUnverified
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	err = unix.Fstatat(fd, directory, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, fs.ErrNotExist) {
		return constants.ReloginChromeDirectoryMissing
	}
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return constants.ReloginChromeUnverified
	}
	return constants.ReloginChromeDirectoryPresent
}

func openChromeDataDirectory(home string) (int, error) {
	if !filepath.IsAbs(home) {
		return -1, os.ErrInvalid
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if runtime.GOOS == "darwin" {
		// Darwin fcntl.h O_SEARCH. The pinned x/sys version does not expose it.
		const darwinSearch = 0x40100000
		flags |= darwinSearch
	}
	fd, err := unix.Open(home, flags, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(reloginChromeDataRoot, "/") {
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func (p reloginChromeProfile) print() {
	if p.Dedicated {
		if p.PrepareOnRelogin {
			reportf("Re-login will prepare this account's dedicated Chrome profile.")
		} else if p.DirectoryStatus == constants.ReloginChromeDirectoryPresent {
			reportf("Dedicated Chrome profile is ready to open. Browser sign-in is unverified.")
		} else {
			reportMessage(dedicatedChromeProfileUnavailable(p.tool, p.account))
		}
		return
	}
	switch p.DirectoryStatus {
	case constants.ReloginChromeDirectoryPresent:
		reportf("Chrome profile %s (%s) has a directory. Browser sign-in is unverified.", p.Alias, p.Directory)
	case constants.ReloginChromeDirectoryMissing:
		reportf("Chrome profile %s (%s) has no directory in the default Chrome data root.", p.Alias, p.Directory)
	case constants.ReloginChromeUnsupported:
		reportf("Chrome profile %s (%s) can be checked on macOS only.", p.Alias, p.Directory)
	default:
		reportf("Could not verify the directory for Chrome profile %s (%s).", p.Alias, p.Directory)
	}
}
