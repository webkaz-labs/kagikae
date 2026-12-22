package cmd

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	codexAppRecordFile     = "app.json"
	codexAppHomeDir        = "home"
	codexAppUserDataDir    = "user-data"
	codexAppSingletonLock  = "SingletonLock"
	codexAppRemovingPrefix = ".removing-"
)

// codexAppID is the name of an app home: random, so that renaming an account
// moves nothing the app has recorded by path. placeCodexAppHome alone changes it.
var codexAppID = regexp.MustCompile("^(?:" + regexp.QuoteMeta(codexAppRemovingPrefix) + ")?[0-9a-f]{16}$")

// codexAppRecord is app.json (docs/DATA-MODEL.md § ChatGPT app homes).
type codexAppRecord struct {
	SchemaVersion int    `json:"schema_version"`
	Account       string `json:"account"`
	ConfigDigest  string `json:"config_digest,omitzero"`
	// MovedFrom is the ID the home had, while the links at that path may be missing.
	MovedFrom string `json:"moved_from,omitzero"`
}

// codexAppHome is the place of one account's ChatGPT app: its Codex home and
// its browser data. dir has no symlink in it.
type codexAppHome struct {
	dir    string
	record codexAppRecord
}

func (h codexAppHome) home() string     { return filepath.Join(h.dir, codexAppHomeDir) }
func (h codexAppHome) userData() string { return filepath.Join(h.dir, codexAppUserDataDir) }

// removing reports whether an earlier kae app rm stopped before the end.
func (h codexAppHome) removing() bool {
	return strings.HasPrefix(filepath.Base(h.dir), codexAppRemovingPrefix)
}

func codexAppLockName(account string) string { return "codex-app-" + account }

func (app *App) acquireCodexAppLock(account string) (*lock.Lock, error) {
	return app.acquireNamedLock(codexAppLockName(account),
		"another kae process is using the ChatGPT app of codex/%s; retry shortly", account)
}

// codexAppDirs lists the app homes by directory without reading their records,
// so a check that must not miss a running app does not depend on one. A
// directory kae did not name is not listed. Below the data directory no link is
// followed, as in createCodexAppHome.
func (app *App) codexAppDirs() ([]string, error) {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root := app.codexSharedPathAt(data, app.Paths.AppHomeRoot(constants.ToolCodex))
	for _, dir := range []string{filepath.Dir(root), root} {
		if _, err := codexSharedEntry(dir, true, false); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && codexAppID.MatchString(entry.Name()) {
			dirs = append(dirs, filepath.Join(root, entry.Name()))
		}
	}
	return dirs, nil
}

