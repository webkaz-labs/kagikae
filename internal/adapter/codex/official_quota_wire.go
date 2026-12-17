package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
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

// RenewalAnswerTimeout is how long codex lets the provider take to answer a
// login renewal (docs/ADAPTERS.md § Codex shared-config launch). Every wait before
// kae stops a server that may be renewing is longer.
const RenewalAnswerTimeout = 45 * time.Second

// A server whose input ends waits less than RenewalAnswerTimeout for a request
// in flight (30 seconds in 0.177.3). codexRenewalSettle keeps the input of a
// server kae stopped waiting for open past that timeout, and codexRenewalLimit
// is when a server that still has not exited is stopped: no renewal it began
// can be unanswered then.
const (
	codexRenewalSettle = RenewalAnswerTimeout + 5*time.Second
	codexRenewalLimit  = 5 * time.Minute
)

// RenewalLimit is codexRenewalLimit for the Desktop trials, which stop a process
// that long after its start (desktop/internal/runner/stdin_renewal.go).
const RenewalLimit = codexRenewalLimit

// runCodexToCompletion runs an App Server on a login it may renew. Within about
// five minutes of access expiry the server renews on its own, and the provider
// may already have replaced the login when kae stops waiting, so a guard that
// holds leases lets the server finish and save. A runner.ErrOwnedGroupStillRunning
// error means the server still runs in workdir.
func runCodexToCompletion(ctx context.Context, binary, workdir string, env, args []string, leases []*lock.Lock, exchange func(*officialQuotaWire) error) error {
	return runner.RunLeasedStdioRenewal(ctx, binary, workdir, env, args, leases, codexRenewalSettle, codexRenewalLimit, ownedCodexWireExchange(exchange))
}

// ReadOfficialCodexQuota starts the absolute executable in the caller's
// private work directory with an explicit environment for the standalone route.
// The server can renew the login it reads, so it runs to completion under
// leases; runner.ErrOwnedGroupStillRunning means workdir must stay.
func ReadOfficialCodexQuota(ctx context.Context, binary, workdir string, env []string, leases []*lock.Lock, authorize func(OfficialQuotaPrincipal) bool) (OfficialQuota, error) {
	if authorize == nil {
		return OfficialQuota{}, errOfficialCodexQuota
	}
	args := []string{"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false"}
	var quota OfficialQuota
	err := runCodexToCompletion(ctx, binary, workdir, env, args, leases, func(wire *officialQuotaWire) error {
		var err error
		quota, err = exchangeOfficialCodexQuota(ctx, wire.call, authorize)
		return err
	})
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return OfficialQuota{}, err
	}
	if err != nil {
		return OfficialQuota{}, errOfficialCodexQuota
	}
	return quota, nil
}

// ownedCodexWireExchange closes the server's input once no request is
// outstanding, which a runner that lets the server finish relies on.
func ownedCodexWireExchange(exchange func(*officialQuotaWire) error) func(io.WriteCloser, io.Reader) error {
	return func(input io.WriteCloser, output io.Reader) error {
		budget := &io.LimitedReader{R: output, N: officialCodexQuotaTotalLimit + 1}
		wire := officialQuotaWire{input: input, output: bufio.NewReaderSize(budget, officialCodexQuotaFrameLimit+1), budget: budget, processGroup: runner.OwnedOutputProcessGroup(output)}
		if err := exchange(&wire); err != nil {
			if !wire.outstanding {
				_ = input.Close()
			}
			return err
		}
		_ = input.Close()
		_, err := wire.receive("")
		return err
	}
}

// ReadManagedCodexQuota uses one new connection to an existing server. The
// caller's dialer must verify the identity of the connected peer. The
// second result reports whether the WebSocket upgrade completed.
func ReadManagedCodexQuota(ctx context.Context, dial wsrpc.Dialer, socket string, authorize func(OfficialQuotaPrincipal) bool) (OfficialQuota, bool, error) {
	var quota OfficialQuota
	connected, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		var err error
		quota, err = exchangeOfficialCodexQuota(ctx, call, authorize)
		return err
	})
	if err != nil {
		return OfficialQuota{}, connected, err
	}
	return quota, connected, nil
}

// ReadManagedCodexLogin reads the current account from a caller-verified
// server without requesting a refresh or a usage reading.
func ReadManagedCodexLogin(ctx context.Context, dial wsrpc.Dialer, socket string) (principal OfficialQuotaPrincipal, loginRequired bool, err error) {
	status, err := ReadManagedCodexStatus(ctx, dial, socket, nil, nil)
	return status.Principal, status.LoginRequired, err
}

type ManagedCodexStatus struct {
	Principal     OfficialQuotaPrincipal
	LoginRequired bool
	Quota         OfficialQuota
	Connected     bool
}

