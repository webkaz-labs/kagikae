package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	conversationA = "11111111-1111-4111-8111-111111111111"
	conversationB = "22222222-2222-4222-8222-222222222222"
	conversationC = "33333333-3333-4333-8333-333333333333"
	conversationD = "44444444-4444-4444-8444-444444444444"
)

// fakeCodexIndexer answers every request and keeps them in its home. The files beside
// it are the first page it lists, the code of the error it answers a read with, and hangs,
// with which it ends when it is asked for another page.
const fakeCodexIndexer = `#!/bin/sh
printf '%s\n' "$@" > argv
printf '%s\n' "$PATH" > path
here=${0%/*}
while IFS= read -r line; do
    printf '%s\n' "$line" >> requests
    case $line in *'"method":"initialized"'*) continue ;; esac
    id=${line#*\"id\":}
    id=${id%%,*}
    case $line in
    *'"cursor":'*) [ ! -e "$here/hangs" ] || exit; printf '{"id":%s,"result":{"data":[],"nextCursor":null}}\n' "$id" ;;
    *'"method":"thread/list"'*) /bin/cat argv >> listings; printf '{"id":%s,"result":%s}\n' "$id" "$(/bin/cat "$here/listed")" ;;
    *'"method":"thread/read"'*)
        if [ -e "$here/code" ]; then
            printf '{"id":%s,"error":{"code":%s,"message":"no"}}\n' "$id" "$(/bin/cat "$here/code")"
        else
            printf '{"id":%s,"result":{"thread":{"name":null}}}\n' "$id"
        fi ;;
    *) printf '{"id":%s,"result":{}}\n' "$id" ;;
    esac
done
`

// useFakeCodexIndexer gives app fakeCodexIndexer as every program, and returns its path.
func useFakeCodexIndexer(t *testing.T, app *App) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "codex")
	writeFile(t, binary, fakeCodexIndexer)
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	app.Env.LookPath = func(string) (string, error) { return binary, nil }
	stubbed := runner.RunOwnedStdioGroup
	runner.RunOwnedStdioGroup = osRunOwnedStdioGroup
	t.Cleanup(func() { runner.RunOwnedStdioGroup = stubbed })
	return binary
}

type codexConversationsFixture struct {
	app          *App
	indexer      string
	home         codexAppHome
	shared, real string // the real Codex home, as kae names it and as the test does
}

func rollout(item, id, suffix string) string {
	dir := item
	if item == codex.HistoryItem {
		dir = filepath.Join(item, "2026", "12", "23")
	}
	return filepath.Join(dir, "rollout-2026-12-23T01-02-03-"+id+suffix)
}

func newCodexConversationsFixture(t *testing.T) codexConversationsFixture {
	t.Helper()
	app := testApp(t, nil)
	real := filepath.Join(app.Env.Home, ".codex")
	writeFile(t, filepath.Join(real, codexSharedConfigFile), "model = \"fixture-model\"\n")
	indexer := useFakeCodexIndexer(t, app)
	home := createTestCodexAppHome(t, app, "side")
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	return codexConversationsFixture{app, indexer, home, shared, real}
}

// open does what kae app open does to the home of a closed app and returns the
// warnings.
func (f *codexConversationsFixture) open(t *testing.T) string {
	t.Helper()
	settings, err := f.app.readCodexAppSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, notes, err := f.app.prepareCodexAppHome(t.Context(), &f.home, settings)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, note := range notes {
		text = append(text, note.Error())
	}
	return strings.Join(text, "\n")
}

func (f codexConversationsFixture) sqliteHome(t *testing.T) string {
	t.Helper()
	var settings struct {
		SQLiteHome string `toml:"sqlite_home"`
	}
	if _, err := toml.Decode(readFile(t, filepath.Join(f.home.home(), codexSharedConfigFile)), &settings); err != nil {
		t.Fatal(err)
	}
	return settings.SQLiteHome
}

func (f codexConversationsFixture) indexHome(t *testing.T) string {
	t.Helper()
	return f.app.Paths.CodexIndexHome()
}

