package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// blockingRunner answers only after its context ends, as a /usr/bin/security
// waiting on a dialog would; it then returns a payload that must not count.
type blockingRunner struct{ runnertest.Fake }

func (r *blockingRunner) Run(ctx context.Context, name string, args ...string) (string, string, int) {
	r.Fake.Run(ctx, name, args...)
	<-ctx.Done()
	return r.Stdout, "", 0
}

func TestReadThroughSecurity(t *testing.T) {
	const (
		path    = "/home-fixture/Library/Keychains/login.keychain-db"
		service = "Claude Code-credentials-1a2b3c4d"
		account = "main"
		secret  = "fixture-secret-access"
	)
	payload := `{"claudeAiOauth":{"accessToken":"` + secret + `"}}`
	revision := LoginItemRevision{Identity: [32]byte{1}, Modified: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)}
	later := LoginItemRevision{Identity: revision.Identity, Modified: revision.Modified.Add(time.Second)}
	for _, tc := range []struct {
		name      string
		fake      runnertest.Fake
		block     bool
		missing   bool
		observeIn error
		after     LoginItemRevision
		want      string
		found     bool
		wantErr   bool
		noRun     bool
	}{
		{name: "verified read", fake: runnertest.Fake{Stdout: payload + "\n"}, want: payload, found: true},
		{name: "hex output", fake: runnertest.Fake{Stdout: hex.EncodeToString([]byte(payload)) + "\n"}, want: payload, found: true},
		{name: "garbage output is returned for the caller to reject", fake: runnertest.Fake{Stdout: "not json\n"}, want: "not json", found: true},
		{name: "no match leaves security unrun", missing: true, noRun: true},
		{name: "metadata route unverified", observeIn: errors.New("fixture route"), wantErr: true, noRun: true},
		{name: "timeout", fake: runnertest.Fake{Stdout: payload + "\n"}, block: true, wantErr: true},
		{name: "item not found after metadata match", fake: runnertest.Fake{Stdout: payload, Stderr: "security: The specified item could not be found in the keychain.", Code: 44}, wantErr: true},
		{name: "authorization denied", fake: runnertest.Fake{Stderr: "security: " + secret, Code: 51}, wantErr: true},
		{name: "dialog cancelled", fake: runnertest.Fake{Code: 128}, wantErr: true},
		{name: "interaction not allowed", fake: runnertest.Fake{Code: 36}, wantErr: true},
		{name: "empty output", fake: runnertest.Fake{Stdout: "\n"}, wantErr: true},
		{name: "oversized output", fake: runnertest.Fake{Stdout: strings.Repeat("a", securityMaxOutput+1)}, wantErr: true},
		{name: "item replaced during the read", fake: runnertest.Fake{Stdout: payload + "\n"}, after: later, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := 0
			observe := func(p, s, a string) (LoginItemRevision, bool, error) {
				if p != path || s != service || a != account {
					t.Fatalf("metadata check used another address")
				}
				observed++
				if observed == 2 && tc.after != (LoginItemRevision{}) {
					return tc.after, true, nil
				}
				return revision, !tc.missing, tc.observeIn
			}
			fake := &blockingRunner{Fake: tc.fake}
			var run runner.Runner = &fake.Fake
			if tc.block {
				run = fake
			}
			got, found, err := readThroughSecurity(t.Context(), run, observe, 10*time.Millisecond, path, service, account)
			if string(got) != tc.want || found != tc.found || (err != nil) != tc.wantErr {
				t.Fatalf("got %q, found %v, err %v", got, found, err)
			}
			if err != nil && strings.Contains(err.Error(), secret) || err != nil && strings.Contains(err.Error(), path) ||
				err != nil && strings.Contains(err.Error(), service) {
				t.Fatal("error carries the payload, stderr or the item address")
			}
			if tc.noRun {
				if fake.Name != "" {
					t.Fatal("security ran without a verified metadata match")
				}
				return
			}
			want := []string{"find-generic-password", "-s", service, "-a", account, "-w", path}
			if fake.Name != "/usr/bin/security" || !slices.Equal(fake.Args, want) {
				t.Fatalf("ran %q %q, want /usr/bin/security %q", fake.Name, fake.Args, want)
			}
		})
	}
}