// ReadManagedCodexStatus optionally reads usage on the same connection after
// the caller authorizes the first account. Connected reports a successful
// WebSocket upgrade. Login evidence survives a quota error.
func ReadManagedCodexStatus(ctx context.Context, dial wsrpc.Dialer, socket string, authorize func(OfficialQuotaPrincipal) bool, beginQuota func() bool) (ManagedCodexStatus, error) {
	var status ManagedCodexStatus
	connected, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		result, err := readOfficialCodexAccount(call)
		if err != nil {
			return err
		}
		ad := Codex{}
		principal, valid := ad.ParseOfficialQuotaPrincipal(result)
		status.Principal = principal
		status.LoginRequired = ad.managedLoginRequired(result)
		if valid && authorize != nil && ctx.Err() == nil && authorize(principal) && ctx.Err() == nil && (beginQuota == nil || beginQuota()) {
			status.Quota, status.Principal, err = readVerifiedCodexLimits(ctx, call, principal)
		}
		return err
	})
	status.Connected = connected
	return status, err
}

type managedCodexRefreshError struct{}

func (managedCodexRefreshError) Error() string { return "managed Codex login refresh failed" }

type managedCodexBrowserRequired struct{}

func (managedCodexBrowserRequired) Error() string { return "managed Codex server requires sign-in" }

var ErrManagedCodexBrowserRequired managedCodexBrowserRequired

type managedCodexBrowserRequiredAfterRefresh struct{ managedCodexBrowserRequired }

func (managedCodexBrowserRequiredAfterRefresh) Unwrap() error { return ErrManagedCodexBrowserRequired }

var ErrManagedCodexBrowserRequiredAfterRefresh managedCodexBrowserRequiredAfterRefresh

// RefreshManagedCodexLogin verifies the cached grant before requesting renewal.
// The caller's dialer must verify the connected peer. An optional begin
// callback can refuse the request after the active grant is verified.
func RefreshManagedCodexLogin(ctx context.Context, dial wsrpc.Dialer, socket string, stored []byte, authorize func(OfficialQuotaPrincipal) bool, begin func(context.Context) bool) error {
	if dial == nil || authorize == nil || ctx.Err() != nil {
		return managedCodexRefreshError{}
	}
	var signIn managedRefreshSignIn
	_, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		var err error
		signIn, err = exchangeManagedCodexRefresh(ctx, call, false, stored, authorize, nil, begin)
		return err
	})
	if signIn == managedSignInAfterRefresh {
		return ErrManagedCodexBrowserRequiredAfterRefresh
	}
	if signIn == managedSignInBeforeRefresh {
		return ErrManagedCodexBrowserRequired
	}
	if err != nil {
		return managedCodexRefreshError{}
	}
	return nil
}

// RefreshIdleManagedCodexLogin starts one leased stdio writer in the caller's
// authoritative managed home and lets it finish when kae stops waiting. A clean
// signed-out reply before the refresh request is the only subprocess outcome
// that allows a browser fallback. runner.ErrOwnedGroupStillRunning means the
// server still runs in workdir, holding the leases, and may yet save a login.
func RefreshIdleManagedCodexLogin(ctx context.Context, binary, workdir string, env []string, leases []*lock.Lock, stored []byte, authorize, renewed func(OfficialQuotaPrincipal) bool) error {
	if authorize == nil || ctx.Err() != nil {
		return managedCodexRefreshError{}
	}
	args := []string{
		"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false",
		"-c", `cli_auth_credentials_store="file"`, "-c", "features.secret_auth_storage=false",
	}
	var signIn managedRefreshSignIn
	err := runCodexToCompletion(ctx, binary, workdir, env, args, leases, func(wire *officialQuotaWire) error {
		var err error
		signIn, err = exchangeManagedCodexRefresh(ctx, wire.call, true, stored, authorize, renewed, nil)
		return err
	})
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return err
	}
	if err != nil || ctx.Err() != nil || signIn == managedSignInAfterRefresh {
		return managedCodexRefreshError{}
	}
	if signIn == managedSignInBeforeRefresh {
		return ErrManagedCodexBrowserRequired
	}
	return nil
}

type managedRefreshSignIn uint8

const (
	managedSignInBeforeRefresh managedRefreshSignIn = iota + 1
	managedSignInAfterRefresh
)

func exchangeManagedCodexRefresh(ctx context.Context, call func(int, ...string) (jsontext.Value, error), verifyConfig bool, stored []byte, authorize, renewed func(OfficialQuotaPrincipal) bool, begin func(context.Context) bool) (managedRefreshSignIn, error) {
	failure := managedCodexRefreshError{}
	saved, known := parseQuotaLogin(stored)
	grant := readManagedLoginRevision(stored).grant
	if !known || grant == (adapter.ResidentAccount{}) {
		return 0, failure
	}
	if _, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_relogin","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
		return 0, failure
	}
	preamble := []string{`{"method":"initialized"}`}
	if verifyConfig {
		config, err := call(6, preamble[0], `{"id":6,"method":"config/read","params":{"includeLayers":false}}`)
		if err != nil || !officialCodexUsesFileStore(config) || ctx.Err() != nil {
			return 0, failure
		}
		preamble = nil
	}
	return refreshInitializedManagedCodex(ctx, call, preamble, grant, saved.owner, authorize, renewed, begin)
}

