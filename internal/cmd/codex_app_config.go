package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/creachadair/tomledit"
	"github.com/creachadair/tomledit/parser"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// codexAppConfigVersion changes the digest when kae starts to leave out or to
// compare other settings, so every app home gets a new copy.
const codexAppConfigVersion = "3"

const codexAppPreviousConfig = codexSharedConfigFile + ".previous"

// codexAppSharedItems are what an app home links to: the user's own items and the
// conversations.
var codexAppSharedItems = slices.Concat([]codexSharedItem{
	{codexSharedInstructionsFile, false, false},
	{codexSharedInstructionOverride, false, false},
	{"skills", true, false},
	{"rules", true, false},
	{"prompts", true, false},
}, codexConversationItems)

// codexAppSettings is the user's Codex settings as an app home gets them.
type codexAppSettings struct {
	sharedHome string
	sqliteHome string // where the databases of the real home are
	content    []byte
	digest     string
}

// readCodexAppSettings reads the user's config.toml, refuses one that changes
// how Codex signs in, and leaves out what the app writes for its own home.
func (app *App) readCodexAppSettings(ctx context.Context) (codexAppSettings, error) {
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return codexAppSettings{}, err
	}
	path := filepath.Join(shared, codexSharedConfigFile)
	var checked, source quotaSourceFile
	if _, err := codexSharedFileSpec(ctx, shared, path, &checked); err != nil {
		return codexAppSettings{}, err
	}
	content, err := source.read(ctx, path, false)
	if errors.Is(err, fs.ErrNotExist) {
		content, err = nil, nil
	}
	if err != nil || !checked.current(ctx) {
		return codexAppSettings{}, errf(constants.ExitUnsafeRefused, "cannot check Codex authentication overrides in %s", path)
	}
	sqliteHome, err := app.codexSQLiteHomeOf(shared, content)
	if err == nil {
		content, err = codexAppConfig(content)
	}
	var digest string
	if err == nil {
		digest, err = codexAppConfigDigest(content)
	}
	if err != nil {
		return codexAppSettings{}, l10n.Errorf("prepare the app's settings from %s: %w", path, err)
	}
	return codexAppSettings{sharedHome: shared, sqliteHome: sqliteHome, content: content, digest: digest}, nil
}

// codexAppConfigDigest is over the settings in content, the result of
// codexAppConfig, that a user changes. A new copy drops what the user changed inside
// the app, so spelling and order do not count, and neither do two settings that
// tools were seen to write in the user's file: the app version that the shared app
// gives its node_repl server, and trust_level = "trusted" of a project. Both are still
// copied. Any other trust_level counts: a project the user stops trusting must reach
// the app at its next open. A deleted "trusted" does not, as a tool may have deleted it.
func codexAppConfigDigest(content []byte) (string, error) {
	var config map[string]any
	if _, err := toml.Decode(string(content), &config); err != nil {
		return "", errf(constants.ExitUnsafeRefused, "kae cannot read config.toml")
	}
	dropTOMLValue(config, "mcp_servers", "node_repl", "env", "BROWSER_USE_CODEX_APP_VERSION")
	if projects, ok := config["projects"].(map[string]any); ok {
		for name, project := range projects {
			if settings, ok := project.(map[string]any); ok && settings["trust_level"] == "trusted" {
				dropTOMLValue(config, "projects", name, "trust_level")
			}
		}
	}
	settings, err := toml.Marshal(config)
	if err != nil {
		return "", errf(constants.ExitUnsafeRefused, "kae cannot read config.toml")
	}
	digest := sha256.Sum256(append([]byte(codexAppConfigVersion+"\x00"), settings...))
	return hex.EncodeToString(digest[:]), nil
}

// dropTOMLValue removes the value at path and the tables it leaves empty.
func dropTOMLValue(table map[string]any, path ...string) {
	if len(path) > 1 {
		below, ok := table[path[0]].(map[string]any)
		if !ok {
			return
		}
		dropTOMLValue(below, path[1:]...)
		if len(below) > 0 {
			return
		}
	}
	delete(table, path[0])
}

// codexAppConfig is the user's config.toml without the settings the ChatGPT app
// writes with paths of its own Codex home: its Computer Use notifier, three
// variables of its node_repl server and the marketplaces it unpacks there. The
// app adds its own again. sqlite_home goes too: writeConfig names the one that goes with the conversations.
// Everything else, the user's own notify included, stays. A UTF-8 byte order mark
// goes, because TOML takes one only at the start and kae writes a line before this
// content.
func codexAppConfig(content []byte) ([]byte, error) {
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	keys, err := codexAppOwnKeys(content)
	if err != nil || len(keys) == 0 {
		return content, err
	}
	edited, err := codexAppConfigWithout(content, keys)
	if err != nil {
		return nil, err
	}
	left, err := codexAppOwnKeys(edited)
	if err != nil {
		return nil, err
	}
	if len(left) > 0 {
		return nil, l10n.Errorf("kae could not leave out %s", parser.Key(left[0]).String())
	}
	return edited, nil
}

// codexAppConfigWithout is content without keys.
func codexAppConfigWithout(content []byte, keys [][]string) ([]byte, error) {
	document, err := tomledit.Parse(bytes.NewReader(content))
	if err != nil {
		return nil, patch.RedactTOMLEditError(err, content)
	}
	for _, key := range keys {
		removeTOMLKey(document, key)
	}
	var edited bytes.Buffer
	if err := tomledit.Format(&edited, document); err != nil {
		return nil, err
	}
	return edited.Bytes(), nil
}

