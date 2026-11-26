package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func captureClaudeStatusline(input []byte, dir string, now time.Time) (string, error) {
	return formatClaudeStatusline(input, now, func() (string, string) { return dir, "" })
}

func TestClaudeStatuslineAccountRouting(t *testing.T) {
	home := t.TempDir()
	p := paths.Resolve(func(string) string { return "" }, home)
	accounts := map[string]string{"main": claudeOAuthAccount("fixture-main", "you@example.com"), "side": claudeOAuthAccount("fixture-side", "you@example.com")}
	for name, identity := range accounts {
		if err := account.Save(p.AccountDir("claude", name), account.Account{Tool: "claude", Name: name, ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(identity))}); err != nil {
			t.Fatal(err)
		}
	}
	pinHome := p.SharedDir("0000000000000000", "claude")
	isolated := p.GlobalIsolatedHomeDir("claude", "side")
	for _, tc := range []struct {
		name, configDir, credDir, runAccount, identity, wantAccount string
	}{
		{"run -s", "", "", "main", "main", "main"},
		{"run -s inside a pin", pinHome, p.CredStoreDir("claude", "side"), "main", "main", "main"},
		{"pin -s", pinHome, p.CredStoreDir("claude", "side"), "", "side", "side"},
		{"run -i", isolated, p.CredStoreDir("claude", "side"), "", "side", "side"},
		{"old pin child after rebind", pinHome, p.CredStoreDir("claude", "side"), "", "main", ""},
		{"ordinary shared home without launch ownership", "", "", "", "main", ""},
		{"unmanaged credential location", isolated, filepath.Join(home, "side"), "", "side", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identityDir := tc.configDir
			if identityDir == "" {
				identityDir = home
			}
			writeFile(t, filepath.Join(identityDir, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, accounts[tc.identity]))
			values := map[string]string{
				"CLAUDE_CONFIG_DIR": tc.configDir, "CLAUDE_SECURESTORAGE_CONFIG_DIR": tc.credDir,
			}
			env := adapter.Env{Home: home, Getenv: func(key string) string { return values[key] }}
			if tc.runAccount != "" {
				values[constants.EnvKaeClaudeRunAccount] = claudeRunScope(tc.runAccount, env.Getenv)
			}
			want := ""
			if tc.wantAccount != "" {
				want = p.AccountDir("claude", tc.wantAccount)
			}
			got, digest := claudeStatuslineAccount(t.Context(), p, claudeScopedStatuslineAccount(p, env))
			if digest != claudeadapter.LiveOAuthIdentityDigest(env) {
				got = ""
			}
			if got != want {
				t.Fatalf("write destination = %q, want %q", got, want)
			}
		})
	}
}

