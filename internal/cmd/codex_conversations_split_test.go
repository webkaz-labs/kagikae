package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/preservation"
)

// Codex has the path of the first app home for a shared conversation. That path goes on
// leading to it when the configuration keeps the conversations apart later.
func TestAppSplitAfterSharingKeepsThePaths(t *testing.T) {
	f := newCodexConversationsFixture(t)
	f.app.desktopGOOS = "darwin"
	name, later := rollout(codex.HistoryItem, conversationA, ".jsonl"), rollout(codex.HistoryItem, conversationB, ".jsonl")
	first := f.home.dir
	recorded := filepath.Join(f.home.home(), name)
	writeFile(t, recorded, "of the app")
	writeFile(t, filepath.Join(first, codexAppUserDataDir, "window"), "state")
	f.open(t)

	leads := func(when string) {
		t.Helper()
		if readFile(t, recorded) != "of the app" || readFile(t, filepath.Join(f.real, name)) != "of the app" {
			t.Errorf("%s: the recorded path does not lead to the conversation", when)
		}
	}
	writeDatabase(t, f.home.home(), "of the first home")
	denyCodexItems(f.app, codex.HistoryItem)
	if warned := f.open(t); warned != "" {
		t.Errorf("warnings = %q", warned)
	}
	own := f.home.home()
	databaseIsAside(t, own, codexEarlierDatabases, "of the first home")
	writeDatabase(t, own, "of the split home")
	if f.home.dir == first || onlyCodexAppHome(t, f.app).dir != f.home.dir || f.sqliteHome(t) != own || codexHasConversationDir(own) || hasLinkedConversations(t, own) {
		t.Errorf("the app does not have a home apart: %s, databases in %s", f.home.dir, f.sqliteHome(t))
	}
	if readFile(t, filepath.Join(f.home.userData(), "window")) != "state" {
		t.Error("the app lost its window data")
	}
	leads("kept apart")
	second := f.home.dir
	if f.open(t); f.home.dir != second {
		t.Error("the next open moved the home again")
	}

	writeFile(t, filepath.Join(own, later), "of the split app")
	denyCodexItems(f.app)
	f.open(t)
	if f.home.dir != second || readFile(t, filepath.Join(f.real, later)) != "of the split app" || !codexConversationsLinked(own, f.shared) {
		t.Error("the app does not share its conversations again")
	}
	leads("shared again")

	denyCodexItems(f.app, codex.HistoryItem)
	f.open(t)
	databaseIsAside(t, f.home.home(), codexEarlierDatabases+"-2", "of the split home")
	writeFile(t, filepath.Join(f.home.home(), later), "of the last app")
	code, stdout, stderr := runApp(t, f.app, "rm", "codex", "side", "--yes")
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	leads("removed")
	if readFile(t, filepath.Join(second, codexAppHomeDir, later)) != "of the split app" {
		t.Error("the path of the second home does not lead to its conversation")
	}
	if _, err := os.Lstat(f.home.dir); !os.IsNotExist(err) {
		t.Errorf("the split home is still there: %v", err)
	}
}

func writeDatabase(t *testing.T, home, content string) {
	t.Helper()
	for _, name := range []string{"state_5.sqlite", "state_5.sqlite-shm", "state_5.sqlite-wal"} {
		writeFile(t, filepath.Join(home, name), content)
	}
}

// databaseIsAside fails when a Codex on home can still use the database it had with the
// shared conversations. It would open one of them there without the lock that a Codex on
// the real home sees.
func databaseIsAside(t *testing.T, home, dir, content string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(home, codex.DatabasePattern+"*"))
	if err != nil || len(left) != 0 {
		t.Errorf("the split home still has %q, %v", left, err)
	}
	for _, name := range []string{"state_5.sqlite", "state_5.sqlite-shm", "state_5.sqlite-wal"} {
		if readFile(t, filepath.Join(home, dir, name)) != content {
			t.Errorf("%s changed", name)
		}
	}
}

func hasLinkedConversations(t *testing.T, home string) bool {
	t.Helper()
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	return hasCodexConversationLink(root)
}

// A move that stopped after the rename goes on, whatever the configuration says by then
// and also when the app is removed.
func TestAppSplitGoesOn(t *testing.T) {
	name := rollout(codex.HistoryItem, conversationA, ".jsonl")
	for _, tc := range []struct {
		name         string
		apart, stays bool
	}{{name: "apart", apart: true}, {name: "shared"}, {name: "the rename did not come about", apart: true, stays: true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexConversationsFixture(t)
			f.app.desktopGOOS = "darwin"
			recorded := filepath.Join(f.home.home(), name)
			writeFile(t, recorded, "of the app")
			f.open(t)
			f.home.record.MovedFrom = filepath.Base(f.home.dir)
			if err := f.home.save(); err != nil {
				t.Fatal(err)
			}
			if !tc.stays {
				moved := filepath.Join(filepath.Dir(f.home.dir), newCodexAppID())
				if err := os.Rename(f.home.dir, moved); err != nil {
					t.Fatal(err)
				}
				f.home.dir = moved
			}
			if tc.apart {
				denyCodexItems(f.app, codex.HistoryItem)
				f.open(t)
			} else {
				code, stdout, stderr := runApp(t, f.app, "rm", "codex", "side", "--yes")
				mustExit(t, constants.ExitOK, code, stdout+stderr)
			}
			if readFile(t, recorded) != "of the app" {
				t.Error("the recorded path does not lead to the conversation")
			}
		})
	}
}

