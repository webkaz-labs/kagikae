package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// setUser gives the test's process USER=value, or no USER for nil, and forgets
// what an earlier App supplied.
func setUser(t *testing.T, value *string) {
	t.Helper()
	t.Setenv("USER", "") // restores the original after the test
	if value == nil {
		if err := os.Unsetenv("USER"); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Setenv("USER", *value); err != nil {
		t.Fatal(err)
	}
	saved := userSupplied.Swap(false)
	t.Cleanup(func() { userSupplied.Store(saved) })
}

func TestSupplyUser(t *testing.T) {
	empty, set, invalid := "", "side", "not a name"
	for _, tc := range []struct {
		name, goos, osName string
		user               *string
		want               string
		supplied           bool
	}{
		{"absent", "darwin", "main", nil, "main", true},
		{"empty", "darwin", "main", &empty, "main", true},
		{"set", "darwin", "main", &set, "side", false},
		// Claude applies its own fallback to such a value, and so does kae.
		{"set to a name claude refuses", "darwin", "main", &invalid, "not a name", false},
		{"OS name unknown", "darwin", "", nil, "", false},
		{"no keychain", "linux", "main", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setUser(t, tc.user)
			if got := supplyUser(tc.goos, tc.osName); got != tc.supplied {
				t.Errorf("supplied = %v, want %v", got, tc.supplied)
			}
			if got := os.Getenv("USER"); got != tc.want {
				t.Errorf("USER = %q, want %q", got, tc.want)
			}
			// A later App of the same process finds USER set and still knows.
			if got := supplyUser(tc.goos, tc.osName); got != tc.supplied {
				t.Errorf("second call: supplied = %v, want %v", got, tc.supplied)
			}
		})
	}
}

// A kae started without USER addresses the item it always has, that of the OS
// user, and hands its children the USER that makes claude address the same one.
func TestAppWithoutUserAgreesWithTheClaudeItStarts(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the account attribute belongs to the macOS Keychain")
	}
	empty := ""
	for name, value := range map[string]*string{"absent": nil, "empty": &empty} {
		t.Run(name, func(t *testing.T) {
			setUser(t, value)
			app := testNewApp("")
			specs, err := claudeadapter.Claude{}.Artifacts(t.Context(), app.Env)
			if err != nil {
				t.Fatal(err)
			}
			// The names are not printed: they are the developer's own.
			if specs[0].KeychainAccount != osUsername() {
				t.Error("kae does not address the OS user's keychain item")
			}
			if !slices.Contains(runner.Environ(), "USER="+specs[0].KeychainAccount) {
				t.Error("a child of kae does not get the USER that names kae's keychain item")
			}
			if !app.Env.UserSupplied {
				t.Error("the App does not record that USER was missing")
			}
		})
	}
}

func TestClaudeDriverGetenvPrecedence(t *testing.T) {
	cfg := config.Default()
	cfg.Tools[constants.ToolClaude] = config.Tool{Driver: constants.DriverValueFile}

	// Config value fills in when the env var is unset.
	get := claudeDriverGetenv(func(string) string { return "" }, cfg)
	if got := get(constants.EnvKaeClaudeDriver); got != constants.DriverValueFile {
		t.Fatalf("config fallback not applied: %q", got)
	}

	// The real env var always wins over config.
	get = claudeDriverGetenv(func(key string) string {
		if key == constants.EnvKaeClaudeDriver {
			return "explicit"
		}
		return ""
	}, cfg)
	if got := get(constants.EnvKaeClaudeDriver); got != "explicit" {
		t.Fatalf("env var did not take precedence: %q", got)
	}

	// Without the config option, Getenv is untouched.
	get = claudeDriverGetenv(func(string) string { return "passthrough" }, config.Default())
	if got := get("ANY_KEY"); got != "passthrough" {
		t.Fatalf("passthrough broken: %q", got)
	}
}

// TestNonToolLockNamesDoNotCollideWithTools pins the one thing that makes the
// shared lock directory safe: the config and state locks are named in the same
// namespace as the per-tool locks, so a tool id equal to either would make an
// unrelated critical section share that tool's lock — visible only as a
// spurious lock_busy, or as two writers to state.json that both think they hold
// it.
func TestNonToolLockNamesDoNotCollideWithTools(t *testing.T) {
	for _, name := range []string{lockNameState, lockNameIsolationPrefix} {
		if constants.IsTool(name) {
			t.Errorf("lock name %q is also a tool id; give it a name no tool can take", name)
		}
	}
	// The pin locks are named pin-<pin-id> in the same directory, so a tool id
	// with that prefix would let a bound directory and a tool share a lock.
	for _, tool := range constants.Tools {
		if strings.HasPrefix(tool, "pin-") {
			t.Errorf("tool id %q collides with the pin-<pin-id> lock namespace", tool)
		}
		if strings.HasPrefix(tool, lockNameIsolationPrefix) {
			t.Errorf("tool id %q collides with the isolation-<tool> lock namespace", tool)
		}
	}
}

// TestStateWritesGoThroughTheSeam pins the convention App.mutateState exists to
// carry. state.Save stays exported (tests fixture state.json with it, and
// unexporting it would ripple through every read-only status path), so nothing
// but this stops a later change from writing state.json directly and silently
// reintroducing the lost update between concurrent tool switches — a normal
// exported call that compiles, passes review, and fails only under concurrency.
func TestStateWritesGoThroughTheSeam(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "app.go" {
			continue // app.go holds the seam; tests fixture state directly
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "state.Save(") {
			t.Errorf("%s writes state.json directly; go through App.mutateState so the write "+
				"re-reads under the state lock", name)
		}
	}
}

// state.synced and the global fragment are one logical record. This structural
// guard prevents a caller from saving one through mutateState and regenerating
// the other after the state lock has already been released.
func TestSyncedWritesKeepTheFragmentInsideTheStateSeam(t *testing.T) {
	for _, name := range []string{"switch.go", "global_fragment.go"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "mutateState(func(st *state.State)") ||
			strings.Contains(string(data), "regenGlobalFragment(st)") {
			t.Errorf("%s splits a synced state write from fragment regeneration; use mutateSyncedAndFragment", name)
		}
	}
}

// The terminal seam says no unless a test injects one, and production's default
// asks textui.
func TestAppTerminalSeam(t *testing.T) {
	app := testApp(t, nil)
	if tty, ok := app.terminal(); ok || tty != nil {
		t.Fatalf("a test App has a terminal: %v %v", tty, ok)
	}
	app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
	if _, ok := app.terminal(); !ok {
		t.Fatal("an injected terminal was ignored")
	}
	if testNewApp("").openTerminal == nil {
		t.Fatal("production App has no terminal opener")
	}
}