// codexAppOwnKeys names the settings in content that belong to the home of the
// app that wrote them.
func codexAppOwnKeys(content []byte) ([][]string, error) {
	var config struct {
		SQLiteHome any `toml:"sqlite_home"`
		Notify     any `toml:"notify"`
		MCPServers map[string]struct {
			Env map[string]any `toml:"env"`
		} `toml:"mcp_servers"`
		Marketplaces map[string]struct {
			Source any `toml:"source"`
		} `toml:"marketplaces"`
	}
	if _, err := toml.Decode(string(content), &config); err != nil {
		return nil, errf(constants.ExitUnsafeRefused, "kae cannot read config.toml")
	}
	var keys [][]string
	if config.SQLiteHome != nil {
		keys = append(keys, []string{"sqlite_home"})
	}
	if command, ok := config.Notify.([]any); ok && len(command) > 0 {
		if program, ok := command[0].(string); ok && strings.Contains(program, "/computer-use/") {
			keys = append(keys, []string{"notify"})
		}
	}
	for _, name := range []string{"CODEX_HOME", "NODE_REPL_TRUSTED_CODE_PATHS", "NODE_REPL_TRUSTED_SERVICES"} {
		if _, ok := config.MCPServers["node_repl"].Env[name]; ok {
			keys = append(keys, []string{"mcp_servers", "node_repl", "env", name})
		}
	}
	for name, marketplace := range config.Marketplaces {
		if source, ok := marketplace.Source.(string); ok && strings.Contains(source, "/.tmp/bundled-marketplaces/") {
			keys = append(keys, []string{"marketplaces", name})
		}
	}
	return keys, nil
}

// removeTOMLKey removes a value, or a table with everything under it, however
// the document spells it.
func removeTOMLKey(document *tomledit.Document, key parser.Key) {
	for {
		var entry *tomledit.Entry
		document.Scan(func(full parser.Key, candidate *tomledit.Entry) bool {
			if full.Equals(key) || key.IsPrefixOf(full) {
				entry = candidate
				return false
			}
			return true
		})
		if !entry.Remove() {
			return
		}
	}
}

// configWrite is what prepareCodexAppHome does to the app's config.toml.
func (h codexAppHome) configWrite(settings codexAppSettings) constants.AppConfigWrite {
	_, err := os.Lstat(filepath.Join(h.home(), codexSharedConfigFile))
	switch {
	case err != nil:
		return constants.AppConfigCopied
	case h.record.ConfigDigest != settings.digest:
		return constants.AppConfigReplaced
	}
	return constants.AppConfigKept
}

// prepareCodexAppHome gives an app that is not running the user's current
// settings. It copies config.toml only when codexAppConfigDigest of the user's
// changed, because the app writes to its own copy; the copy it replaces is kept once, as
// config.toml.previous. A copy it keeps still gets the present place of the
// databases. The messages are about the conversations it shares.
func (app *App) prepareCodexAppHome(ctx context.Context, home *codexAppHome, settings codexAppSettings) (constants.AppConfigWrite, []message, error) {
	fail := func(err error) (constants.AppConfigWrite, []message, error) { return "", nil, err }
	root, err := openCodexRoot(home.home())
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	shared, err := openCodexRoot(settings.sharedHome)
	if err != nil {
		return fail(err)
	}
	defer shared.Close()
	notes, err := app.mergeCodexConversations(ctx, root, home.home(), shared, settings.sharedHome)
	if err != nil {
		return fail(err)
	}
	if _, err := app.linkCodexItems(ctx, root, home.home(), shared, settings.sharedHome, codexAppSharedItems); err != nil {
		return fail(err)
	}
	linked := codexConversationsLinked(home.home(), settings.sharedHome)
	databases := home.home()
	if linked {
		databases = settings.sqliteHome
	}
	done := home.configWrite(settings)
	if done == constants.AppConfigKept {
		err = home.keepSQLiteHome(root, databases)
	} else if err = root.Rename(codexSharedConfigFile, codexAppPreviousConfig); err == nil || errors.Is(err, fs.ErrNotExist) {
		if err = home.writeConfig(root, settings.content, databases); err == nil {
			home.record.ConfigDigest = settings.digest
			err = home.save()
		}
	}
	if err != nil {
		return fail(err)
	}
	if linked {
		notes = append(notes, app.indexCodexConversations(ctx, databases, app.codexAppIndexers())...)
	}
	return done, notes, nil
}

// codexAppIndexers is the Codex that the ChatGPT app runs, then the one on PATH.
func (app *App) codexAppIndexers() []string {
	return append(slices.Clone(app.chatGPTCodex), constants.ToolCodex)
}

// writeConfig writes content, which has no sqlite_home, as the app's config.toml.
// Codex keeps its conversation database in sqlite_home, and a value here outranks
// the CODEX_SQLITE_HOME that a login shell can still give the app.
func (h codexAppHome) writeConfig(root *os.Root, content []byte, databases string) error {
	own, err := toml.Marshal(map[string]string{"sqlite_home": databases})
	if err != nil {
		return err
	}
	return patch.WriteFileAtomicRoot(root, codexSharedConfigFile, append(own, content...), 0o600)
}

// keepSQLiteHome gives the app's own config.toml the present place of the databases
// and leaves the app's other settings as they are.
func (h codexAppHome) keepSQLiteHome(root *os.Root, databases string) error {
	content, err := root.ReadFile(codexSharedConfigFile)
	if err != nil {
		return err
	}
	var config struct {
		SQLiteHome string `toml:"sqlite_home"`
	}
	if _, err := toml.Decode(string(content), &config); err == nil && config.SQLiteHome == databases {
		return nil
	}
	if content, err = codexAppConfigWithout(content, [][]string{{"sqlite_home"}}); err != nil {
		return l10n.Errorf("prepare the app's settings from %s: %w", filepath.Join(h.home(), codexSharedConfigFile), err)
	}
	return h.writeConfig(root, content, databases)
}
