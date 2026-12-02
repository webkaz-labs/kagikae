package cmd

import (
	"context"
	"errors"
	"io/fs"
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
	tool, account, dedicatedID string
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
		DirectoryStatus: constants.ReloginChromeUnsupported,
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
	return errf(constants.ExitUnsafeRefused, "Dedicated Chrome profile is unavailable. Run kae relogin %s %s --setup-browser.", tool, name).
		withReason(constants.ReloginReasonBrowserProfileUnavailable)
}

func chromeDirectoryStatus(home, directory string) string {
	if !filepath.IsAbs(home) || !config.ValidChromeDirectory(directory) {
		return constants.ReloginChromeUnverified
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if runtime.GOOS == "darwin" {
		// Darwin fcntl.h O_SEARCH. The pinned x/sys version does not expose it.
		const darwinSearch = 0x40100000
		flags |= darwinSearch
	}
	fd, err := unix.Open(home, flags, 0)
	if err != nil {
		return constants.ReloginChromeUnverified
	}
	for _, part := range strings.Split(reloginChromeDataRoot, "/") {
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return constants.ReloginChromeDirectoryMissing
			}
			return constants.ReloginChromeUnverified
		}
		fd = next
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

func (p reloginChromeProfile) print() {
	if p.Dedicated {
		if p.DirectoryStatus == constants.ReloginChromeDirectoryPresent {
			reportf("Dedicated Chrome profile is ready to open. Browser sign-in is unverified.")
		} else {
			reportf("Dedicated Chrome profile is unavailable. Run kae relogin %s %s --setup-browser.", p.tool, p.account)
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