func TestCodexAppHomeMovesItsConversationsToTheSharedHome(t *testing.T) {
	f := newCodexConversationsFixture(t)
	own := f.home.home()
	active := rollout(codex.HistoryItem, conversationA, ".jsonl")
	rewound := rollout(codex.HistoryItem, conversationA, "_"+conversationD+".jsonl.zst")
	archived := rollout(codex.ArchivedItem, conversationB, ".jsonl.zst")
	same := rollout(codex.HistoryItem, conversationC, ".jsonl")
	for _, name := range []string{active, rewound, archived, same} {
		writeFile(t, filepath.Join(own, name), "of the app: "+name)
	}
	unknown := filepath.Join(codex.HistoryItem, "notes.txt")
	writeFile(t, filepath.Join(own, unknown), "kept")
	writeFile(t, filepath.Join(own, codexWriterLocks, writerLockThread), "")
	// The real home archived its conversation of that ID, under another name.
	theirs := rollout(codex.ArchivedItem, conversationC, ".jsonl")
	writeFile(t, filepath.Join(f.real, theirs), "of the real home")
	writeFile(t, filepath.Join(own, codex.SessionIndexFile), `{"id":"`+conversationA+`","thread_name":"my work"}`+"\n")

	warned := f.open(t)
	for _, name := range []string{active, rewound, archived} {
		if got := readFile(t, filepath.Join(f.real, name)); got != "of the app: "+name {
			t.Errorf("%s = %q", name, got)
		}
	}
	if readFile(t, filepath.Join(f.real, theirs)) != "of the real home" {
		t.Error("a conversation of the real home changed")
	}
	if _, err := os.Lstat(filepath.Join(f.real, same)); !os.IsNotExist(err) {
		t.Errorf("a second conversation with one ID in the real home: %v", err)
	}
	for _, name := range []string{same, unknown} {
		if _, err := os.Stat(filepath.Join(own, codexKeptConversations, name)); err != nil {
			t.Errorf("not kept: %v", err)
		}
	}
	if !strings.Contains(warned, "2 conversations or other files are not shared") {
		t.Errorf("warnings = %q", warned)
	}
	if !codexConversationsLinked(own, f.shared) || f.sqliteHome(t) != f.shared {
		t.Errorf("the app does not use the shared conversations: databases in %s", f.sqliteHome(t))
	}
	index := f.indexHome(t)
	requests := readFile(t, filepath.Join(index, "requests"))
	for _, want := range []string{`"threadId":"` + conversationA, `"threadId":"` + conversationB, `"name":"my work"`} {
		if !strings.Contains(requests, want) {
			t.Errorf("Codex was not asked %s: %s", want, requests)
		}
	}
	if argv := readFile(t, filepath.Join(index, "argv")); !strings.Contains(argv, f.shared) {
		t.Errorf("Codex indexed into %q", argv)
	}
	if _, err := os.Lstat(filepath.Join(index, codexUnindexedFile)); !os.IsNotExist(err) {
		t.Errorf("conversations are still to index: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(index, codexSharedAuthFile)); !os.IsNotExist(err) {
		t.Errorf("a login in the index home: %v", err)
	}
	if again := f.open(t); again != "" || readFile(t, filepath.Join(index, "requests")) != requests {
		t.Errorf("the next open did it again: %q", again)
	}
}

// A merge can stop after any step, and the next one ends it: here one file is gone from
// the old place already, and the other has both.
func TestCodexConversationMergeGoesOn(t *testing.T) {
	name, second := rollout(codex.HistoryItem, conversationA, ".jsonl"), rollout(codex.HistoryItem, conversationA, "_"+conversationD+".jsonl")
	f := newCodexConversationsFixture(t)
	writeFile(t, filepath.Join(f.home.home(), second), second)
	for _, file := range []string{name, second} {
		writeFile(t, filepath.Join(f.real, file), file)
	}
	if warned := f.open(t); warned != "" {
		t.Errorf("warnings = %q", warned)
	}
	for _, file := range []string{name, second} {
		if got := readFile(t, filepath.Join(f.real, file)); got != file {
			t.Errorf("%s = %q", file, got)
		}
	}
	if !codexConversationsLinked(f.home.home(), f.shared) {
		t.Error("the home does not use the shared conversations")
	}
}

// What is kept a second time gets a place of its own.
func TestCodexKeptConversationsKeepEachOther(t *testing.T) {
	f := newCodexConversationsFixture(t)
	own := f.home.home()
	unknown := filepath.Join(codex.HistoryItem, "a-later-format.bin")
	for _, content := range []string{"first", "second"} {
		if err := os.Remove(filepath.Join(own, codex.HistoryItem)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(own, unknown), content)
		f.open(t)
	}
	kept := filepath.Join(own, codexKeptConversations)
	if readFile(t, filepath.Join(kept, unknown)) != "first" || readFile(t, filepath.Join(kept, codex.HistoryItem+"-2", "a-later-format.bin")) != "second" {
		t.Errorf("kept = %q", dirNames(t, kept))
	}
}

// A home whose own writer locks are in use gets none of the links, because its Codex
// would write shared files that only its own database lists.
func TestCodexConversationsWaitForTheWriterLocks(t *testing.T) {
	f := newCodexConversationsFixture(t)
	own, name := f.home.home(), rollout(codex.HistoryItem, conversationA, ".jsonl")
	lock := filepath.Join(own, codexWriterLocks, writerLockThread)
	writeFile(t, lock, "")
	held, err := os.OpenFile(lock, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if hasLinkedConversations(t, own) || f.sqliteHome(t) != own {
		t.Fatalf("the home shares files but not the database, which is in %s", f.sqliteHome(t))
	}
	writeFile(t, filepath.Join(own, name), "of the app")
	_ = held.Close()
	f.open(t)
	if readFile(t, filepath.Join(f.real, name)) != "of the app" || !strings.Contains(readFile(t, filepath.Join(f.indexHome(t), "requests")), conversationA) {
		t.Error("the conversation is not shared and listed later")
	}
}

func TestCodexIndexerWaits(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	var noted codexUnindexed
	for _, hours := range []int{0, 0, 1, 2, 4, 8, 16, 24, 24} {
		noted.attempted(false, now)
		wait := time.Duration(hours) * time.Hour
		if wait > 0 && !noted.waits(now.Add(wait-time.Second)) || noted.waits(now.Add(wait)) {
			t.Errorf("after %d failures the wait ends at %v, want %v", noted.Failures, noted.RetryAt, wait)
		}
	}
	if noted.waits(now.Add(-time.Hour)) {
		t.Error("a clock that was set back makes the wait longer")
	}
	if noted.attempted(true, now); noted.waits(now) || noted.Failures != 0 {
		t.Errorf("a success leaves %+v", noted)
	}
	noted.failed("a")
	if order := noted.fewestTries([]string{"a", "c", "b"}, nil); !slices.Equal(order, []string{"b", "c", "a"}) {
		t.Errorf("order = %q", order)
	}
}

func TestCodexConversationsStayApart(t *testing.T) {
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f codexConversationsFixture)
		warns string
	}{
		{"a Codex of the home has one open", func(t *testing.T, f codexConversationsFixture) {
			path := filepath.Join(f.home.home(), codexWriterLocks, writerLockThread)
			writeFile(t, path, "")
			holdWriterLock(t, path)
		}, "may be using them"},
		{"a Codex elsewhere has it open", func(t *testing.T, f codexConversationsFixture) {
			path := filepath.Join(f.real, codexWriterLocks, conversationA+".lock")
			writeFile(t, path, "")
			holdWriterLock(t, path)
		}, "may be using them"},
		{"the shared directory is a link", func(t *testing.T, f codexConversationsFixture) {
			elsewhere := t.TempDir()
			if err := os.Symlink(elsewhere, filepath.Join(f.real, codex.ArchivedItem)); err != nil {
				t.Fatal(err)
			}
		}, "is a link"},
		{"another kae adds conversations", func(t *testing.T, f codexConversationsFixture) {
			holdLock(t, f.app, "codex-index")
		}, "another kae process"},
		{"the configuration keeps one item apart", func(_ *testing.T, f codexConversationsFixture) {
			denyCodexItems(f.app, codex.ArchivedItem)
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexConversationsFixture(t)
			own := f.home.home()
			writeFile(t, filepath.Join(own, name), "of the app")
			tc.setup(t, f)
			if warned := f.open(t); !strings.Contains(warned, tc.warns) || tc.warns == "" && warned != "" {
				t.Errorf("warnings = %q", warned)
			}
			if readFile(t, filepath.Join(own, name)) != "of the app" || f.sqliteHome(t) != own {
				t.Errorf("the conversation or the databases moved: %s", f.sqliteHome(t))
			}
			for _, item := range []string{codex.HistoryItem, codex.ArchivedItem} {
				if link, err := os.Readlink(filepath.Join(own, item)); err == nil {
					t.Errorf("%s leads to %s", item, link)
				}
			}
			if _, err := os.Lstat(filepath.Join(f.real, name)); !os.IsNotExist(err) {
				t.Errorf("a conversation in the real home: %v", err)
			}
		})
	}
}

