package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const quotaSourceFileLimit = 1 << 20

type quotaSourceError string

func (e quotaSourceError) Error() string { return string(e) }

const (
	quotaSourceNotSelected      quotaSourceError = "not_selected"
	quotaSourceBindingChanged   quotaSourceError = "binding_changed"
	quotaSourceUnsupportedStore quotaSourceError = "unsupported_store"
	quotaSourceMissing          quotaSourceError = "source_missing"
	quotaSourceUnreadable       quotaSourceError = "source_unreadable"
	quotaSourceUnsafe           quotaSourceError = "unsafe_source"
	quotaSourceTooLarge         quotaSourceError = "source_too_large"
)

// quotaFileSource authorizes a read of one adapter-resolved file against the
// caller's recorded selection. Resolve and read it under the shared state lock.
type quotaFileSource struct {
	stateFile, fragment, configFile quotaSourceFile
	credentialPath                  string
}

type quotaFileMode uint8

const (
	quotaFileIsolated quotaFileMode = iota
	quotaFileShared
	quotaFileManaged
)

func (app *App) readQuotaLiveCodexFile(ctx context.Context, tick *state.State, captured account.Account, createLock bool) ([]byte, bool) {
	return app.readQuotaCodexFile(ctx, tick, captured, quotaFileIsolated, createLock)
}

func (app *App) readQuotaSharedCodexFile(ctx context.Context, tick *state.State, captured account.Account, createLock bool) ([]byte, bool) {
	if !app.quotaSharedCodexEnvAllowed("") {
		return nil, false
	}
	return app.readQuotaCodexFile(ctx, tick, captured, quotaFileShared, createLock)
}

func (app *App) readQuotaSelectedCodexFile(ctx context.Context, tick *state.State, captured account.Account, createLock bool) ([]byte, bool) {
	if quotaSharedSelected(tick, captured.Name) {
		if !app.quotaSharedCodexEnvAllowed(app.codexSharedRunHome(captured.Name)) {
			return nil, false
		}
		return app.readQuotaCodexFile(ctx, tick, captured, quotaFileShared, createLock)
	}
	return app.readQuotaLiveCodexFile(ctx, tick, captured, createLock)
}

func (app *App) readQuotaManagedCodexFile(ctx context.Context, tick *state.State, captured account.Account, createLock bool) ([]byte, bool) {
	auth := captured.Artifacts["auth"]
	if !createLock || app.ConfigErr != nil || auth.Kind != "" && auth.Kind != constants.KindFile {
		return nil, false
	}
	return app.readQuotaCodexFile(ctx, tick, captured, quotaFileManaged, createLock)
}

func quotaManagedCodexInactive(st *state.State, name string) bool {
	// A case-folded label can be another spelling of the same store.
	return st != nil && !strings.EqualFold(st.Active[constants.ToolCodex], name) &&
		!strings.EqualFold(st.Synced[constants.ToolCodex], name)
}

// readQuotaCodexFile validates the capture's label and secret reference
// against the canonical metadata before touching the authorized live source.
func (app *App) readQuotaCodexFile(ctx context.Context, tick *state.State, captured account.Account, mode quotaFileMode, createLock bool) ([]byte, bool) {
	key := toolAccount{captured.Tool, captured.Name}
	if key.tool != constants.ToolCodex || !config.ValidFileName(key.account) || captured.CapturedAt.IsZero() {
		return nil, false
	}
	saved := captured.Artifacts["auth"]
	if !saved.Present || saved.SecretRef != account.SecretRef(key.tool, key.account, "auth") {
		return nil, false
	}
	var stateLock quotaSourceFile
	file, err := stateLock.open(ctx, lock.Path(app.Paths.LocksDir(), lockNameState), true, nil, createLock)
	if err != nil {
		return nil, false
	}
	held, err := lock.AcquireSharedFile(file)
	if err != nil {
		return nil, false
	}
	stop := context.AfterFunc(ctx, held.Release)
	defer func() {
		if stop() {
			held.Release()
		}
	}()
	if !stateLock.current(ctx) {
		return nil, false
	}
	var metadata quotaSourceFile
	raw, err := metadata.read(ctx, filepath.Join(app.Paths.AccountDir(key.tool, key.account), "account.toml"), true)
	if err != nil {
		return nil, false
	}
	current, err := account.DecodeMetadata(raw)
	if err != nil || current.Tool != key.tool || current.Name != key.account ||
		!current.CapturedAt.Equal(captured.CapturedAt) || current.Artifacts["auth"] != saved {
		return nil, false
	}
	source, err := app.resolveQuotaFileSource(ctx, tick, key, mode)
	if err != nil || !metadata.current(ctx) {
		return nil, false
	}
	var payload []byte
	if mode == quotaFileManaged {
		payload, err = app.readManagedCodexQuotaSource(ctx, key.account)
		if !source.fragment.current(ctx) {
			return nil, false
		}
	} else {
		payload, err = source.read(ctx)
	}
	if err != nil || !metadata.current(ctx) || !stateLock.current(ctx) ||
		!source.stateFile.current(ctx) || ctx.Err() != nil {
		return nil, false
	}
	// The state writer stays excluded through source selection. The returned
	// bytes are used to build a request after releasing the lock.
	return payload, true
}

