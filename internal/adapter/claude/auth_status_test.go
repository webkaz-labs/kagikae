//go:build darwin

package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A status check stops waiting once Claude Code prints its JSON, but the
// client may then be renewing the login: the guard must let it save the
// replacement instead of stopping it with its caller.
func TestClaudeAuthStatusLetsARenewalFinish(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		drain bool
		wait  time.Duration // the caller's own time
	}{
		{name: "status check returns after the JSON", wait: 8 * time.Second},
		{name: "renewal wait ends before the client", drain: true, wait: 300 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(dir, "claude-fixture")
			script := `#!/bin/sh
[ "$*" = 'auth status --json' ] || exit 2
printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"pro","configDirectory":"%s"}\n' "$PWD"
while [ ! -e release ]; do sleep 0.05; done
: > saved
`
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), tc.wait)
			defer cancel()
			started := time.Now()
			status, finished, err := claudeAuthStatus(ctx, binary, dir, []string{"PATH=/usr/bin:/bin"}, nil, tc.drain)
			if err != nil || finished || status == nil {
				t.Fatalf("status = %s, finished %v, err %v", status, finished, err)
			}
			if _, err := parseOfficialQuotaLogin(status, dir, true); err != nil {
				t.Fatalf("status was not the client's JSON: %v", err)
			}
			if elapsed := time.Since(started); elapsed > tc.wait+5*time.Second {
				t.Fatalf("the caller waited %s for a renewing client", elapsed)
			}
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
		})
	}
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
	deadline, finished, err := nativeConfigLoginDeadline(t.Context(), binary, dir, dir, []string{"PATH=/usr/bin:/bin"})
	if err != nil || !deadline.Reported || finished {
		t.Fatalf("deadline %+v, finished %v, err %v", deadline, finished, err)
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
