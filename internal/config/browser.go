package config

import (
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

var chromeDirectoryRE = regexp.MustCompile(`^Profile [1-9][0-9]{0,9}$`)

func ValidChromeDirectory(directory string) bool {
	return directory == "Default" || chromeDirectoryRE.MatchString(directory)
}

type Browser struct {
	Profiles map[string]BrowserProfile    `toml:"profiles"`
	Accounts map[string]map[string]string `toml:"accounts"`
}

type BrowserProfile struct {
	Directory string `toml:"directory"`
}

// TOML decoding matches struct fields case-insensitively. Require exact
// spellings before accepting a profile chosen from the decoded struct.
func validateBrowserKeySpelling(meta toml.MetaData) error {
	for _, key := range meta.Keys() {
		if len(key) == 0 || !strings.EqualFold(key[0], "browser") {
			continue
		}
		if key[0] != "browser" ||
			(len(key) >= 2 && key[1] != "profiles" && key[1] != "accounts") ||
			(len(key) >= 4 && key[1] == "profiles" && key[3] != "directory") {
			return l10n.Errorf("unknown key in [browser]; check profiles, directory and accounts")
		}
	}
	return nil
}

func (b *Browser) validate() error {
	if b == nil {
		return nil
	}
	for alias, profile := range b.Profiles {
		if !ValidFileName(alias) {
			return l10n.Errorf("invalid Chrome profile alias in [browser.profiles]")
		}
		if !ValidChromeDirectory(profile.Directory) {
			return l10n.Errorf("browser.profiles.%s.directory must be Default or Profile followed by a positive number", alias)
		}
	}
	for tool, accounts := range b.Accounts {
		if tool != constants.ToolClaude && tool != constants.ToolCodex {
			return l10n.Errorf("[browser.accounts] supports only claude and codex")
		}
		for account, alias := range accounts {
			if !ValidFileName(account) {
				return l10n.Errorf("invalid account name in [browser.accounts.%s]", tool)
			}
			if _, ok := b.Profiles[alias]; !ok {
				return l10n.Errorf("browser.accounts.%s.%s must reference an alias in [browser.profiles]", tool, account)
			}
		}
	}
	return nil
}