func (app *App) resolveQuotaFileSource(ctx context.Context, tick *state.State, key toolAccount, mode quotaFileMode) (quotaFileSource, error) {
	selected := func(st *state.State) bool {
		switch mode {
		case quotaFileShared:
			return quotaSharedSelected(st, key.account)
		case quotaFileManaged:
			return quotaManagedCodexInactive(st, key.account)
		default:
			return st != nil && st.Synced[key.tool] == key.account
		}
	}
	if key.tool != constants.ToolCodex || !config.ValidFileName(key.account) || !selected(tick) {
		return quotaFileSource{}, quotaSourceNotSelected
	}
	var source quotaFileSource
	source.stateFile.allowMissingParent = mode == quotaFileManaged
	current, err := source.stateFile.read(ctx, app.Paths.StateFile(), true)
	var recorded state.State
	switch {
	case mode == quotaFileManaged && errors.Is(err, fs.ErrNotExist):
	case errors.Is(err, fs.ErrNotExist):
		return quotaFileSource{}, quotaSourceBindingChanged
	case err != nil:
		return quotaFileSource{}, err
	default:
		if err := json.Unmarshal(current, &recorded, json.RejectUnknownMembers(mode != quotaFileIsolated)); err != nil || recorded.SchemaVersion != constants.SchemaVersion {
			return quotaFileSource{}, quotaSourceUnsafe
		}
	}
	if !selected(&recorded) {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	source.fragment.allowMissingParent = mode != quotaFileIsolated
	content, err := source.fragment.read(ctx, app.Paths.MiseGlobalFragmentFile(), false)
	if errors.Is(err, fs.ErrNotExist) && mode == quotaFileIsolated {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return quotaFileSource{}, err
	}
	consistent, err := app.globalFragmentContentConsistent(string(content), &recorded)
	if err != nil || !consistent {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	if mode == quotaFileManaged {
		return source, nil
	}
	env := adapter.Env{GOOS: app.Env.GOOS, Getenv: func(string) string { return "" }}
	if mode == quotaFileShared {
		env.Home = app.Env.Home
	} else {
		home := app.Paths.GlobalIsolatedHomeDir(key.tool, key.account)
		env.Getenv = func(name string) string {
			if name == isolationEnvVar(key.tool) {
				return home
			}
			return ""
		}
	}
	home := (codex.Codex{}).UsageHome(env)
	spec, err := (codex.Codex{}).LocalFileCredentialSpec(env, func(path string) ([]byte, error) {
		if filepath.Dir(path) != home {
			return nil, quotaSourceUnsafe
		}
		content, err := source.configFile.read(ctx, path, false)
		if err == nil && mode == quotaFileShared && !quotaSharedCodexConfigAllowed(content) {
			return nil, quotaSourceUnsupportedStore
		}
		return content, err
	})
	if errors.Is(err, adapter.ErrUnsupported) {
		return quotaFileSource{}, quotaSourceUnsupportedStore
	}
	if err != nil {
		return quotaFileSource{}, err
	}
	if spec.Kind != constants.KindFile || filepath.Dir(spec.Target) != home {
		return quotaFileSource{}, quotaSourceUnsafe
	}
	source.credentialPath = spec.Target
	return source, nil
}

func (app *App) quotaSharedCodexEnvAllowed(managedLaunchHome string) bool {
	env := app.Env
	if app.shellEnv != nil {
		env = *app.shellEnv
	}
	if env.IsSet("CODEX_HOME") && (managedLaunchHome == "" || env.Getenv("CODEX_HOME") != managedLaunchHome) {
		return false
	}
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL"} {
		if env.IsSet(name) {
			return false
		}
	}
	home := app.Env.Home
	return filepath.IsAbs(home) && filepath.Clean(home) == home && home != "/"
}

func quotaSharedCodexConfigAllowed(content []byte) bool {
	var settings map[string]any
	meta, err := toml.Decode(string(content), &settings)
	if err != nil {
		return false
	}
	for _, key := range meta.Keys() {
		setting := key[0]
		if len(key) >= 3 && strings.EqualFold(setting, "profiles") {
			setting = key[2]
		}
		switch strings.ToLower(setting) {
		case "chatgpt_base_url", "openai_base_url", "model_provider", "model_providers":
			return false
		}
	}
	return true
}

func (source quotaFileSource) current(ctx context.Context) bool {
	return source.stateFile.current(ctx) && source.fragment.current(ctx) && source.configFile.current(ctx)
}

func (source quotaFileSource) read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !source.current(ctx) {
		return nil, quotaSourceBindingChanged
	}
	var credential quotaSourceFile
	data, err := credential.readInParent(ctx, source.credentialPath, true, &source.configFile.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, quotaSourceMissing
	}
	if err != nil {
		return nil, err
	}
	if !source.current(ctx) || !credential.current(ctx) {
		return nil, quotaSourceBindingChanged
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// The reader opens path components without following links. Missing files
// normally require an opened parent.
type quotaSourceFile struct {
	path               string
	dir                unix.Stat_t
	file               unix.Stat_t
	root               *guardedSourceRoot
	maxBytes           int64
	exists             bool
	allowMissingParent bool
	// allowUnownedAbsence permits ENOENT for discovery metadata in a shared cwd.
	// Existing entries still require private ownership and no links.
	allowUnownedAbsence bool
	missingParent       bool
}

type guardedSourceRoot struct {
	path string
	dir  unix.Stat_t
}

func (root *guardedSourceRoot) matches(info unix.Stat_t) bool {
	return info.Dev == root.dir.Dev && info.Ino == root.dir.Ino && quotaSourceParentOwned(info)
}

func (file *quotaSourceFile) read(ctx context.Context, path string, private bool) ([]byte, error) {
	return file.readInParent(ctx, path, private, nil)
}

func (file *quotaSourceFile) readInParent(ctx context.Context, path string, private bool, expectedParent *unix.Stat_t) ([]byte, error) {
	f, err := file.open(ctx, path, private, expectedParent, false)
	return file.readOpened(ctx, f, err)
}

func (file *quotaSourceFile) byteLimit() int64 {
	if file.maxBytes > 0 {
		return file.maxBytes
	}
	return quotaSourceFileLimit
}

func (file *quotaSourceFile) readOpened(ctx context.Context, f *os.File, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := file.byteLimit()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, quotaSourceUnreadable
	}
	if int64(len(data)) > limit {
		return nil, quotaSourceTooLarge
	}
	var observed unix.Stat_t
	if int64(len(data)) != file.file.Size ||
		unix.Fstat(int(f.Fd()), &observed) != nil || !sameQuotaSourceFile(observed, file.file) || !file.current(ctx) {
		return nil, quotaSourceBindingChanged
	}
	return data, nil
}

func (file *quotaSourceFile) open(ctx context.Context, path string, private bool, expectedParent *unix.Stat_t, createLock bool) (*os.File, error) {
	file.path = path
	dir, parent, err := file.openParent(ctx, path)
	if err != nil {
		file.missingParent = errors.Is(err, fs.ErrNotExist)
		file.dir = parent
		return nil, err
	}
	defer unix.Close(dir)
	if expectedParent != nil && (parent.Dev != expectedParent.Dev || parent.Ino != expectedParent.Ino) {
		return nil, quotaSourceBindingChanged
	}
	return file.openAt(ctx, dir, parent, private, createLock)
}

func (file *quotaSourceFile) openInRoot(ctx context.Context, root *os.Root, path string, private, createLock bool) (*os.File, error) {
	file.path = path
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var parent unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &parent); err != nil || !quotaSourceParentOwned(parent) {
		return nil, quotaSourceUnsafe
	}
	return file.openAt(ctx, int(dir.Fd()), parent, private, createLock)
}