// The same for the home of the shared-config runs, which has the login.
func TestRunSplitAfterSharingKeepsThePaths(t *testing.T) {
	f := newCodexCopyFixture(t)
	useFakeCodexIndexer(t, f.app)
	name, later := rollout(codex.HistoryItem, conversationA, ".jsonl"), rollout(codex.HistoryItem, conversationB, ".jsonl")
	first := f.app.codexSharedRunHome("side")
	copies := f.app.codexRunCopyHome("side")
	writeFile(t, filepath.Join(first, name), "of side")
	run := func() string {
		t.Helper()
		code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi")
		if code != 0 {
			t.Fatalf("exit %d, %s", code, stderr)
		}
		return stderr
	}
	run()
	lease := holdLock(t, f.app, codexSharedRunLockName("side"))
	run() // on a copy
	lease.Release()
	login := readFile(t, f.store("side"))
	leads := func(when string) {
		t.Helper()
		for _, home := range []string{first, copies} {
			if readFile(t, filepath.Join(home, name)) != "of side" {
				t.Errorf("%s: %s does not lead to the conversation", when, home)
			}
		}
	}
	leads("shared")

	denyCodexItems(f.app, codex.HistoryItem)
	client := holdLock(t, f.app, codexRunCopyClientsLock("side"))
	if warned := run(); !strings.Contains(warned, "stay shared for now") || f.app.codexSharedRunHome("side") != first || !hasLinkedConversations(t, first) {
		t.Errorf("the home moved away from a Codex that runs on a copy: %s", warned)
	}
	client.Release()
	writeDatabase(t, first, "of the first home")
	run()
	split := f.app.codexSharedRunHome("side")
	databaseIsAside(t, split, codexEarlierDatabases, "of the first home")
	if split == first || hasLinkedConversations(t, split) || f.app.codexRunCopyHome("side") == copies {
		t.Fatalf("the conversations are not apart: %s", split)
	}
	if readFile(t, f.store("side")) != login {
		t.Error("the login changed")
	}
	if _, err := os.Lstat(filepath.Join(copies, codexSharedAuthFile)); !os.IsNotExist(err) {
		t.Errorf("the old home of the copies still has a login: %v", err)
	}
	leads("kept apart")
	lease = holdLock(t, f.app, codexSharedRunLockName("side"))
	run()
	lease.Release()
	leads("kept apart, on a copy")

	writeFile(t, filepath.Join(split, later), "of the split home")
	if err := os.RemoveAll(first); err != nil { // as if the move had stopped before the links
		t.Fatal(err)
	}
	run()
	leads("repaired")

	// A kae from before the move ran at the first path and left a login there.
	left := filepath.Join(first, codexSharedAuthFile)
	leave := func(content string, mode os.FileMode) {
		t.Helper()
		writeFile(t, left, content)
		if err := os.Chmod(left, mode); err != nil {
			t.Fatal(err)
		}
	}
	leave(login, 0o600)
	if warned := run(); !strings.Contains(warned, "second copy") || strings.Contains(warned, "another login") {
		t.Errorf("warnings for the same login = %s", warned)
	}
	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Errorf("the copy is still there: %v", err)
	}
	leave(login+" ", 0o644)
	if warned := run(); !strings.Contains(warned, "chmod 600 '") || !strings.Contains(warned, codexSharedAuthFile+"'") || readFile(t, left) != login+" " {
		t.Errorf("warnings for a login others can read = %s", warned)
	}
	leave(login+" ", 0o600)
	if warned := run(); !strings.Contains(warned, "kae preservation restore ") {
		t.Errorf("warnings for another login = %s", warned)
	}
	if _, err := os.Lstat(left); !os.IsNotExist(err) || readFile(t, f.store("side")) != login {
		t.Errorf("the other login is still there, or in use: %v", err)
	}

	denyCodexItems(f.app)
	client = holdLock(t, f.app, codexRunCopyClientsLock("side"))
	if warned := run(); !strings.Contains(warned, "stay apart for now") || f.app.codexSharedRunHome("side") != split {
		t.Errorf("the home moved away from a Codex that runs on a copy: %s", warned)
	}
	client.Release()
	writeFile(t, filepath.Join(first, "note"), "of the user")
	leave(login+"\n", 0o644)
	if warned := run(); !strings.Contains(warned, "stay apart until that login is gone") || f.app.codexSharedRunHome("side") != split {
		t.Errorf("the home moved to a path with a login: %s", warned)
	}
	leave(login+"\n", 0o600)
	warned := run()
	records, err := preservation.ListRecords(f.app.Paths.PreservationsDir())
	kept := slices.IndexFunc(records, func(r preservation.Record) bool { return r.Digest == preservation.Digest([]byte(login+"\n")) })
	if err != nil || len(records) != 2 || kept < 0 || !strings.Contains(warned, "kae preservation restore "+records[kept].ID) {
		t.Errorf("the other login is not preserved: %v, %v, %s", records, err, warned)
	}
	if left, err := filepath.Glob(first + "-left-*/*"); err != nil || len(left) != 1 || filepath.Base(left[0]) != "note" {
		t.Errorf("left %q, %v", left, err)
	}
	if f.app.codexSharedRunHome("side") != first || readFile(t, filepath.Join(first, later)) != "of the split home" || readFile(t, f.store("side")) != login {
		t.Error("the account does not share its conversations again")
	}
	if left, _ := filepath.Glob(first + "-left-*/note"); len(left) != 1 {
		t.Errorf("left %q", left)
	}
	leads("shared again")
}

