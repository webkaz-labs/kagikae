package secret

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func lookPathFound(string) (string, error)   { return "/usr/bin/x", nil }
func lookPathMissing(string) (string, error) { return "", errors.New("not found") }

func TestResolve(t *testing.T) {
	cases := []struct {
		configured, goos string
		lookPath         func(string) (string, error)
		wantName         string
		wantErr          bool
	}{
		{"auto", "darwin", lookPathMissing, BackendKeychain, false},
		{"auto", "linux", lookPathFound, BackendLibsecret, false},
		{"auto", "linux", lookPathMissing, "", true},
		{"keychain", "darwin", lookPathMissing, BackendKeychain, false},
		{"keychain", "linux", lookPathMissing, "", true},
		{"libsecret", "linux", lookPathFound, BackendLibsecret, false},
		{"libsecret", "linux", lookPathMissing, "", true},
		{"file", "linux", lookPathMissing, BackendFile, false},
		{"bogus", "linux", lookPathFound, "", true},
	}
	for _, tc := range cases {
		b, err := Resolve(tc.configured, tc.goos, Stores{Dir: t.TempDir(), LookPath: tc.lookPath, Run: answer(proc.Result{})})
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s/%s: expected error", tc.configured, tc.goos)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.configured, tc.goos, err)
		}
		if b.Name() != tc.wantName {
			t.Fatalf("%s/%s: got backend %s", tc.configured, tc.goos, b.Name())
		}
	}
}

func TestResolveUnavailableIsTyped(t *testing.T) {
	_, err := Resolve("auto", "linux", Stores{Dir: t.TempDir(), LookPath: lookPathMissing})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

// An OS backend is refused at Resolve without a runner, rather than failing at
// its first call; the file backend needs none.
func TestResolveRefusesAnOSStoreWithoutARunner(t *testing.T) {
	for _, tc := range []struct{ configured, goos string }{
		{BackendKeychain, "darwin"}, {BackendAuto, "darwin"}, {BackendLibsecret, "linux"}, {BackendAuto, "linux"},
	} {
		if _, err := Resolve(tc.configured, tc.goos, Stores{LookPath: lookPathFound}); !errors.Is(err, ErrNoRunner) {
			t.Errorf("%s/%s without a runner: %v, want ErrNoRunner", tc.configured, tc.goos, err)
		}
	}
	if _, err := Resolve(BackendFile, "linux", Stores{Dir: t.TempDir()}); err != nil {
		t.Errorf("file backend without a runner: %v", err)
	}
}

func TestFileBackendRoundTrip(t *testing.T) {
	b := fileBackend{dir: t.TempDir()}
	ctx := context.Background()
	if _, found, err := b.Get(ctx, "claude/main/oauth"); err != nil || found {
		t.Fatalf("expected absent: found=%v err=%v", found, err)
	}
	payload := []byte(`{"token":"s3cret"}`)
	if err := b.Set(ctx, "claude/main/oauth", payload); err != nil {
		t.Fatal(err)
	}
	got, found, err := b.Get(ctx, "claude/main/oauth")
	if err != nil || !found || string(got) != string(payload) {
		t.Fatalf("round trip failed: %s %v %v", got, found, err)
	}
	path := filepath.Join(b.dir, "claude", "main", "oauth.secret")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode: %v", info.Mode())
	}
	raw, _ := os.ReadFile(path)
	if string(raw) == string(payload) {
		t.Fatal("payload stored without encoding")
	}
	if err := b.Delete(ctx, "claude/main/oauth"); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(ctx, "claude/main/oauth"); err != nil {
		t.Fatal("double delete should be safe:", err)
	}
}

func TestValidateKey(t *testing.T) {
	for _, bad := range []string{"", "/abs", "a//b", "a/../b", "x/.."} {
		if err := validateKey(bad); err == nil {
			t.Fatalf("expected invalid: %q", bad)
		}
	}
	if err := validateKey("backup/20260611T000000Z/claude/oauth"); err != nil {
		t.Fatal(err)
	}
}

// call is a runner whose one expected call is the named program in
// runner.SystemDir with args, given stdin and answered by reply.
func call(t *testing.T, name, stdin string, reply runnertest.Reply, args ...string) proc.Runner {
	t.Helper()
	return runnertest.Proc(runnertest.NewExpect(t, runnertest.Call{
		Name: name, Args: args, Dir: runner.SystemDir, Stdin: stdin, Reply: reply,
	}))
}

func security(t *testing.T, reply runnertest.Reply, args ...string) keychainBackend {
	t.Helper()
	return keychainBackend{run: call(t, "security", "", reply, args...)}
}

func secretTool(t *testing.T, stdin string, reply runnertest.Reply, args ...string) libsecretBackend {
	t.Helper()
	return libsecretBackend{run: call(t, "secret-tool", stdin, reply, args...)}
}

const testKey = "claude/main/oauth"

var (
	findArgs   = []string{"find-generic-password", "-s", Service, "-a", testKey, "-w"}
	deleteArgs = []string{"delete-generic-password", "-s", Service, "-a", testKey}
	lookupArgs = []string{"lookup", "service", Service, "key", testKey}
)

func TestKeychainBackend(t *testing.T) {
	ctx := context.Background()
	payload := []byte(`{"v":1}`)
	encoded := base64.StdEncoding.EncodeToString(payload)

	got, found, err := security(t, runnertest.Reply{Stdout: encoded + "\n"}, findArgs...).Get(ctx, testKey)
	if err != nil || !found || string(got) != string(payload) {
		t.Fatalf("get: %s %v %v", got, found, err)
	}

	_, found, err = security(t, runnertest.Reply{Stderr: "security: ... could not be found ...", Code: 44}, findArgs...).Get(ctx, testKey)
	if err != nil || found {
		t.Fatalf("expected not found: %v %v", found, err)
	}

	// The payload is base64 in argv: security takes no password on stdin.
	set := security(t, runnertest.Reply{}, "add-generic-password", "-U", "-s", Service, "-a", testKey, "-w", encoded)
	if err := set.Set(ctx, testKey, payload); err != nil {
		t.Fatal(err)
	}

	if err := security(t, runnertest.Reply{Stderr: "could not be found", Code: 44}, deleteArgs...).Delete(ctx, testKey); err != nil {
		t.Fatal("delete of missing entry should be safe:", err)
	}
}

func TestLibsecretBackend(t *testing.T) {
	ctx := context.Background()
	payload := []byte(`{"v":1}`)
	encoded := base64.StdEncoding.EncodeToString(payload)

	got, found, err := secretTool(t, "", runnertest.Reply{Stdout: encoded}, lookupArgs...).Get(ctx, testKey)
	if err != nil || !found || string(got) != string(payload) {
		t.Fatalf("get: %s %v %v", got, found, err)
	}

	// exit 1 with empty stderr means not found
	_, found, err = secretTool(t, "", runnertest.Reply{Code: 1}, lookupArgs...).Get(ctx, testKey)
	if err != nil || found {
		t.Fatalf("expected not found: %v %v", found, err)
	}

	// exit 1 with stderr means error
	failing := runnertest.Reply{Code: 1, Stderr: "cannot connect to secret service"}
	if _, _, err := secretTool(t, "", failing, lookupArgs...).Get(ctx, testKey); err == nil {
		t.Fatal("expected error")
	}

	// The payload goes via stdin, never argv.
	store := secretTool(t, encoded, runnertest.Reply{}, "store", "--label", Service+"/"+testKey, "service", Service, "key", testKey)
	if err := store.Set(ctx, testKey, payload); err != nil {
		t.Fatal(err)
	}
}
