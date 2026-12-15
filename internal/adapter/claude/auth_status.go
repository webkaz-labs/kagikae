package claude

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

var claudeAuthStatusArgs = []string{"auth", "status", "--json"}

// runClaudeToCompletion starts a Claude Code client that may renew its login:
// within about five minutes of access expiry it renews when it starts, before
// or after it prints, so stopping it when kae stops waiting could interrupt a
// renewal the provider already accepted. A detached guard lets it run until
// upstreamRefreshStale, the age after which Claude Code abandons a renewal
// lock. Every such client goes through this one runner seam.
func runClaudeToCompletion(ctx context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	return runner.RunLeasedStdioToCompletion(ctx, binary, dir, env, args, nil, upstreamRefreshStale, exchange)
}

// readClaudeAuthStatus closes the client's input and reads the first JSON
// value it prints. The returned reader holds the rest of the bounded output.
func readClaudeAuthStatus(in io.WriteCloser, out io.Reader) (jsontext.Value, *io.LimitedReader, error) {
	if err := in.Close(); err != nil {
		return nil, nil, errOfficialQuota
	}
	limited := &io.LimitedReader{R: out, N: officialQuotaOutputLimit + 1}
	value, err := jsontext.NewDecoder(limited).ReadValue()
	if err != nil || limited.N <= 0 {
		return nil, nil, errOfficialQuota
	}
	return value.Clone(), limited, nil
}

// claudeAuthStatus runs `auth status --json` under runClaudeToCompletion and
// returns its JSON once read and the runner's short exit wait ends. finished
// reports that the client had exited cleanly by then; a client still running
// is not an error. On any other error the JSON it read, if any, comes back
// beside the error, for a caller that reads a signed-out status from a client
// that then exits non-zero.
func claudeAuthStatus(ctx context.Context, binary, work string, env []string) (status jsontext.Value, finished bool, err error) {
	err = runClaudeToCompletion(ctx, binary, work, env, claudeAuthStatusArgs, func(in io.WriteCloser, out io.Reader) error {
		var readErr error
		status, _, readErr = readClaudeAuthStatus(in, out)
		return readErr
	})
	switch {
	case status == nil:
		return nil, false, err
	case err == nil:
		return status, true, nil
	case errors.Is(err, runner.ErrOwnedGroupStillRunning):
		return status, false, nil
	default:
		return status, false, err
	}
}

// claudeClientRunning reports whether a status call left its client running
// under the guard, so its work directory must stay.
func claudeClientRunning(finished bool, err error) bool {
	return !finished && (err == nil || errors.Is(err, runner.ErrOwnedGroupStillRunning))
}

// claudeAuthStatusDrained is claudeAuthStatus for a renewal: it also waits,
// within ctx, for the client's output to end, and its guard holds leases,
// which may be empty, until the client exits. finished reports that the
// output ended. A nil error means status holds the client's JSON.
func claudeAuthStatusDrained(ctx context.Context, binary, work string, env []string, leases []*lock.Lock) (status jsontext.Value, finished bool, err error) {
	var unfinished bool
	err = runner.RunLeasedStdioToCompletion(ctx, binary, work, env, claudeAuthStatusArgs, leases, upstreamRefreshStale,
		func(in io.WriteCloser, out io.Reader) error {
			value, rest, err := readClaudeAuthStatus(in, out)
			if err != nil {
				return err
			}
			status = value
			if _, err := io.Copy(io.Discard, rest); err != nil {
				// kae stopped waiting; the guard lets the client finish.
				unfinished = true
				return errOfficialQuota
			}
			if rest.N <= 0 {
				return errOfficialQuota
			}
			finished = true
			return nil
		})
	// The runner reports the guard's state, not the exchange's error: an
	// unfinished drain ends the wait with the client still running, and a
	// drained client's exit status does not change what it wrote.
	switch {
	case status == nil:
		return nil, false, err
	case finished:
		return status, true, nil
	case unfinished, errors.Is(err, runner.ErrOwnedGroupStillRunning):
		return status, false, nil
	default:
		return nil, false, err
	}
}