// Without a Codex to run, the conversations are shared all the same and the next
// open goes on.
func TestCodexConversationsAreIndexedLater(t *testing.T) {
	f := newCodexConversationsFixture(t)
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	writeFile(t, filepath.Join(f.home.home(), name), "of the app")
	found := f.app.Env.LookPath
	f.app.Env.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	if warned := f.open(t); !strings.Contains(warned, "not in its list yet") || !strings.Contains(warned, "None is lost") {
		t.Errorf("warnings = %q", warned)
	}
	if readFile(t, filepath.Join(f.real, name)) != "of the app" {
		t.Error("the conversation did not move")
	}
	f.app.Env.LookPath = found
	if warned := f.open(t); warned != "" {
		t.Errorf("warnings = %q", warned)
	}
	if requests := readFile(t, filepath.Join(f.indexHome(t), "requests")); !strings.Contains(requests, conversationA) {
		t.Errorf("requests = %s", requests)
	}
}

func TestAppRmKeepsConversations(t *testing.T) {
	name, unknown := rollout(codex.HistoryItem, conversationA, ".jsonl"), filepath.Join(codex.ArchivedItem, "a-later-format.bin")
	linked := func(item string) error {
		return errors.Join(os.RemoveAll(item), os.Mkdir(item+".elsewhere", 0o700), os.Symlink(item+".elsewhere", item))
	}
	open := func(item string) error {
		return errors.Join(os.MkdirAll(item, 0o700), os.Chmod(item, 0o777))
	}
	for _, tc := range []struct {
		name string
		// opened is an app that shares its conversations already.
		opened, unknown, busy, denied bool
		// unsafe makes an item of the real home one that kae does not share.
		unsafe func(item string) error
		item   string
	}{
		{name: "an app that never shared them"},
		{name: "an app that shares them", opened: true},
		{name: "a file kae does not know", unknown: true},
		{name: "one is open elsewhere", busy: true},
		{name: "kept apart by the configuration", denied: true},
		{name: "linked sessions", unsafe: linked, item: codex.HistoryItem},
		{name: "linked archive", unsafe: linked, item: codex.ArchivedItem},
		{name: "linked locks", unsafe: linked, item: codexWriterLocks},
		{name: "sessions others can change", unsafe: open, item: codex.HistoryItem},
		{name: "kept apart by the configuration, with linked sessions", denied: true, unsafe: linked, item: codex.HistoryItem},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexConversationsFixture(t)
			f.app.desktopGOOS = "darwin"
			own := f.home.home()
			writeFile(t, filepath.Join(own, name), "of the app")
			if tc.opened {
				f.open(t)
			}
			if tc.unknown {
				writeFile(t, filepath.Join(own, unknown), "later")
			}
			if tc.busy {
				lock := filepath.Join(f.real, codexWriterLocks, conversationA+".lock")
				writeFile(t, lock, "")
				holdWriterLock(t, lock)
			}
			if tc.denied {
				denyCodexItems(f.app, codex.HistoryItem)
			}
			if tc.unsafe != nil {
				if err := tc.unsafe(filepath.Join(f.real, tc.item)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafe != nil && !tc.denied {
				for _, confirmed := range []string{"--dry-run", "--yes"} {
					code, stdout, stderr := runApp(t, f.app, "rm", "codex", "side", confirmed)
					mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
					if !strings.Contains(stderr, "does not share") || readFile(t, filepath.Join(own, name)) != "of the app" || onlyCodexAppHome(t, f.app).dir != f.home.dir {
						t.Errorf("%s: the app lost its conversation: %q", confirmed, stderr)
					}
				}
				return
			}
			code, stdout, stderr := runApp(t, f.app, "rm", "codex", "side")
			mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
			if tc.denied == strings.Contains(stderr, "keeps the conversations") {
				t.Errorf("stderr = %q", stderr)
			}
			code, stdout, stderr = runApp(t, f.app, "rm", "codex", "side", "--yes")
			if tc.busy {
				mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
				if onlyCodexAppHome(t, f.app).dir != f.home.dir || readFile(t, filepath.Join(own, name)) != "of the app" {
					t.Error("a refused removal removed something")
				}
				return
			}
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			if homes, err := f.app.codexAppHomes(t.Context()); err != nil || len(homes) != 0 {
				t.Errorf("app homes = %v, %v", homes, err)
			}
			if tc.denied {
				if left := dirNames(t, filepath.Dir(f.home.dir)); len(left) != 0 {
					t.Errorf("left %q", left)
				}
				return
			}
			if readFile(t, filepath.Join(f.real, name)) != "of the app" {
				t.Error("the shared conversation changed")
			}
			// Codex finds a conversation by the path it had in the app home.
			if readFile(t, filepath.Join(own, name)) != "of the app" {
				t.Error("the old path does not lead to the conversation")
			}
			want := []string{codex.ArchivedItem, codex.HistoryItem}
			if tc.unknown {
				want = append(want, codexKeptConversations)
				if readFile(t, filepath.Join(own, codexKeptConversations, unknown)) != "later" {
					t.Error("the unknown file changed")
				}
			}
			slices.Sort(want)
			if left := dirNames(t, own); !slices.Equal(left, want) || !slices.Equal(dirNames(t, f.home.dir), []string{codexAppHomeDir}) {
				t.Errorf("left %q", left)
			}
		})
	}
}