func TestClaudeDirectStatuslineChecksLastSwitchAndProcessStart(t *testing.T) {
	app := testApp(t, nil)
	const tool = constants.ToolClaude
	held, err := lock.Acquire(app.Paths.LocksDir(), tool)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.saveActive(map[string]string{tool: "side"}, ""); err != nil {
		held.Release()
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		held.Release()
		t.Fatal(err)
	}
	at := st.ClaudeSharedSelection.At
	now := app.Now().Add(time.Second)
	var precision time.Duration
	lookup := func(start time.Time, env adapter.Env) string {
		name, reader := claudeDirectStatuslineAccount(t.Context(), app.Paths, env, 42, now, func(_ context.Context, pid int) claudeLaunchTime {
			if pid != 42 {
				t.Fatalf("lookup parent = %d", pid)
			}
			return claudeLaunchTime{earliest: start, latest: start.Add(precision)}
		}, nil)
		defer reader.Release()
		return name
	}
	if got := lookup(at.Add(time.Nanosecond), app.Env); got != "" {
		t.Fatalf("callback during a temporary switch was assigned to %q", got)
	}
	held.Release()
	for _, tc := range []struct {
		test   string
		start  time.Time
		env    adapter.Env
		result string
	}{
		{"before switch", at.Add(-time.Second), app.Env, ""},
		{"new Claude", at.Add(time.Nanosecond), app.Env, "side"},
		{"unrecognised launcher", time.Time{}, app.Env, ""},
		{"different config scope", at.Add(time.Nanosecond), adapter.Env{Getenv: func(string) string { return "/different" }}, ""},
	} {
		t.Run(tc.test, func(t *testing.T) {
			if got := lookup(tc.start, tc.env); got != tc.result {
				t.Fatalf("account = %q, want %q", got, tc.result)
			}
		})
	}
	temporaryStart := at.Add(2 * time.Nanosecond)
	if _, err := app.mutateState(func(st *state.State) {
		st.ClaudeSharedSelection.Temporary = []state.ClaudeTemporaryRun{
			{From: temporaryStart, To: temporaryStart.Add(time.Nanosecond)},
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got := lookup(temporaryStart, app.Env); got != "" {
		t.Fatalf("Claude started during a temporary run was assigned to %q", got)
	}
	if got := lookup(at.Add(time.Nanosecond), app.Env); got != "side" {
		t.Fatalf("Claude from before a temporary run stopped matching: %q", got)
	}
	precision = time.Nanosecond
	if got := lookup(temporaryStart.Add(-time.Nanosecond), app.Env); got != "" {
		t.Fatalf("Claude with a start range overlapping a temporary run was assigned to %q", got)
	}
}

func TestCaptureClaudeStatuslineWritesNormalizedRecordPrivately(t *testing.T) {
	configDir := t.TempDir()
	input := []byte(`{"session_id":"SESSION-CANARY","transcript_path":"PATH-CANARY","rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}},"model":{"id":"MODEL-CANARY"}}`)
	summary, err := captureClaudeStatusline(input, configDir, time.Unix(1799990000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if summary != "5h 27% (2h46m)" {
		t.Fatalf("summary = %q", summary)
	}
	path := filepath.Join(configDir, "usage-exact.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}` {
		t.Fatalf("record = %s", data)
	}
	for _, canary := range []string{"SESSION-CANARY", "PATH-CANARY", "MODEL-CANARY"} {
		if strings.Contains(string(data), canary) {
			t.Fatalf("record contains %s: %s", canary, data)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestCaptureClaudeStatuslineDoesNotEraseGoodRecord(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "usage-exact.json")
	previous := []byte(`{"schemaVersion":2,"fiveHour":{"usedPercent":17,"resetsAt":1800000000}}`)
	if err := os.WriteFile(path, previous, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{`, `{}`, `{"rate_limits":null}`,
		`{"rate_limits":{"five_hour":{"used_percentage":101,"resets_at":1800000000}}}`,
	} {
		if _, err := captureClaudeStatusline([]byte(input), configDir, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(previous) {
			t.Fatalf("input %s changed record to %s (err %v)", input, got, err)
		}
	}
}

func TestClaudeStatuslineReplacesPriorRecordOutsideDedupeScope(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}`
	cases := []struct {
		name   string
		create func(path, other string) error
	}{
		{"symlink", func(path, other string) error { return os.Symlink(other, path) }},
		{"fifo", func(path, _ string) error { return unix.Mkfifo(path, 0o600) }},
		{"hardlink", func(path, other string) error { return os.Link(other, path) }},
		{"loose mode", func(path, _ string) error {
			if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
				return err
			}
			return os.Chmod(path, 0o644)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "usage-exact.json")
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			otherTime := time.Unix(1600000000, 0)
			if err := os.Chtimes(other, otherTime, otherTime); err != nil {
				t.Fatal(err)
			}
			if err := tc.create(path, other); err != nil {
				t.Fatal(err)
			}
			prior, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := captureClaudeStatusline([]byte(input), dir, time.Now()); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || os.SameFile(prior, info) {
				t.Fatalf("prior record was not replaced by a new private file: %v", info)
			}
			got, err := os.ReadFile(other)
			if err != nil || string(got) != record {
				t.Fatalf("outside file changed: %q, %v", got, err)
			}
			outside, err := os.Stat(other)
			if err != nil || !outside.ModTime().Equal(otherTime) {
				t.Fatalf("outside file mtime changed: %v", err)
			}
		})
	}
}

func TestClaudeStatuslineChecksTheWriteDestination(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":0}}`
	t.Run("normalize parent before checking", func(t *testing.T) {
		base := t.TempDir()
		dest := filepath.Join(base, "target")
		other := t.TempDir()
		for _, dir := range []string{dest, filepath.Join(other, "nested"), filepath.Join(other, "target")} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join(other, "nested"), filepath.Join(base, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "target", "usage-exact.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), base+"/link/../target", time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "usage-exact.json"))
		if err != nil || string(got) != record {
			t.Fatalf("wrong destination: %q, %v", got, err)
		}
	})
	t.Run("final symlink with trailing slash", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "usage-exact.json")
		if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		prior, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), alias+"/", time.Now()); err != nil {
			t.Fatal(err)
		}
		current, err := os.Stat(path)
		if err != nil || os.SameFile(prior, current) {
			t.Fatalf("statusline record was not replaced through the existing writer: %v", err)
		}
	})
}
