package cmd

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// claudeUserSettingsName is Claude's user settings file in a configuration
// directory. Its env applies over the process environment, so a kae-owned
// directory that links the real file would take the real home's credential
// directory over its own (docs/ADAPTERS.md § User settings reference).
const claudeUserSettingsName = "settings.json"

// claudeSettingsCopyMarkSuffix names the file beside a kae-written copy of the
// user settings that holds the copy's digest. A copy whose bytes still match
// it is kae's to replace; any other regular file is a private override.
const claudeSettingsCopyMarkSuffix = ".kae-copy"

// claudeUserSettingsCredentialPointer is the JSON pointer of the credential
// directory in a Claude settings document.
var claudeUserSettingsCredentialPointer = "/env/" + claudeadapter.EnvSecureStorageDir

// claudeSettingsWithoutCredentialDir reads the real user settings at source
// and returns what a kae-owned configuration directory must hold instead of a
// link: the document without the credential directory entry. want is false
// when the document has no such entry, so a link stays correct. A document kae
// cannot read, or cannot parse while its text does not name the variable, is
// linked as before.
func claudeSettingsWithoutCredentialDir(source string) (copy []byte, want bool, err error) {
	data, err := readClaudeSettingsFile(source, quotaSourceFileLimit)
	if err != nil {
		// A file kae cannot read, such as a link to nothing, is linked as
		// before: Claude reads the same file through the link.
		return nil, false, nil
	}
	return stripClaudeCredentialDir(source, data)
}

// stripClaudeCredentialDir is claudeSettingsWithoutCredentialDir for the
// document data read from source.
func stripClaudeCredentialDir(source string, data []byte) (copy []byte, want bool, err error) {
	_, present, getErr := patch.GetPointerJSONC(data, claudeUserSettingsCredentialPointer)
	if getErr != nil {
		if bytes.Contains(data, []byte(claudeadapter.EnvSecureStorageDir)) {
			return nil, false, errf(constants.ExitUnsafeRefused,
				"cannot leave %s out of the Claude user settings %s; fix the file, then run the command again",
				claudeadapter.EnvSecureStorageDir, source)
		}
		return nil, false, nil
	}
	if !present {
		return nil, false, nil
	}
	stripped, err := patch.DeletePointerJSONC(data, claudeUserSettingsCredentialPointer)
	if err != nil {
		return nil, false, l10n.Errorf("leave %s out of %s: %w", claudeadapter.EnvSecureStorageDir, source, err)
	}
	return stripped, true, nil
}

type claudeSettingsPlaceKind int

const (
	claudeSettingsMissing claudeSettingsPlaceKind = iota
	claudeSettingsLink
	claudeSettingsKaeCopy
	claudeSettingsLocal
)

// claudeSettingsPlace is what a configuration directory holds as its user
// settings: a link and its target, a copy kae wrote and its bytes, or a
// private override.
type claudeSettingsPlace struct {
	kind    claudeSettingsPlaceKind
	target  string
	content []byte
}

func inspectClaudeSettingsPlace(dest string) (claudeSettingsPlace, error) {
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return claudeSettingsPlace{kind: claudeSettingsMissing}, nil
	}
	if err != nil {
		return claudeSettingsPlace{}, l10n.Errorf("stat link item %s: %w", dest, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(dest)
		if err != nil {
			return claudeSettingsPlace{}, l10n.Errorf("stat link item %s: %w", dest, err)
		}
		return claudeSettingsPlace{kind: claudeSettingsLink, target: target}, nil
	}
	if !info.Mode().IsRegular() {
		return claudeSettingsPlace{kind: claudeSettingsLocal}, nil
	}
	mark, err := os.ReadFile(dest + claudeSettingsCopyMarkSuffix)
	if err != nil {
		return claudeSettingsPlace{kind: claudeSettingsLocal}, nil
	}
	content, err := readClaudeSettingsFile(dest, quotaSourceFileLimit)
	if err != nil {
		return claudeSettingsPlace{kind: claudeSettingsLocal}, nil
	}
	if strings.TrimSpace(string(mark)) != claudeSettingsDigest(content) {
		return claudeSettingsPlace{kind: claudeSettingsLocal}, nil
	}
	return claudeSettingsPlace{kind: claudeSettingsKaeCopy, content: content}, nil
}

func claudeSettingsDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// placeClaudeSettings gives a kae-owned configuration directory the real user
// settings at source: a link while the real file names no credential
// directory, otherwise a copy without that entry. A private override is left
// as it is. After making a link it reads the source once more, so a reference
// written meanwhile turns the link into a copy (the writer's sweep covers links
// it finds; this covers the one made after it looked).
func placeClaudeSettings(source, dest string) error {
	stripped, want, err := claudeSettingsWithoutCredentialDir(source)
	if err != nil {
		return err
	}
	linked, err := placeClaudeSettingsFrom(source, dest, stripped, want)
	if err != nil || !linked {
		return err
	}
	if stripped, want, err = claudeSettingsWithoutCredentialDir(source); err != nil || !want {
		return err
	}
	_, err = placeClaudeSettingsFrom(source, dest, stripped, want)
	return err
}

// placeClaudeSettingsFrom renders dest for a real file whose copy without the
// entry is stripped, wanted when want is true, and reports whether it made a
// new link to source. It reads dest again right before it replaces a link or
// kae's copy and leaves it alone when it changed since it was inspected, so a
// setting a running Claude wrote to the copy meanwhile stays.
func placeClaudeSettingsFrom(source, dest string, stripped []byte, want bool) (linked bool, err error) {
	current, err := inspectClaudeSettingsPlace(dest)
	if err != nil {
		return false, err
	}
	unchanged := func() error {
		claudeSettingsBeforeReplace(dest)
		again, err := inspectClaudeSettingsPlace(dest)
		if err != nil {
			return err
		}
		if again.kind != current.kind || again.target != current.target || !bytes.Equal(again.content, current.content) {
			return errClaudeSettingsChanged
		}
		return nil
	}
	switch {
	case current.kind == claudeSettingsLocal && want && claudeSettingsFileIs(dest, stripped):
		// kae's copy whose digest file a crash left out or behind: the bytes
		// are the copy the real file calls for, so only the digest is written.
		return false, writeClaudeSettingsCopyMark(dest, stripped)
	case current.kind == claudeSettingsLocal:
		return false, nil
	case want:
		if current.kind == claudeSettingsKaeCopy && bytes.Equal(current.content, stripped) {
			return false, nil
		}
		err := writeClaudeSettingsCopy(dest, stripped, unchanged)
		if errors.Is(err, errClaudeSettingsChanged) {
			return false, nil
		}
		return false, err
	case current.kind == claudeSettingsLink && current.target == source:
		return false, nil
	case current.kind == claudeSettingsKaeCopy:
		// Replaced by a rename, so a reader never finds the item missing.
		tmp := dest + claudeSettingsLinkTempInfix + rand.Text()
		if err := os.Symlink(source, tmp); err != nil {
			return false, l10n.Errorf("refresh link %s: %w", dest, err)
		}
		defer os.Remove(tmp)
		if err := unchanged(); errors.Is(err, errClaudeSettingsChanged) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if err := os.Rename(tmp, dest); err != nil {
			return false, l10n.Errorf("refresh link %s: %w", dest, err)
		}
	default:
		if err := linkSharedItem(source, dest); err != nil {
			return false, err
		}
	}
	if err := os.Remove(dest + claudeSettingsCopyMarkSuffix); err != nil && !os.IsNotExist(err) {
		return false, l10n.Errorf("remove %s: %w", dest+claudeSettingsCopyMarkSuffix, err)
	}
	return true, nil
}

// claudeSettingsLinkTempInfix names the temporary link that turns kae's copy
// back into a link by a rename. One a stopped kae left behind is not a stale
// shared link for a launch's check; the next preparation removes it.
const claudeSettingsLinkTempInfix = ".kae-link-"

// claudeSettingsLinkTemp reports whether name is such a temporary link of the
// user settings.
func claudeSettingsLinkTemp(name string) bool {
	return strings.HasPrefix(name, claudeUserSettingsName+claudeSettingsLinkTempInfix)
}

// claudeSettingsBeforeReplace runs right before the rendering checks dest again
// for its replace; tests use it to write dest as a running Claude would.
var claudeSettingsBeforeReplace = func(dest string) {}

// errClaudeSettingsChanged is a settings item that changed after kae inspected
// it; the rendering leaves it to the next one.
var errClaudeSettingsChanged = l10n.Errorf("settings item changed while rendering")

