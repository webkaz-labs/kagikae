package cmd

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// codexConversationItems are what the homes of every account have in common with the
// real Codex home, besides its databases (docs/ADAPTERS.md § Codex conversations).
// They go together: Codex keeps a second process off a conversation only where both
// lock it in one place.
var codexConversationItems = []codexSharedItem{
	{codex.HistoryItem, true, true},
	{codex.ArchivedItem, true, true},
	{codexWriterLocks, true, true},
}

const (
	codexSQLiteHomeEnv = "CODEX_SQLITE_HOME"
	// codexKeptConversations is where a home keeps files kae could not share.
	codexKeptConversations = "kept-conversations"
	// codexUnindexedFile holds codexUnindexed in the index home, while there is any.
	codexUnindexedFile  = "unindexed.json"
	codexUnindexedLimit = 64 << 20
	// codexIndexTimeout bounds what one launch waits for. The next one goes on.
	codexIndexTimeout = 20 * time.Second
	// codexIndexTries is how often Codex may fail on one thing before kae gives it up.
	codexIndexTries = 3
)

// codexUnindexed is what is in the shared home and may not be in its database yet.
type codexUnindexed struct {
	SchemaVersion int               `json:"schema_version"`
	Threads       map[string]string `json:"threads"` // the name of each conversation, or ""
	// Homes had linked the conversations, but not the database, which is still in them.
	Homes []string       `json:"homes,omitempty"`
	Tries map[string]int `json:"tries,omitempty"` // failures, by conversation or home
}

// codexDeniedItems is the items a Codex home keeps apart. All of
// codexConversationItems are on it, or none.
func (app *App) codexDeniedItems() []string {
	denied := slices.DeleteFunc(slices.Clone(app.bondDenylistItems(constants.ToolCodex)), isCodexConversationItem)
	if app.codexConversationsApart() {
		for _, item := range codexConversationItems {
			denied = append(denied, item.name)
		}
	}
	return denied
}

func isCodexConversationItem(name string) bool {
	return slices.ContainsFunc(codexConversationItems, func(item codexSharedItem) bool { return item.name == name })
}

// codexConversationsApart reports whether the homes keep their conversations apart: one
// of codexConversationItems is in shared_denylist_extra, or kae cannot share them.
func (app *App) codexConversationsApart() bool {
	if app.codexConversationsStay != nil {
		return *app.codexConversationsStay
	}
	return slices.ContainsFunc(app.bondDenylistItems(constants.ToolCodex), isCodexConversationItem) || app.unsafeCodexConversations() != ""
}

// withCodexConversations is app with codexConversationsApart decided.
func (app *App) withCodexConversations(apart bool) *App {
	decided := *app
	decided.codexConversationsStay = &apart
	return &decided
}

// unsafeCodexConversations is the directory of the real Codex home that kae does not
// share, because it is a link or others can change it, or "".
func (app *App) unsafeCodexConversations() string {
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return ""
	}
	for _, item := range codexConversationItems {
		path := filepath.Join(shared, item.name)
		if _, err := codexSharedEntry(path, true, false); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return path
		}
	}
	return ""
}

// codexConversationsLinked reports whether home has the conversations of shared.
func codexConversationsLinked(home, shared string) bool {
	return !slices.ContainsFunc(codexConversationItems, func(item codexSharedItem) bool {
		link, err := os.Readlink(filepath.Join(home, item.name))
		return err != nil || link != filepath.Join(shared, item.name)
	})
}

// codexSQLiteHomeOf is where a Codex on the real home keeps its databases: config is
// the content of the config.toml there.
func (app *App) codexSQLiteHomeOf(shared string, config []byte) (string, error) {
	var settings struct {
		SQLiteHome string `toml:"sqlite_home"`
	}
	if _, err := toml.Decode(string(config), &settings); err != nil {
		return "", errf(constants.ExitUnsafeRefused, "kae cannot read config.toml")
	}
	base, dir := shared, settings.SQLiteHome
	if dir == "" {
		base, dir = app.Env.WorkDir, strings.TrimSpace(app.Env.Getenv(codexSQLiteHomeEnv))
	}
	if below, ok := strings.CutPrefix(dir, "~/"); ok {
		base, dir = app.Env.Home, below
	}
	switch {
	case dir == "":
		return shared, nil
	case filepath.IsAbs(dir):
		return filepath.Clean(dir), nil
	}
	return filepath.Join(base, dir), nil
}