func (file *quotaSourceFile) openAt(ctx context.Context, dir int, parent unix.Stat_t, private, createLock bool) (*os.File, error) {
	file.dir = parent
	leaf := filepath.Base(file.path)
	err := unix.Fstatat(dir, leaf, &file.file, unix.AT_SYMLINK_NOFOLLOW)
	if createLock && errors.Is(err, fs.ErrNotExist) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := createQuotaSourceLock(dir, leaf); err != nil {
			return nil, err
		}
		err = unix.Fstatat(dir, leaf, &file.file, unix.AT_SYMLINK_NOFOLLOW)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, quotaSourceUnreadable
	}
	file.exists = true
	mode := file.file.Mode
	if !ownQuotaSourceFile(file.file) || mode&0o022 != 0 || private && mode&0o7777 != 0o600 {
		return nil, quotaSourceUnsafe
	}
	if file.file.Size > file.byteLimit() {
		return nil, quotaSourceTooLarge
	}
	fd, err := unix.Openat(dir, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, quotaSourceUnreadable
	}
	var observed unix.Stat_t
	if unix.Fstat(fd, &observed) != nil || !sameQuotaSourceFile(observed, file.file) {
		unix.Close(fd)
		return nil, quotaSourceBindingChanged
	}
	return os.NewFile(uintptr(fd), leaf), nil
}

