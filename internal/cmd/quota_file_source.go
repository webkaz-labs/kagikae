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

// readQuotaLiveCodexFile validates the capture's label and secret reference
// against the canonical metadata before touching the authorized live source.
func (app *App) readQuotaLiveCodexFile(ctx context.Context, tick *state.State, captured account.Account, createLock bool) ([]byte, bool) {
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
	source, err := app.resolveQuotaFileSource(ctx, tick, key)
	if err != nil || !metadata.current(ctx) {
		return nil, false
	}
	payload, err := source.read(ctx)
	if err != nil || !metadata.current(ctx) || !stateLock.current(ctx) ||
		!source.stateFile.current(ctx) || ctx.Err() != nil {
		return nil, false
	}
	// The state writer stays excluded through source selection. The returned
	// bytes are used to build a request after releasing the lock.
	return payload, true
}

func (app *App) resolveQuotaFileSource(ctx context.Context, tick *state.State, key toolAccount) (quotaFileSource, error) {
	if key.tool != constants.ToolCodex || tick == nil || tick.Synced[key.tool] != key.account || !config.ValidFileName(key.account) {
		return quotaFileSource{}, quotaSourceNotSelected
	}
	var source quotaFileSource
	current, err := source.stateFile.read(ctx, app.Paths.StateFile(), true)
	if errors.Is(err, fs.ErrNotExist) {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	if err != nil {
		return quotaFileSource{}, err
	}
	var recorded state.State
	if err := json.Unmarshal(current, &recorded); err != nil || recorded.SchemaVersion != constants.SchemaVersion {
		return quotaFileSource{}, quotaSourceUnsafe
	}
	if recorded.Synced[key.tool] != key.account {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	content, err := source.fragment.read(ctx, app.Paths.MiseGlobalFragmentFile(), false)
	if errors.Is(err, fs.ErrNotExist) {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	if err != nil {
		return quotaFileSource{}, err
	}
	consistent, err := app.globalFragmentContentConsistent(string(content), recorded.Synced)
	if err != nil || !consistent {
		return quotaFileSource{}, quotaSourceBindingChanged
	}
	home := app.Paths.GlobalIsolatedHomeDir(key.tool, key.account)
	env := adapter.Env{GOOS: app.Env.GOOS, Getenv: func(name string) string {
		if name == isolationEnvVar(key.tool) {
			return home
		}
		return ""
	}}
	spec, err := (codex.Codex{}).LocalFileCredentialSpec(env, func(path string) ([]byte, error) {
		if filepath.Dir(path) != home {
			return nil, quotaSourceUnsafe
		}
		return source.configFile.read(ctx, path, false)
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

// The reader opens each path component without following links. Only an absent
// leaf in an opened directory can stand for a missing config file.
type quotaSourceFile struct {
	path   string
	dir    unix.Stat_t
	file   unix.Stat_t
	exists bool
}

func (file *quotaSourceFile) read(ctx context.Context, path string, private bool) ([]byte, error) {
	return file.readInParent(ctx, path, private, nil)
}

func (file *quotaSourceFile) readInParent(ctx context.Context, path string, private bool, expectedParent *unix.Stat_t) ([]byte, error) {
	f, err := file.open(ctx, path, private, expectedParent, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, quotaSourceFileLimit+1))
	if err != nil {
		return nil, quotaSourceUnreadable
	}
	if len(data) > quotaSourceFileLimit {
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
	dir, parent, err := openQuotaSourceParent(ctx, path)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	if expectedParent != nil && (parent.Dev != expectedParent.Dev || parent.Ino != expectedParent.Ino) {
		return nil, quotaSourceBindingChanged
	}
	file.path, file.dir = path, parent
	leaf := filepath.Base(path)
	err = unix.Fstatat(dir, leaf, &file.file, unix.AT_SYMLINK_NOFOLLOW)
	if createLock && errors.Is(err, fs.ErrNotExist) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := createQuotaStateLock(dir, leaf); err != nil {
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
	if mode&unix.S_IFMT != unix.S_IFREG || int(file.file.Uid) != os.Geteuid() ||
		file.file.Nlink != 1 || mode&0o022 != 0 || private && mode&0o7777 != 0o600 {
		return nil, quotaSourceUnsafe
	}
	if file.file.Size > quotaSourceFileLimit {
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

// Create only the standard state lock leaf. A concurrent writer that
// wins creation is inspected by the same guarded open as an existing lock.
func createQuotaStateLock(dir int, leaf string) error {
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

func (file quotaSourceFile) current(ctx context.Context) bool {
	dir, parent, err := openQuotaSourceParent(ctx, file.path)
	if err != nil {
		return false
	}
	defer unix.Close(dir)
	if parent.Dev != file.dir.Dev || parent.Ino != file.dir.Ino {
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

func openQuotaSourceParent(ctx context.Context, path string) (int, unix.Stat_t, error) {
	var info unix.Stat_t
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return -1, info, quotaSourceUnsafe
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return -1, info, quotaSourceUnreadable
	}
	if parent := strings.TrimPrefix(filepath.Dir(path), "/"); parent != "" {
		for part := range strings.SplitSeq(parent, "/") {
			if err := ctx.Err(); err != nil {
				unix.Close(fd)
				return -1, info, err
			}
			next, err := unix.Openat(fd, part, flags, 0)
			unix.Close(fd)
			if err != nil {
				return -1, info, quotaSourceUnsafe
			}
			fd = next
		}
	}
	if unix.Fstat(fd, &info) != nil || int(info.Uid) != os.Geteuid() || info.Mode&0o022 != 0 {
		unix.Close(fd)
		return -1, info, quotaSourceUnsafe
	}
	return fd, info, nil
}
