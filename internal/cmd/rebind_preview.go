package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

type rebindPreview struct {
	SchemaVersion int                              `json:"schema_version"`
	OK            bool                             `json:"ok"`
	DryRun        bool                             `json:"dry_run"`
	Directory     string                           `json:"directory"`
	Tool          string                           `json:"tool"`
	Account       string                           `json:"account"`
	BeforeAccount string                           `json:"before_account"`
	Mode          constants.PinMode                `json:"mode"`
	BeforeProfile string                           `json:"before_profile"`
	AfterProfile  string                           `json:"after_profile"`
	AfterAccounts reportschema.Map[string, string] `json:"after_accounts"`
	CompanionEnv  reportschema.List[string]        `json:"companion_env"`
	ReviewDigest  string                           `json:"review_digest"`
}

type rebindPlan struct {
	Report            rebindPreview
	Previous          fragmentInfo
	BeforeDigest      [sha256.Size]byte
	Fragment          string
	TargetHome        string
	TargetCredential  string
	PrepareCompanions func() error
}

// rebindReviewInput covers reviewed metadata and policy. It contains no
// credential payload, identity cache, or snapshot secret reference.
type rebindReviewInput struct {
	Report       rebindPreview
	Fragment     [sha256.Size]byte
	Proposed     [sha256.Size]byte
	Device       int64
	Inode        uint64
	Paths        paths.Paths
	ConfigPath   string
	Home         string
	ToolConfig   config.Tool
	Backend      string
	ClaudeDriver string
	Companions   map[string]config.CompanionData
	CompanionEnv []companionEnvEntry
	Redactions   []string
	CapturedAt   time.Time
	Artifacts    map[string]rebindReviewArtifact
}

type rebindReviewArtifact struct {
	Kind    string
	Present bool
}

