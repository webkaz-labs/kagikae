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
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// A quota watch that opts in makes a launch's move at its scheduled tick, after
// its own Keychain check and only when a file is due, reports each decision in
// claude_plaintext_moves and lists no moved file in the same snapshot
// (docs/CLI.md § Watch plaintext moves).
func TestQuotaWatchMovesAnUnusedPlaintextCredential(t *testing.T) {
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	expired := now.Add(-time.Hour)
	for _, tc := range []struct {
		name, content string
		optOut        bool
		answer        error
		wantChecks    int
		want          []claudePlaintextMove // path and preservation_id are checked apart
	}{
		{
			name: "moved", content: datedClaudeCredential("zeta-uuid", "org-1", expired), wantChecks: 1,
			want: []claudePlaintextMove{{Outcome: constants.ClaudePlaintextMoveMoved}},
		},
		{
			name: "a newer login stays", content: datedClaudeCredential("main-uuid", "org-1", expired), wantChecks: 1,
			want: []claudePlaintextMove{{Outcome: constants.ClaudePlaintextMoveKeptNewer, Accounts: []string{"main"}}},
		},
		{name: "not opted in", content: datedClaudeCredential("zeta-uuid", "org-1", expired), optOut: true},
		{name: "still in use", content: datedClaudeCredential("zeta-uuid", "org-1", now.Add(time.Hour))},
		{name: "a session without Keychain access", content: datedClaudeCredential("zeta-uuid", "org-1", expired), answer: errKeychainExit36, wantChecks: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"SECURITYSESSIONID": "1a2b"}
			if !tc.optOut {
				env[constants.QuotaClaudePlaintextMoveEnv] = "1"
			}
			app := plaintextFallbackApp(t, env)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("no provider in this test")
			})}
			path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			writeFile(t, path, tc.content)
			checks := stubLoginKeychain(t, tc.answer)
			security := &recordingSecurity{Fake: runnertest.Fake{}}
			var code int
			var raw string
			runner.With(security, func() {
				ticks := make(chan time.Time)
				close(ticks)
				code, raw = captureStdout(t, func() int {
					return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
				})
			})
			assertNoClaudeItemWrite(t, security)
			// The JSON names absolute paths by contract; nothing read from a file.
			for _, secretValue := range []string{plaintextAccessCanary, plaintextRefreshCanary, "main-uuid", "zeta-uuid", "org-1"} {
				if strings.Contains(raw, secretValue) {
					t.Errorf("output carries %q", secretValue)
				}
			}
			lines := strings.Split(strings.TrimSpace(raw), "\n")
			var snapshot struct {
				Phase     string                `json:"phase"`
				Moves     []claudePlaintextMove `json:"claude_plaintext_moves"`
				Plaintext []string              `json:"claude_plaintext_fallback"`
			}
			if code != constants.ExitOK || json.Unmarshal([]byte(lines[len(lines)-1]), &snapshot) != nil || snapshot.Phase != constants.QuotaPhaseComplete {
				t.Fatalf("exit %d, output %s", code, raw)
			}
			if *checks != tc.wantChecks {
				t.Errorf("the watch checked the Keychain %d times, want %d", *checks, tc.wantChecks)
			}
			records := plaintextRecords(t, app)
			moved := len(tc.want) == 1 && tc.want[0].Outcome == constants.ClaudePlaintextMoveMoved
			_, statErr := os.Lstat(path)
			if gone := errors.Is(statErr, os.ErrNotExist); gone != moved || moved != (len(records) == 1) {
				t.Fatalf("file removed = %v, records %+v, want moved %v", gone, records, moved)
			}
			if listed := slices.Contains(snapshot.Plaintext, path); listed == moved {
				t.Errorf("claude_plaintext_fallback %q after the move", snapshot.Plaintext)
			}
			if len(snapshot.Moves) != len(tc.want) {
				t.Fatalf("claude_plaintext_moves %+v, want %+v", snapshot.Moves, tc.want)
			}
			for i, got := range snapshot.Moves {
				want := tc.want[i]
				wantID := ""
				if moved {
					wantID = records[0].ID
				}
				if got.Path != path || got.Outcome != want.Outcome || got.PreservationID != wantID || !slices.Equal(got.Accounts, want.Accounts) {
					t.Errorf("entry %+v, want %+v with path %q and record %q", got, want, path, wantID)
				}
			}
			// Each line but the last is a baseline, which never carries a move.
			for _, line := range lines[:len(lines)-1] {
				if strings.Contains(line, "claude_plaintext_moves") {
					t.Errorf("a baseline carries a move: %s", line)
				}
			}
		})
	}
}

// The launch's move runs only once its own check found the Keychain usable,
// so it passes a check that always answers yes.
func TestClaudePlaintextMoveSkipsTheCheckWithoutADueFile(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	asked := 0
	if got := app.moveClaudePlaintextFallbacks(context.Background(), func(context.Context) bool { asked++; return true }); len(got) != 0 || asked != 0 {
		t.Fatalf("results %+v after %d checks with no file", got, asked)
	}
}