func TestCodexSQLiteHomeOf(t *testing.T) {
	const real = "/home-of-user/.codex"
	for _, tc := range []struct{ name, config, variable, want string }{
		{name: "neither", want: real},
		{name: "the setting", config: "sqlite_home = \"/databases/x/\"\n", variable: "/other", want: "/databases/x"},
		{name: "a setting relative to config.toml", config: "sqlite_home = \"db\"\n", want: real + "/db"},
		{name: "a setting below the home", config: "sqlite_home = \"~/db\"\n", want: "HOME/db"},
		{name: "the variable", variable: " /other ", want: "/other"},
		{name: "a relative variable", variable: "db", want: "WORK/db"},
	} {
		app := testApp(t, map[string]string{codexSQLiteHomeEnv: tc.variable})
		want := strings.NewReplacer("HOME", app.Env.Home, "WORK", app.Env.WorkDir).Replace(tc.want)
		if got, err := app.codexSQLiteHomeOf(real, []byte(tc.config)); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, want)
		}
	}
}

// The launch of another program gives the databases in the environment, where a
// Codex it starts reads them.
func TestCodexChildOnDatabases(t *testing.T) {
	argv, env, err := codexChildOnDatabases([]string{"/bin/codex", "exec"}, []string{"A=1"}, "/db")
	if err != nil || !slices.Equal(argv, []string{"/bin/codex", "-c", `sqlite_home = "/db"`, "exec"}) || !slices.Equal(env, []string{"A=1"}) {
		t.Errorf("codex: %q, %q, %v", argv, env, err)
	}
	argv, env, err = codexChildOnDatabases([]string{"make", "codex"}, []string{"A=1"}, "/db")
	if err != nil || !slices.Equal(argv, []string{"make", "codex"}) || !slices.Equal(env, []string{"A=1", "CODEX_SQLITE_HOME=/db"}) {
		t.Errorf("another program: %q, %q, %v", argv, env, err)
	}
}

// A direct launch moves what an earlier kae left in the account's own home.
func TestDirectCodexLaunchSharesItsConversations(t *testing.T) {
	f := newCodexCopyFixture(t)
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	home := f.app.codexSharedRunHome("side")
	writeFile(t, filepath.Join(home, name), "of side")
	if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 || !strings.Contains(stderr, "None is lost") {
		t.Fatalf("exit %d, %s", code, stderr)
	}
	shared, err := f.app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(shared, name)) != "of side" || !codexConversationsLinked(home, shared) {
		t.Error("the conversation is not shared")
	}
}