// codexAppHomes reads the app homes. A directory without a record is a creation
// that stopped before its end, or what a removal leaves for the conversations.
func (app *App) codexAppHomes(ctx context.Context) ([]codexAppHome, error) {
	dirs, err := app.codexAppDirs()
	if err != nil {
		return nil, err
	}
	var homes []codexAppHome
	for _, dir := range dirs {
		record, err := readCodexAppRecord(ctx, dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		homes = append(homes, codexAppHome{dir: dir, record: record})
	}
	return homes, nil
}

// codexAppHomesOf is the app homes of one account: the one in use first, then
// any whose removal stopped before its end.
func (app *App) codexAppHomesOf(ctx context.Context, account string) ([]codexAppHome, error) {
	homes, err := app.codexAppHomes(ctx)
	if err != nil {
		return nil, err
	}
	var inUse, removing []codexAppHome
	for _, home := range homes {
		switch {
		case home.record.Account != account:
		case home.removing():
			removing = append(removing, home)
		default:
			inUse = append(inUse, home)
		}
	}
	return append(inUse, removing...), nil
}

// codexAppAccountPreflight refuses to take the name of an account away from an
// app home, or to give a new account one that another left behind.
func (app *App) codexAppAccountPreflight(ctx context.Context, tool, name string) error {
	if tool != constants.ToolCodex {
		return nil
	}
	homes, err := app.codexAppHomesOf(ctx, name)
	if err != nil || len(homes) == 0 {
		return err
	}
	return errf(constants.ExitUnsafeRefused, "codex/%s has a ChatGPT app on this Mac. Run kae app rm codex %s first.", name, name)
}

func readCodexAppRecord(ctx context.Context, dir string) (codexAppRecord, error) {
	root, err := openCodexRoot(dir)
	if err != nil {
		return codexAppRecord{}, err
	}
	defer root.Close()
	path := filepath.Join(dir, codexAppRecordFile)
	var file quotaSourceFile
	opened, err := file.openInRoot(ctx, root, path, true, false)
	content, err := file.readOpened(ctx, opened, err)
	if errors.Is(err, fs.ErrNotExist) {
		return codexAppRecord{}, err
	}
	var record codexAppRecord
	if err != nil || json.Unmarshal(content, &record) != nil ||
		record.SchemaVersion != constants.SchemaVersion || record.Account == "" {
		return codexAppRecord{}, errf(constants.ExitUnsafeRefused, "kae cannot read the record of a ChatGPT app: %s", path)
	}
	return record, nil
}

// save writes the record under the caller's app lock.
func (h codexAppHome) save() error {
	root, err := openCodexRoot(h.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	content, err := json.Marshal(h.record)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomicRoot(root, codexAppRecordFile, append(content, '\n'), patch.CredentialFileMode)
}

// createCodexAppHome makes an empty app home. The record comes last: until it
// exists, the directory is no app home.
func (app *App) createCodexAppHome(account string) (codexAppHome, error) {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return codexAppHome{}, err
	}
	anchor, err := openCodexRoot(data)
	if err != nil {
		return codexAppHome{}, err
	}
	defer anchor.Close()
	dir := filepath.Join(app.codexSharedPathAt(data, app.Paths.AppHomeRoot(constants.ToolCodex)), newCodexAppID())
	relative, err := filepath.Rel(data, dir)
	if err != nil {
		return codexAppHome{}, err
	}
	root, _, err := openCodexRootDir(anchor, data, relative, createCodexHome)
	if err != nil {
		return codexAppHome{}, err
	}
	defer root.Close()
	for _, name := range []string{codexAppHomeDir, codexAppUserDataDir} {
		if err := root.Mkdir(name, 0o700); err != nil {
			return codexAppHome{}, err
		}
	}
	home := codexAppHome{dir: dir, record: codexAppRecord{SchemaVersion: constants.SchemaVersion, Account: account}}
	return home, home.save()
}

// codexAppLockAge bounds how much later than its SingletonLock a process may
// have started and still be the one that wrote it.
const codexAppLockAge = 10 * time.Second

// codexAppProcess reports whether the app of one app home is running, from the
// SingletonLock link the app keeps in its browser data ("<host>-<pid>"), and its
// process id. It reads no other process's argv or environment. A lock kae cannot
// read counts as running, with process id 0: every caller refuses or leaves
// something alone for a running app.
func codexAppProcess(dir string) (pid int, running bool) {
	path := filepath.Join(dir, codexAppUserDataDir, codexAppSingletonLock)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false
	}
	if err != nil {
		return 0, true
	}
	target, err := os.Readlink(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false
	}
	pid, parseErr := strconv.Atoi(target[strings.LastIndexByte(target, '-')+1:])
	if err != nil || parseErr != nil || pid <= 1 {
		return 0, true
	}
	birth, err := runner.ProcessBirth(pid)
	switch signal := unix.Kill(pid, 0); {
	case errors.Is(signal, unix.ESRCH):
		return 0, false
	case errors.Is(signal, unix.EPERM) && errors.Is(err, fs.ErrInvalid):
		return 0, false // another user's process, which took the process id later
	}
	seconds, _, _ := strings.Cut(birth, ".")
	started, parseErr := strconv.ParseInt(seconds, 10, 64)
	if err != nil || parseErr != nil {
		return pid, true
	}
	if time.Unix(started, 0).After(info.ModTime().Add(codexAppLockAge)) {
		return 0, false
	}
	return pid, true
}

// runningCodexApps is the process ids of every running ChatGPT app kae opened;
// 0 stands for one kae cannot identify. An unreadable root counts as one too.
func (app *App) runningCodexApps() []int {
	dirs, err := app.codexAppDirs()
	if err != nil {
		return []int{0}
	}
	var pids []int
	for _, dir := range dirs {
		if pid, running := codexAppProcess(dir); running {
			pids = append(pids, pid)
		}
	}
	return pids
}

