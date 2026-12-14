package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// security is the call Expect expects: the program, the arguments and the
// directory every security call runs in.
func security(reply runnertest.Reply, args ...string) runnertest.Call {
	return runnertest.Call{Name: "security", Args: args, Dir: runner.SystemDir, Reply: reply}
}

// expectKeychain is a Keychain over an Expect that answers calls in order and
// fails the test on any other call.
func expectKeychain(t *testing.T, calls ...runnertest.Call) Keychain {
	t.Helper()
	return Keychain{Run: runnertest.Proc(runnertest.NewExpect(t, calls...))}
}

// fixedProc answers every request with res and records the requests, for a test
// that asks one question of many calls.
type fixedProc struct {
	res  proc.Result
	reqs []proc.Request
}

func (f *fixedProc) Run(_ context.Context, req proc.Request) proc.Result {
	f.reqs = append(f.reqs, req)
	return f.res
}

func TestReadItemPlain(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{Stdout: `{"claudeAiOauth":{"a":1}}` + "\n"},
		"find-generic-password", "-s", "Claude Code-credentials", "-w"))
	payload, found, err := kc.ReadItem(context.Background(), "Claude Code-credentials")
	if err != nil || !found || string(payload) != `{"claudeAiOauth":{"a":1}}` {
		t.Fatalf("unexpected: %s %v %v", payload, found, err)
	}
}

func TestReadItemHexEncoded(t *testing.T) {
	payload := `{"claudeAiOauth":{"name":"日本語"}}`
	kc := expectKeychain(t, security(runnertest.Reply{Stdout: hex.EncodeToString([]byte(payload)) + "\n"},
		"find-generic-password", "-s", "svc", "-w"))
	got, found, err := kc.ReadItem(context.Background(), "svc")
	if err != nil || !found || string(got) != payload {
		t.Fatalf("hex decode failed: %s %v %v", got, found, err)
	}
}

func TestReadItemNotFound(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{Stderr: "security: ... could not be found ...", Code: 44},
		"find-generic-password", "-s", "svc", "-w"))
	_, found, err := kc.ReadItem(context.Background(), "svc")
	if err != nil || found {
		t.Fatalf("expected not found: %v %v", found, err)
	}
}

func TestItemAccountParsesAcct(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{Stdout: "keychain: \"login\"\nattributes:\n    \"acct\"<blob>=\"alice\"\n"},
		"find-generic-password", "-s", "svc"))
	acct, found, err := kc.ItemAccount(context.Background(), "svc")
	if err != nil || !found || acct != "alice" {
		t.Fatalf("unexpected: %q %v %v", acct, found, err)
	}
}

// ReadItemForAccount / DeleteItemForAccount scope the security call to a single
// account of a shared service (agy's gemini/antigravity) by passing -a, so a
// sibling item under a different account is never read or removed. The service-only
// ReadItem above passes no -a, so the single-item drivers (claude/cursor/codex)
// keep their account-agnostic match.
func TestReadItemForAccountScopesByAccount(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{Stdout: "opaque-token\n"},
		"find-generic-password", "-s", "gemini", "-a", "antigravity", "-w"))
	payload, found, err := kc.ReadItemForAccount(context.Background(), "gemini", "antigravity")
	if err != nil || !found || string(payload) != "opaque-token" {
		t.Fatalf("unexpected: %s %v %v", payload, found, err)
	}
}

func TestDeleteItemForAccountScopesByAccount(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{},
		"delete-generic-password", "-s", "gemini", "-a", "antigravity"))
	if err := kc.DeleteItemForAccount(context.Background(), "gemini", "antigravity"); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteItemServiceOnlyOmitsAccount(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{Stderr: "could not be found", Code: 44},
		"delete-generic-password", "-s", "svc"))
	if err := kc.DeleteItem(context.Background(), "svc"); err != nil {
		t.Fatalf("a missing item is not an error: %v", err)
	}
}

func TestItemExistsReadsAttributesOnly(t *testing.T) {
	ctx := context.Background()
	kc := expectKeychain(t,
		security(runnertest.Reply{}, "find-generic-password", "-s", "svc"),
		security(runnertest.Reply{Stderr: "could not be found", Code: 44}, "find-generic-password", "-s", "svc", "-a", "main"),
	)
	if found, err := kc.ItemExists(ctx, "svc"); err != nil || !found {
		t.Fatalf("ItemExists = %v, %v", found, err)
	}
	if found, err := kc.ItemExistsForAccount(ctx, "svc", "main"); err != nil || found {
		t.Fatalf("ItemExistsForAccount = %v, %v", found, err)
	}
}

