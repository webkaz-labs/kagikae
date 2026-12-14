package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// The ways TestQuotaWatchMovesAnUnusedPlaintextCredential runs a watch.
const (
	plaintextWatchOverview     = iota // the overview stream the menu-bar app reads
	plaintextWatchRefresh             // the same, with one stdin gaps refresh after the first tick
	plaintextWatchHuman               // human output
	plaintextWatchNoLocalUsage        // JSON without --include-local-usage
)

// A quota watch that opts in makes a launch's move at its scheduled tick, after
// its own uncached Keychain check and only when a file or a renamed leftover is
// there, reports each decision in claude_plaintext_moves and lists no moved file
// in the same snapshot (docs/CLI.md § Watch plaintext moves).
func TestQuotaWatchMovesAnUnusedPlaintextCredential(t *testing.T) {
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	expired := now.Add(-time.Hour)
	unused := datedClaudeCredential("zeta-uuid", "org-1", expired)
	const leftoverID = "0c876c55deb23caf7e19c2d1fc886a1c"
	for _, tc := range []struct {
		name, content string // content "" writes no file at the path
		leftover      bool   // a renamed file no record matches
		mode          int
		optOut        bool
		answers       []error // the Keychain checks in order; the last repeats
		cachedUsable  bool    // the remembered answer of the last check is yes
		historyFails  bool    // the tick cannot write quota history after it collected
		wantChecks    int
		want          []claudePlaintextMove // Path "" is the file's path; preservation_id is checked apart
	}{
		{
			name: "moved", content: unused, wantChecks: 1,
			want: []claudePlaintextMove{{Outcome: constants.ClaudePlaintextMoveMoved}},
		},
		{
			name: "a newer login stays", content: datedClaudeCredential("main-uuid", "org-1", expired), wantChecks: 1,
			want: []claudePlaintextMove{{Outcome: constants.ClaudePlaintextMoveKeptNewer, Accounts: []string{"main"}}},
		},
		{
			name: "a leftover", leftover: true, wantChecks: 1,
			want: []claudePlaintextMove{{Outcome: constants.ClaudePlaintextMoveLeftoverKept, Path: "aside"}},
		},
		{name: "a leftover without Keychain access", leftover: true, answers: []error{errKeychainExit36}, wantChecks: 1},
		{name: "not opted in", content: unused, optOut: true},
		{name: "still in use", content: datedClaudeCredential("zeta-uuid", "org-1", now.Add(time.Hour))},
		{name: "a session without Keychain access", content: unused, answers: []error{errKeychainExit36}, wantChecks: 1},
		{name: "a failed check after a cached yes", content: unused, answers: []error{errors.New("timed out")}, cachedUsable: true, wantChecks: 1},
		// The first tick finds no usable Keychain; a refresh would find one.
		{name: "a stdin refresh", content: unused, mode: plaintextWatchRefresh, answers: []error{errKeychainExit36, nil}, wantChecks: 1},
		{name: "human output", content: unused, mode: plaintextWatchHuman},
		{name: "a tick whose quota history cannot be written", content: unused, historyFails: true},
		{name: "without local usage", content: unused, mode: plaintextWatchNoLocalUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"SECURITYSESSIONID": "1a2b"}
			if !tc.optOut {
				env[constants.QuotaClaudePlaintextMoveEnv] = "1"
			}
			if tc.mode == plaintextWatchRefresh {
				env[constants.QuotaRefreshGapsEnv] = "1"
			}
			app := plaintextFallbackApp(t, env)
			historyDir := filepath.Dir(app.quotaHistoryFile())
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tc.historyFails {
					// The watch read its history before collecting; a symlinked
					// directory now refuses the write.
					if err := os.RemoveAll(historyDir); err != nil || os.Symlink(t.TempDir(), historyDir) != nil {
						t.Error("cannot make the quota history unwritable")
					}
				}
				return nil, errors.New("no provider in this test")
			})}
			path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			if tc.content != "" {
				writeFile(t, path, tc.content)
			}
			aside := path + claudePlaintextAside + leftoverID
			if tc.leftover {
				writeFile(t, aside, unused)
			}
			if tc.cachedUsable {
				storeClaudeKeychainAccess(app.Paths, app.Env, claudeKeychainUsable, app.Now())
			}
			checks := 0
			savedAnswer := loginKeychainAnswer
			t.Cleanup(func() { loginKeychainAnswer = savedAnswer })
			loginKeychainAnswer = func(context.Context) proc.Result {
				answer := error(nil)
				if len(tc.answers) != 0 {
					answer = tc.answers[min(checks, len(tc.answers)-1)]
				}
				checks++
				switch {
				case answer == nil:
					return proc.Result{}
				case errors.Is(answer, keychain.ErrInteractionNotAllowed):
					return proc.Result{Code: 36}
				}
				return proc.Result{Code: 51}
			}
			opts, flags := commonOpts{Format: formatJSON}, quotaFlags{includeLocalUsage: true}
			ticks := make(chan time.Time)
			var refresh *quotaRefreshInput
			switch tc.mode {
			case plaintextWatchRefresh:
				ready := make(chan struct{}, 1)
				ready <- struct{}{}
				close(ready)
				refresh = &quotaRefreshInput{ready: ready}
			case plaintextWatchHuman:
				opts.Format = formatText
			case plaintextWatchNoLocalUsage:
				flags = quotaFlags{}
			}
			if refresh == nil {
				close(ticks)
			}
			security := &recordingSecurity{Fake: runnertest.Fake{}}
			var code int
			var raw string
			runner.With(security, func() {
				code, raw = captureStdout(t, func() int {
					return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, flags, refresh)
				})
			})
			assertNoClaudeItemWrite(t, security)
			// The JSON names absolute paths by contract; nothing read from a file.
			for _, secretValue := range []string{plaintextAccessCanary, plaintextRefreshCanary, "main-uuid", "zeta-uuid", "org-1"} {
				if strings.Contains(raw, secretValue) {
					t.Errorf("output carries %q", secretValue)
				}
			}
			if (code != constants.ExitOK) != tc.historyFails {
				t.Fatalf("exit %d, output %s", code, raw)
			}
			if checks != tc.wantChecks {
				t.Errorf("the watch checked the Keychain %d times, want %d", checks, tc.wantChecks)
			}
			records := plaintextRecords(t, app)
			moved := len(tc.want) == 1 && tc.want[0].Outcome == constants.ClaudePlaintextMoveMoved
			if tc.content != "" {
				_, statErr := os.Lstat(path)
				if gone := errors.Is(statErr, os.ErrNotExist); gone != moved || moved != (len(records) == 1) {
					t.Fatalf("file removed = %v, records %+v, want moved %v", gone, records, moved)
				}
			}
			if tc.leftover {
				if _, err := os.Lstat(aside); err != nil {
					t.Fatalf("a leftover no record matches was removed: %v", err)
				}
			}
			lines := strings.Split(strings.TrimSpace(raw), "\n")
			if tc.historyFails {
				if strings.Contains(raw, "claude_plaintext_moves") {
					t.Fatalf("a failed tick reported a move: %s", raw)
				}
				return
			}
			if opts.Format != formatJSON {
				if strings.Contains(raw, "claude_plaintext_moves") || len(tc.want) != 0 {
					t.Fatalf("human output carries moves: %s", raw)
				}
				return
			}
			var snapshot struct {
				Phase     string                `json:"phase"`
				Moves     []claudePlaintextMove `json:"claude_plaintext_moves"`
				Plaintext []string              `json:"claude_plaintext_fallback"`
			}
			// The scheduled tick's complete snapshot; a refresh prints after it.
			complete := len(lines) - 1
			if tc.mode == plaintextWatchRefresh {
				complete--
			}
			if json.Unmarshal([]byte(lines[complete]), &snapshot) != nil || flags.includeLocalUsage && constants.QuotaPhase(snapshot.Phase) != constants.QuotaPhaseComplete {
				t.Fatalf("output %s", raw)
			}
			if tc.content != "" {
				if listed := slices.Contains(snapshot.Plaintext, path); listed == moved {
					t.Errorf("claude_plaintext_fallback %q after the move", snapshot.Plaintext)
				}
			}
			if len(snapshot.Moves) != len(tc.want) {
				t.Fatalf("claude_plaintext_moves %+v, want %+v", snapshot.Moves, tc.want)
			}
			for i, got := range snapshot.Moves {
				want := tc.want[i]
				wantPath, wantID := path, ""
				if want.Path == "aside" {
					wantPath = aside
				}
				if moved {
					wantID = records[0].ID
				}
				if got.Path != wantPath || got.Outcome != want.Outcome || got.PreservationID != wantID || !slices.Equal(got.Accounts, want.Accounts) {
					t.Errorf("entry %+v, want %+v with path %q and record %q", got, want, wantPath, wantID)
				}
			}
			// Only the scheduled tick's complete snapshot carries a move.
			for i, line := range lines {
				if i != complete && strings.Contains(line, "claude_plaintext_moves") {
					t.Errorf("another line carries a move: %s", line)
				}
			}
		})
	}
}