// shareCodexConversations gives a Codex on home the items, with the conversations of
// the real home and the database of those, or keeps the conversations apart. It
// returns the names that are links now and the place of the databases. The caller made
// sure that no Codex kae knows of runs on home. binaries are the programs that can
// enter conversations into the database, the first that is there.
func (app *App) shareCodexConversations(ctx context.Context, root *os.Root, home string, sharedRoot *os.Root, shared string, items []codexSharedItem, binaries []string) (links map[string]bool, databases string, notes []message, err error) {
	fail := func(err error) (map[string]bool, string, []message, error) { return nil, "", nil, err }
	apart := app.codexConversationsApart()
	if !apart {
		if notes, err = app.mergeCodexConversations(ctx, root, home, sharedRoot, shared); err != nil {
			return fail(err)
		}
	} else if path := app.unsafeCodexConversations(); path != "" && !slices.ContainsFunc(app.bondDenylistItems(constants.ToolCodex), isCodexConversationItem) {
		notes = append(notes, msgf("The conversations in %s stay apart from those of the other codex accounts, because kae does not share %s: it is a link or another user can change it.", app.displayPath(home), app.displayPath(path)))
	}
	if links, err = app.linkCodexItems(ctx, root, home, sharedRoot, shared, items); err != nil {
		return fail(err)
	}
	if databases, err = app.codexRunSQLiteHome(ctx, home, home); err != nil {
		return fail(err)
	}
	if codexConversationsLinked(home, shared) {
		notes = append(notes, app.indexCodexConversations(ctx, databases, binaries)...)
	}
	return links, databases, notes, nil
}

// codexRunSQLiteHome is where a Codex on home keeps its databases: with the
// conversations it reads, or in own.
func (app *App) codexRunSQLiteHome(ctx context.Context, home, own string) (string, error) {
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return "", err
	}
	if !codexConversationsLinked(home, shared) {
		return own, nil
	}
	path := filepath.Join(shared, codexSharedConfigFile)
	var file quotaSourceFile
	config, err := file.read(ctx, path, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", errf(constants.ExitUnsafeRefused, "cannot check Codex authentication overrides in %s", path)
	}
	return app.codexSQLiteHomeOf(shared, config)
}

// codexChildOnDatabases points child at the databases in dir. A program other than
// codex gets the variable, which a Codex it starts reads.
func codexChildOnDatabases(child, env []string, dir string) (argv, childEnv []string, err error) {
	if filepath.Base(child[0]) != constants.ToolCodex {
		return child, append(env, codexSQLiteHomeEnv+"="+dir), nil
	}
	args, err := codex.SQLiteHomeArgs(dir)
	return slices.Insert(slices.Clone(child), 1, args...), env, err
}

// ownCodexConversationDirs is the items with conversations that home has as
// directories of its own.
func ownCodexConversationDirs(root *os.Root) ([]string, error) {
	var own []string
	for _, name := range []string{codex.HistoryItem, codex.ArchivedItem} {
		info, err := root.Lstat(name)
		dest, err := sharedDestState(info, err)
		if err != nil {
			return nil, err
		}
		if codexDestState(dest, root.FS(), name) == sharedDestLocal {
			own = append(own, name)
		}
	}
	return own, nil
}

// codexHasConversationDir reports whether home has a directory of conversations that is
// not a link.
func codexHasConversationDir(home string) bool {
	return slices.ContainsFunc([]string{codex.HistoryItem, codex.ArchivedItem}, func(name string) bool {
		info, err := os.Lstat(filepath.Join(home, name))
		return err == nil && info.IsDir()
	})
}

