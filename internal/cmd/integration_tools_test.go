package cmd

// Per-tool capture and switch round trips (codex).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// With the keyring store, capture/use round-trip through the single
// `Codex Auth` keychain item. The per-login opaque account is captured verbatim
// and apply deletes the prior item before writing the target's, so exactly one
// item — with the target account's id and payload — remains. The keychainSim
// (a stateful `security` double) keeps the test off the real keychain.
func TestCodexKeyringRoundTrip(t *testing.T) {
	sim := &keychainSim{}
	app := testApp(t, nil)
	useProc(app, sim)
	app.Env.GOOS = "darwin"
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"),
		"cli_auth_credentials_store = \"keyring\"\n")

	// codex logged in as main in this codex home: one keychain item, under the
	// account codex derives from CODEX_HOME. The sim answers any account here so
	// the derivation stays pinned in the codex package's golden test; what this
	// test pins is that capture and apply agree on one item.
	sim.present = true
	sim.payload = `{"tokens":{"access_token":"main-access","refresh_token":"main-refresh"}}`
	captureCode, captureOut := captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "main") })
	if captureCode != constants.ExitOK {
		t.Fatalf("capture main: %s", captureOut)
	}
	// Redaction: the keyring payload is a credential and must never reach
	// stdout or the snapshot metadata (only the opaque account id is stored).
	if strings.Contains(captureOut, "main-access") {
		t.Fatalf("keyring token leaked to capture output: %s", captureOut)
	}
	meta := readFile(t, filepath.Join(app.Paths.AccountDir("codex", "main"), "account.toml"))
	if strings.Contains(meta, "main-access") {
		t.Fatalf("keyring token leaked into account.toml: %s", meta)
	}
	// The account the apply must use is the one the adapter derives for *this*
	// codex home, resolved the same way production resolves it (the derivation
	// itself is pinned in the codex package's golden test).
	derived := codexItemAccount(t, ctx, app)
	if !strings.HasPrefix(derived, "cli|") {
		t.Fatalf("adapter derived no keychain account: %q", derived)
	}
	// A re-login as side rewrote the item's payload. Its account did not change:
	// one codex home has one item, whatever account is logged in.
	sim.payload = `{"tokens":{"access_token":"side-access","refresh_token":"side-refresh"}}`
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "side") }); code != constants.ExitOK {
		t.Fatalf("capture side: %s", out)
	}
	// Switch back to main: upsert this home's item, and nothing else.
	sim.ops = nil // isolate the apply's keychain mutations
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "main") }); code != constants.ExitOK {
		t.Fatalf("switch to main: %s", out)
	}
	if !sim.present {
		t.Fatal("no Codex Auth item after switch")
	}
	// A single add, no delete: `Codex Auth` holds one item per CODEX_HOME, so a
	// delete on this path removed another codex home's login (shipped in v0.12.0).
	if len(sim.ops) != 1 || sim.ops[0] != "add" {
		t.Fatalf("expected a single add on apply, got %v", sim.ops)
	}
	if sim.account != derived {
		t.Fatalf("item account = %q, want the derived %q", sim.account, derived)
	}
	if !strings.Contains(sim.payload, "main-access") || strings.Contains(sim.payload, "side-access") {
		t.Fatalf("item payload not restored to main verbatim: %s", sim.payload)
	}
}

// codexItemAccount returns the account attribute codex's adapter derives for the
// codex home app's environment names — the value an apply must address the
// `Codex Auth` item by.
func codexItemAccount(t *testing.T, ctx context.Context, app *App) string {
	t.Helper()
	adp, err := adapter.ForTool(constants.ToolCodex)
	if err != nil {
		t.Fatal(err)
	}
	specs, err := adp.Artifacts(ctx, app.Env)
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range specs {
		if sp.Kind == constants.KindKeychain {
			return sp.KeychainAccount
		}
	}
	t.Fatal("codex declared no keychain artifact")
	return ""
}

// A `Codex Auth` item belonging to *another* CODEX_HOME is not this home's
// credential: capture must report none rather than storing a stranger's login
// under this home's account. kae used to read the service's first item, so a
// second codex home's credential was capturable — and then written back here.
func TestCodexKeyringForeignHomeItemNotCaptured(t *testing.T) {
	sim := &keychainSim{
		present: true,
		account: "cli|0000000000000000", // some other CODEX_HOME's item
		payload: `{"tokens":{"access_token":"other-home-access"}}`,
	}
	app := testApp(t, nil)
	useProc(app, sim)
	app.Env.GOOS = "darwin"
	ctx := context.Background()
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"),
		"cli_auth_credentials_store = \"keyring\"\n")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, "codex", "main") })
	if code == constants.ExitOK {
		t.Fatalf("expected capture to find no credential for this codex home: %s", out)
	}
	if strings.Contains(out, "other-home-access") {
		t.Fatalf("another home's payload reached the output: %s", out)
	}
}