// An earlier kae run had the files of the real home but a database and names of its own.
// They are entered once, and again after a failure, but not without end.
func TestRunConversationsOfAnEarlierKaeAreListed(t *testing.T) {
	name, archived := rollout(codex.HistoryItem, conversationA, ".jsonl"), rollout(codex.HistoryItem, conversationC, ".jsonl")
	setup := func(t *testing.T) (f codexCopyFixture, indexer, requests string) {
		f = newCodexCopyFixture(t)
		indexer = useFakeCodexIndexer(t, f.app)
		shared, err := f.app.codexSharedSourceHome()
		if err != nil {
			t.Fatal(err)
		}
		home := f.app.codexSharedRunHome("side")
		for _, file := range []string{name, archived, rollout(codex.HistoryItem, conversationD, ".jsonl")} {
			writeFile(t, filepath.Join(shared, file), "of side")
		}
		if err := os.Symlink(filepath.Join(shared, codex.HistoryItem), filepath.Join(home, codex.HistoryItem)); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, "state_5.sqlite"), "")
		// B was deleted since.
		writeFile(t, filepath.Join(home, codex.SessionIndexFile), `{"id":"`+conversationA+`","thread_name":"my work"}`+"\n"+`{"id":"`+conversationB+`","thread_name":"gone"}`+"\n")
		if err := os.Symlink(filepath.Join(shared, codex.ArchivedItem), filepath.Join(home, codex.ArchivedItem)); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.app.codexRunCopyHome("side"), "state_5.sqlite"), "")
		writeFile(t, filepath.Join(f.app.codexRunCopyHome("side"), codex.SessionIndexFile), `{"id":"`+conversationC+`","thread_name":"named on a copy"}`+"\n")
		writeFile(t, filepath.Join(filepath.Dir(indexer), "listed"), `{"data":[{"id":"`+conversationD+`","name":null}],"nextCursor":null}`)
		return f, indexer, filepath.Join(f.app.Paths.CodexIndexHome(), "requests")
	}
	run := func(t *testing.T, f codexCopyFixture) string {
		t.Helper()
		code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi")
		if code != 0 {
			t.Fatalf("exit %d, %s", code, stderr)
		}
		return stderr
	}
	t.Run("listed", func(t *testing.T) {
		f, _, requests := setup(t)
		if warned := run(t, f); strings.Contains(warned, "None is lost") {
			t.Errorf("warnings = %q", warned)
		}
		asked := readFile(t, requests)
		for _, want := range []string{`"thread/list"`, `"threadId":"` + conversationA, `"name":"my work"`, `"name":"named on a copy"`, `"threadId":"` + conversationD} {
			if !strings.Contains(asked, want) {
				t.Errorf("Codex was not asked %s: %s", want, asked)
			}
		}
		if strings.Contains(asked, conversationB) {
			t.Error("Codex was asked for a conversation that is gone")
		}
		if run(t, f); readFile(t, requests) != asked {
			t.Error("the next launch did it again")
		}
	})
	// The home moves to where it does not see them. The shared list still gets them.
	for _, tc := range []struct {
		name string
		busy bool // another kae holds the index when the home moves
	}{{"kept apart before they were shared", false}, {"kept apart while another kae holds the index", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, requests := setup(t)
			denyCodexItems(f.app, codex.HistoryItem)
			if tc.busy {
				index := holdLock(t, f.app, "codex-index")
				run(t, f)
				index.Release()
			}
			run(t, f)
			split := f.app.codexSharedRunHome("side")
			if filepath.Base(split) != codexSplitRunDir || hasLinkedConversations(t, split) {
				t.Fatalf("the home is not apart: %s", split)
			}
			asked := readFile(t, requests)
			for _, want := range []string{`"threadId":"` + conversationA, `"name":"my work"`, `"name":"named on a copy"`, `"threadId":"` + conversationD} {
				if !strings.Contains(asked, want) {
					t.Errorf("Codex was not asked %s: %s", want, asked)
				}
			}
			shared, err := f.app.codexSharedSourceHome()
			if err != nil {
				t.Fatal(err)
			}
			if argv := readFile(t, filepath.Join(f.app.Paths.CodexIndexHome(), "argv")); !strings.Contains(argv, "sqlite_home = \""+shared+"\"") {
				t.Errorf("they do not go to the shared list: %s", argv)
			}
			if run(t, f); readFile(t, requests) != asked {
				t.Error("the next launch did it again")
			}
		})
	}
	t.Run("kept apart before all are entered", func(t *testing.T) {
		f, indexer, requests := setup(t)
		writeFile(t, filepath.Join(filepath.Dir(indexer), "code"), "-32603")
		run(t, f)
		if err := os.Remove(filepath.Join(filepath.Dir(indexer), "code")); err != nil {
			t.Fatal(err)
		}
		asked := readFile(t, requests)
		denyCodexItems(f.app, codex.HistoryItem)
		run(t, f)
		if asked = strings.TrimPrefix(readFile(t, requests), asked); !strings.Contains(asked, `"name":"my work"`) || !strings.Contains(asked, conversationD) {
			t.Errorf("kae does not go on: %s", asked)
		}
		if _, err := os.Lstat(filepath.Join(f.app.Paths.CodexIndexHome(), codexUnindexedFile)); !os.IsNotExist(err) {
			t.Errorf("something is still to do: %v", err)
		}
	})
	t.Run("page by page", func(t *testing.T) {
		f, indexer, requests := setup(t)
		here := filepath.Dir(indexer)
		writeFile(t, filepath.Join(here, "listed"), `{"data":[{"id":"`+conversationD+`","name":null}],"nextCursor":"second"}`)
		writeFile(t, filepath.Join(here, "hangs"), "")
		run(t, f)
		if asked := readFile(t, requests); !strings.Contains(asked, `"threadId":"`+conversationD) {
			t.Errorf("the page kae read is lost: %s", asked)
		}
		if err := os.Remove(filepath.Join(here, "hangs")); err != nil {
			t.Fatal(err)
		}
		now := f.app.Now()
		f.app.Now = func() time.Time { return now.Add(codexIndexMaxWait) }
		asked := readFile(t, requests)
		run(t, f)
		if asked = strings.TrimPrefix(readFile(t, requests), asked); strings.Count(asked, `"archived":false,"cursor":"second"`) != 2 || strings.Contains(asked, `"archived":false,"limit"`) {
			t.Errorf("kae starts again: %s", asked)
		}
		if _, err := os.Lstat(filepath.Join(f.app.Paths.CodexIndexHome(), codexUnindexedFile)); !os.IsNotExist(err) {
			t.Errorf("something is still to do: %v", err)
		}
	})
	t.Run("the record of the page is damaged", func(t *testing.T) {
		f, _, requests := setup(t)
		home := f.app.codexSharedRunHome("side")
		writeFile(t, filepath.Join(home, codexSharedDatabasesFile), "")
		index := f.app.Paths.CodexIndexHome()
		writeFile(t, filepath.Join(index, codexUnindexedFile), `{"schema_version":1,"threads":{},"homes":["`+home+`"],"pages":{"`+home+`":7}}`)
		for path, mode := range map[string]os.FileMode{filepath.Dir(index): 0o700, index: 0o700, filepath.Join(index, codexUnindexedFile): 0o600} {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
		if run(t, f); !strings.Contains(readFile(t, requests), `"threadId":"`+conversationD) {
			t.Error("kae does not start again")
		}
	})
	t.Run("a database of a home that was kept apart since", func(t *testing.T) {
		f, _, requests := setup(t)
		for _, home := range []string{f.app.codexSharedRunHome("side"), f.app.codexRunCopyHome("side")} {
			if err := os.Remove(filepath.Join(home, "state_5.sqlite")); err != nil {
				t.Fatal(err)
			}
		}
		denyCodexItems(f.app, codex.HistoryItem)
		run(t, f)
		writeFile(t, filepath.Join(f.app.codexSharedRunHome("side"), "state_5.sqlite"), "")
		if warned := run(t, f); strings.Contains(warned, "Adding conversations") {
			t.Errorf("warnings = %q", warned)
		}
		if _, err := os.Lstat(requests); !os.IsNotExist(err) {
			t.Errorf("kae asked Codex: %v", err)
		}
		// Once they are shared, that database has names that are nowhere else.
		denyCodexItems(f.app)
		if run(t, f); !strings.Contains(readFile(t, requests), `"threadId":"`+conversationD) {
			t.Error("the database is not read when the home shares its conversations again")
		}
	})
	t.Run("kept apart after they were entered, and shared again", func(t *testing.T) {
		f, _, requests := setup(t)
		listings := filepath.Join(f.app.Paths.CodexIndexHome(), "listings")
		run(t, f)
		for _, busy := range []bool{false, true} {
			denyCodexItems(f.app, codex.HistoryItem)
			if warned := run(t, f); strings.Contains(warned, "Adding conversations") {
				t.Errorf("kept apart: warnings = %q", warned)
			}
			split := f.app.codexSharedRunHome("side")
			writeFile(t, filepath.Join(split, "state_5.sqlite"), "of the split home")
			denyCodexItems(f.app)
			if busy {
				index := holdLock(t, f.app, "codex-index")
				if warned := run(t, f); !strings.Contains(warned, "stay apart from those in") || f.app.codexSharedRunHome("side") != split {
					t.Errorf("kae shares them without a note of the database: %q", warned)
				}
				index.Release()
			}
			asked, listed := readFile(t, requests), readFile(t, listings)
			run(t, f)
			asked, listed = strings.TrimPrefix(readFile(t, requests), asked), strings.TrimPrefix(readFile(t, listings), listed)
			if !strings.Contains(asked, `"threadId":"`+conversationD) || !strings.Contains(listed, codexSplitRunDir+"\"") || strings.Contains(listed, codexEarlierDatabases) {
				t.Errorf("shared again: the database is not read: %q, %q", asked, listed)
			}
			if filepath.Base(f.app.codexSharedRunHome("side")) != codexSharedRunDir {
				t.Error("the home does not share its conversations again")
			}
			if warned := run(t, f); strings.Contains(warned, "Adding conversations") {
				t.Errorf("the next launch did it again: %q", warned)
			}
		}
	})
	t.Run("a home that never shared them", func(t *testing.T) {
		f, _, requests := setup(t)
		home := f.app.codexSharedRunHome("side")
		for _, item := range []string{codex.HistoryItem, codex.ArchivedItem} {
			if err := os.Remove(filepath.Join(home, item)); err != nil {
				t.Fatal(err)
			}
		}
		denyCodexItems(f.app, codex.HistoryItem)
		run(t, f)
		if _, err := os.Lstat(filepath.Join(home, codexSharedDatabasesFile)); !os.IsNotExist(err) {
			t.Errorf("kae took its database for a shared one: %v", err)
		}
		if _, err := os.Lstat(requests); !os.IsNotExist(err) {
			t.Errorf("kae asked Codex: %v", err)
		}
	})
	t.Run("later", func(t *testing.T) {
		f, _, requests := setup(t)
		index := holdLock(t, f.app, "codex-index")
		run(t, f)
		index.Release()
		client := holdLock(t, f.app, codexRunCopyClientsLock("side"))
		run(t, f)
		if asked := readFile(t, requests); !strings.Contains(asked, conversationA) || strings.Contains(asked, conversationC) {
			t.Errorf("requests while a Codex runs on a copy = %s", asked)
		}
		client.Release()
		if run(t, f); !strings.Contains(readFile(t, requests), conversationC) {
			t.Error("the conversations of the copies are not entered")
		}
	})
	t.Run("failures", func(t *testing.T) {
		f, indexer, requests := setup(t)
		writeFile(t, filepath.Join(filepath.Dir(indexer), "code"), "-32603")
		writeFile(t, filepath.Join(filepath.Dir(indexer), "listed"), "not a page")
		for range codexIndexTries - 1 {
			if warned := run(t, f); !strings.Contains(warned, "not in its list yet") {
				t.Errorf("warnings = %q", warned)
			}
		}
		run(t, f)
		asked := readFile(t, requests)
		if warned := run(t, f); strings.Contains(warned, "conversations") || readFile(t, requests) != asked {
			t.Errorf("kae does not wait: %q", warned)
		}
		// Later it goes on with all of them, also when Codex starts to work only then.
		writeFile(t, filepath.Join(filepath.Dir(indexer), "listed"), `{"data":[{"id":"`+conversationD+`","name":null}],"nextCursor":null}`)
		if err := os.Remove(filepath.Join(filepath.Dir(indexer), "code")); err != nil {
			t.Fatal(err)
		}
		now := f.app.Now()
		f.app.Now = func() time.Time { return now.Add(time.Hour) }
		if warned := run(t, f); strings.Contains(warned, "None is lost") {
			t.Errorf("warnings = %q", warned)
		}
		asked = strings.TrimPrefix(readFile(t, requests), asked)
		for _, want := range []string{`"name":"my work"`, `"name":"named on a copy"`, `"threadId":"` + conversationD} {
			if !strings.Contains(asked, want) {
				t.Errorf("Codex was not asked %s: %s", want, asked)
			}
		}
		if _, err := os.Lstat(filepath.Join(f.app.Paths.CodexIndexHome(), codexUnindexedFile)); !os.IsNotExist(err) {
			t.Errorf("something is still to do: %v", err)
		}
	})
}

