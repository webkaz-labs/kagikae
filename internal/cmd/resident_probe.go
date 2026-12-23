package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// Limits of the resident-daemon probe (docs/SECURITY.md § Resident processes).
const (
	defaultResidentProbeTimeout = 2 * time.Second
	// defaultResidentWaitTimeout covers a daemon that has just started: it asks its
	// backend for the workspace before it answers its first account/read
	// (docs/ADAPTERS.md § Resident processes, protocol).
	defaultResidentWaitTimeout = 10 * time.Second
	// residentProbeRetryInterval is the pause before the one repeat after an internal error.
	residentProbeRetryInterval = time.Second
	residentProbeMaxMsg        = 1 << 20

	// rpcInternalError is JSON-RPC's code for a failure inside the server, which the
	// daemon answers with when that question to its backend failed or was overtaken.
	rpcInternalError = -32603
)

// credentialReader returns the credential payload a probe compares the daemon
// with; ok is false when there is none to read.
type credentialReader func(context.Context) ([]byte, bool)

// residentProbeLimit bounds one probe: App.residentProbeTimeout, or the default.
func (app *App) residentProbeLimit() time.Duration {
	if app.residentProbeTimeout > 0 {
		return app.residentProbeTimeout
	}
	return defaultResidentProbeTimeout
}

// probeWait is how a probe waits for a daemon that has just started.
type probeWait int

const (
	// probePatient waits residentWaitLimit, repeats the probe once after an internal
	// error, and says so once the wait is longer than residentProbeLimit.
	probePatient probeWait = iota
	// probePatientSaid is probePatient for a run that has said so already.
	probePatientSaid
	// probeBrief is one connection within residentProbeLimit.
	probeBrief
)

// residentWaitLimit bounds the probes of askResidentDaemon and of the plan of a run
// that may restart the daemon, which a person waits for:
// App.residentWaitTimeout, or the default.
func (app *App) residentWaitLimit() time.Duration {
	return cmp.Or(app.residentWaitTimeout, defaultResidentWaitTimeout)
}

// unixDialer is the seam the daemon probe connects through: App.dialUnix, or
// the standard dialer.
func (app *App) unixDialer() wsrpc.Dialer {
	if app.dialUnix != nil {
		return app.dialUnix
	}
	return (&net.Dialer{}).DialContext
}

func (app *App) euid() int {
	if app.euidForTest != nil {
		return app.euidForTest()
	}
	return os.Geteuid()
}

// daemonProbe is what askResidentDaemon read: observed, one of the
// constants.ResidentObserved* tokens, and originated, whether the daemon's
// answer to initialize says the probe became its first client
// (adapter.ProbeOriginated). saidWait is whether it said that it waits.
type daemonProbe struct {
	observed             string
	originated, saidWait bool
}

// askResidentDaemon asks the managed daemon spec describes which account it
// holds and compares it with the account of the credential that credential
// returns, read only once the socket is known to exist. Only a run that may
// restart the daemon, and doctor --yes, call it: connecting has side effects on
// the daemon (docs/CLI.md § kae use Semantics, step 1). The caller derives spec
// once (h.ResidentDaemon) and uses the same one for a restart, so the two
// cannot resolve the home differently. Its observed token is one of:
//
//   - absent: the declared socket, or the target it links to, does not exist;
//   - unknown: the socket exists but kae could not read the daemon's answer, or
//     the credential names no account — the resolved socket is not a socket or
//     not owned by the current user (no connection is made then), the
//     connection is refused (a socket left behind by a daemon that exited), the
//     exchange failed, no answer came within residentWaitLimit or both were an
//     internal error, the answer is unreadable, or the credential is an
//     API-key login;
//   - matches / differs: the credential's account was read and the daemon
//     answered; a daemon that answers it holds no account differs.
//
// originated is read from the answer to initialize whenever one arrived, also
// when account/read then failed.
//
// It sends adapter.DaemonProbeRequests and nothing else, once more after an internal
// error (awaitDaemonReply), and no account, email,
// plan or user agent leaves it: the result is the token and the flag only.
func (app *App) askResidentDaemon(ctx context.Context, h adapter.ResidentHolder, spec adapter.DaemonSpec,
	credential credentialReader,
) daemonProbe {
	return app.compareResidentDaemon(ctx, h, spec, credential, false, probePatient)
}