// What a kae from before the move left at the first path, and what the notice says of it.
func TestRunSplitExplainsTheLoginAtTheFirstPath(t *testing.T) {
	for _, tc := range []struct {
		name      string
		leave     func(t *testing.T, left string)
		signedOut bool
		says, not string
		stays     bool
	}{
		{name: "others can read it", leave: func(t *testing.T, left string) {
			writeFile(t, left, "{}")
			if err := os.Chmod(left, 0o644); err != nil {
				t.Fatal(err)
			}
		}, says: "chmod 600 '", stays: true},
		{name: "a link", leave: func(t *testing.T, left string) {
			if err := os.Symlink("elsewhere", left); err != nil {
				t.Fatal(err)
			}
		}, says: "kae cannot read it as a file with a login", not: "chmod", stays: true},
		{name: "a directory", leave: func(t *testing.T, left string) {
			if err := os.Mkdir(left, 0o700); err != nil {
				t.Fatal(err)
			}
		}, says: "kae cannot read it as a file with a login", not: "chmod", stays: true},
		{name: "too large", leave: func(t *testing.T, left string) {
			writeFile(t, left, strings.Repeat(" ", quotaSourceFileLimit+1))
			if err := os.Chmod(left, 0o600); err != nil {
				t.Fatal(err)
			}
		}, says: "kae cannot read it as a file with a login", not: "chmod", stays: true},
		{name: "no login in use", signedOut: true, leave: func(t *testing.T, left string) {
			writeFile(t, left, "{}")
			if err := os.Chmod(left, 0o600); err != nil {
				t.Fatal(err)
			}
		}, says: "now has no login. To use the moved one there, run: kae preservation restore ", not: "until now"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			useFakeCodexIndexer(t, f.app)
			first := f.app.codexSharedRunHome("side")
			writeFile(t, filepath.Join(first, rollout(codex.HistoryItem, conversationA, ".jsonl")), "of side")
			f.launchAlone(t, "side", "codex", "exec", "hi")
			denyCodexItems(f.app, codex.HistoryItem)
			f.launchAlone(t, "side", "codex", "exec", "hi")
			if f.app.codexSharedRunHome("side") == first {
				t.Fatal("the home did not move")
			}
			left := filepath.Join(first, codexSharedAuthFile)
			tc.leave(t, left)
			if tc.signedOut {
				if err := os.Remove(f.store("side")); err != nil {
					t.Fatal(err)
				}
			}
			_, warned := f.launchAlone(t, "side", "codex", "exec", "hi")
			if !strings.Contains(warned, tc.says) || tc.not != "" && strings.Contains(warned, tc.not) {
				t.Errorf("warnings = %s", warned)
			}
			if _, err := os.Lstat(left); (err == nil) != tc.stays {
				t.Errorf("at the first path: %v", err)
			}
		})
	}
}

func TestPreservedLoginFollowsTheRunHome(t *testing.T) {
	origin := func(dir string) preservation.Origin {
		return preservation.Origin{
			Directory: dir, ConfigDir: dir, Mode: constants.ReloginScopeSharedRun,
			Locator: preservation.Locator{Target: filepath.Join(dir, codexSharedAuthFile)},
		}
	}
	first, split := origin("/data/side/"+codexSharedRunDir), origin("/data/side/"+codexSplitRunDir)
	if recordedNow(first, split) != split || recordedNow(split, first) != first {
		t.Error("a record does not follow the home")
	}
	odd := first
	odd.Locator.Target = "/elsewhere/auth.json"
	for _, recorded := range []preservation.Origin{origin("/data/main/" + codexSharedRunDir), origin("/data/side/other"), odd} {
		if recordedNow(recorded, split) != recorded {
			t.Errorf("%+v follows the home", recorded)
		}
	}
}