func refreshInitializedManagedCodex(ctx context.Context, call func(int, ...string) (jsontext.Value, error), preamble []string,
	grant adapter.ResidentAccount, owner chatGPTIdentity, authorize, renewed func(OfficialQuotaPrincipal) bool, begin func(context.Context) bool,
) (managedRefreshSignIn, error) {
	failure := managedCodexRefreshError{}
	// The cached list establishes the active login before account/read can
	// perform workspace discovery. Recheck it again before requesting renewal.
	matched, signedOut, err := readCachedManagedSession(call, 7, grant, owner, preamble...)
	if err != nil || (!matched && !signedOut) || ctx.Err() != nil {
		return 0, failure
	}
	ad := Codex{}
	before, err := call(2, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`)
	if err == nil && ad.managedLoginRequired(before) {
		if !signedOut {
			_, signedOut, err = readCachedManagedSession(call, 3, grant, owner)
		}
		if err == nil && signedOut && ctx.Err() == nil {
			return managedSignInBeforeRefresh, nil
		}
		return 0, failure
	}
	principal, ok := ad.ParseOfficialQuotaPrincipal(before)
	if err != nil || !matched || !ok || (!authorize(principal) && (renewed == nil || !renewed(principal))) {
		return 0, failure
	}
	matched, _, err = readCachedManagedSession(call, 3, grant, owner)
	if err != nil || !matched || ctx.Err() != nil {
		return 0, failure
	}
	if renewed != nil && renewed(principal) {
		return 0, nil
	}
	if !authorize(principal) || ctx.Err() != nil {
		return 0, failure
	}
	if begin != nil && (!begin(ctx) || !authorize(principal) || ctx.Err() != nil) {
		return 0, failure
	}
	result, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":true}}`)
	if err == nil && ad.managedLoginRequired(result) {
		return managedSignInAfterRefresh, nil
	}
	verified, ok := ad.ParseOfficialQuotaPrincipal(result)
	if err != nil || !ok || !principal.Same(verified) {
		return 0, failure
	}
	matched, _, err = readCachedManagedSession(call, 5, grant, owner)
	if err != nil || !matched || ctx.Err() != nil {
		return 0, failure
	}
	return 0, nil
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

func exchangeOfficialCodexQuota(ctx context.Context, call func(int, ...string) (jsontext.Value, error), authorize func(OfficialQuotaPrincipal) bool) (OfficialQuota, error) {
	if authorize == nil || ctx.Err() != nil {
		return OfficialQuota{}, errOfficialCodexQuota
	}
	ad := Codex{}
	before, err := readOfficialCodexAccount(call)
	principal, ok := ad.ParseOfficialQuotaPrincipal(before)
	if err != nil || !ok || ctx.Err() != nil || !authorize(principal) || ctx.Err() != nil {
		return OfficialQuota{}, errOfficialCodexQuota
	}
	quota, _, err := readVerifiedCodexLimits(ctx, call, principal)
	return quota, err
}

// The ordinary-usage value is accepted only inside the same account bracket
// as the windows: the result's workspace and both account reads must agree.
func readVerifiedCodexLimits(ctx context.Context, call func(int, ...string) (jsontext.Value, error), principal OfficialQuotaPrincipal) (OfficialQuota, OfficialQuotaPrincipal, error) {
	ad := Codex{}
	result, err := call(3, `{"id":3,"method":"account/rateLimits/read"}`)
	if err != nil || ctx.Err() != nil {
		return OfficialQuota{}, principal, errOfficialCodexQuota
	}
	after, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":false}}`)
	verified, ok := ad.ParseOfficialQuotaPrincipal(after)
	if err != nil || !ok || !principal.Same(verified) {
		return OfficialQuota{}, verified, errOfficialCodexQuota
	}
	quota, ok := ad.ParseOfficialQuota(result, principal.Workspace)
	if !ok {
		return OfficialQuota{}, verified, errOfficialCodexQuota
	}
	return quota, verified, nil
}

type officialQuotaWire struct {
	input        io.Writer
	output       *bufio.Reader
	budget       *io.LimitedReader
	processGroup int
	// outstanding reports a request the server has not answered.
	outstanding bool
}

func (wire *officialQuotaWire) call(id int, requests ...string) (jsontext.Value, error) {
	wire.outstanding = true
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
		fields, method, err := officialCodexFrame(frame)
		if err != nil {
			return nil, err
		}
		if method != "" {
			continue
		}
		if want != "" && string(fields["id"]) == want {
			wire.outstanding = false
		}
		return officialReplyResult(fields, want)
	}
}

func officialQuotaResult(frame []byte, want string) (jsontext.Value, error) {
	fields, method, err := officialCodexFrame(frame)
	if err != nil || method != "" {
		return nil, err
	}
	return officialReplyResult(fields, want)
}

func officialReplyResult(fields map[string]jsontext.Value, want string) (jsontext.Value, error) {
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