// compareResidentDaemon is askResidentDaemon with the wait of choice. compareCodexUser
// also tells the users of one workspace apart.
func (app *App) compareResidentDaemon(ctx context.Context, h adapter.ResidentHolder, spec adapter.DaemonSpec,
	credential credentialReader, compareCodexUser bool, wait probeWait,
) daemonProbe {
	unknown := daemonProbe{observed: constants.ResidentObservedUnknown}
	socket, observed := socketOf(spec, app.euid())
	if observed != "" {
		return daemonProbe{observed: observed}
	}
	payload, ok := credential(ctx)
	if !ok {
		return unknown
	}
	want, ok := h.CredentialAccount(payload)
	if !ok {
		return unknown
	}

	// The connection goes to the resolved path the owner check examined, which
	// also keeps a long declared path from reaching the sun_path limit.
	reply, got := app.awaitDaemonReply(ctx, spec, socket, wait)
	if !reply.answered {
		return got
	}
	held, ok := h.ParseDaemonAccount(reply.result)
	if !ok {
		return got
	}
	got.observed = constants.ResidentObservedDiffers
	if held.Held && held.Account.Same(want) {
		got.observed = constants.ResidentObservedMatches
		if ad, ok := h.(codex.Codex); compareCodexUser && ok {
			target, targetKnown := ad.CapturedQuotaPrincipal(payload)
			current, currentKnown := ad.ParseOfficialQuotaPrincipal(reply.result)
			if targetKnown && currentKnown && !current.Same(target) {
				got.observed = constants.ResidentObservedDiffers
			}
		}
	}
	return got
}

// daemonReply is what one probe connection read. result is the account/read
// result, and answered is false without one; originated is read from the answer to
// initialize whenever one arrived, also when account/read then failed. retry is
// whether the daemon answered with an internal error, which can pass.
type daemonReply struct {
	result                      json.RawMessage
	originated, answered, retry bool
}

