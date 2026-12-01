package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

const (
	officialQuotaOrigin          = "https://chatgpt.com"
	officialQuotaBackend         = `chatgpt_base_url="` + officialQuotaOrigin + `/backend-api/"`
	officialCodexQuotaFrameLimit = runner.QueryMaxOutput
	officialCodexQuotaTotalLimit = 2 * runner.QueryMaxOutput
)

type officialCodexQuotaError struct{}

func (officialCodexQuotaError) Error() string { return "official Codex quota read failed" }

var errOfficialCodexQuota officialCodexQuotaError

// ReadOfficialCodexQuota starts the absolute executable in the caller's
// private work directory with an explicit environment for the standalone route.
func ReadOfficialCodexQuota(ctx context.Context, binary, workdir string, env []string, authorize func(OfficialQuotaPrincipal) bool) ([]usagelimit.Window, error) {
	if authorize == nil {
		return nil, errOfficialCodexQuota
	}
	args := []string{"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false"}
	var windows []usagelimit.Window
	err := withOwnedCodexWire(ctx, binary, workdir, env, args, func(wire *officialQuotaWire) error {
		var err error
		windows, err = exchangeOfficialCodexQuota(ctx, wire.call, authorize)
		return err
	})
	if err != nil {
		return nil, errOfficialCodexQuota
	}
	return windows, nil
}

func withOwnedCodexWire(ctx context.Context, binary, workdir string, env, args []string, exchange func(*officialQuotaWire) error) error {
	return runner.RunOwnedStdio(ctx, binary, workdir, env, args, func(input io.WriteCloser, output io.Reader) error {
		budget := &io.LimitedReader{R: output, N: officialCodexQuotaTotalLimit + 1}
		wire := officialQuotaWire{input: input, output: bufio.NewReaderSize(budget, officialCodexQuotaFrameLimit+1), budget: budget}
		if err := exchange(&wire); err != nil {
			return err
		}
		_ = input.Close()
		_, err := wire.receive("")
		return err
	})
}

// ReadManagedCodexQuota uses one new connection to an existing server. The
// caller's dialer must verify the identity of the connected peer. The
// second result reports whether the WebSocket upgrade completed.
func ReadManagedCodexQuota(ctx context.Context, dial wsrpc.Dialer, socket string, authorize func(OfficialQuotaPrincipal) bool) ([]usagelimit.Window, bool, error) {
	var windows []usagelimit.Window
	connected, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		var err error
		windows, err = exchangeOfficialCodexQuota(ctx, call, authorize)
		return err
	})
	if err != nil {
		return nil, connected, err
	}
	return windows, connected, nil
}

// ReadManagedCodexLogin reads the current account from a caller-verified
// server without requesting a refresh or a usage reading.
func ReadManagedCodexLogin(ctx context.Context, dial wsrpc.Dialer, socket string) (principal OfficialQuotaPrincipal, loginRequired bool, err error) {
	_, err = withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		result, err := readOfficialCodexAccount(call)
		if err != nil {
			return err
		}
		ad := Codex{}
		principal, _ = ad.ParseOfficialQuotaPrincipal(result)
		loginRequired = ad.managedLoginRequired(result)
		return nil
	})
	return principal, loginRequired, err
}

type managedCodexRefreshError struct{}

func (managedCodexRefreshError) Error() string { return "managed Codex login refresh failed" }

type managedCodexBrowserRequired struct{}

func (managedCodexBrowserRequired) Error() string { return "managed Codex server requires sign-in" }

var ErrManagedCodexBrowserRequired managedCodexBrowserRequired

// RefreshManagedCodexLogin verifies the cached grant before requesting renewal.
// The caller's dialer must verify the connected peer.
func RefreshManagedCodexLogin(ctx context.Context, dial wsrpc.Dialer, socket string, stored []byte, authorize func(OfficialQuotaPrincipal) bool) error {
	if dial == nil || authorize == nil || ctx.Err() != nil {
		return managedCodexRefreshError{}
	}
	grant := readManagedLoginRevision(stored).grant
	loginRequired := false
	_, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		if _, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_relogin","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
			return err
		}
		ad := Codex{}
		before, err := call(2, `{"method":"initialized"}`, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`)
		loginRequired = err == nil && ad.managedLoginRequired(before)
		principal, ok := ad.ParseOfficialQuotaPrincipal(before)
		if err != nil || !ok || !authorize(principal) {
			return managedCodexRefreshError{}
		}
		active, err := call(3, `{"id":3,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`)
		if err != nil || !grant.Same(managedActiveGrant(active)) || !authorize(principal) || ctx.Err() != nil {
			return managedCodexRefreshError{}
		}
		result, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":true}}`)
		loginRequired = err == nil && ad.managedLoginRequired(result)
		verified, ok := ad.ParseOfficialQuotaPrincipal(result)
		if err != nil || !ok || !principal.Same(verified) {
			return managedCodexRefreshError{}
		}
		active, err = call(5, `{"id":5,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`)
		if err != nil || !grant.Same(managedActiveGrant(active)) || ctx.Err() != nil {
			return managedCodexRefreshError{}
		}
		return nil
	})
	if loginRequired {
		return ErrManagedCodexBrowserRequired
	}
	if err != nil {
		return managedCodexRefreshError{}
	}
	return nil
}

