//go:build darwin

package claude

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const renewingClaudeFixture = `#!/bin/sh
[ "$*" = 'auth status --json' ] || exit 2
printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"pro","configDirectory":"%s"}\n' "$PWD"
while [ ! -e release ]; do sleep 0.05; done
: > saved
`

func writeRenewingClaudeFixture(t *testing.T) (dir, binary string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(dir, "claude-fixture")
	if err := os.WriteFile(binary, []byte(renewingClaudeFixture), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, binary
}

// awaitRenewingClaudeSave releases the fixture and waits for it to save.
func awaitRenewingClaudeSave(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "saved")); err == nil {
		t.Fatal("fixture saved before it was released")
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "saved")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the client was stopped before it saved its renewal")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A status check stops waiting once Claude Code prints its JSON, but the
// client may then be renewing the login: the guard must let it save the
// replacement instead of stopping it with its caller.
func TestClaudeAuthStatusLetsARenewalFinish(t *testing.T) {
	t.Parallel()
	dir, binary := writeRenewingClaudeFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	status, finished, err := claudeAuthStatus(ctx, binary, dir, []string{"PATH=/usr/bin:/bin"})
	if err != nil || finished || status == nil {
		t.Fatalf("status = %s, finished %v, err %v", status, finished, err)
	}
	if _, err := parseOfficialQuotaLogin(status, dir, true); err != nil {
		t.Fatalf("status was not the client's JSON: %v", err)
	}
	awaitRenewingClaudeSave(t, dir)
}

// jsonReadEnds ends the caller's wait once the client's JSON line has been
// read, as a renewal attempt's time can end while the client runs.
type jsonReadEnds struct {
	out io.Reader
	end context.CancelFunc
}

func (r jsonReadEnds) Read(p []byte) (int, error) {
	n, err := r.out.Read(p)
	if bytes.IndexByte(p[:n], '\n') >= 0 {
		r.end()
	}
	return n, err
}

// A renewal's wait can end before the client does; the guard still lets the
// client save its renewal. Not parallel: it wraps the shared runner seam.
func TestClaudeAuthStatusDrainedLetsARenewalFinish(t *testing.T) {
	dir, binary := writeRenewingClaudeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	real := runner.RunLeasedStdioToCompletion
	t.Cleanup(func() { runner.RunLeasedStdioToCompletion = real })
	runner.RunLeasedStdioToCompletion = func(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock,
		limit time.Duration, exchange func(io.WriteCloser, io.Reader) error,
	) error {
		return real(ctx, binary, dir, env, args, leases, limit, func(in io.WriteCloser, out io.Reader) error {
			return exchange(in, jsonReadEnds{out: out, end: cancel})
		})
	}
	status, finished, err := claudeAuthStatusDrained(ctx, binary, dir, []string{"PATH=/usr/bin:/bin"}, nil)
	if err != nil || finished || status == nil || ctx.Err() == nil {
		t.Fatalf("status = %s, finished %v, err %v, wait ended %v", status, finished, err, ctx.Err() != nil)
	}
	if _, err := parseOfficialQuotaLogin(status, dir, true); err != nil {
		t.Fatalf("status was not the client's JSON: %v", err)
	}
	awaitRenewingClaudeSave(t, dir)
}

// The status checks the launch, maintenance and browser paths make go through
// the completion guard.
func TestNativeConfigLoginDeadlineLetsARenewalFinish(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "claude-fixture")
	script := `#!/bin/sh
printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"pro","configDirectory":"%s","loginExpiresAt":null}\n' "$PWD"
while [ ! -e release ]; do sleep 0.05; done
: > saved
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	deadline, running, err := nativeConfigLoginDeadline(t.Context(), binary, dir, dir, []string{"PATH=/usr/bin:/bin"})
	if err != nil || !deadline.Reported || !running {
		t.Fatalf("deadline %+v, running %v, err %v", deadline, running, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "saved")); err == nil {
			return
		}
		if time.Now().After(until) {
			t.Fatal("the status check stopped a renewing client")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A client that has not answered within the limit is reported as such, not as a
// login that failed the check.
func TestNativeConfigLoginDeadlineReportsATimeout(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "claude-fixture")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nwhile [ -e \"$0\" ]; do sleep 0.05; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, err = nativeConfigLoginDeadlineWithin(t.Context(), 200*time.Millisecond, binary, dir, dir, []string{"PATH=/usr/bin:/bin"})
	if !errors.Is(err, ErrNativeConfigLoginTimeout) {
		t.Fatalf("err = %v, want the timeout", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = nativeConfigLoginDeadlineWithin(ended, time.Minute, binary, dir, dir, []string{"PATH=/usr/bin:/bin"}); err == nil || errors.Is(err, ErrNativeConfigLoginTimeout) {
		t.Fatalf("err = %v, want the caller's own end", err)
	}
}

// A client that prints a signed-out status and exits non-zero reports the
// sign-out, not a failed command.
func TestNativeConfigLoginDeadlineReadsASignedOutStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config string
		exit         int
		want         error
	}{
		{"named directory, exit 1", "$PWD", 1, ErrSignedOut},
		{"another directory", "/elsewhere", 1, ErrSignedOutUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(dir, "claude-fixture")
			script := "#!/bin/sh\nprintf '{\"loggedIn\":false,\"configDirectory\":\"%s\"}\\n' \"" + tc.config + "\"\nexit " + string(rune('0'+tc.exit)) + "\n"
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			_, _, err = nativeConfigLoginDeadline(t.Context(), binary, dir, dir, []string{"PATH=/usr/bin:/bin"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
