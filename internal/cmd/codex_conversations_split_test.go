package cmd

import (
	"os"
	"path/filepath"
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
	denyCodexItems(f.app, codex.HistoryItem)
	if warned := f.open(t); warned != "" {
		t.Errorf("warnings = %q", warned)
	}
	own := f.home.home()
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
	run()
	split := f.app.codexSharedRunHome("side")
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

	denyCodexItems(f.app)
	client = holdLock(t, f.app, codexRunCopyClientsLock("side"))
	if warned := run(); !strings.Contains(warned, "stay apart for now") || f.app.codexSharedRunHome("side") != split {
		t.Errorf("the home moved away from a Codex that runs on a copy: %s", warned)
	}
	client.Release()
	writeFile(t, filepath.Join(first, "note"), "of the user")
	run()
	if f.app.codexSharedRunHome("side") != first || readFile(t, filepath.Join(first, later)) != "of the split home" || readFile(t, f.store("side")) != login {
		t.Error("the account does not share its conversations again")
	}
	if left, _ := filepath.Glob(first + "-left-*/note"); len(left) != 1 {
		t.Errorf("left %q", left)
	}
	leads("shared again")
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