// writeClaudeSettingsCopy replaces dest, a link or kae's earlier copy, with
// data and records its digest, provided ready still holds right before the
// replace. A crash between the two leaves a copy without the entry that kae
// then treats as a private override until its bytes are rendered again, never
// a link that carries the entry.
func writeClaudeSettingsCopy(dest string, data []byte, ready func() error) error {
	if err := patch.WriteFileAtomicChecked(dest, data, 0o600, ready); err != nil {
		if errors.Is(err, errClaudeSettingsChanged) {
			return err
		}
		return l10n.Errorf("write %s: %w", dest, err)
	}
	return writeClaudeSettingsCopyMark(dest, data)
}

// writeClaudeSettingsCopyMark records data, the bytes of kae's copy at dest, as
// the copy's digest.
func writeClaudeSettingsCopyMark(dest string, data []byte) error {
	if err := patch.WriteFileAtomic(dest+claudeSettingsCopyMarkSuffix, []byte(claudeSettingsDigest(data)+"\n"), 0o600); err != nil {
		return l10n.Errorf("write %s: %w", dest+claudeSettingsCopyMarkSuffix, err)
	}
	return nil
}

// claudeSettingsFileIs reports whether dest is a regular file holding exactly data.
func claudeSettingsFileIs(dest string, data []byte) bool {
	info, err := os.Lstat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, err := readClaudeSettingsFile(dest, quotaSourceFileLimit)
	return err == nil && bytes.Equal(content, data)
}

// refreshClaudeSettingsCopy brings dest, the user settings of a prepared
// configuration directory, in line with the real file at source at a launch that
// does not prepare the directory, such as one under the shared side of the
// account's lease (docs/ADAPTERS.md § User settings reference): kae's copy that
// lags the real file is rendered again, and a copy or link of the wrong kind is
// turned into the right one. It looks first without a lock and takes the
// reference writer's lock only when something is to change, so no write of the
// reference passes between its read of the real file and its placement; a busy
// lock leaves dest as it is. A missing item, a link elsewhere and a private
// override are left to the preparation and its note.
func (app *App) refreshClaudeSettingsCopy(source, dest string) error {
	if needed, err := claudeSettingsRefreshNeeded(source, dest); err != nil || !needed {
		return err
	}
	held, err := lock.Acquire(app.Paths.LocksDir(), lockNameClaudeUserSettings)
	if errors.Is(err, lock.ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer held.Close()
	if needed, err := claudeSettingsRefreshNeeded(source, dest); err != nil || !needed {
		return err
	}
	stripped, want, err := claudeSettingsWithoutCredentialDir(source)
	if err != nil {
		return err
	}
	_, err = placeClaudeSettingsFrom(source, dest, stripped, want)
	return err
}

// claudeSettingsRefreshNeeded reports whether refreshClaudeSettingsCopy has
// anything to change at dest.
func claudeSettingsRefreshNeeded(source, dest string) (bool, error) {
	current, err := inspectClaudeSettingsPlace(dest)
	if err != nil {
		return false, err
	}
	if current.kind == claudeSettingsMissing || current.kind == claudeSettingsLink && current.target != source {
		return false, nil
	}
	stripped, want, err := claudeSettingsWithoutCredentialDir(source)
	if err != nil {
		return false, err
	}
	switch current.kind {
	case claudeSettingsLink:
		return want, nil
	case claudeSettingsKaeCopy:
		if want {
			return !bytes.Equal(current.content, stripped), nil
		}
		// Linking back needs the real file to link to.
		_, err := os.Stat(source)
		return err == nil, nil
	}
	return want && claudeSettingsFileIs(dest, stripped), nil
}

// withClaudeCredentialSettings returns a claude child's arguments with a
// --settings env entry naming credDir, so the launch keeps its credential
// directory over a reference in the user settings (--settings wins over them;
// ACCEPTANCE § Claude same-store relogin with ordinary launches). A --settings
// the child already has, as --settings <value> or --settings=<value> with inline
// JSON or a settings file path, is read and merged into one inline JSON value
// that keeps its other keys and env entries; one kae cannot merge stops with
// exit 10 (docs/CLI.md § kae run Semantics). named reports whether the real user
// settings name a credential directory; without one, and for other children,
// the arguments are returned as they are. It is separate from
// claudeSharedRunArgs because the shared-config and native launches know
// credDir only after their preparation, long after the arguments are checked.
func withClaudeCredentialSettings(child []string, credDir string, named bool) ([]string, error) {
	if !named || len(child) == 0 || filepath.Base(child[0]) != toolBinary(constants.ToolClaude) {
		return child, nil
	}
	args, err := withClaudeLoginSettings(child[1:], credDir)
	if err != nil {
		return nil, err
	}
	return append([]string{child[0]}, args...), nil
}

// withClaudeLoginSettings is withClaudeCredentialSettings for claude's arguments
// alone, without the executable: what kae's claude entry merges for a claude it
// starts.
func withClaudeLoginSettings(args []string, credDir string) ([]string, error) {
	at, end, value, err := findClaudeSettingsArg(args)
	if err != nil {
		return nil, err
	}
	settings := map[string]json.RawMessage{}
	if at >= 0 {
		if settings, err = readClaudeSettingsArg(value); err != nil {
			return nil, err
		}
	} else {
		at, end = 0, 0
	}
	// Merged into the child's own env entries, which it keeps.
	env := map[string]json.RawMessage{}
	if raw, ok := settings["env"]; ok && (json.Unmarshal(raw, &env) != nil || env == nil) {
		return nil, claudeSettingsMergeRefusal(msgf("its env is not a JSON object"))
	}
	dir, err := json.Marshal(credDir)
	if err != nil {
		return nil, err
	}
	env[claudeadapter.EnvSecureStorageDir] = dir
	if settings["env"], err = json.Marshal(env); err != nil {
		return nil, err
	}
	merged, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	return slices.Replace(slices.Clone(args), at, end, "--settings", string(merged)), nil
}

// findClaudeSettingsArg finds the one --settings in claude's arguments (without
// the executable) before the prompt separator: the index of its first argument,
// the index past its value and the value; at is -1 without one.
func findClaudeSettingsArg(args []string) (at, end int, value string, err error) {
	at = -1
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		flag, inline, hasInline := strings.Cut(args[i], "=")
		if flag != "--settings" {
			continue
		}
		if at >= 0 {
			return 0, 0, "", claudeSettingsMergeRefusal(msgf("it is given more than once"))
		}
		at, end, value = i, i+1, inline
		if !hasInline && i+1 < len(args) {
			value, end = args[i+1], i+2
			i++
		}
		if strings.TrimSpace(value) == "" {
			return 0, 0, "", claudeSettingsMergeRefusal(msgf("it has no value"))
		}
	}
	return at, end, value, nil
}