// Those that are not entered in time are the ones the user needs least.
func TestCodexConversationsAreEnteredLatestFirst(t *testing.T) {
	f := newCodexConversationsFixture(t)
	for id, name := range map[string]string{
		conversationA: filepath.Join(codex.HistoryItem, "2026", "12", "21", "rollout-2026-12-21T01-02-03-"+conversationA+".jsonl"),
		conversationB: rollout(codex.HistoryItem, conversationB, ".jsonl"),
		conversationC: filepath.Join(codex.ArchivedItem, "rollout-2026-12-22T01-02-03-"+conversationC+".jsonl.zst"),
	} {
		writeFile(t, filepath.Join(f.home.home(), name), id)
	}
	f.open(t)
	asked := readFile(t, filepath.Join(f.indexHome(t), "requests"))
	var order []int
	for _, id := range []string{conversationB, conversationC, conversationA} {
		order = append(order, strings.Index(asked, `"threadId":"`+id))
	}
	if order[0] < 0 || !slices.IsSorted(order) {
		t.Errorf("requests = %s", asked)
	}
}

// While one kae moves conversations, another one that adds them to the list finds
// neither a note without a file nor a file without a note.
func TestCodexConversationsAreNotForgottenWhileTheyMove(t *testing.T) {
	f := newCodexConversationsFixture(t)
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	writeFile(t, filepath.Join(f.home.home(), name), "of the app")
	looked := false
	f.app.beforeCodexConversationsMoveForTest = func() {
		looked = true
		if notes := f.app.indexCodexConversations(t.Context(), f.shared, []string{"codex"}); len(notes) != 1 || !strings.Contains(notes[0].Error(), "another kae process") {
			t.Errorf("the other kae did not wait: %v", notes)
		}
	}
	f.open(t)
	if requests := readFile(t, filepath.Join(f.indexHome(t), "requests")); !looked || !strings.Contains(requests, conversationA) {
		t.Errorf("requests = %s", requests)
	}
}

