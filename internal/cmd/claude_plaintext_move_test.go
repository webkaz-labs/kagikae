package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

const keychainItemMissing = "security: The specified item could not be found in the keychain.\n"

// datedClaudeCredential is plaintextClaudeCredential with its access token
// expiring at expires.
func datedClaudeCredential(uuid, organization string, expires time.Time) string {
	return strings.Replace(plaintextClaudeCredential(uuid, organization), "1893456000000", fmt.Sprint(expires.UnixMilli()), 1)
}

// undatedClaudeCredential carries a token and nothing kae can date or attribute.
const undatedClaudeCredential = `{"claudeAiOauth":{"accessToken":"` + plaintextAccessCanary + `"}}`

type plaintextMoveRun struct {
	err      error
	stderr   string
	security *recordingSecurity
}

// launchClaudeOverPlaintext runs a launch's Keychain check, answering answer,
// with security answering the item lookup as itemCode.
func launchClaudeOverPlaintext(t *testing.T, app *App, answer proc.Result, itemCode int) plaintextMoveRun {
	t.Helper()
	stubLoginKeychain(t, app, answer)
	security := &recordingSecurity{Fake: runnertest.Fake{Code: itemCode}}
	if itemCode != 0 {
		security.Stderr = keychainItemMissing
	}
	var run plaintextMoveRun
	runner.With(security, func() {
		_, run.stderr = captureStderr(t, func() int {
			run.err = app.prepareClaudeLaunch(context.Background(), constants.ToolClaude)
			return 0
		})
	})
	run.security = security
	return run
}

// assertPlaintextOutputRedacted checks that nothing read from a file reaches out.
func assertPlaintextOutputRedacted(t *testing.T, app *App, out string) {
	t.Helper()
	for _, secretValue := range []string{plaintextAccessCanary, plaintextRefreshCanary, "main-uuid", "zeta-uuid", "alt-uuid", "org-1", app.Env.Home} {
		if strings.Contains(out, secretValue) {
			t.Errorf("output carries %q: %q", secretValue, out)
		}
	}
}

func plaintextRecords(t *testing.T, app *App) []preservation.Record {
	t.Helper()
	records, issues := preservation.Inspect(app.Paths.PreservationsDir())
	if len(issues) != 0 {
		t.Fatalf("an older kae's strict metadata read reports %+v", issues)
	}
	return records
}