func withManagedCodexWire(ctx context.Context, dial wsrpc.Dialer, socket string, exchange func(func(int, ...string) (jsontext.Value, error)) error) (bool, error) {
	connected := false
	err := wsrpc.Sequential(ctx, dial, socket, officialCodexQuotaFrameLimit, officialCodexQuotaTotalLimit, func(rpc *wsrpc.Exchange) error {
		connected = true
		return exchange(func(id int, requests ...string) (jsontext.Value, error) {
			frames := make([][]byte, 0, len(requests))
			for _, request := range requests {
				frames = append(frames, []byte(request))
			}
			reply, err := rpc.Call(frames, id)
			if err != nil {
				return nil, errOfficialCodexQuota
			}
			return officialQuotaResult(reply, strconv.Itoa(id))
		})
	})
	if err != nil {
		return connected, errOfficialCodexQuota
	}
	return connected, nil
}

func readOfficialCodexAccount(call func(int, ...string) (jsontext.Value, error)) (jsontext.Value, error) {
	if _, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}`); err != nil {
		return nil, err
	}
	return call(2, `{"method":"initialized"}`, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`)
}

func exchangeOfficialCodexQuota(ctx context.Context, call func(int, ...string) (jsontext.Value, error), authorize func(OfficialQuotaPrincipal) bool) ([]usagelimit.Window, error) {
	if authorize == nil || ctx.Err() != nil {
		return nil, errOfficialCodexQuota
	}
	ad := Codex{}
	before, err := readOfficialCodexAccount(call)
	principal, ok := ad.ParseOfficialQuotaPrincipal(before)
	if err != nil || !ok || ctx.Err() != nil || !authorize(principal) || ctx.Err() != nil {
		return nil, errOfficialCodexQuota
	}
	quota, err := call(3, `{"id":3,"method":"account/rateLimits/read"}`)
	if err != nil || ctx.Err() != nil {
		return nil, errOfficialCodexQuota
	}
	after, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":false}}`)
	verified, ok := ad.ParseOfficialQuotaPrincipal(after)
	if err != nil || !ok || !principal.Same(verified) {
		return nil, errOfficialCodexQuota
	}
	windows, ok := ad.ParseOfficialQuota(quota, principal.Workspace)
	if !ok {
		return nil, errOfficialCodexQuota
	}
	return windows, nil
}

type officialQuotaWire struct {
	input  io.Writer
	output *bufio.Reader
	budget *io.LimitedReader
}

func (wire *officialQuotaWire) call(id int, requests ...string) (jsontext.Value, error) {
	for _, request := range requests {
		if err := wire.send(request); err != nil {
			return nil, err
		}
	}
	return wire.receive(strconv.Itoa(id))
}

func (wire *officialQuotaWire) send(request string) error {
	if _, err := io.WriteString(wire.input, request+"\n"); err != nil {
		return errOfficialCodexQuota
	}
	return nil
}

func (wire *officialQuotaWire) nextFrame() ([]byte, error) {
	frame, err := wire.output.ReadSlice('\n')
	if wire.budget.N == 0 || (err != nil && (err != io.EOF || len(frame) != 0)) {
		return nil, errOfficialCodexQuota
	}
	return frame, err
}

// An empty want means the peer must finish with EOF and no more replies.
func (wire *officialQuotaWire) receive(want string) (jsontext.Value, error) {
	for {
		frame, err := wire.nextFrame()
		if err == io.EOF && want == "" {
			return nil, nil
		}
		if err != nil {
			return nil, errOfficialCodexQuota
		}
		result, err := officialQuotaResult(frame, want)
		if err != nil || result != nil {
			return result, err
		}
	}
}

func officialQuotaResult(frame []byte, want string) (jsontext.Value, error) {
	fields, method, err := officialCodexFrame(frame)
	if err != nil || method != "" {
		return nil, err
	}
	result := fields["result"]
	if want == "" || string(fields["id"]) != want || fields["error"] != nil ||
		fields["params"] != nil || result.Kind() != '{' {
		return nil, errOfficialCodexQuota
	}
	return result, nil
}

func officialCodexFrame(frame []byte) (map[string]jsontext.Value, string, error) {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(frame, &fields); err != nil {
		return nil, "", errOfficialCodexQuota
	}
	method := fields["method"]
	core := []string{"jsonrpc", "id", "method", "params", "result", "error"}
	for key := range fields {
		if slices.Contains(core, key) {
			continue
		}
		if method == nil || slices.ContainsFunc(core, func(name string) bool { return strings.EqualFold(key, name) }) {
			return nil, "", errOfficialCodexQuota
		}
	}
	if version := fields["jsonrpc"]; version != nil && string(version) != `"2.0"` {
		return nil, "", errOfficialCodexQuota
	}
	if method != nil {
		var name string
		if fields["id"] != nil || fields["result"] != nil || fields["error"] != nil ||
			json.Unmarshal(method, &name) != nil || name == "" {
			return nil, "", errOfficialCodexQuota
		}
		return fields, name, nil
	}
	return fields, "", nil
}