// readClaudeSettingsArg reads a --settings value, inline JSON or a settings file
// path, as a JSON object.
func readClaudeSettingsArg(value string) (map[string]json.RawMessage, error) {
	data := []byte(strings.TrimSpace(value))
	if data[0] != '{' {
		var err error
		if data, err = readClaudeSettingsFile(value, claudeRunPermissionSettingsLimit); err != nil {
			return nil, claudeSettingsMergeRefusal(msgf("kae cannot read the settings file"))
		}
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(data, &settings) != nil || settings == nil {
		return nil, claudeSettingsMergeRefusal(msgf("it is not a JSON object"))
	}
	return settings, nil
}

// claudeSettingsMergeRefusal is the exit 10 of a --settings kae cannot merge the
// credential directory into.
func claudeSettingsMergeRefusal(why message) error {
	return errf(constants.ExitUnsafeRefused,
		"kae cannot add its Claude login to the command's --settings because %s; nothing was changed. Pass one --settings with a JSON object or a readable settings file",
		why)
}

// withCredentialSettings is withClaudeCredentialSettings for the real user
// settings of app.
func (app *App) withCredentialSettings(child []string, credDir string) ([]string, error) {
	return withClaudeCredentialSettings(child, credDir, app.claudeUserSettingsNamed())
}

// linkBindItem links dst to src as linkSharedItem does, except Claude's user
// settings, which placeClaudeSettings renders.
func linkBindItem(tool, src, dst string) error {
	if tool == constants.ToolClaude && filepath.Base(dst) == claudeUserSettingsName {
		return placeClaudeSettings(src, dst)
	}
	return linkSharedItem(src, dst)
}

// claudeSettingsPlaceStale reports whether dest needs a preparation before a
// launch may read it: a link to source while source names a credential
// directory, or kae's copy while source names none. A copy whose other content
// lags the source is not stale here: a launch that shares the prepared
// directory renders it first (refreshClaudeSettingsCopy), and one whose render
// met a busy lock goes on with the copy it has.
func claudeSettingsPlaceStale(source string, current claudeSettingsPlace) (bool, error) {
	_, want, err := claudeSettingsWithoutCredentialDir(source)
	if err != nil {
		return false, err
	}
	switch current.kind {
	case claudeSettingsLink:
		return current.target != source || want, nil
	case claudeSettingsKaeCopy:
		return !want, nil
	}
	return false, nil
}

// claudeSettingsDirs lists every kae-owned Claude configuration directory that
// can link the real user settings: bound directories' shared, tree and
// isolated stores, global isolated homes, shared-config homes and managed
// login generations.
func (app *App) claudeSettingsDirs() ([]string, error) {
	root := app.Paths.IsolationDir()
	tool := constants.ToolClaude
	patterns := []string{
		filepath.Join(root, "*", tool, "shared"),
		filepath.Join(root, "*", tool, "tree"),
		filepath.Join(root, "*", tool, "isolated", "*", "config"),
		filepath.Join(app.Paths.GlobalIsolationDir(), tool, "*"),
		filepath.Join(app.Paths.GlobalIsolationDir(), tool, "*", ".shared-run"),
		filepath.Join(app.Paths.GlobalIsolationDir(), tool, "*", ".shared-run", ".native-login", "*"),
	}
	var dirs []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		for _, dir := range matches {
			if info, err := os.Lstat(dir); err == nil && info.IsDir() {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs, nil
}

// renderClaudeSettingsCopies brings every kae-owned configuration directory
// whose user settings are a link to the real file, or kae's copy of it, in
// line with the real file (placeClaudeSettings). Private overrides and
// directories without the file are left alone. It returns the directories it
// could not render; the caller decides whether that stops it.
func (app *App) renderClaudeSettingsCopies() ([]string, error) {
	return app.renderClaudeSettingsCopiesFor(nil)
}

// renderClaudeSettingsCopiesFor is renderClaudeSettingsCopies for a writer
// about to replace the real file with next: each link to the real file and
// each kae copy gets the copy next calls for, before next is visible. A nil
// next renders from the file as it is.
func (app *App) renderClaudeSettingsCopiesFor(next []byte) ([]string, error) {
	source := filepath.Join(app.realToolHome(constants.ToolClaude), claudeUserSettingsName)
	var stripped []byte
	want := false
	if next != nil {
		var err error
		if stripped, want, err = stripClaudeCredentialDir(source, next); err != nil {
			return nil, err
		}
	}
	dirs, err := app.claudeSettingsDirs()
	if err != nil {
		return nil, err
	}
	var failed []string
	for _, dir := range dirs {
		dest := filepath.Join(dir, claudeUserSettingsName)
		current, err := inspectClaudeSettingsPlace(dest)
		if err != nil {
			failed = append(failed, dir)
			continue
		}
		switch current.kind {
		case claudeSettingsMissing, claudeSettingsLocal:
			continue
		case claudeSettingsLink:
			reaches, known := claudeSettingsLinkReaches(dest, current.target, source)
			if !known {
				failed = append(failed, dir)
				continue
			}
			if !reaches {
				continue
			}
		}
		if !want {
			// Linking back needs the real file to link to.
			if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if next == nil {
			err = placeClaudeSettings(source, dest)
		} else {
			_, err = placeClaudeSettingsFrom(source, dest, stripped, want)
		}
		if err != nil {
			failed = append(failed, dir)
		}
	}
	return failed, nil
}

// claudeSettingsLinkReaches reports whether the link dest, whose text is
// target, reaches the real user settings at source, under whatever spelling of
// the home, the data directory or /var it was written with. known is false
// for a link kae cannot resolve that does not name source literally, which the
// writer refuses rather than skips.
func claudeSettingsLinkReaches(dest, target, source string) (reaches, known bool) {
	if target == source {
		return true, true
	}
	linked, err := os.Stat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return claudeSettingsDanglingLinkReaches(target, source)
	}
	if err != nil {
		return false, false
	}
	real, err := os.Stat(source)
	if err != nil {
		return false, errors.Is(err, os.ErrNotExist)
	}
	return os.SameFile(linked, real), true
}

// claudeSettingsDanglingLinkReaches settles a link to nothing: with the real
// file absent, the link reaches it when the link's directory resolves to the
// real file's directory, so a deleted real file does not leave kae refusing
// every write behind a link that relinking cannot remove.
func claudeSettingsDanglingLinkReaches(target, source string) (reaches, known bool) {
	if _, err := os.Lstat(source); !errors.Is(err, os.ErrNotExist) {
		return false, false
	}
	want, err := preservationFileTarget(source)
	if err != nil {
		return false, false
	}
	got, err := preservationFileTarget(target)
	if err != nil {
		return false, false
	}
	return got == want, true
}
