package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// blockingProc answers only after its context ends, as a /usr/bin/security
// waiting on a dialog would; it then returns a payload that must not count.
type blockingProc struct{ *fixedProc }

func (r *blockingProc) Run(ctx context.Context, req proc.Request) proc.Result {
	r.fixedProc.Run(ctx, req)
	<-ctx.Done()
	return proc.Result{Stdout: r.res.Stdout}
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
		res       proc.Result
		block     bool
		observeIn error
		after     LoginItemRevision
		want      string
		found     bool
		wantErr   bool
		noRun     bool
	}{
		{name: "verified read", res: proc.Result{Stdout: payload + "\n"}, want: payload, found: true},
		{name: "hex output", res: proc.Result{Stdout: hex.EncodeToString([]byte(payload)) + "\n"}, want: payload, found: true},
		{name: "garbage output is returned for the caller to reject", res: proc.Result{Stdout: "not json\n"}, want: "not json", found: true},
		// An empty metadata search is an error from the in-process reader.
		{name: "metadata search unverified", observeIn: errors.New("fixture empty search"), wantErr: true, noRun: true},
		{name: "timeout", res: proc.Result{Stdout: payload + "\n"}, block: true, wantErr: true},
		{name: "item not found after metadata match", res: proc.Result{Stdout: payload, Stderr: "security: The specified item could not be found in the keychain.", Code: 44}, wantErr: true},
		{name: "authorization denied", res: proc.Result{Stderr: "security: " + secret, Code: 51}, wantErr: true},
		{name: "dialog cancelled", res: proc.Result{Code: 128}, wantErr: true},
		{name: "interaction not allowed", res: proc.Result{Code: 36}, wantErr: true},
		{name: "empty output", res: proc.Result{Stdout: "\n"}, wantErr: true},
		{name: "oversized output", res: proc.Result{Stdout: strings.Repeat("a", securityMaxOutput+1)}, wantErr: true},
		{name: "item replaced during the read", res: proc.Result{Stdout: payload + "\n"}, after: later, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := 0
			observe := func(p, s, a string) (LoginItemRevision, error) {
				if p != path || s != service || a != account {
					t.Fatalf("metadata check used another address")
				}
				observed++
				if observed == 2 && tc.after != (LoginItemRevision{}) {
					return tc.after, nil
				}
				return revision, tc.observeIn
			}
			fake := &fixedProc{res: tc.res}
			var run proc.Runner = fake
			// Only a read that blocks may reach its limit, however busy the machine.
			limit := time.Hour
			if tc.block {
				run, limit = &blockingProc{fake}, 10*time.Millisecond
			}
			got, found, err := readThroughSecurity(t.Context(), run, observe, limit, path, service, account)
			if string(got) != tc.want || found != tc.found || (err != nil) != tc.wantErr {
				t.Fatalf("got %q, found %v, err %v", got, found, err)
			}
			if err != nil && strings.Contains(err.Error(), secret) || err != nil && strings.Contains(err.Error(), path) ||
				err != nil && strings.Contains(err.Error(), service) {
				t.Fatal("error carries the payload, stderr or the item address")
			}
			if tc.noRun {
				if len(fake.reqs) != 0 {
					t.Fatal("security ran without a verified metadata match")
				}
				return
			}
			want := []string{"find-generic-password", "-s", service, "-a", account, "-w", path}
			if len(fake.reqs) != 1 {
				t.Fatalf("security ran %d times, want once", len(fake.reqs))
			}
			if got := fake.reqs[0]; got.Name != "/usr/bin/security" || !slices.Equal(got.Args, want) || got.Dir != runner.SystemDir {
				t.Fatalf("ran %q %q in %q, want /usr/bin/security %q in %q", got.Name, got.Args, got.Dir, want, runner.SystemDir)
			}
		})
	}
}