// awaitDaemonReply asks the daemon at socket, as wait says. A patient one waits for a
// slow answer on its one connection, and connects a second time after an internal
// error, once it has resolved the socket and checked its owner again. Every other
// ending settles it at once: an answer, another error, a refused or closed
// connection. got is what the probe read when reply is not answered: unknown, or what
// the socket reads when it is no longer the user's.
func (app *App) awaitDaemonReply(ctx context.Context, spec adapter.DaemonSpec, socket string, wait probeWait) (
	reply daemonReply, got daemonProbe,
) {
	limit := app.residentWaitLimit()
	if wait == probeBrief {
		limit = app.residentProbeLimit()
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	stopNote := func() bool { return false }
	if wait == probePatient {
		stopNote = sayDaemonWait(app.residentProbeLimit(), limit)
	}
	got.observed = constants.ResidentObservedUnknown
	reply = callDaemonProbe(ctx, app.unixDialer(), socket)
	got.originated = reply.originated
	if reply.retry && wait != probeBrief && pause(ctx, cmp.Or(app.residentRetryInterval, residentProbeRetryInterval)) {
		if again, observed := socketOf(spec, app.euid()); observed != "" {
			got.observed = observed
		} else {
			reply = callDaemonProbe(ctx, app.unixDialer(), again)
			got.originated = got.originated || reply.originated
		}
	}
	got.saidWait = stopNote()
	return reply, got
}

// sayDaemonWait says on stderr, after the given time, that kae waits up to limit for
// the daemon. stop ends that and reports whether it was said.
func sayDaemonWait(after, limit time.Duration) (stop func() (said bool)) {
	done := make(chan struct{})
	timer := time.AfterFunc(after, func() {
		defer close(done)
		notef("codex: waiting up to %d seconds for the managed daemon to say which account it uses", int(limit/time.Second))
	})
	return func() bool {
		if timer.Stop() {
			return false
		}
		<-done
		return true
	}
}

// callDaemonProbe sends adapter.DaemonProbeRequests to socket over dial, once. ctx
// must have a deadline.
func callDaemonProbe(ctx context.Context, dial wsrpc.Dialer, socket string) (reply daemonReply) {
	msgs, err := wsrpc.CallEach(ctx, dial, socket, adapter.DaemonProbeRequests(),
		[]int{adapter.DaemonProbeInitializeID, adapter.DaemonProbeResponseID}, residentProbeMaxMsg)
	// CallEach returns one entry per wanted id, whatever the error.
	if init, ok := rpcResult(msgs[0]); ok {
		reply.originated = adapter.ProbeOriginated(init)
	}
	if err != nil {
		return reply
	}
	reply.result, reply.answered = rpcResult(msgs[1])
	reply.retry = !reply.answered && rpcErrorCode(msgs[1]) == rpcInternalError
	return reply
}

// residentSocket is what a run that may not restart the daemon reads without
// connecting to it (docs/CLI.md § kae use Semantics, step 1): absent, present
// for a socket owned by the current user, or unknown for a declared path that
// resolves to anything else or cannot be resolved.
func (app *App) residentSocket(spec adapter.DaemonSpec) string {
	if _, observed := socketOf(spec, app.euid()); observed != "" {
		return observed
	}
	return constants.ResidentObservedPresent
}

// socketOf resolves spec's declared socket and checks that it is a socket uid
// owns. It returns the resolved path and "" when it is, and otherwise the token
// the daemon reads without a connection: absent, or unknown.
func socketOf(spec adapter.DaemonSpec, uid int) (socket, observed string) {
	socket, _, observed = socketInfoOf(spec, uid)
	return socket, observed
}

func socketInfoOf(spec adapter.DaemonSpec, uid int) (socket string, info os.FileInfo, observed string) {
	socket, absent, err := resolveDeclaredSocket(spec.Socket)
	if absent {
		return "", nil, constants.ResidentObservedAbsent
	}
	if err != nil {
		return "", nil, constants.ResidentObservedUnknown
	}
	info = ownedSocketInfo(socket, uid)
	if info == nil {
		return "", nil, constants.ResidentObservedUnknown
	}
	return socket, info, ""
}

// rpcResult returns the `result` member of a JSON-RPC response that carries no
// error; ok is false for anything else.
func rpcResult(msg []byte) (json.RawMessage, bool) {
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	// A member present as null is absent (encoding/json keeps the literal).
	if msg == nil || json.Unmarshal(msg, &reply) != nil || jsonMember(reply.Error) || !jsonMember(reply.Result) {
		return nil, false
	}
	return reply.Result, true
}

// rpcErrorCode returns the code of a JSON-RPC error response, 0 for anything else.
func rpcErrorCode(msg []byte) int {
	var reply struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(msg, &reply) != nil {
		return 0
	}
	return reply.Error.Code
}

// resolveDeclaredSocket resolves the symlinks of a daemon's declared socket
// path, as the probe and doctor's `daemon version` half both compare it.
// absent is true, with a nil error, when the path or the target it links to
// does not exist; err is any other failure to resolve it.
func resolveDeclaredSocket(declared string) (resolved string, absent bool, err error) {
	resolved, err = filepath.EvalSymlinks(declared)
	if errors.Is(err, fs.ErrNotExist) {
		return "", true, nil
	}
	return resolved, false, err
}

// sameSocket reports whether the socket a restart reported is the declared one:
// the same path, or two existing paths that resolve to the same one, as the
// probe resolves the declared socket (resolveDeclaredSocket).
func sameSocket(reported, declared string) bool {
	if filepath.Clean(reported) == filepath.Clean(declared) {
		return true
	}
	got, err := filepath.EvalSymlinks(reported)
	if err != nil {
		return false
	}
	want, absent, err := resolveDeclaredSocket(declared)
	return err == nil && !absent && got == want
}

// jsonMember reports whether a raw JSON-RPC member is present and not null.
func jsonMember(raw json.RawMessage) bool {
	return len(raw) != 0 && string(raw) != "null"
}

func ownedSocketInfo(path string, uid int) os.FileInfo {
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Type() != fs.ModeSocket {
		return nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int64(st.Uid) != int64(uid) {
		return nil
	}
	return info
}

// liveCredential returns a reader of ad's live credential in env, from
// whichever store the adapter resolves (auth.json or the keyring item), for
// askResidentDaemon. It reads what is live when called, not what a switch
// will leave: the probe before a switch is given the target's payload instead.
// ok is false when the store cannot be resolved or read, or holds nothing.
func liveCredential(ad adapter.Adapter, env adapter.Env) credentialReader {
	return func(ctx context.Context) ([]byte, bool) {
		specs, err := ad.Artifacts(ctx, env)
		if err != nil {
			return nil, false
		}
		var credential []artifact.Spec
		for _, sp := range specs {
			if !sp.IdentityOnly {
				credential = append(credential, sp)
			}
		}
		if len(credential) != 1 {
			return nil, false
		}
		live, err := artifact.ReadLive(ctx, env.Keychain(), credential[0])
		if err != nil || !live.Present {
			return nil, false
		}
		return live.Data, true
	}
}

// residentRestartCommand is the command a person types to restart the daemon
// spec describes, for every message that names that manual step (the switch's
// warnings, and doctor's resident_drift). It is the bare restart argv when the
// shell kae was started from resolves the same daemon; otherwise it prefixes
// the spec's environment (CODEX_HOME=<real home>), because a shell that exports
// a bound directory's or a global isolation's CODEX_HOME would otherwise
// restart that home's daemon (docs/SECURITY.md § Resident processes). Values
// are single-quoted like kae's other printed shell lines.
func (app *App) residentRestartCommand(h adapter.ResidentHolder, spec adapter.DaemonSpec) string {
	command := strings.Join(spec.Restart, " ")
	shell := app.Env
	if app.shellEnv != nil {
		shell = *app.shellEnv
	}
	if slices.Equal(h.ResidentDaemon(shell).Env, spec.Env) {
		return command
	}
	parts := make([]string, 0, len(spec.Env)+1)
	for _, kv := range spec.Env {
		key, value, _ := strings.Cut(kv, "=")
		parts = append(parts, key+"="+shellSingleQuote(value))
	}
	return strings.Join(append(parts, command), " ")
}