// A concurrent writer that wins lock creation is inspected by the same
// guarded open as an existing lock.
func createQuotaSourceLock(dir int, leaf string) error {
	const flags = unix.O_RDONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(dir, leaf, flags, 0o600)
	if err == nil {
		unix.Close(fd)
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return quotaSourceUnreadable
}

// ownQuotaSourceFile reports whether info is a regular file of the user with one link.
func ownQuotaSourceFile(info unix.Stat_t) bool {
	return info.Mode&unix.S_IFMT == unix.S_IFREG && int(info.Uid) == os.Geteuid() && info.Nlink == 1
}

// onlyModeUnsafe reports whether a file that open refused is one it takes with the mode 0600.
func (file *quotaSourceFile) onlyModeUnsafe() bool {
	return file.exists && ownQuotaSourceFile(file.file) && file.file.Mode&0o7777 != 0o600 && file.file.Size <= file.byteLimit()
}

func (file quotaSourceFile) current(ctx context.Context) bool {
	dir, parent, err := file.openParent(ctx, file.path)
	sameParent := parent.Dev == file.dir.Dev && parent.Ino == file.dir.Ino
	if err != nil {
		return file.missingParent && errors.Is(err, fs.ErrNotExist) && sameParent
	}
	defer unix.Close(dir)
	if file.missingParent || !sameParent {
		return false
	}
	var observed unix.Stat_t
	err = unix.Fstatat(dir, filepath.Base(file.path), &observed, unix.AT_SYMLINK_NOFOLLOW)
	if !file.exists {
		return errors.Is(err, fs.ErrNotExist)
	}
	return err == nil && sameQuotaSourceFile(observed, file.file)
}

func sameQuotaSourceFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mode == b.Mode &&
		a.Uid == b.Uid && a.Nlink == b.Nlink && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func (file *quotaSourceFile) openParent(ctx context.Context, path string) (int, unix.Stat_t, error) {
	var info unix.Stat_t
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return -1, info, quotaSourceUnsafe
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	start := "/"
	parent := strings.TrimPrefix(filepath.Dir(path), "/")
	if file.root != nil {
		start = file.root.path
		var err error
		parent, err = filepath.Rel(start, filepath.Dir(path))
		if err != nil || !filepath.IsLocal(parent) {
			return -1, info, quotaSourceUnsafe
		}
	}
	fd, err := unix.Open(start, flags, 0)
	if err != nil {
		return -1, info, quotaSourceUnreadable
	}
	if file.root != nil && (unix.Fstat(fd, &info) != nil || !file.root.matches(info)) {
		unix.Close(fd)
		return -1, info, quotaSourceBindingChanged
	}
	if parent != "" && parent != "." {
		for part := range strings.SplitSeq(parent, "/") {
			if err := ctx.Err(); err != nil {
				unix.Close(fd)
				return -1, info, err
			}
			next, err := unix.Openat(fd, part, flags, 0)
			if err != nil {
				missing := file.allowMissingParent && errors.Is(err, fs.ErrNotExist) && unix.Fstat(fd, &info) == nil &&
					(file.allowUnownedAbsence || quotaSourceParentOwned(info))
				unix.Close(fd)
				if missing {
					return -1, info, fs.ErrNotExist
				}
				return -1, info, quotaSourceUnsafe
			}
			unix.Close(fd)
			fd = next
		}
	}
	if unix.Fstat(fd, &info) != nil {
		unix.Close(fd)
		return -1, info, quotaSourceUnsafe
	}
	if !quotaSourceParentOwned(info) {
		defer unix.Close(fd)
		var leaf unix.Stat_t
		if file.allowUnownedAbsence &&
			errors.Is(unix.Fstatat(fd, filepath.Base(path), &leaf, unix.AT_SYMLINK_NOFOLLOW), fs.ErrNotExist) {
			return -1, info, fs.ErrNotExist
		}
		return -1, info, quotaSourceUnsafe
	}
	return fd, info, nil
}

func quotaSourceParentOwned(info unix.Stat_t) bool {
	return int(info.Uid) == os.Geteuid() && info.Mode&0o022 == 0
}
