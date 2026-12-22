package cmd

import (
	"bytes"
	"context"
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
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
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
	codexIndexTimeout   = time.Minute
)

// codexUnindexed names the conversations that moved to the shared home and may not be
// in its database yet.
type codexUnindexed struct {
	SchemaVersion int               `json:"schema_version"`
	Threads       map[string]string `json:"threads"` // the name of each, or ""
}

// codexDeniedItems is the items a Codex home keeps apart. One of
// codexConversationItems on the list keeps all of them apart.
func (app *App) codexDeniedItems() []string {
	denied := app.bondDenylistItems(constants.ToolCodex)
	if slices.ContainsFunc(codexConversationItems, func(item codexSharedItem) bool { return slices.Contains(denied, item.name) }) {
		for _, item := range codexConversationItems {
			denied = append(denied, item.name)
		}
	}
	return denied
}

func (app *App) codexConversationsDenied() bool {
	return slices.Contains(app.codexDeniedItems(), codex.HistoryItem)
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
	if err != nil || len(own) == 0 || app.codexConversationsDenied() {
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
	if err := app.noteUnindexedCodexThreads(ctx, root, threads); exitOf(err) == constants.ExitLockBusy {
		return []message{msgf("The conversations in %s stay apart from those in %s for now: %v", app.displayPath(home), app.displayPath(shared), err)}, nil
	} else if err != nil {
		return nil, err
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
		err := os.Link(from, to)
		if errors.Is(err, syscall.EXDEV) {
			err = copyCodexFile(root, name, to)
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

// copyCodexFile copies name to a path on another volume, where the whole file appears
// at once and replaces none.
func copyCodexFile(root *os.Root, name, to string) (err error) {
	from, err := root.Open(name)
	if err != nil {
		return err
	}
	defer from.Close()
	info, err := from.Stat()
	if err != nil {
		return err
	}
	draft, err := os.CreateTemp(filepath.Dir(to), ".kae-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(draft.Name()) }()
	_, err = io.Copy(draft, from)
	if err = errors.Join(err, draft.Chmod(info.Mode().Perm()), draft.Sync(), draft.Close()); err != nil {
		return err
	}
	if err := os.Chtimes(draft.Name(), info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Link(draft.Name(), to)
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
	if len(noted.Threads) == 0 {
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

// noteUnindexedCodexThreads records what is about to move out of a home, with the
// names, which the conversation files do not have.
func (app *App) noteUnindexedCodexThreads(ctx context.Context, root *os.Root, threads map[string][]string) error {
	if len(threads) == 0 {
		return nil
	}
	names := map[string]string{}
	if index, err := root.Open(codex.SessionIndexFile); err == nil {
		names, err = codex.ThreadNames(index)
		_ = index.Close()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	index, err := app.openCodexIndex()
	if err != nil {
		return err
	}
	defer index.close()
	noted, err := index.read(ctx)
	if err != nil {
		return err
	}
	for id := range threads {
		if noted.Threads[id] == "" {
			noted.Threads[id] = names[id]
		}
	}
	return index.save(noted)
}

// indexCodexConversations has Codex enter the conversations that moved to the shared
// home into the database in sqliteHome, which the ChatGPT app lists from. A failure
// loses none: the files are in place and the next call goes on. binaries are the
// programs to use, the first that is there.
func (app *App) indexCodexConversations(ctx context.Context, sqliteHome string, binaries []string) []message {
	if _, err := os.Lstat(filepath.Join(app.Paths.CodexIndexHome(), codexUnindexedFile)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	index, err := app.openCodexIndex()
	if err != nil {
		return []message{msgf("kae could not add conversations to the list of the ChatGPT app: %v", err)}
	}
	defer index.close()
	noted, err := index.read(ctx)
	if err != nil {
		return []message{msgf("kae could not add conversations to the list of the ChatGPT app: %v", err)}
	}
	done, err := app.runCodexIndexer(ctx, index, sqliteHome, binaries, noted.Threads)
	for _, id := range done.Done {
		delete(noted.Threads, id)
	}
	err = errors.Join(err, index.save(noted))
	var notes []message
	if err != nil {
		notes = append(notes, msgf("%d conversations moved to the shared history but are not in the list of the ChatGPT app yet (%v). None is lost: codex resume <session-id> opens one. The next kae app open codex <account> tries again.", len(noted.Threads), err))
	}
	if done.Unread > 0 {
		notes = append(notes, msgf("Codex could not read %d of the conversations that moved to the shared history. Their files are kept there.", done.Unread))
	}
	if done.Unnamed > 0 {
		notes = append(notes, msgf("%d of the conversations that moved to the shared history lost their names, because Codex does not name an archived conversation.", done.Unnamed))
	}
	return notes
}

func (app *App) runCodexIndexer(ctx context.Context, index codexIndex, sqliteHome string, binaries []string, threads map[string]string) (codex.IndexedConversations, error) {
	var none codex.IndexedConversations
	binary := ""
	for _, name := range binaries {
		if found, err := app.Env.LookPath(name); err == nil && filepath.IsAbs(found) {
			binary = found
			break
		}
	}
	if binary == "" {
		return none, errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return none, err
	}
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		return none, err
	}
	defer sharedRoot.Close()
	if _, err := app.linkCodexItems(ctx, index.root, index.home, sharedRoot, shared, codexConversationItems); err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, codexIndexTimeout)
	defer cancel()
	env := []string{"HOME=" + index.home, isolationEnvVar(constants.ToolCodex) + "=" + index.home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + os.TempDir()}
	return codex.IndexConversations(ctx, binary, index.home, env, sqliteHome, threads)
}

// keepCodexConversationPaths leaves links in place of an app home that is going away.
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