func previewPin(ctx context.Context, opts commonOpts, parsed *flag.FlagSet, positionals []string, newApp func(string) *App) int {
	if len(positionals) == 1 {
		return previewPinCreate(ctx, opts, parsed, positionals[0], newApp)
	}
	if len(positionals) != 2 {
		return finish(opts, errf(constants.ExitUsage,
			"--dry-run requires a profile or the single-tool form: kae pin --dry-run [-s|-i] <profile> | kae pin --dry-run <tool> <account>"))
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
	reviewed, err := app.planRebind(ctx, positionals[0], positionals[1])
	if err != nil {
		return finish(opts, err)
	}
	plan := reviewed.Report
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

// planRebind validates the exact directory binding and capture metadata
// without opening the secret backend or taking a lock.
func (app *App) planRebind(ctx context.Context, tool, accountName string) (rebindPlan, error) {
	if !config.ValidFileName(accountName) {
		return rebindPlan{}, errf(constants.ExitUsage, "invalid account name %q (allowed: [a-zA-Z0-9._-], max 64 chars)", accountName)
	}
	var fragment string
	tool, info, err := app.rebindTarget(tool, accountName, func() (fragmentInfo, bool, error) {
		return readFragmentWith("", func(content string) (fragmentInfo, error) {
			fragment = content
			return parseRebindPreviewBinding(content)
		})
	})
	if err != nil {
		return rebindPlan{}, err
	}
	dir, err := cwdAbs()
	if err != nil {
		return rebindPlan{}, err
	}
	profile, err := app.rebindProfile(info, tool, accountName)
	if err != nil {
		return rebindPlan{}, err
	}
	artName := credentialArtifactName(tool)
	capture, _, err := app.snapshotCredentialMetadata(tool, accountName, artName)
	if err != nil {
		return rebindPlan{}, err
	}
	if err := validateRebindCapture(capture, tool, accountName); err != nil {
		return rebindPlan{}, err
	}
	artifacts := make(map[string]rebindReviewArtifact, len(capture.Artifacts))
	for name, artifact := range capture.Artifacts {
		artifacts[name] = rebindReviewArtifact{Kind: artifact.Kind, Present: artifact.Present}
	}
	entries, redactions, prepare, err := app.companionPlan(profile)
	if err != nil {
		return rebindPlan{}, err
	}
	companionEnv := make([]string, 0, len(entries))
	for _, entry := range entries {
		companionEnv = append(companionEnv, entry.EnvVar)
	}
	accounts := maps.Clone(info.Accounts)
	accounts[tool] = accountName
	mode, _ := bindModeFor(info.Mode)
	pinID := paths.PinID(dir)
	if info.HomeDirs[tool] != mode.storeDir(app.Paths, pinID, tool, info.Accounts[tool]) {
		return rebindPlan{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
	}
	nextHome := mode.storeDir(app.Paths, pinID, tool, accountName)
	nextCredential := app.credStoreDir(tool, accountName)
	managed, err := app.claudePinUsesManaged(ctx, dir, tool, accountName, info)
	if err != nil {
		return rebindPlan{}, err
	}
	if managed {
		// Read without the native lease: the apply resolves it again under the
		// lease, and a selection change in between changes the review digest.
		// The identity check reads no secret backend here; the apply checks a
		// capture without a recorded digest before it writes anything.
		entry, err := app.resolveClaudeAdoption(ctx, accountName, claudeIdentityRecorded)
		if err != nil {
			return rebindPlan{}, err
		}
		nextCredential = entry.dir
	}
	exportHome := ""
	if mode.configMovesWithAccount() {
		exportHome = nextHome
	}
	updated, err := renderRebindFragment(fragment, tool, accountName, exportHome, nextCredential, profile, companionFragmentLines(entries), redactions)
	if err != nil {
		return rebindPlan{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
	}
	updatedInfo, err := parseRebindPreviewBinding(updated)
	if err != nil || updatedInfo.Mode != info.Mode || updatedInfo.Profile != profile ||
		!maps.Equal(updatedInfo.Accounts, accounts) ||
		updatedInfo.HomeDirs[tool] != nextHome || updatedInfo.CredDirs[tool] != nextCredential {
		return rebindPlan{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
	}
	fragmentDigest := sha256.Sum256([]byte(fragment))
	report := rebindPreview{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: true,
		Directory: dir, Tool: tool, Account: accountName, BeforeAccount: info.Accounts[tool],
		Mode: reportedPinMode(info.Mode), BeforeProfile: info.Profile, AfterProfile: profile,
		AfterAccounts: accounts, CompanionEnv: companionEnv,
	}
	identity, err := os.Stat(".")
	if err != nil {
		return rebindPlan{}, err
	}
	stat := identity.Sys().(*syscall.Stat_t)
	input := rebindReviewInput{
		Report: report, Fragment: fragmentDigest, Proposed: sha256.Sum256([]byte(updated)),
		Device: int64(stat.Dev), Inode: stat.Ino,
		Paths: app.Paths, ConfigPath: app.ConfigPath, Home: app.Env.Home,
		ToolConfig: app.Config.Tools[tool], Backend: app.Config.Security.SecretBackend,
		ClaudeDriver: app.Env.Getenv(constants.EnvKaeClaudeDriver), Companions: app.Config.Profiles[profile].Companions,
		CompanionEnv: entries, Redactions: redactions,
		CapturedAt: capture.CapturedAt, Artifacts: artifacts,
	}
	data, err := json.Marshal(input)
	if err != nil {
		return rebindPlan{}, err
	}
	digest := sha256.Sum256(data)
	report.ReviewDigest = hex.EncodeToString(digest[:])
	return rebindPlan{
		Report: report, Previous: info, BeforeDigest: fragmentDigest, Fragment: updated,
		TargetHome: nextHome, TargetCredential: nextCredential, PrepareCompanions: prepare,
	}, nil
}

func parseRebindPreviewBinding(content string) (fragmentInfo, error) {
	info := parseDirFragment(content)
	if !validRebindPreviewBinding(content, &info) {
		return fragmentInfo{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
	}
	return info, nil
}

func validRebindPreviewBinding(content string, info *fragmentInfo) bool {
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
	info.HomeDirs = make(map[string]string, len(info.Accounts))
	for tool, account := range info.Accounts {
		home := isolationEnvVar(tool)
		if home == "" || !mode.bindsTool(tool) || !config.ValidName(account) ||
			!literalBindingPath(doc.Env[home]) {
			return false
		}
		info.HomeDirs[tool] = doc.Env[home]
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