// A file that came to the shared home during the merge keeps its content, and the
// conversation stays whole in the other home.
func TestCodexConversationThatAppearsDuringTheMerge(t *testing.T) {
	f := newCodexConversationsFixture(t)
	first, second := rollout(codex.HistoryItem, conversationA, ".jsonl"), rollout(codex.HistoryItem, conversationA, "_"+conversationD+".jsonl")
	for _, name := range []string{first, second} {
		writeFile(t, filepath.Join(f.home.home(), name), "of the app")
	}
	moved := linkCodexFile
	t.Cleanup(func() { linkCodexFile = moved })
	linkCodexFile = func(from, to string) error {
		if filepath.Base(to) == filepath.Base(second) {
			writeFile(t, to, "of another")
		}
		return moved(from, to)
	}
	if warned := f.open(t); !strings.Contains(warned, "1 conversations or other files are not shared") {
		t.Errorf("warnings = %q", warned)
	}
	kept := filepath.Join(f.home.home(), codexKeptConversations)
	if readFile(t, filepath.Join(f.real, second)) != "of another" || readFile(t, filepath.Join(kept, first)) != "of the app" || readFile(t, filepath.Join(kept, second)) != "of the app" {
		t.Error("a file changed")
	}
	if _, err := os.Lstat(filepath.Join(f.real, first)); !os.IsNotExist(err) {
		t.Errorf("half of the conversation is in the shared home: %v", err)
	}
}

