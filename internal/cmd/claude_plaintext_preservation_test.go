package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// recordingSecurity answers every subprocess with its Fake's reply and keeps
// each argv, so a test can assert what was never asked.
type recordingSecurity struct {
	runnertest.Fake
	calls [][]string
}

func (r *recordingSecurity) Run(ctx context.Context, name string, args ...string) (string, string, int) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.Fake.Run(ctx, name, args...)
}

func (r *recordingSecurity) RunInput(ctx context.Context, stdin, name string, args ...string) (string, string, int) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.Fake.RunInput(ctx, stdin, name, args...)
}

// assertNoClaudeItemWrite fails when kae asked security to write any item of
// Claude's own service (docs/CREDENTIAL-RULES.md § Moving Claude's plaintext
// fallback into preservation).
func assertNoClaudeItemWrite(t *testing.T, r *recordingSecurity) {
	t.Helper()
	for _, call := range r.calls {
		if slices.Contains(call, "add-generic-password") && strings.HasPrefix(valueAfter(call, "-s"), "Claude Code-credentials") {
			t.Errorf("kae wrote Claude's Keychain item: %q", call)
		}
	}
}

// claudePlaintextRecord saves content as the record a launch would make for the
// plaintext credential of store ("" is the real home's ~/.claude).
func claudePlaintextRecord(t *testing.T, app *App, store, content string) (string, preservation.Record) {
	t.Helper()
	path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	if store != "" {
		path = filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, store), ".credentials.json")
	}
	origin, _, err := app.claudePlaintextOrigin(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := app.preservationStore(testBackend(t, app)).Save(context.Background(), origin, []byte(content), "")
	if err != nil {
		t.Fatal(err)
	}
	return path, saved.Record
}

// Restore puts a moved plaintext Claude credential back byte for byte, 0600,
// keeps what was at the path first, marks the path, and never writes Claude's
// item; it refuses a path that is no longer one kae keeps in the Keychain alone.
// The record itself is metadata an older kae accepts.
func TestClaudePlaintextRestore(t *testing.T) {
	const displaced = "displaced bytes"
	for _, tc := range []struct {
		name, store, existing string
		symlink, unregister   bool
		dryRun, busy          bool
		stateBusy, readOnly   bool
		wantExit              int
	}{
		{name: "real home round trip"},
		{name: "account store round trip", store: "side"},
		{name: "a file at the path is preserved first", existing: displaced},
		{name: "dry-run writes nothing", dryRun: true},
		{name: "a symlink at the path refuses", symlink: true, wantExit: constants.ExitUnsafeRefused},
		{name: "an account no longer registered refuses", store: "side", unregister: true, wantExit: constants.ExitUnsafeRefused},
		{name: "a move or restore in progress", busy: true, wantExit: constants.ExitLockBusy},
		{name: "state in use elsewhere", stateBusy: true, wantExit: constants.ExitLockBusy},
		{name: "a failed write leaves no mark", readOnly: true, wantExit: constants.ExitSecretStore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, nil)
			content := plaintextClaudeCredential("zeta-uuid", "org-1")
			path, record := claudePlaintextRecord(t, app, tc.store, content)
			if records, issues := preservation.Inspect(app.Paths.PreservationsDir()); len(issues) != 0 || len(records) != 1 ||
				records[0].Origin.Mode != constants.PreservationModeClaudePlaintext {
				t.Fatalf("an older kae's strict metadata read: %+v %+v", records, issues)
			}
			removeIfPresent(t, path)
			if tc.existing != "" {
				writeFile(t, path, tc.existing)
			}
			if tc.symlink {
				target := filepath.Join(app.Env.Home, "elsewhere")
				writeFile(t, target, "other")
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unregister {
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolClaude, tc.store)); err != nil {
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
			if tc.stateBusy {
				held, err := lock.Acquire(app.Paths.LocksDir(), lockNameState)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
			}
			if tc.readOnly {
				dir := filepath.Dir(path)
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			}
			security := &recordingSecurity{Fake: runnertest.Fake{Code: 1}}
			var code int
			var out string
			runner.With(security, func() {
				code, out = captureStdout(t, func() int {
					return runPreservation(context.Background(), app, commonOpts{Format: formatJSON, DryRun: tc.dryRun}, "restore", record.ID)
				})
			})
			mustExit(t, tc.wantExit, code, out)
			assertNoClaudeItemWrite(t, security)
			if strings.Contains(out, plaintextAccessCanary) || strings.Contains(out, plaintextRefreshCanary) {
				t.Fatalf("restore output carries the credential: %s", out)
			}
			st, err := app.loadState()
			if err != nil {
				t.Fatal(err)
			}
			marked := claudePlaintextRestored(st, path)
			restored := tc.wantExit == constants.ExitOK && !tc.dryRun
			if marked != restored {
				t.Fatalf("restored mark = %v, want %v", marked, restored)
			}
			info, statErr := os.Lstat(path)
			switch {
			case restored:
				if statErr != nil || info.Mode().Perm() != 0o600 || readFile(t, path) != content {
					t.Fatalf("restored file: %v, mode %v", statErr, info)
				}
			case tc.symlink:
				if statErr != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("the symlink was replaced: %v %v", statErr, info)
				}
			case tc.existing == "" && statErr == nil:
				t.Fatalf("a refused or dry-run restore wrote %s", path)
			}
			records, err := app.preservationStore(testBackend(t, app)).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			wantRecords := 1
			if tc.existing != "" && restored {
				wantRecords = 2
			}
			if len(records) != wantRecords {
				t.Fatalf("%d records, want %d", len(records), wantRecords)
			}
		})
	}
}