// hasOwnCodexConversations reports whether home holds conversation files outside the
// shared ones.
func hasOwnCodexConversations(root *os.Root) (bool, error) {
	own, err := ownCodexConversationDirs(root)
	if err != nil {
		return false, err
	}
	threads, others, err := codexConversationFiles(root, own)
	return len(threads)+others > 0, err
}

// codexConversationFiles is the files below items by conversation, and how many
// others there are.
func codexConversationFiles(root *os.Root, items []string) (threads map[string][]string, others int, err error) {
	threads = map[string][]string{}
	for _, item := range items {
		err := fs.WalkDir(root.FS(), item, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if id, ok := codex.RolloutThread(entry.Name()); ok && entry.Type().IsRegular() {
				threads[id] = append(threads[id], path)
			} else if entry.Name() != ".DS_Store" {
				others++
			}
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return threads, others, nil
}

// mergeCodexConversations moves the conversations that home has of its own to the
// shared home, so that linkCodexItems can link the directories. The caller made sure
// that no Codex kae knows of runs on home. It leaves everything where it is when one
// has a conversation open there all the same. It replaces no file: a conversation
// whose ID the shared home already has stays in codexKeptConversations. A file gets
// its second name before it loses the first, so a merge that stops at any point
// leaves every conversation in place and the next one goes on.
func (app *App) mergeCodexConversations(ctx context.Context, root *os.Root, home string, sharedRoot *os.Root, shared string) ([]message, error) {
	own, err := ownCodexConversationDirs(root)
	if err != nil || len(own) == 0 || app.codexConversationsApart() {
		return nil, err
	}
	for _, name := range own {
		if _, err := codexSharedEntryAt(root, filepath.Join(home, name), true, false); err != nil {
			return nil, err
		}
	}
	for _, item := range codexConversationItems {
		if err := createCodexItemDir(sharedRoot, item.name); err != nil {
			return nil, err
		}
		if _, err := codexSharedEntryAt(sharedRoot, filepath.Join(shared, item.name), true, false); err != nil {
			return nil, err
		}
	}
	inUse := []message{msgf("The conversations in %s stay apart from those in %s for now, because a Codex may be using them. Quit every Codex of this account, then retry.", app.displayPath(home), app.displayPath(shared))}
	if free, err := shareCodexWriterLocks(root, shared); err != nil {
		return nil, err
	} else if !free {
		return inUse, nil
	}
	threads, others, err := codexConversationFiles(root, own)
	if err != nil {
		return nil, err
	}
	held, free, err := lockCodexThreads(sharedRoot, threads)
	defer releaseLocks(held)
	if err != nil {
		return nil, err
	} else if !free {
		return inUse, nil
	}
	present, _, err := codexConversationFiles(sharedRoot, []string{codex.HistoryItem, codex.ArchivedItem})
	if err != nil {
		return nil, err
	}
	if len(threads) > 0 {
		// Held until the files are there: another kae would find a conversation it
		// reads of now without a file, and forget it.
		index, err := app.openCodexIndex()
		if exitOf(err) == constants.ExitLockBusy {
			return []message{msgf("The conversations in %s stay apart from those in %s for now: %v", app.displayPath(home), app.displayPath(shared), err)}, nil
		} else if err != nil {
			return nil, err
		}
		defer index.close()
		names, err := codexThreadNames(root)
		if err != nil {
			return nil, err
		}
		if err := index.note(ctx, slices.Collect(maps.Keys(threads)), names, ""); err != nil {
			return nil, err
		}
	}
	if app.beforeCodexConversationsMoveForTest != nil {
		app.beforeCodexConversationsMoveForTest()
	}
	kept := others
	for _, id := range slices.Sorted(maps.Keys(threads)) {
		moved, err := moveCodexThread(root, home, sharedRoot, shared, threads[id], present[id])
		if err != nil {
			return nil, err
		}
		if !moved {
			kept++
		}
	}
	for _, name := range own {
		if err := replaceCodexConversationDir(root, shared, name); err != nil {
			return nil, err
		}
	}
	if kept == 0 {
		return nil, nil
	}
	return []message{msgf("%d conversations or other files are not shared, because %s already has a conversation with the same ID or kae does not know the file. kae kept them in %s.",
		kept, app.displayPath(shared), app.displayPath(filepath.Join(home, codexKeptConversations)))}, nil
}

// shareCodexWriterLocks makes the writer locks of home the shared ones, unless one of
// its own is in use.
func shareCodexWriterLocks(root *os.Root, shared string) (bool, error) {
	info, err := root.Lstat(codexWriterLocks)
	dest, err := sharedDestState(info, err)
	if err != nil {
		return false, err
	}
	if dest = codexDestState(dest, root.FS(), codexWriterLocks); dest == sharedDestLocal {
		if released, err := releaseCodexWriterLocks(root); err != nil || !released {
			return false, err
		}
		dest = sharedDestMissing
	}
	linked, err := linkCodexSharedItem(root, shared, codexWriterLocks, dest)
	if errors.Is(err, fs.ErrExist) {
		return false, nil // a Codex made the directory again
	}
	return linked, err
}

// lockCodexThreads takes the shared writer lock of each conversation that has one.
func lockCodexThreads(sharedRoot *os.Root, threads map[string][]string) (held []*lock.Lock, free bool, err error) {
	for id := range threads {
		file, err := sharedRoot.Open(filepath.Join(codexWriterLocks, id+".lock"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return held, false, err
		}
		l, err := lock.AcquireFile(file)
		if errors.Is(err, lock.ErrBusy) {
			return held, false, nil
		}
		if err != nil {
			return held, false, err
		}
		held = append(held, l)
	}
	return held, true, nil
}

// linkCodexFile is os.Link. A test replaces it for a volume without hard links.
var linkCodexFile = os.Link

// moveCodexThread moves the files of one conversation to the same places in the
// shared home, or none of them when that home has the conversation. present is its
// files there; those an earlier merge put there are the same as in home.
func moveCodexThread(root *os.Root, home string, sharedRoot *os.Root, shared string, files, present []string) (bool, error) {
	there := map[string]bool{}
	for _, name := range files {
		same, err := sameCodexFile(root, sharedRoot, name)
		if err != nil {
			return false, err
		}
		there[name] = same
	}
	missing := slices.DeleteFunc(slices.Clone(files), func(name string) bool { return there[name] })
	if len(missing) > 0 && slices.ContainsFunc(present, func(name string) bool { return !there[name] }) {
		return false, nil
	}
	var linked []string
	for _, name := range missing {
		if err := sharedRoot.MkdirAll(path.Dir(name), 0o700); err != nil {
			return false, err
		}
		from, to := filepath.Join(home, name), filepath.Join(shared, name)
		err := linkCodexFile(from, to)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			// Another volume, or one without hard links.
			err = copyCodexFile(root, name, sharedRoot)
		}
		if errors.Is(err, fs.ErrExist) {
			// The conversation came to the shared home meanwhile.
			for _, name := range linked {
				if err := sharedRoot.Remove(name); err != nil {
					return false, err
				}
			}
			return false, nil
		}
		if err != nil {
			return false, err
		}
		linked = append(linked, name)
	}
	for _, name := range files {
		if err := root.Remove(name); err != nil {
			return false, err
		}
	}
	return true, nil
}

// sameCodexFile reports whether both homes have name as one file or with one content.
func sameCodexFile(root, sharedRoot *os.Root, name string) (bool, error) {
	theirs, err := sharedRoot.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer theirs.Close()
	ours, err := root.Open(name)
	if err != nil {
		return false, err
	}
	defer ours.Close()
	oursInfo, err := ours.Stat()
	if err != nil {
		return false, err
	}
	theirsInfo, err := theirs.Stat()
	if err != nil {
		return false, err
	}
	if os.SameFile(oursInfo, theirsInfo) {
		return true, nil
	}
	if oursInfo.Size() != theirsInfo.Size() || !theirsInfo.Mode().IsRegular() {
		return false, nil
	}
	a, b := make([]byte, 1<<16), make([]byte, 1<<16)
	for {
		n, err := io.ReadFull(ours, a)
		m, otherErr := io.ReadFull(theirs, b)
		if n != m || !bytes.Equal(a[:n], b[:m]) {
			return false, nil
		}
		switch {
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return true, nil
		case err != nil:
			return false, err
		case otherErr != nil:
			return false, otherErr
		}
	}
}

// copyCodexFile copies name to the same place in sharedRoot, where the whole file
// appears at once and replaces none. It is on the disk when the copy returns, so the
// caller can remove the first one.
func copyCodexFile(root *os.Root, name string, sharedRoot *os.Root) error {
	from, err := root.Open(name)
	if err != nil {
		return err
	}
	defer from.Close()
	info, err := from.Stat()
	if err != nil {
		return err
	}
	dir, err := sharedRoot.OpenRoot(path.Dir(name))
	if err != nil {
		return err
	}
	defer dir.Close()
	leaf := path.Base(name)
	draft := ".kae-" + rand.Text()
	to, err := dir.OpenFile(draft, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(draft) }()
	_, err = io.Copy(to, from)
	if err = errors.Join(err, to.Chmod(info.Mode().Perm()), to.Sync(), to.Close()); err != nil {
		return err
	}
	if err := dir.Chtimes(draft, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	if err := publishCodexFile(dir, draft, leaf); err != nil {
		return err
	}
	// The directories may be new as well.
	for parent := path.Dir(name); ; parent = path.Dir(parent) {
		held, err := sharedRoot.Open(parent)
		if err != nil {
			return err
		}
		if err := errors.Join(held.Sync(), held.Close()); err != nil {
			return err
		}
		if parent == "." {
			return nil
		}
	}
}

// renameCodexFileNew is patch.RenameNewAt. A test replaces it for a volume that cannot.
var renameCodexFileNew = patch.RenameNewAt

// publishCodexFile gives draft the name leaf in dir, unless there is one.
func publishCodexFile(dir *os.Root, draft, leaf string) error {
	held, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer held.Close()
	err = renameCodexFileNew(int(held.Fd()), draft, leaf)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// This volume has no such rename. The name is taken first, by an empty file.
	taken, err := dir.OpenFile(leaf, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(taken.Close(), dir.Rename(draft, leaf)); err != nil {
		return errors.Join(err, dir.Remove(leaf))
	}
	return nil
}

// replaceCodexConversationDir puts the link to the shared directory in place of name.
// What is left in name moves to codexKeptConversations.
func replaceCodexConversationDir(root *os.Root, shared, name string) error {
	var dirs []string
	err := fs.WalkDir(root.FS(), name, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			dirs = append(dirs, path)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, dir := range slices.Backward(dirs) {
		_ = root.Remove(dir) // one that still holds something stays
	}
	if _, err := root.Lstat(name); err == nil {
		if err := createCodexItemDir(root, codexKeptConversations); err != nil {
			return err
		}
		kept := filepath.Join(codexKeptConversations, name)
		for n := 2; ; n++ {
			if _, err := root.Lstat(kept); errors.Is(err, fs.ErrNotExist) {
				break
			} else if err != nil {
				return err
			}
			kept = filepath.Join(codexKeptConversations, fmt.Sprintf("%s-%d", name, n))
		}
		if err := root.Rename(name, kept); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Symlink(filepath.Join(shared, name), name)
}

// codexIndex is the home on which kae runs Codex to enter conversations into the
// shared database, held by one kae at a time. It has no login. Codex records each
// conversation by its path in that home, so the home stays.
type codexIndex struct {
	home string
	root *os.Root
	held *lock.Lock
}

func (x codexIndex) close() {
	_ = x.root.Close()
	x.held.Release()
}

func (app *App) openCodexIndex() (codexIndex, error) {
	held, err := app.acquireNamedLock("codex-index", "another kae process is adding conversations to the shared Codex history; retry shortly")
	if err != nil {
		return codexIndex{}, err
	}
	index, err := app.openHeldCodexIndex()
	if err != nil {
		held.Release()
		return codexIndex{}, err
	}
	index.held = held
	return index, nil
}

func (app *App) openHeldCodexIndex() (codexIndex, error) {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return codexIndex{}, err
	}
	anchor, err := openCodexRoot(data)
	if err != nil {
		return codexIndex{}, err
	}
	defer anchor.Close()
	home := app.codexSharedPathAt(data, app.Paths.CodexIndexHome())
	root, _, err := openCodexPrivateDir(anchor, data, home, createCodexDir)
	return codexIndex{home: home, root: root}, err
}

func (x codexIndex) read(ctx context.Context) (codexUnindexed, error) {
	noted := codexUnindexed{SchemaVersion: constants.SchemaVersion, Threads: map[string]string{}}
	file := quotaSourceFile{maxBytes: codexUnindexedLimit}
	path := filepath.Join(x.home, codexUnindexedFile)
	opened, err := file.openInRoot(ctx, x.root, path, true, false)
	content, err := file.readOpened(ctx, opened, err)
	if errors.Is(err, fs.ErrNotExist) {
		return noted, nil
	}
	if err != nil || json.Unmarshal(content, &noted) != nil || noted.SchemaVersion != constants.SchemaVersion || noted.Threads == nil {
		return noted, errf(constants.ExitUnsafeRefused, "kae cannot read %s", path)
	}
	return noted, nil
}

func (x codexIndex) save(noted codexUnindexed) error {
	if len(noted.Threads)+len(noted.Homes) == 0 {
		if err := x.root.Remove(codexUnindexedFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	content, err := json.Marshal(noted, json.Deterministic(true))
	if err != nil {
		return err
	}
	return patch.WriteFileAtomicRoot(x.root, codexUnindexedFile, append(content, '\n'), 0o600)
}

// codexThreadNames is the names of conversations that the home of root has. The
// conversation files do not have them.
func codexThreadNames(root *os.Root) (map[string]string, error) {
	index, err := root.Open(codex.SessionIndexFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer index.Close()
	return codex.ThreadNames(index)
}

// note records the conversations ids with their names, and dir, if not "", as a home
// whose database has more.
func (x codexIndex) note(ctx context.Context, ids []string, names map[string]string, dir string) error {
	noted, err := x.read(ctx)
	if err != nil {
		return err
	}
	if dir != "" && !slices.Contains(noted.Homes, dir) {
		noted.Homes = append(noted.Homes, dir)
	}
	for _, id := range ids {
		if noted.Threads[id] == "" {
			noted.Threads[id] = names[id]
		}
	}
	return x.save(noted)
}

// codexSharedDatabasesFile marks a home whose own database noteCodexDatabaseHome noted.
const codexSharedDatabasesFile = ".kae-shared-databases"

// noteCodexDatabaseHome records home, one of an account's kae run codex, for
// indexCodexConversations when it has a database of its own: an earlier kae shared the
// files alone. The names are in home, and only the database says which files are of its
// conversations. root is home.
func (app *App) noteCodexDatabaseHome(ctx context.Context, root *os.Root, home string) error {
	if _, err := root.Lstat(codexSharedDatabasesFile); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if databases, err := fs.Glob(root.FS(), codex.DatabasePattern); err != nil || len(databases) == 0 {
		return err
	}
	names, err := codexThreadNames(root)
	if err != nil {
		return err
	}
	index, err := app.openCodexIndex()
	if exitOf(err) == constants.ExitLockBusy {
		return nil // the next launch does it
	}
	if err != nil {
		return err
	}
	defer index.close()
	if err := index.note(ctx, slices.Collect(maps.Keys(names)), names, home); err != nil {
		return err
	}
	mark, err := root.OpenFile(codexSharedDatabasesFile, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return mark.Close()
}

// noteCodexRunDatabases is noteCodexDatabaseHome for the home of the shared-config runs,
// which root is, and for that of the login copies while no Codex runs there.
func (app *App) noteCodexRunDatabases(ctx context.Context, account string, root *os.Root) error {
	home := filepath.Join(filepath.Dir(app.codexSharedRunHome(account)), codexSharedRunDir)
	if err := app.noteCodexDatabaseHome(ctx, root, home); err != nil {
		return err
	}
	copies := app.codexRunCopyHome(account)
	copiesRoot, err := openCodexRoot(copies)
	if errors.Is(err, fs.ErrNotExist) || err == nil && lock.ExistingBusy(app.Paths.LocksDir(), codexRunCopyClientsLock(account)) {
		if copiesRoot != nil {
			_ = copiesRoot.Close()
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer copiesRoot.Close()
	return app.noteCodexDatabaseHome(ctx, copiesRoot, copies)
}

// indexCodexConversations has Codex enter what codexUnindexed names into the database
// in sqliteHome, which every list comes from. A failure loses no conversation: the
// files are in place and the next call goes on.
func (app *App) indexCodexConversations(ctx context.Context, sqliteHome string, binaries []string) []message {
	if _, err := os.Lstat(filepath.Join(app.Paths.CodexIndexHome(), codexUnindexedFile)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	index, err := app.openCodexIndex()
	if err != nil {
		return []message{msgf("kae could not add conversations to the shared list: %v", err)}
	}
	defer index.close()
	noted, err := index.read(ctx)
	if err != nil {
		return []message{msgf("kae could not add conversations to the shared list: %v", err)}
	}
	notef("Adding conversations to the list that every codex account shares. This can take up to %d seconds.", int(codexIndexTimeout/time.Second))
	done, err := app.runCodexIndexer(ctx, index, sqliteHome, binaries, &noted)
	err = errors.Join(err, index.save(noted))
	var notes []message
	if err == nil && len(noted.Threads)+len(noted.Homes) > 0 {
		err = l10n.Errorf("Codex could not add them now")
	}
	if err != nil {
		notes = append(notes, msgf("Some conversations are in the shared history but not in its list yet (%v). None is lost: codex resume <session-id> opens one. The next Codex that kae starts tries again.", err))
	}
	if done.Unread > 0 {
		notes = append(notes, msgf("Codex could not read %d of the conversations in the shared history, so its list does not have them. Their files are kept there.", done.Unread))
	}
	if done.Unnamed > 0 {
		notes = append(notes, msgf("%d of the conversations in the shared history lost their names, because Codex does not name an archived conversation.", done.Unnamed))
	}
	for _, home := range done.unlisted {
		notes = append(notes, msgf("Codex could not list the earlier conversations of %s, so the shared list lacks those without a name. None is lost: codex resume <session-id> opens one.", app.displayPath(home)))
	}
	return notes
}

type codexIndexed struct {
	codex.IndexedConversations
	unlisted []string // homes kae gave up
}

// runCodexIndexer takes out of noted what Codex entered and what kae gives up.
func (app *App) runCodexIndexer(ctx context.Context, index codexIndex, sqliteHome string, binaries []string, noted *codexUnindexed) (codexIndexed, error) {
	var done codexIndexed
	ctx, cancel := context.WithTimeout(ctx, codexIndexTimeout)
	defer cancel()
	binary, err := app.resolveCodexIndexer(ctx, binaries)
	if err != nil {
		return done, err
	}
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return done, err
	}
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		return done, err
	}
	defer sharedRoot.Close()
	if _, err := app.linkCodexItems(ctx, index.root, index.home, sharedRoot, shared, codexConversationItems); err != nil {
		return done, err
	}
	indexer := codex.ConversationIndexer{Binary: binary, Dir: index.home, Env: []string{
		"HOME=" + index.home, isolationEnvVar(constants.ToolCodex) + "=" + index.home, "PATH=" + app.Env.Getenv("PATH"), "TMPDIR=" + os.TempDir(),
	}}
	gaveUp := func(name string) bool {
		if noted.Tries == nil {
			noted.Tries = map[string]int{}
		}
		noted.Tries[name]++
		if noted.Tries[name] < codexIndexTries {
			return false
		}
		delete(noted.Tries, name)
		return true
	}
	var failed error
	for _, home := range slices.Clone(noted.Homes) {
		threads, err := listCodexDatabase(ctx, indexer, home)
		if err != nil {
			if !gaveUp(home) {
				failed = err
				continue
			}
			done.unlisted = append(done.unlisted, home)
		}
		for id, name := range threads {
			if noted.Threads[id] == "" {
				noted.Threads[id] = name
			}
		}
		delete(noted.Tries, home)
		noted.Homes = slices.DeleteFunc(noted.Homes, func(other string) bool { return other == home })
	}
	// The user can have deleted one since.
	present, _, err := codexConversationFiles(sharedRoot, []string{codex.HistoryItem, codex.ArchivedItem})
	if err != nil {
		return done, err
	}
	maps.DeleteFunc(noted.Threads, func(id, _ string) bool { return present[id] == nil })
	if len(noted.Threads) == 0 {
		return done, failed
	}
	done.IndexedConversations, err = indexer.Index(ctx, sqliteHome, noted.Threads)
	for _, id := range done.Done {
		delete(noted.Threads, id)
		delete(noted.Tries, id)
	}
	for _, id := range done.Failed {
		if gaveUp(id) {
			delete(noted.Threads, id)
			done.Unread++
		}
	}
	return done, cmp.Or(err, failed)
}

// listCodexDatabase is the conversations in the database of home, if it has one.
func listCodexDatabase(ctx context.Context, indexer codex.ConversationIndexer, home string) (map[string]string, error) {
	homes := []string{home}
	if filepath.Base(home) == codexSharedRunDir {
		homes = append(homes, filepath.Join(filepath.Dir(home), codexSplitRunDir)) // see placeCodexRunHome
	}
	for _, home := range homes {
		if databases, err := filepath.Glob(filepath.Join(home, codex.DatabasePattern)); err != nil {
			return nil, err
		} else if len(databases) > 0 {
			return indexer.List(ctx, home)
		}
	}
	return nil, nil
}

// resolveCodexIndexer is the first of binaries that is there. The indexer has a HOME of
// its own, where a mise shim finds no tool, so a shim is resolved here.
func (app *App) resolveCodexIndexer(ctx context.Context, binaries []string) (string, error) {
	err := error(errf(constants.ExitUnsupported, "could not find the Codex executable"))
	for _, name := range binaries {
		var binary string
		if binary, err = app.resolveCodexLoginExecutable(name); err != nil {
			continue
		}
		if binary, err = app.resolveMiseBinary(ctx, binary, constants.ToolCodex); err == nil {
			return binary, nil
		}
		err = errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	return "", err
}

// keepCodexConversationPaths leaves links in place of an app home that goes away or gets
// another name.
// Codex records a conversation by its path in the home it ran on and finds it by
// that path only. What kae could not share stays beside them. name is the app home
// below parent now, and original the name it had.
func keepCodexConversationPaths(parent *os.Root, name, original string) error {
	old, home := filepath.Join(name, codexAppHomeDir), filepath.Join(original, codexAppHomeDir)
	for _, item := range []string{codex.HistoryItem, codex.ArchivedItem} {
		target, err := parent.Readlink(filepath.Join(old, item))
		if err != nil {
			continue // not shared, or an earlier removal got past this
		}
		if err := parent.MkdirAll(home, 0o700); err != nil {
			return err
		}
		if err := parent.Symlink(target, filepath.Join(home, item)); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	kept := filepath.Join(old, codexKeptConversations)
	if _, err := parent.Lstat(kept); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := parent.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return parent.Rename(kept, filepath.Join(home, codexKeptConversations))
}
