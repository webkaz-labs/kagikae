package cmd

import (
	"flag"
	"maps"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

type rebindPreview struct {
	SchemaVersion int               `json:"schema_version"`
	OK            bool              `json:"ok"`
	DryRun        bool              `json:"dry_run"`
	Directory     string            `json:"directory"`
	Tool          string            `json:"tool"`
	Account       string            `json:"account"`
	BeforeAccount string            `json:"before_account"`
	Mode          string            `json:"mode"`
	BeforeProfile string            `json:"before_profile"`
	AfterProfile  string            `json:"after_profile"`
	AfterAccounts map[string]string `json:"after_accounts"`
	CompanionEnv  []string          `json:"companion_env"`
}

func previewPin(opts commonOpts, parsed *flag.FlagSet, positionals []string) int {
	if len(positionals) != 2 {
		return finish(opts, errf(constants.ExitUsage, "--dry-run requires the single-tool form: kae pin --dry-run <tool> <account>"))
	}
	var noLink, modeGiven bool
	parsed.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "no-link":
			noLink = true
		case "shared", "s", "isolated", "i", "tree", "t":
			modeGiven = true
		}
	})
	if noLink {
		return finish(opts, errf(constants.ExitUsage, "kae pin --dry-run does not support --no-link"))
	}
	if modeGiven {
		return finish(opts, errf(constants.ExitUsage,
			"--shared/--isolated/--tree do not apply to `kae pin <tool> <account>`; the directory's existing mode is left unchanged"))
	}
	app := newApp(opts.ConfigPath)
	plan, err := app.previewRebind(positionals[0], positionals[1])
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(plan)
	}
	reportf("Would re-bind %s in %s from account %s to %s (%s)", plan.Tool, app.displayPath(plan.Directory),
		plan.BeforeAccount, plan.Account, plan.Mode)
	if plan.AfterProfile == "" {
		reportf("Would clear the directory's profile and companion bindings")
	} else {
		reportf("Would apply profile %s and its companion bindings", plan.AfterProfile)
	}
	return constants.ExitOK
}

// previewRebind validates the exact directory binding and capture metadata
// without opening the secret backend or taking a lock.
func (app *App) previewRebind(tool, accountName string) (rebindPreview, error) {
	if !config.ValidFileName(accountName) {
		return rebindPreview{}, errf(constants.ExitUsage, "invalid account name %q (allowed: [a-zA-Z0-9._-], max 64 chars)", accountName)
	}
	tool, info, err := app.rebindTarget(tool, accountName, func() (fragmentInfo, bool, error) {
		return readFragmentWith("", parseRebindPreviewBinding)
	})
	if err != nil {
		return rebindPreview{}, err
	}
	dir, err := cwdAbs()
	if err != nil {
		return rebindPreview{}, err
	}
	profile, err := app.rebindProfile(info, tool, accountName)
	if err != nil {
		return rebindPreview{}, err
	}
	if artName := credentialArtifactName(tool); artName != "" {
		if _, _, err := app.snapshotCredentialMetadata(tool, accountName, artName); err != nil {
			return rebindPreview{}, err
		}
	}
	entries, _, _, err := app.companionPlan(profile)
	if err != nil {
		return rebindPreview{}, err
	}
	companionEnv := make([]string, 0, len(entries))
	for _, entry := range entries {
		companionEnv = append(companionEnv, entry.EnvVar)
	}
	accounts := maps.Clone(info.Accounts)
	accounts[tool] = accountName
	return rebindPreview{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: true,
		Directory: dir, Tool: tool, Account: accountName, BeforeAccount: info.Accounts[tool],
		Mode: info.Mode, BeforeProfile: info.Profile, AfterProfile: profile,
		AfterAccounts: accounts, CompanionEnv: companionEnv,
	}, nil
}

func parseRebindPreviewBinding(content string) (fragmentInfo, error) {
	info := parseDirFragment(content)
	if !validRebindPreviewBinding(content, info) {
		return fragmentInfo{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
	}
	return info, nil
}

func validRebindPreviewBinding(content string, info fragmentInfo) bool {
	mode, known := bindModeFor(info.Mode)
	if !known || (info.Profile != "" && !config.ValidName(info.Profile)) {
		return false
	}
	const envHeader = "\n[env]\n"
	header, body, found := strings.Cut(content, envHeader)
	if !found || !validBindingHeader(header) {
		return false
	}
	var doc struct {
		Env map[string]string `toml:"env"`
	}
	if meta, err := toml.Decode(envHeader+body, &doc); err != nil || len(meta.Undecoded()) != 0 {
		return false
	}
	// Match the assignments the re-bind writer can edit. A canonical line
	// must be an actual export, rather than a line inside another value.
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, "# kae:") {
			return false
		}
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, " = ")
		value, exported := doc.Env[key]
		if !ok || !exported || raw != strconv.Quote(value) {
			return false
		}
	}
	if profile, exists := doc.Env[constants.EnvKaeProfile]; !exists || profile != info.Profile {
		return false
	}
	for tool, account := range info.Accounts {
		home := isolationEnvVar(tool)
		if home == "" || !mode.bindsTool(tool) || !config.ValidName(account) ||
			!literalBindingPath(doc.Env[home]) {
			return false
		}
		// Fragments from before credential stores split from homes have no
		// separate credential export. If present, it must be recognizable.
		cred := credentialEnvVar(tool)
		if path, exists := doc.Env[cred]; cred != "" && exists && !literalBindingPath(path) {
			return false
		}
	}
	return true
}

func validBindingHeader(header string) bool {
	seen := make(map[string]bool)
	redactionsSeen := false
	for line := range strings.SplitSeq(header, "\n") {
		switch {
		case strings.HasPrefix(line, "# kae:"):
			name, _, ok := strings.Cut(line, "=")
			known := name+"=" == fragProfilePrefix || name+"=" == fragModePrefix || strings.HasPrefix(name, fragAccountPrefix)
			if !ok || !known || seen[name] {
				return false
			}
			seen[name] = true
		case strings.TrimSpace(line) == "", strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "redactions = ") && !redactionsSeen:
			var top struct {
				Redactions []string `toml:"redactions"`
			}
			// The writer uses a single line. A multiline value could hide
			// metadata comments or a literal [env] marker inside its value.
			if meta, err := toml.Decode(line, &top); err != nil || len(meta.Undecoded()) != 0 {
				return false
			}
			redactionsSeen = true
		default:
			return false
		}
	}
	return true
}

func literalBindingPath(path string) bool {
	return filepath.IsAbs(path) && !strings.Contains(path, "{{")
}
