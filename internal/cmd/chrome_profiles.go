package cmd

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const chromeSelectionDedicated = "dedicated"

type chromeProfilesReport struct {
	SchemaVersion int      `json:"schema_version"`
	Tool          string   `json:"tool"`
	Account       string   `json:"account"`
	Selection     string   `json:"selection"`
	Directories   []string `json:"directories"`
	Revision      string   `json:"selection_revision"`
}

func cmdChromeProfiles(ctx context.Context, args []string) int {
	opts := commonOpts{Format: formatJSON}
	if len(args) != 2 && len(args) != 4 {
		return finish(opts, errf(constants.ExitUsage, "expected a tool and account, optionally with a Chrome profile selection and revision"))
	}
	report, err := runChromeProfiles(ctx, newApp(""), args)
	if err != nil {
		return finish(opts, err)
	}
	return encodeJSON(report)
}

func runChromeProfiles(ctx context.Context, app *App, args []string) (chromeProfilesReport, error) {
	tool, name := args[0], args[1]
	if (tool != constants.ToolClaude && tool != constants.ToolCodex) || !config.ValidFileName(name) || strings.HasPrefix(name, "-") {
		return chromeProfilesReport{}, errf(constants.ExitUsage, "expected a registered Claude or Codex account")
	}
	if app.Env.GOOS != "darwin" {
		return chromeProfilesReport{}, errf(constants.ExitUnsupported, "selecting a Chrome profile requires macOS")
	}
	if err := app.requireConfigFile(); err != nil {
		return chromeProfilesReport{}, err
	}
	if len(args) == 4 {
		held, err := app.acquireConfigLock()
		if err != nil {
			return chromeProfilesReport{}, err
		}
		defer held.Release()
		cfg, _, err := config.Load(app.ConfigPath)
		if err != nil {
			return chromeProfilesReport{}, err
		}
		app.Config = cfg
	}
	metadata, err := app.readAccountMetadata(ctx, tool, name)
	if err != nil || metadata.Tool != tool || metadata.Name != name {
		return chromeProfilesReport{}, errf(constants.ExitNotFound, "expected a registered Claude or Codex account")
	}
	alias := app.configuredChromeAlias(tool, name)
	selection := chromeSelectionDedicated
	if alias != "" {
		selection = app.Config.Browser.Profiles[alias].Directory
	}
	identity := reloginReviewDigest(metadata.Identity, metadata.ClaudeIdentityDigest, metadata.CapturedAt.String())
	report := chromeProfilesReport{
		SchemaVersion: constants.SchemaVersion, Tool: tool, Account: name, Selection: selection,
		Revision:    reloginReviewDigest(tool, name, alias, selection, identity),
		Directories: chromeProfileDirectories(app.Env.Home),
	}
	if len(args) == 2 {
		return report, nil
	}
	choice := args[2]
	if args[3] != report.Revision {
		return chromeProfilesReport{}, errReviewedChromeProfileChanged()
	}
	if choice == selection {
		return report, nil
	}
	if choice != chromeSelectionDedicated && chromeDirectoryStatus(app.Env.Home, choice) != constants.ReloginChromeDirectoryPresent {
		return chromeProfilesReport{}, errf(constants.ExitUnsafeRefused, "Chrome profile directory is unavailable").
			withReason(constants.ReloginReasonBrowserProfileUnavailable)
	}
	alias = ""
	if choice != chromeSelectionDedicated {
		alias = chromeAliasForDirectory(app.Config.Browser, choice)
	}
	browser := app.Config.Browser
	if err := app.editConfigChecked(func(ed *config.Editor) {
		ed.SetChromeMapping(tool, name, alias, choice)
	}, func(current *config.Config) error {
		if !reflect.DeepEqual(browser, current.Browser) {
			return errReviewedChromeProfileChanged()
		}
		return nil
	}); err != nil {
		return chromeProfilesReport{}, err
	}
	report.Selection = choice
	report.Revision = reloginReviewDigest(tool, name, alias, choice, identity)
	return report, nil
}

func chromeProfileDirectories(home string) []string {
	found := []string{}
	fd, err := openChromeDataDirectory(home)
	if err != nil {
		return found
	}
	defer unix.Close(fd)
	readFD, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return found
	}
	root := os.NewFile(uintptr(readFD), "Chrome")
	defer root.Close()
	entries, err := root.ReadDir(-1)
	if err != nil {
		return found
	}
	for _, entry := range entries {
		name := entry.Name()
		if !config.ValidChromeDirectory(name) {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	return found
}

func chromeAliasForDirectory(settings *config.Browser, directory string) string {
	stem := "chrome-" + strings.ToLower(strings.ReplaceAll(directory, " ", "-"))
	if settings == nil {
		return stem
	}
	var aliases []string
	for alias, profile := range settings.Profiles {
		if profile.Directory == directory {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) > 0 {
		slices.Sort(aliases)
		return aliases[0]
	}
	for i, alias := 2, stem; ; i++ {
		if _, used := settings.Profiles[alias]; !used {
			return alias
		}
		alias = fmt.Sprintf("%s-%d", stem, i)
	}
}