func TestWriteItemArgv(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{},
		"add-generic-password", "-U", "-s", "svc", "-a", "main", "-w", "{}"))
	if err := kc.WriteItem(context.Background(), "svc", "main", []byte("{}")); err != nil {
		t.Fatal(err)
	}
}

// A Keychain without a runner refuses every call with ErrNoRunner and never
// reaches a default runner, even where the read cache could have answered.
func TestKeychainWithoutRunnerRefuses(t *testing.T) {
	var kc Keychain
	plain := context.Background()
	cached := WithReadCache(plain)
	// Fill the cache through a Keychain that has a runner, so a zero Keychain
	// could answer from it if it did not check its runner first.
	full := Keychain{Run: &fixedProc{res: proc.Result{Stdout: "{}\n"}}}
	if _, found, err := full.ReadItem(cached, "svc"); err != nil || !found {
		t.Fatalf("filling the cache: %v %v", found, err)
	}
	if _, found, err := full.ReadItemForAccount(cached, "svc", "main"); err != nil || !found {
		t.Fatalf("filling the cache: %v %v", found, err)
	}
	if _, found, err := full.ItemAccount(cached, "svc"); err != nil || !found {
		t.Fatalf("filling the cache: %v %v", found, err)
	}
	calls := map[string]func(ctx context.Context) error{
		"read":               func(ctx context.Context) error { _, _, err := kc.ReadItem(ctx, "svc"); return err },
		"read for account":   func(ctx context.Context) error { _, _, err := kc.ReadItemForAccount(ctx, "svc", "main"); return err },
		"exists":             func(ctx context.Context) error { _, err := kc.ItemExists(ctx, "svc"); return err },
		"exists for account": func(ctx context.Context) error { _, err := kc.ItemExistsForAccount(ctx, "svc", "main"); return err },
		"item account":       func(ctx context.Context) error { _, _, err := kc.ItemAccount(ctx, "svc"); return err },
		"write":              func(ctx context.Context) error { return kc.WriteItem(ctx, "svc", "main", []byte("x")) },
		"delete":             func(ctx context.Context) error { return kc.DeleteItem(ctx, "svc") },
		"delete for account": func(ctx context.Context) error { return kc.DeleteItemForAccount(ctx, "svc", "main") },
		"check interaction":  func(ctx context.Context) error { return kc.CheckInteraction(ctx) },
		"read through security": func(ctx context.Context) error {
			_, _, err := kc.ReadLoginThroughSecurity(ctx, "/login.keychain-db", "svc", "main")
			return err
		},
	}
	for name, call := range calls {
		for label, ctx := range map[string]context.Context{"plain": plain, "cached": cached} {
			if err := call(ctx); !errors.Is(err, ErrNoRunner) {
				t.Errorf("%s (%s): %v, want ErrNoRunner", name, label, err)
			}
		}
	}
}

// A run that gives no exit to read is an error, not a missing item or a success:
// the child did not start, was cut short or was stopped.
func TestSecurityFailureWithoutAnExitIsAnError(t *testing.T) {
	ctx := context.Background()
	startErr := errors.New("start refused")
	for name, res := range map[string]proc.Result{
		"not started": {Code: -1, NotStarted: true, Err: startErr},
		"overflow":    {Stdout: "{}", Overflow: true},
		"pipes cut":   {PipesCut: true},
		"signaled":    {Signaled: true},
	} {
		kc := Keychain{Run: &fixedProc{res: res}}
		if _, found, err := kc.ReadItem(ctx, "svc"); err == nil || found {
			t.Errorf("%s: ReadItem = found %v, err %v", name, found, err)
		}
		if err := kc.DeleteItem(ctx, "svc"); err == nil {
			t.Errorf("%s: DeleteItem succeeded", name)
		}
		if err := kc.CheckInteraction(ctx); err == nil {
			t.Errorf("%s: CheckInteraction answered usable", name)
		}
	}
	_, _, err := Keychain{Run: &fixedProc{res: proc.Result{Code: -1, NotStarted: true, Err: startErr}}}.ReadItem(ctx, "svc")
	if !errors.Is(err, startErr) {
		t.Errorf("the start error is lost: %v", err)
	}
}

func TestDecodeHexPayloadRejectsPlainHexPassword(t *testing.T) {
	// a password that merely looks hexadecimal must stay literal
	if _, ok := decodeHexPayload("deadbeef"); ok {
		t.Fatal("non-JSON hex must not be decoded")
	}
}
