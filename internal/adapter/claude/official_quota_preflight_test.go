package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// A version check that outlives its own limit is a slow client; one that the
// caller's deadline ended is the caller's.
func TestReadStoreQuotaNamesWhoEndedTheVersionCheck(t *testing.T) {
	for _, tc := range []struct {
		name          string
		callerExpires bool
		want          error
	}{
		{name: "version check limit", want: ErrQuotaClientTimeout},
		{name: "caller deadline", callerExpires: true, want: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(binDir, "claude")
			if err := os.WriteFile(binary, []byte("fixture"), 0o700); err != nil {
				t.Fatal(err)
			}
			lockDir := t.TempDir()
			native, err := lock.AcquireShared(lockDir, NativeLeasePrefix+"main")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(native.Release)
			reader, err := lock.Acquire(lockDir, StoreQuotaLeasePrefix+"main")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(reader.Release)
			previousLimit, previousRun := storeQuotaPreflightLimit, runner.RunLeasedStdio
			t.Cleanup(func() { storeQuotaPreflightLimit, runner.RunLeasedStdio = previousLimit, previousRun })
			storeQuotaPreflightLimit = 20 * time.Millisecond
			ctx := t.Context()
			if tc.callerExpires {
				storeQuotaPreflightLimit = time.Minute
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 20*time.Millisecond)
				defer cancel()
			}
			runner.RunLeasedStdio = func(ctx context.Context, _, _ string, _, _ []string, _ []*lock.Lock, _ func(io.WriteCloser, io.Reader) error) error {
				<-ctx.Done()
				return ctx.Err()
			}
			env := adapter.Env{Home: t.TempDir(), GOOS: "darwin", Getenv: func(string) string { return "" }}
			store := filepath.Join(t.TempDir(), "store-0123")
			leases := StoreQuotaLeases{Dir: lockDir, Account: "main", Native: native, Reader: reader}
			got, err := (Claude{}).ReadStoreQuota(ctx, env, binary, t.TempDir(), store, leases)
			if !errors.Is(err, tc.want) || got.Started {
				t.Fatalf("err = %v started = %v, want %v", err, got.Started, tc.want)
			}
		})
	}
}
