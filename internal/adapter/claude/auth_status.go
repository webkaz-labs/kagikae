package claude

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// claudeAuthStatus runs `auth status --json` and returns the first JSON value
// it prints. Within about five minutes of access expiry Claude Code renews the
// login before it exits, after printing that JSON, so stopping the client when
// kae stops waiting could interrupt a renewal the provider already accepted.
// A detached guard therefore lets it run until upstreamRefreshStale, the age
// after which Claude Code abandons a renewal lock, holding copies of leases,
// which may be empty.
//
// Without drain, the call returns once the JSON is read and the runner's short
// exit wait ends; finished reports that the client had exited by then. With
// drain, it also waits, within ctx, for the client's output to end, and
// finished reports that it did. A client still running is not an error.
func claudeAuthStatus(ctx context.Context, binary, work string, env []string, leases []*lock.Lock, drain bool) (status jsontext.Value, finished bool, err error) {
	var ended, unfinished bool
	err = runner.RunLeasedStdioToCompletion(ctx, binary, work, env, []string{"auth", "status", "--json"}, leases, upstreamRefreshStale,
		func(in io.WriteCloser, out io.Reader) error {
			if err := in.Close(); err != nil {
				return errOfficialQuota
			}
			limited := &io.LimitedReader{R: out, N: officialQuotaOutputLimit + 1}
			value, err := jsontext.NewDecoder(limited).ReadValue()
			if err != nil || limited.N <= 0 {
				return errOfficialQuota
			}
			status = value.Clone()
			if !drain {
				return nil
			}
			if _, err := io.Copy(io.Discard, limited); err != nil {
				// kae stopped waiting; the guard lets the client finish.
				unfinished = true
				return errOfficialQuota
			}
			if limited.N <= 0 {
				return errOfficialQuota
			}
			ended = true
			return nil
		})
	// The runner reports the guard's state, not the exchange's error: an
	// unfinished drain ends the wait with the client still running, and a
	// drained client's exit status does not change what it wrote.
	switch {
	case status == nil:
		if err == nil {
			err = errOfficialQuota
		}
		return nil, false, err
	case ended:
		return status, true, nil
	case err == nil && !drain:
		return status, true, nil
	case unfinished, errors.Is(err, runner.ErrOwnedGroupStillRunning):
		return status, false, nil
	default:
		return nil, false, err
	}
}
