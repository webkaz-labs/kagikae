package claude

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestSweepStaleClaudeWork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-staleClaudeWorkAge - time.Minute)
	entries := map[string]bool{ // name: removed
		officialQuotaWorkPrefix + "old":    true,
		officialQuotaWorkPrefix + "recent": false,
		nativeRenewalWorkPrefix + "old":    false, // another prefix
		"kae-claude-browser-old":           false,
	}
	for name := range entries {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "file"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "recent") {
			if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	target := t.TempDir()
	link := filepath.Join(dir, officialQuotaWorkPrefix+"link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	sweepStaleClaudeWork(dir, officialQuotaWorkPrefix, now)
	for name, removed := range entries {
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) != removed {
			t.Errorf("%s: removed = %v, want %v", name, err != nil, removed)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error("swept a symlink")
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("followed a symlink")
	}
}

// A client still running under the completion guard keeps the work directory
// it runs in; one that has exited leaves nothing behind. Not parallel: it
// replaces the shared runner seams and TMPDIR.
func TestClaudeStatusWorkOutlivesARunningClient(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := adapter.Env{
		GOOS: "darwin", Home: t.TempDir(), Getenv: func(string) string { return "" },
		LookPath: func(string) (string, error) { return binary, nil },
	}
	for _, tc := range []struct {
		name, prefix string
		read         func(context.Context) error
	}{
		{"quota", officialQuotaWorkPrefix, func(ctx context.Context) error {
			_, err := (Claude{}).ReadOfficialQuota(ctx, env)
			return err
		}},
		{"ordinary status", ordinaryStatusWorkPrefix, func(ctx context.Context) error {
			_, err := ObserveDefaultLoginDeadline(ctx, binary, env)
			return err
		}},
	} {
		for _, running := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s running %v", tc.name, running), func(t *testing.T) {
				tmp := t.TempDir()
				t.Setenv("TMPDIR", tmp)
				owned, guarded := runner.RunOwnedStdio, runner.RunLeasedStdioToCompletion
				t.Cleanup(func() { runner.RunOwnedStdio, runner.RunLeasedStdioToCompletion = owned, guarded })
				runner.RunOwnedStdio = func(_ context.Context, _, _ string, _, _ []string, exchange func(io.WriteCloser, io.Reader) error) error {
					return exchange(nopWriteCloser{}, strings.NewReader("2.1.339 (Claude Code)\n"))
				}
				runner.RunLeasedStdioToCompletion = func(context.Context, string, string, []string, []string, []*lock.Lock, time.Duration, func(io.WriteCloser, io.Reader) error) error {
					if running {
						return runner.ErrOwnedGroupStillRunning
					}
					return errors.New("fixture status failure")
				}
				if err := tc.read(t.Context()); err == nil {
					t.Fatal("a status without JSON was accepted")
				}
				left, err := filepath.Glob(filepath.Join(tmp, tc.prefix+"*"))
				if err != nil || (len(left) == 1) != running || len(left) > 1 {
					t.Fatalf("running %v left %v", running, left)
				}
			})
		}
	}
}

// statusClientKeepsRunning makes every guarded Claude client print a status
// naming its CLAUDE_CONFIG_DIR and then outlive the caller's wait. The caller
// must not run in parallel.
func statusClientKeepsRunning(t *testing.T) {
	t.Helper()
	saved := runner.RunLeasedStdioToCompletion
	t.Cleanup(func() { runner.RunLeasedStdioToCompletion = saved })
	runner.RunLeasedStdioToCompletion = func(_ context.Context, _, _ string, env, args []string, _ []*lock.Lock, _ time.Duration,
		exchange func(io.WriteCloser, io.Reader) error,
	) error {
		if !slices.Equal(args, claudeAuthStatusArgs) {
			t.Fatalf("unexpected guarded client %v", args)
		}
		var config string
		for _, entry := range env {
			if value, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok {
				config = value
			}
		}
		status := fmt.Sprintf(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"fixture","configDirectory":%q}`, config)
		if err := exchange(nopWriteCloser{}, strings.NewReader(status+"\n")); err != nil {
			t.Fatal(err)
		}
		return runner.ErrOwnedGroupStillRunning
	}
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }
