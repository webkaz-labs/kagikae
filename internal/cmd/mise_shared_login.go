package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/creachadair/tomledit/scanner"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	miseSharedLoginSynopsis = "mise shared-login enable|disable|status"
	miseClaudeAlias         = "command kae run --current claude --"
	miseCodexAlias          = "command kae run --current codex --"
	miseSharedLoginAliases  = "claude = \"" + miseClaudeAlias + "\"\ncodex = \"" + miseCodexAlias + "\"\n"
	miseSharedLoginFragment = `# Managed by kae mise shared-login.
[shell_alias]
` + miseSharedLoginAliases
	miseSharedLoginStart  = "# >>> kae mise shared-login >>>"
	miseSharedLoginEnd    = "# <<< kae mise shared-login <<<"
	miseSharedLoginBlock  = "\n" + miseSharedLoginStart + "\n" + miseSharedLoginAliases + miseSharedLoginEnd + "\n"
	miseSharedLoginDotted = miseSharedLoginStart + "\n" +
		"shell_alias.claude = \"" + miseClaudeAlias + "\"\n" +
		"shell_alias.codex = \"" + miseCodexAlias + "\"\n" + miseSharedLoginEnd + "\n"
)

var miseShellAliasHeading = regexp.MustCompile(`^\[[ \t]*(?:shell_alias|"shell_alias"|'shell_alias')[ \t]*\][ \t]*(?:#[^\r\n]*)?\r?$`)

func (app *App) miseSharedLoginPath() string {
	return filepath.Join(filepath.Dir(filepath.Dir(app.Paths.MiseGlobalFragmentFile())), "config.local.toml")
}

func (app *App) legacyMiseSharedLoginPath() string {
	return filepath.Join(filepath.Dir(app.Paths.MiseGlobalFragmentFile()), "kagikae-shared-login.toml")
}