// Two homes have one path for different conversations of the same size.
func TestCodexConversationWithTheSamePathAndSizeIsKept(t *testing.T) {
	f := newCodexConversationsFixture(t)
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	writeFile(t, filepath.Join(f.home.home(), name), "of the app!!")
	writeFile(t, filepath.Join(f.real, name), "of real home")
	if warned := f.open(t); !strings.Contains(warned, "1 conversations or other files are not shared") {
		t.Errorf("warnings = %q", warned)
	}
	if readFile(t, filepath.Join(f.real, name)) != "of real home" || readFile(t, filepath.Join(f.home.home(), codexKeptConversations, name)) != "of the app!!" {
		t.Error("one of the two is lost")
	}
}

// A volume that has no hard links, and maybe no rename that keeps a file, gets a copy.
func TestCodexConversationsMoveWithoutHardLinks(t *testing.T) {
	link, rename := linkCodexFile, renameCodexFileNew
	t.Cleanup(func() { linkCodexFile, renameCodexFileNew = link, rename })
	linkCodexFile = func(string, string) error { return syscall.ENOTSUP }
	for _, tc := range []struct {
		name   string
		rename func(int, string, string) error
	}{{"a rename that keeps a file", rename}, {"no such rename", func(int, string, string) error { return syscall.ENOTSUP }}} {
		t.Run(tc.name, func(t *testing.T) {
			renameCodexFileNew = tc.rename
			f := newCodexConversationsFixture(t)
			name := rollout(codex.HistoryItem, conversationA, ".jsonl")
			from := filepath.Join(f.home.home(), name)
			writeFile(t, from, strings.Repeat("of the app", 1<<14))
			written := time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC)
			if err := errors.Join(os.Chmod(from, 0o640), os.Chtimes(from, written, written)); err != nil {
				t.Fatal(err)
			}
			f.open(t)
			to := filepath.Join(f.real, name)
			info, err := os.Stat(to)
			if err != nil || info.Mode().Perm() != 0o640 || !info.ModTime().Equal(written) || readFile(t, to) != strings.Repeat("of the app", 1<<14) {
				t.Errorf("the copy differs: %v, %v", info, err)
			}
			if left := dirNames(t, filepath.Dir(to)); len(left) != 1 {
				t.Errorf("left %q", left)
			}

			home, err := os.OpenRoot(f.app.Env.Home)
			if err != nil {
				t.Fatal(err)
			}
			defer home.Close()
			shared, err := os.OpenRoot(f.real)
			if err != nil {
				t.Fatal(err)
			}
			defer shared.Close()
			writeFile(t, filepath.Join(f.app.Env.Home, name), "another")
			if err := copyCodexFile(home, name, shared); !errors.Is(err, fs.ErrExist) || readFile(t, to) != strings.Repeat("of the app", 1<<14) {
				t.Errorf("the copy replaced a file: %v", err)
			}
		})
	}
}

// The indexer has a HOME of its own, where a mise shim finds no tool, and the PATH of
// the caller, where the interpreter of a script is.
func TestCodexIndexerIsNotAShim(t *testing.T) {
	f := newCodexConversationsFixture(t)
	bin := t.TempDir()
	mise, shim := filepath.Join(bin, "mise"), filepath.Join(bin, "shims", "codex")
	writeFile(t, mise, "#!/bin/sh\n[ \"$1 $2\" = 'which codex' ] || exit 9\necho '"+f.indexer+"'\n")
	mkdirs(t, filepath.Dir(shim))
	if err := errors.Join(os.Chmod(mise, 0o700), os.Symlink(mise, shim)); err != nil {
		t.Fatal(err)
	}
	stubbed := runner.QueryBounded
	runner.QueryBounded = osQueryBounded
	t.Cleanup(func() { runner.QueryBounded = stubbed })
	f.app.Env.LookPath = func(name string) (string, error) {
		return map[string]string{"codex": shim, "mise": mise}[name], nil
	}
	path := bin + ":/usr/bin:/bin"
	getenv := f.app.Env.Getenv
	f.app.Env.Getenv = func(name string) string {
		if name == "PATH" {
			return path
		}
		return getenv(name)
	}
	writeFile(t, filepath.Join(f.home.home(), rollout(codex.HistoryItem, conversationA, ".jsonl")), "of the app")
	if warned := f.open(t); warned != "" {
		t.Errorf("warnings = %q", warned)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(f.indexHome(t), "path"))); got != path {
		t.Errorf("PATH = %q", got)
	}
}
