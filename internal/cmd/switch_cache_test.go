package cmd

import (
	"context"
	"sync"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// countingBackend wraps a real backend and counts Get calls per key, so a test
// can assert how many times a single switch reads a given snapshot from kae's
// own secret store (the backend seam).
type countingBackend struct {
	secret.Backend
	mu   sync.Mutex
	gets map[string]int
}

func (c *countingBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	c.mu.Lock()
	c.gets[key]++
	c.mu.Unlock()
	return c.Backend.Get(ctx, key)
}

func (c *countingBackend) reset() {
	c.mu.Lock()
	c.gets = map[string]int{}
	c.mu.Unlock()
}

// Acceptance: a single kae use reads each target snapshot payload from the
// secret backend once before its locks and once under them (the stale-warning read
// and the applySnapshot read share the context-scoped secret.WithReadCache). codex makes both reads: a claude
// switch applies no snapshot (docs/CLI.md § kae use Semantics).
func TestSwitchReadsTargetSnapshotOncePerPhase(t *testing.T) {
	app := testApp(t, nil)
	fileBE, err := secret.Resolve(secret.BackendFile, app.Env.GOOS, secret.Stores{Dir: app.Paths.SecretsDir()})
	if err != nil {
		t.Fatal(err)
	}
	counter := &countingBackend{Backend: fileBE, gets: map[string]int{}}
	app.backendForTest = counter
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	captureCodexAuth(t, app, "main", `{"tokens":{"access_token":"codex-main"}}`)
	captureCodexAuth(t, app, "side", `{"tokens":{"access_token":"codex-side"}}`)
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "main") }); code != constants.ExitOK {
		t.Fatalf("switch to main: %s", out)
	}

	target := account.SecretRef(constants.ToolCodex, "side", credentialArtifactName(constants.ToolCodex))
	counter.reset()
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "side") }); code != constants.ExitOK {
		t.Fatalf("switch to side: %s", out)
	}
	if got := counter.gets[target]; got != 2 {
		t.Fatalf("expected 2 backend reads of the target snapshot %s, got %d", target, got)
	}
}