// Serialize registration and executable removal against the directory that
// owns the fragment, including when callers use different runtime roots.
func (app *App) acquireMiseSharedLogin() (*lock.Lock, error) {
	dir := filepath.Dir(app.legacyMiseSharedLoginPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	held, err := lock.AcquireFile(file)
	if errors.Is(err, lock.ErrBusy) {
		return nil, errf(constants.ExitLockBusy, "another kae process is updating this integration; retry shortly")
	}
	return held, err
}

func (app *App) inspectMiseSharedLogin(p *uninstallPlan) {
	p.inspectFile(constants.UninstallShellAliases, app.legacyMiseSharedLoginPath(), "", func(content string) ([]byte, bool) {
		return nil, content == miseSharedLoginFragment
	})
	p.inspectFile(constants.UninstallShellAliases, app.miseSharedLoginPath(), "", func(content string) ([]byte, bool) {
		remainder, _, err := miseSharedLoginRemainder([]byte(content))
		return remainder, err == nil
	})
}

// miseSharedLoginReport is `kae mise shared-login <action> --json`.
type miseSharedLoginReport struct {
	SchemaVersion int  `json:"schema_version"`
	Enabled       bool `json:"enabled"`
}

func cmdMiseSharedLogin(args []string, newApp func(string) *App) int {
	flags, actions := splitArgs(args)
	opts, ok := parseCommon("mise shared-login", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(actions) != 1 {
		return finish(opts, errf(constants.ExitUsage, miseSharedLoginSynopsis))
	}
	action := actions[0]
	if action != "enable" && action != "disable" && action != "status" {
		return finish(opts, errf(constants.ExitUsage, miseSharedLoginSynopsis))
	}
	app := newApp(opts.ConfigPath)
	enabled, err := app.setMiseSharedLogin(action)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(miseSharedLoginReport{SchemaVersion: constants.SchemaVersion, Enabled: enabled})
	}
	if enabled {
		reportf("The mise shared login registration is enabled.")
	} else {
		reportf("The mise shared login registration is disabled.")
	}
	return constants.ExitOK
}

func (app *App) setMiseSharedLogin(action string) (bool, error) {
	if action == "enable" && app.Env.Getenv("MISE_GLOBAL_CONFIG_FILE") != "" {
		return false, errf(constants.ExitUnsafeRefused, "MISE_GLOBAL_CONFIG_FILE is set; unset it or configure shared login in your shell")
	}
	if action != "status" {
		lock, err := app.acquireMiseSharedLogin()
		if err != nil {
			return false, err
		}
		defer lock.Release()
	}
	legacy, err := integration.Read(app.legacyMiseSharedLoginPath())
	if err != nil {
		return false, err
	}
	if legacy.Exists && string(legacy.Content) != miseSharedLoginFragment {
		return false, errCustomizedMiseSharedLogin()
	}
	file, err := integration.Read(app.miseSharedLoginPath())
	if err != nil {
		return false, err
	}
	remainder, enabled, err := miseSharedLoginRemainder(file.Content)
	if err != nil {
		return false, err
	}
	if action == "enable" {
		if err := checkMiseSharedLoginSourceAliases(filepath.Dir(file.Path)); err != nil {
			return false, err
		}
	}
	switch {
	case action == "status":
		return enabled || legacy.Exists, nil
	case action == "disable":
		if enabled {
			if err := file.Apply(remainder); err != nil {
				return false, err
			}
		}
		return false, legacy.Apply(nil)
	case enabled:
		return true, legacy.Apply(nil)
	}
	// Uninstall holds the registration lock through executable removal.
	executable, err := os.Executable()
	if err != nil {
		return false, err
	}
	info, err := os.Stat(executable)
	if err != nil || !info.Mode().IsRegular() {
		return false, errf(constants.ExitUnsafeRefused, "the kae executable is no longer available")
	}
	updated, err := insertMiseSharedLogin(file.Content)
	if err != nil {
		return false, err
	}
	if file.Exists {
		err = file.Apply(updated)
	} else {
		err = patch.WriteFileAtomicNew(file.Path, updated, 0o600)
	}
	if err != nil {
		return false, err
	}
	// Publish the working replacement before removing the legacy aliases.
	return true, legacy.Apply(nil)
}

func errCustomizedMiseSharedLogin() error {
	return errf(constants.ExitUnsafeRefused, "the mise shared login integration has been customized")
}

func checkMiseSharedLoginSourceAliases(dir string) error {
	if err := checkMiseAliasFiles(dir, func(name string) bool {
		return name != "config.local.toml" && (strings.HasPrefix(name, "config.") || strings.HasPrefix(name, "mise."))
	}); err != nil {
		return err
	}
	fragments := filepath.Join(dir, "conf.d")
	entries, err := os.ReadDir(fragments)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		configName, err := miseAliasConfigName(fragments, entry)
		if err != nil {
			return err
		}
		if configName == "kagikae-shared-login.toml" {
			continue
		}
		path := filepath.Join(fragments, name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			err = checkMiseAliasFiles(path, func(name string) bool { return strings.HasPrefix(name, "mise.") })
		case strings.HasSuffix(name, ".toml"):
			err = checkMiseSharedLoginAliases(path)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func checkMiseAliasFiles(dir string, include func(string) bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name, err := miseAliasConfigName(dir, entry)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".toml") && include(name) {
			if err := checkMiseSharedLoginAliases(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func miseAliasConfigName(dir string, entry os.DirEntry) (string, error) {
	name := entry.Name()
	lower := strings.ToLower(name)
	if name == lower || !strings.HasSuffix(lower, ".toml") {
		return name, nil
	}
	// Mise probes fixed names with the filesystem's own case rules.
	canonical, err := os.Lstat(filepath.Join(dir, lower))
	if errors.Is(err, os.ErrNotExist) {
		return name, nil
	}
	if err != nil {
		return "", err
	}
	actual, err := entry.Info()
	if err != nil {
		return "", err
	}
	if os.SameFile(canonical, actual) {
		return lower, nil
	}
	return name, nil
}

func checkMiseSharedLoginAliases(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	file, err := integration.Read(resolved)
	if err != nil {
		return err
	}
	var src struct {
		Aliases map[string]string `toml:"shell_alias"`
	}
	if _, err := toml.Decode(string(file.Content), &src); err != nil {
		return integration.ErrUnsafe
	}
	for name, command := range map[string]string{"claude": miseClaudeAlias, "codex": miseCodexAlias} {
		if existing, ok := src.Aliases[name]; ok && existing != command {
			return errf(constants.ExitUnsafeRefused, "a global mise config already defines a different Claude or Codex alias; reconcile the aliases before enabling shared login")
		}
	}
	return nil
}

func miseSharedLoginRemainder(content []byte) ([]byte, bool, error) {
	data := string(content)
	if !strings.Contains(data, miseSharedLoginStart) && !strings.Contains(data, miseSharedLoginEnd) {
		return content, false, nil
	}
	if strings.Count(data, miseSharedLoginStart) == 1 && strings.Count(data, miseSharedLoginEnd) == 1 {
		for _, block := range []string{miseSharedLoginDotted, miseSharedLoginBlock} {
			before, after, ok := strings.Cut(data, block)
			if ok {
				remainder := []byte(before + after)
				if miseSharedLoginAddsOnlyAliases(remainder, content) {
					return remainder, true, nil
				}
			}
		}
	}
	return nil, false, errCustomizedMiseSharedLogin()
}

func insertMiseSharedLogin(content []byte) ([]byte, error) {
	if len(content)+len(miseSharedLoginDotted) <= integration.MaxFileBytes {
		updated := append([]byte(miseSharedLoginDotted), content...)
		if miseSharedLoginAddsOnlyAliases(content, updated) {
			return updated, nil
		}
	}
	if len(content)+len(miseSharedLoginBlock) > integration.MaxFileBytes {
		return nil, integration.ErrUnsafe
	}
	if at, ok := miseShellAliasHeadingEnd(content); ok {
		updated := append(bytes.Clone(content[:at]), miseSharedLoginBlock...)
		updated = append(updated, content[at:]...)
		if miseSharedLoginAddsOnlyAliases(content, updated) {
			return updated, nil
		}
	}
	return nil, errf(constants.ExitUnsafeRefused, "cannot add mise shared login without changing existing settings; configure it in your shell instead")
}

func miseShellAliasHeadingEnd(content []byte) (int, bool) {
	tokens := scanner.New(bytes.NewReader(content))
	depth := 0
	for tokens.Next() == nil {
		switch tokens.Token() {
		case scanner.LBracket:
			depth++
			if depth != 1 {
				continue
			}
			start := tokens.Span().Pos
			lineStart := bytes.LastIndexByte(content[:start], '\n') + 1
			if len(bytes.TrimSpace(content[lineStart:start])) != 0 {
				continue
			}
			line, _, _ := bytes.Cut(content[start:], []byte("\n"))
			if miseShellAliasHeading.Match(line) {
				return start + len(line), true
			}
		case scanner.RBracket:
			depth--
		}
	}
	return 0, false
}

func miseSharedLoginAddsOnlyAliases(before, after []byte) bool {
	var old, next map[string]any
	if _, err := toml.Decode(string(before), &old); err != nil {
		return false
	}
	if _, err := toml.Decode(string(after), &next); err != nil {
		return false
	}
	aliases, ok := next["shell_alias"].(map[string]any)
	if !ok || aliases["claude"] != miseClaudeAlias || aliases["codex"] != miseCodexAlias {
		return false
	}
	delete(aliases, "claude")
	delete(aliases, "codex")
	if _, existed := old["shell_alias"]; !existed && len(aliases) == 0 {
		delete(next, "shell_alias")
	}
	return reflect.DeepEqual(old, next)
}