// A launch whose own check found the Keychain usable moves a plaintext Claude
// credential only when every condition of docs/CLI.md § kae run Semantics
// holds, warns once with the record ID, never writes Claude's item and never
// changes the launch's outcome.
func TestClaudeLaunchMovesAnUnusedPlaintextCredential(t *testing.T) {
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	expired := now.Add(-time.Hour)
	const moved, kept, failed = "moved the plaintext Claude credential at", "holds a login of main newer than kae's snapshot", "kae could not move"
	for _, tc := range []struct {
		name, store, content string
		age                  time.Duration // file age; 0 is written just now
		answer               proc.Result
		itemCode             int
		refreshHeld, busy    bool
		restored, symlink    bool
		restoredMeanwhile    bool
		cachedUnknown        bool // the remembered answer of the last check is unknown
		failingGet, noRoom   bool
		wantMoved            bool
		wantWarning          string
	}{
		{name: "expired and unattributed", content: datedClaudeCredential("zeta-uuid", "org-1", expired), wantMoved: true, wantWarning: moved},
		{name: "an account credential store", store: "side", content: datedClaudeCredential("zeta-uuid", "org-1", expired), wantMoved: true, wantWarning: moved},
		{name: "older than the matching snapshot", content: datedClaudeCredential("alt-uuid", "org-1", expired), wantMoved: true, wantWarning: moved},
		{name: "newer than the matching snapshot", content: datedClaudeCredential("main-uuid", "org-1", expired), wantWarning: kept},
		{name: "a snapshot kae cannot read", content: datedClaudeCredential("main-uuid", "org-1", expired), failingGet: true},
		{name: "still in use", content: datedClaudeCredential("zeta-uuid", "org-1", now.Add(time.Hour))},
		{name: "expired within the grace", content: datedClaudeCredential("zeta-uuid", "org-1", now.Add(-5*time.Minute))},
		{name: "undated and recent", content: undatedClaudeCredential, age: time.Hour},
		{name: "undated and old", content: undatedClaudeCredential, age: 10 * time.Hour, wantMoved: true, wantWarning: moved},
		{name: "no Keychain item", content: datedClaudeCredential("zeta-uuid", "org-1", expired), itemCode: 44},
		{name: "Claude is renewing", content: datedClaudeCredential("zeta-uuid", "org-1", expired), refreshHeld: true},
		{name: "another kae is moving it", content: datedClaudeCredential("zeta-uuid", "org-1", expired), busy: true},
		{name: "restored by the user", content: datedClaudeCredential("zeta-uuid", "org-1", expired), restored: true},
		{name: "restored while the launch waited for the lock", content: datedClaudeCredential("zeta-uuid", "org-1", expired), restoredMeanwhile: true},
		{name: "a symlink", content: datedClaudeCredential("zeta-uuid", "org-1", expired), symlink: true},
		{name: "larger than the bound", content: strings.Repeat("x", claude.PlaintextFileLimit+1), age: 10 * time.Hour},
		{name: "a session without Keychain access", content: datedClaudeCredential("zeta-uuid", "org-1", expired), answer: keychainRefused},
		{name: "a failed check", content: datedClaudeCredential("zeta-uuid", "org-1", expired), answer: keychainFailed},
		{name: "a check that failed in the last minute", content: datedClaudeCredential("zeta-uuid", "org-1", expired), cachedUnknown: true},
		{name: "a copy that cannot be saved only warns", content: datedClaudeCredential("zeta-uuid", "org-1", expired), noRoom: true, wantWarning: failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, map[string]string{"SECURITYSESSIONID": "1a2b"})
			if !app.Now().Equal(now) {
				t.Fatalf("the fixture clock moved: %v", app.Now())
			}
			dir := filepath.Join(app.Env.Home, ".claude")
			if tc.store != "" {
				dir = app.Paths.CredStoreDir(constants.ToolClaude, tc.store)
			}
			path := filepath.Join(dir, ".credentials.json")
			if tc.symlink {
				target := filepath.Join(app.Env.Home, "elsewhere")
				writeFile(t, target, tc.content)
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, path, tc.content)
				if err := os.Chtimes(path, now.Add(-tc.age), now.Add(-tc.age)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.refreshHeld {
				if err := os.Mkdir(filepath.Join(dir, ".oauth_refresh.lock"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.busy {
				held, err := lock.Acquire(app.Paths.LocksDir(), claudePlaintextLockName(path))
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
			}
			if tc.restored {
				if _, err := app.markClaudePlaintextRestored(path); err != nil {
					t.Fatal(err)
				}
			}
			if tc.restoredMeanwhile {
				// A restore finishes between the launch's first look and its lock.
				app.claudePlaintextMoveHook = func(stage, hooked string) {
					if stage == claudePlaintextBeforeLock && hooked == path {
						if _, err := app.markClaudePlaintextRestored(path); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if tc.failingGet {
				be, err := app.secretBackend()
				if err != nil {
					t.Fatal(err)
				}
				app.backendForTest = failingGetBackend{be}
			}
			if tc.cachedUnknown {
				storeClaudeKeychainAccess(app.Paths, app.Env, claudeKeychainUnknown, app.Now())
			}
			if tc.noRoom {
				app.Config.Security.PreservationMaxBytes = 1
			}
			run := launchClaudeOverPlaintext(t, app, tc.answer, tc.itemCode)
			if (tc.answer.Code == 36) != (run.err != nil) {
				t.Fatalf("launch error %v", run.err)
			}
			assertNoClaudeItemWrite(t, run.security)
			for _, call := range run.security.calls {
				if slices.Contains(call, "-w") {
					t.Errorf("kae read a secret from security: %q", call)
				}
			}
			assertPlaintextOutputRedacted(t, app, run.stderr)
			_, statErr := os.Lstat(path)
			if gone := errors.Is(statErr, os.ErrNotExist); gone != tc.wantMoved {
				t.Fatalf("file removed = %v, want %v; stderr %q", gone, tc.wantMoved, run.stderr)
			}
			if tc.wantWarning == "" && strings.Contains(run.stderr, "plaintext Claude credential") ||
				tc.wantWarning != "" && strings.Count(run.stderr, tc.wantWarning) != 1 {
				t.Fatalf("stderr %q, want one %q", run.stderr, tc.wantWarning)
			}
			records := plaintextRecords(t, app)
			if !tc.wantMoved {
				if len(records) != 0 {
					t.Fatalf("a file left in place still made records: %+v", records)
				}
				return
			}
			bound := constants.PreservationRealHomeAccount
			if tc.store != "" {
				bound = tc.store
			}
			if len(records) != 1 || records[0].Origin.Mode != constants.PreservationModeClaudePlaintext ||
				records[0].Origin.Locator.Target != path || records[0].Origin.BoundAccount != bound ||
				!strings.Contains(run.stderr, "kae preservation restore "+records[0].ID) {
				t.Fatalf("records %+v, stderr %q", records, run.stderr)
			}
			_, data, err := app.preservationStore(testBackend(t, app)).Load(context.Background(), records[0].ID)
			if err != nil || string(data) != tc.content {
				t.Fatalf("the record does not hold the file's bytes: %v", err)
			}
			if leftovers, _ := filepath.Glob(path + claudePlaintextAside + "*"); len(leftovers) != 0 {
				t.Fatalf("the renamed file stayed: %q", leftovers)
			}
			// A later launch finds nothing to move and says nothing.
			if again := launchClaudeOverPlaintext(t, app, keychainUsable, 0); again.stderr != "" {
				t.Fatalf("a second launch warned: %q", again.stderr)
			}
		})
	}
}

// A file Claude rewrites after kae copied it stays with the new bytes; a file
// Claude starts renewing after the copy stays as it was; a file written to the
// path after the rename stays for a later launch while the copied one moves.
// Each way the bytes kae read are in a record.
func TestClaudePlaintextMoveRaces(t *testing.T) {
	const rewritten = "rewritten by Claude"
	for _, tc := range []struct {
		name, stage string
		renew       bool // Claude takes its renewal lock instead of rewriting
		wantWarning string
	}{
		{name: "rewritten after the copy", stage: claudePlaintextAfterCopy, wantWarning: "changed while kae was moving it"},
		{name: "renewing after the copy", stage: claudePlaintextAfterCopy, renew: true, wantWarning: "Claude started renewing the plaintext credential"},
		{name: "written after the rename", stage: claudePlaintextAfterRename, wantWarning: "moved the plaintext Claude credential at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, nil)
			path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			content := datedClaudeCredential("zeta-uuid", "org-1", app.Now().Add(-time.Hour))
			writeFile(t, path, content)
			app.claudePlaintextMoveHook = func(stage, hooked string) {
				if stage != tc.stage || hooked != path {
					return
				}
				if tc.renew {
					if err := os.Mkdir(filepath.Join(filepath.Dir(path), ".oauth_refresh.lock"), 0o700); err != nil {
						t.Fatal(err)
					}
					return
				}
				// Claude writes a new file and renames it over the path.
				next := filepath.Join(filepath.Dir(path), ".credentials.json.next")
				writeFile(t, next, rewritten)
				if err := os.Rename(next, path); err != nil {
					t.Fatal(err)
				}
			}
			run := launchClaudeOverPlaintext(t, app, keychainUsable, 0)
			if run.err != nil || !strings.Contains(run.stderr, tc.wantWarning) {
				t.Fatalf("err %v, stderr %q", run.err, run.stderr)
			}
			want := rewritten
			if tc.renew {
				want = content
			}
			if got := readFile(t, path); got != want {
				t.Fatalf("the path holds %q, want %q", got, want)
			}
			records := plaintextRecords(t, app)
			if len(records) != 1 {
				t.Fatalf("records %+v", records)
			}
			if _, data, err := app.preservationStore(testBackend(t, app)).Load(context.Background(), records[0].ID); err != nil || string(data) != content {
				t.Fatalf("the copied bytes are not kept: %v", err)
			}
			if leftovers, _ := filepath.Glob(path + claudePlaintextAside + "*"); len(leftovers) != 0 {
				t.Fatalf("a renamed file stayed: %q", leftovers)
			}
		})
	}
}

// A renamed file an interrupted move left is deleted once its bytes match the
// record its name carries and reported otherwise; a restored mark is dropped
// once its path is absent, but not while a restore holds the path's lock.
func TestClaudePlaintextMoveCleansUpAfterAnInterruption(t *testing.T) {
	t.Run("a restore in progress keeps its mark", func(t *testing.T) {
		app := plaintextFallbackApp(t, nil)
		path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
		if _, err := app.markClaudePlaintextRestored(path); err != nil {
			t.Fatal(err)
		}
		held, err := lock.Acquire(app.Paths.LocksDir(), claudePlaintextLockName(path))
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		launchClaudeOverPlaintext(t, app, keychainUsable, 0)
		if st, err := app.loadState(); err != nil || !claudePlaintextRestored(st, path) {
			t.Fatalf("the mark of a path being restored was dropped: %v", err)
		}
	})
	t.Run("the mark of an absent path is forgotten and a later file moves", func(t *testing.T) {
		app := plaintextFallbackApp(t, nil)
		path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
		if _, err := app.markClaudePlaintextRestored(path); err != nil {
			t.Fatal(err)
		}
		// No file and no renamed file: nothing is due, and the mark still goes.
		launchClaudeOverPlaintext(t, app, keychainUsable, 0)
		if st, err := app.loadState(); err != nil || claudePlaintextRestored(st, path) {
			t.Fatalf("the mark of an absent path stayed: %v", err)
		}
		writeFile(t, path, datedClaudeCredential("zeta-uuid", "org-1", app.Now().Add(-time.Hour)))
		run := launchClaudeOverPlaintext(t, app, keychainUsable, 0)
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) || !strings.Contains(run.stderr, "moved the plaintext Claude credential at") {
			t.Fatalf("a file Claude wrote after the mark went was not moved: %v, stderr %q", err, run.stderr)
		}
	})
	app := plaintextFallbackApp(t, nil)
	content := datedClaudeCredential("zeta-uuid", "org-1", app.Now().Add(-time.Hour))
	path, record := claudePlaintextRecord(t, app, "", content)
	matching := path + claudePlaintextAside + record.ID
	writeFile(t, matching, content)
	unknown := path + claudePlaintextAside + strings.Repeat("0", 32)
	writeFile(t, unknown, content)
	if _, err := app.markClaudePlaintextRestored(path); err != nil {
		t.Fatal(err)
	}
	run := launchClaudeOverPlaintext(t, app, keychainUsable, 0)
	if _, err := os.Lstat(matching); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the matching renamed file stayed: %v", err)
	}
	if _, err := os.Lstat(unknown); err != nil || !strings.Contains(run.stderr, "kae was moving is still at") {
		t.Fatalf("the unmatched renamed file: %v, stderr %q", err, run.stderr)
	}
	assertPlaintextOutputRedacted(t, app, run.stderr)
	st, err := app.loadState()
	if err != nil || len(st.ClaudePlaintextRestored) != 0 {
		t.Fatalf("the mark of an absent path stayed: %+v %v", st.ClaudePlaintextRestored, err)
	}
}

// countingGetBackend counts the payload reads of the attribution.
type countingGetBackend struct {
	secret.Backend
	gets *int
}

func (b countingGetBackend) Get(ctx context.Context, ref string) ([]byte, bool, error) {
	*b.gets++
	return b.Backend.Get(ctx, ref)
}

// A file a launch left in place after looking up the item and the accounts is
// not looked up again while it is the same file and the decision is recent;
// each launch still repeats the decision's warning.
func TestClaudePlaintextKeptDecisionIsRemembered(t *testing.T) {
	const kept = "holds a login of main newer than kae's snapshot"
	for _, tc := range []struct {
		name        string
		itemCode    int
		change      func(t *testing.T, app *App, path string)
		wantLookup  bool
		wantWarning string
	}{
		{name: "a newer login, unchanged", wantWarning: kept},
		{name: "no Keychain item, unchanged", itemCode: 44},
		{name: "a newer login, rewritten", wantLookup: true, wantWarning: kept, change: func(t *testing.T, app *App, path string) {
			if err := os.Chtimes(path, app.Now().Add(-time.Minute), app.Now().Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a newer login, an hour later", wantLookup: true, wantWarning: kept, change: func(t *testing.T, app *App, _ string) {
			later := app.Now().Add(claudePlaintextKeptRecheck)
			app.Now = func() time.Time { return later }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, nil)
			path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			writeFile(t, path, datedClaudeCredential("main-uuid", "org-1", app.Now().Add(-time.Hour)))
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			var gets int
			app.backendForTest = countingGetBackend{Backend: be, gets: &gets}
			if first := launchClaudeOverPlaintext(t, app, keychainUsable, tc.itemCode); len(first.security.calls) == 0 {
				t.Fatalf("the first launch did not look up the item: %q", first.stderr)
			}
			if tc.change != nil {
				tc.change(t, app, path)
			}
			gets = 0
			again := launchClaudeOverPlaintext(t, app, keychainUsable, tc.itemCode)
			if looked := len(again.security.calls) > 0 || gets > 0; looked != tc.wantLookup {
				t.Fatalf("looked up again = %v (calls %q, %d reads), want %v", looked, again.security.calls, gets, tc.wantLookup)
			}
			if tc.wantWarning == "" && again.stderr != "" || tc.wantWarning != "" && strings.Count(again.stderr, tc.wantWarning) != 1 {
				t.Fatalf("stderr %q, want %q", again.stderr, tc.wantWarning)
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("the kept file moved: %v", err)
			}
		})
	}
}