// codexAppActive reports whether the shared app must be left alone because of an
// app kae opened: one that runs, or one whose lock another kae command holds. The
// app writes its own lock only some time after kae asked macOS for it, and until
// then that command's lock is the only sign of it. The locks are looked at first,
// so an app that starts in between is seen one way or the other.
func (app *App) codexAppActive() bool {
	return app.codexAppLockHeld() || len(app.runningCodexApps()) > 0
}

// codexAppLockHeld reports whether a kae command is using any account's app. It
// neither waits for a lock nor keeps one.
func (app *App) codexAppLockHeld() bool {
	if app.beforeCodexAppLockCheckForTest != nil {
		app.beforeCodexAppLockCheckForTest()
	}
	dir := app.Paths.LocksDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		name, isLock := strings.CutSuffix(entry.Name(), ".lock")
		return isLock && strings.HasPrefix(name, codexAppLockName("")) && lock.ExistingWriter(dir, name)
	})
}

// codexAppSize is the bytes of the regular files in an app home. It follows no
// link and leaves out what it cannot read.
func codexAppSize(dir string) int64 {
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable part only lowers the figure
		}
		if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

func errCodexAppOpen(account string) *cmdError {
	return errf(constants.ExitUnsafeRefused, "ChatGPT for codex/%s is open. Quit it, then retry.", account)
}

// keepOpenCodexAppHome gives an app home that was renamed for its removal its
// name back, because its app is open.
func keepOpenCodexAppHome(parent *os.Root, home codexAppHome, renamed string) error {
	if name := filepath.Base(home.dir); name != renamed && parent.Rename(renamed, name) != nil {
		return errf(constants.ExitUnsafeRefused, "ChatGPT for codex/%[1]s was opened while kae was removing it. kae deleted nothing, but could not give its folder its name back, so the app no longer finds its data. Quit it, then run kae app rm codex %[1]s to finish the removal.", home.record.Account)
	}
	return errCodexAppOpen(home.record.Account)
}

// removeCodexAppHome deletes an app home. It renames the directory first, so a
// removal that stops half way is no longer an app to open and the next kae app
// rm goes on with it; the record goes last for the same reason. An app that
// started since the caller looked is seen after the rename, while nothing is
// deleted yet. No link is followed: a link is removed, never what it names. The
// links to the shared conversations stay at the old path, in a directory without a
// record (keepCodexConversationPaths).
func removeCodexAppHome(home codexAppHome) error {
	parent, err := openCodexRoot(filepath.Dir(home.dir))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(home.dir)
	if _, err := codexSharedEntryAt(parent, home.dir, true, false); err != nil {
		return err
	}
	if !home.removing() {
		if err := parent.Rename(name, codexAppRemovingPrefix+name); err != nil {
			return err
		}
		name = codexAppRemovingPrefix + name
	}
	if _, running := codexAppProcess(filepath.Join(filepath.Dir(home.dir), name)); running {
		return keepOpenCodexAppHome(parent, home, name)
	}
	if err := keepCodexConversationPaths(parent, name, strings.TrimPrefix(name, codexAppRemovingPrefix)); err != nil {
		return err
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	// The app leaves directories without write permission, which keep their
	// files from being deleted.
	_ = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil //nolint:nilerr // the removal below reports what stays
		}
		info, err := root.Lstat(path)
		if err != nil || !info.IsDir() {
			return nil //nolint:nilerr // as above
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0o700 != 0o700 {
			_ = root.Chmod(path, info.Mode().Perm()|0o700)
		}
		return nil
	})
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		if entry.Name() == codexAppRecordFile {
			continue
		}
		failed = errors.Join(failed, root.RemoveAll(entry.Name()))
	}
	var left *fs.PathError
	if errors.As(failed, &left) {
		return &fs.PathError{Op: left.Op, Path: filepath.Join(filepath.Dir(home.dir), name, left.Path), Err: left.Err}
	}
	if failed != nil {
		return failed
	}
	if err := root.Remove(codexAppRecordFile); err != nil {
		return err
	}
	return parent.Remove(name)
}
