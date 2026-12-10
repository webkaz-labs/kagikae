package cmd

import (
	"cmp"
	"context"
	"net"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// Bounds of the Claude switch receipt (docs/CLI.md § `kae use ... --json`
// (the switch report)).
const (
	claudeAdoptionWindow   = 24 * time.Hour
	claudeAdoptionSessions = 32
)

// switchAdoption is what an applied shared switch keeps for its session
// adoption receipt (docs/CLI.md § Session adoption after a switch): the
// commit time and the tool's first evidence. It never reaches the report.
type switchAdoption struct {
	switchedAt time.Time
	// claude is the sessions the bridge recorded before the switch.
	claude []state.ClaudeAdoptionSession
	// targetLogin is the target credential's Codex login digest, "" when it
	// has none.
	targetLogin string
	// probe is the Codex post-switch check's probe, nil when it recorded none.
	probe *state.CodexAdoptionProbe
}

// adoptionEvidence is the evidence read before the switch writes anything.
type adoptionEvidence struct {
	claude      []state.ClaudeAdoptionSession
	targetLogin string
}

// adoptionBeforeSwitch reads, per planned Claude or Codex tool, what the
// receipt needs from before the switch: the Claude sessions the statusline
// bridge saw in the 24 hours before now, newest first and at most 32, with
// their values, and the Codex target's login digest.
func (app *App) adoptionBeforeSwitch(ctx context.Context, be secret.Backend, plans []toolPlan) map[string]adoptionEvidence {
	evidence := map[string]adoptionEvidence{}
	now := app.Now()
	for _, plan := range plans {
		switch plan.Tool {
		case constants.ToolClaude:
			records, _ := claudeadapter.ReadStatuslineSessions(app.Paths.StateDir)
			records = slices.DeleteFunc(slices.Clone(records), func(r claudeadapter.SessionRecord) bool {
				return r.SeenAt.After(now) || now.Sub(r.SeenAt) > claudeAdoptionWindow
			})
			slices.SortStableFunc(records, func(a, b claudeadapter.SessionRecord) int { return b.SeenAt.Compare(a.SeenAt) })
			sessions := []state.ClaudeAdoptionSession{}
			for _, r := range records[:min(len(records), claudeAdoptionSessions)] {
				sessions = append(sessions, state.ClaudeAdoptionSession{
					SessionID: r.SessionID, FiveHourResetsAt: r.FiveHourResetsAt, SevenDayResetsAt: r.SevenDayResetsAt,
				})
			}
			evidence[plan.Tool] = adoptionEvidence{claude: sessions}
		case constants.ToolCodex:
			var digest string
			if payload, ok := snapshotCredential(be, plan)(ctx); ok {
				digest, _ = (codex.Codex{}).CredentialLoginDigest(payload)
			}
			evidence[plan.Tool] = adoptionEvidence{targetLogin: digest}
		}
	}
	return evidence
}

// adoptionAfterApply starts each applied Claude or Codex result's adoption at
// switchedAt. A Claude switch with recorded sessions is pending; a Codex one
// stays unverified until settleSessionAdoption runs its post-switch check.
func adoptionAfterApply(results []switchResult, evidence map[string]adoptionEvidence, switchedAt time.Time) {
	for i := range results {
		res := &results[i]
		ev, ok := evidence[res.Tool]
		if !ok {
			continue
		}
		res.adoption = &switchAdoption{switchedAt: switchedAt.UTC(), claude: ev.claude, targetLogin: ev.targetLogin}
		res.SessionAdoption = constants.SwitchSessionAdoptionUnverified
		if res.Tool == constants.ToolClaude && len(ev.claude) > 0 {
			res.SessionAdoption = constants.SwitchSessionAdoptionPending
		}
	}
}

// settleSessionAdoption runs the Codex post-switch check (docs/CLI.md § kae
// use Semantics, step 4) once the resident reconcile has settled, and records
// every applied result's receipt in state.json. It runs once per switch.
func (app *App) settleSessionAdoption(ctx context.Context, results []switchResult, mode residentMode) {
	pending := false
	for i := range results {
		res := &results[i]
		if res.adoption == nil {
			continue
		}
		pending = true
		if res.Tool == constants.ToolCodex {
			res.SessionAdoption = app.codexPostSwitchCheck(ctx, res, mode)
		}
	}
	if !pending {
		return
	}
	_, err := app.mutateState(func(st *state.State) {
		if st.SessionAdoption == nil {
			st.SessionAdoption = &state.SessionAdoption{}
		}
		receipts := st.SessionAdoption
		for _, res := range results {
			a := res.adoption
			if a == nil {
				continue
			}
			switch res.Tool {
			case constants.ToolClaude:
				// A concurrent later switch of the tool keeps its own receipt.
				if receipts.Claude == nil || !receipts.Claude.SwitchedAt.After(a.switchedAt) {
					receipts.Claude = &state.ClaudeAdoptionReceipt{SwitchedAt: a.switchedAt, Account: res.Account, Sessions: a.claude}
				}
			case constants.ToolCodex:
				if receipts.Codex == nil || !receipts.Codex.SwitchedAt.After(a.switchedAt) {
					receipts.Codex = &state.CodexAdoptionReceipt{SwitchedAt: a.switchedAt, Account: res.Account, TargetLogin: a.targetLogin, Probe: a.probe}
				}
			}
		}
	})
	if err != nil {
		warnf("could not record the open-session check of this switch; later session readings cannot report adoption")
	}
}

// codexPostSwitchCheck is the session_adoption of an applied Codex switch,
// read from what the reconcile observed and did, and the receipt's probe.
// It never connects to a daemon kae's own restart started, and connects only
// when step 1 connected and kae did not restart the daemon.
func (app *App) codexPostSwitchCheck(ctx context.Context, res *switchResult, mode residentMode) string {
	var daemon *residentEntry
	for i := range res.Residents {
		if res.Residents[i].Kind == constants.ResidentKindDaemon {
			daemon = &res.Residents[i]
		}
	}
	if daemon == nil || mode.stance() != stanceAct {
		return constants.SwitchSessionAdoptionUnverified
	}
	spec := (codex.Codex{}).ResidentDaemon(app.Env)
	a := res.adoption
	switch daemon.Observed {
	case constants.ResidentObservedMatches, constants.ResidentObservedDiffers:
	case constants.ResidentObservedUnknown:
		return constants.SwitchSessionAdoptionUnknown
	default:
		// absent: no managed daemon socket.
		return constants.SwitchSessionAdoptionUnverified
	}
	switch daemon.Outcome {
	case constants.ResidentOutcomeRestarted:
		// The new daemon read the login on disk when it started; connecting
		// would make kae its first client.
		generation := app.codexDaemonPIDGeneration(spec)
		if generation == "" {
			return constants.SwitchSessionAdoptionUnknown
		}
		a.probe = &state.CodexAdoptionProbe{At: app.Now().UTC(), Generation: generation, Login: a.targetLogin}
	case constants.ResidentOutcomeNone:
		probe, originated := app.codexAdoptionProbe(ctx, spec)
		if originated {
			warnMessage(probeOriginatorMessage(app.residentRestartCommand(codex.Codex{}, spec)))
		}
		if probe == nil {
			return constants.SwitchSessionAdoptionUnknown
		}
		// The bracket's lower bound is the end of the exchange.
		probe.At = app.Now().UTC()
		a.probe = probe
	default:
		// restart_pending, restart_unverified, restart_failed.
		return constants.SwitchSessionAdoptionUnknown
	}
	if a.targetLogin == "" || a.probe.Login == "" {
		return constants.SwitchSessionAdoptionUnknown
	}
	return constants.SwitchSessionAdoptionPending
}

// codexDaemonPIDGeneration is the process generation of the daemon behind
// spec's socket from the stock PID records alone, without connecting and
// without running codex: the one live process either record names. It is ""
// when neither or both name a live process. A wrong record cannot settle
// adoption: the manual reading compares it with the peer of its own
// connections and reads server_replaced on a mismatch.
func (app *App) codexDaemonPIDGeneration(spec adapter.DaemonSpec) string {
	socket, observed := socketOf(spec, app.euid())
	if observed != "" {
		return ""
	}
	legacy, current := codex.ManagedDaemonPIDFiles(spec)
	found := ""
	for _, path := range []string{legacy, current} {
		pid := codex.ReadManagedDaemonPID(path)
		if pid == 0 {
			continue
		}
		generation := runner.CodexAppServerGeneration(socket, pid)
		if generation == "" {
			continue
		}
		if found != "" && found != generation {
			return ""
		}
		found = generation
	}
	return found
}

func (app *App) peerGeneration(socket string, conn net.Conn) string {
	if app.codexPeerGeneration != nil {
		return app.codexPeerGeneration(socket, conn)
	}
	return runner.CodexAppServerPeerGeneration(socket, conn)
}

// generationDialer dials through app.unixDialer and records the peer process
// generation of the connection in *generation.
func (app *App) generationDialer(generation *string) wsrpc.Dialer {
	dial := app.unixDialer()
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err == nil {
			*generation = app.peerGeneration(address, conn)
		}
		return conn, err
	}
}

// codexAdoptionProbe is one more credential-probe connection to the daemon
// behind spec: the fixed initialize and account/read sequence, then
// disconnect. It reads no credential. The probe carries the peer generation
// and the login digest of the answer ("" for a daemon without a readable
// login), and its At is when the connection started; nil is a probe without
// an answer. originated reports that it became the daemon's first client.
func (app *App) codexAdoptionProbe(ctx context.Context, spec adapter.DaemonSpec) (probe *state.CodexAdoptionProbe, originated bool) {
	socket, observed := socketOf(spec, app.euid())
	if observed != "" {
		return nil, false
	}
	started := app.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	var generation string
	msgs, err := wsrpc.CallEach(ctx, app.generationDialer(&generation), socket, adapter.DaemonProbeRequests(),
		[]int{adapter.DaemonProbeInitializeID, adapter.DaemonProbeResponseID}, residentProbeMaxMsg)
	if result, ok := rpcResult(msgs[0]); ok {
		originated = adapter.ProbeOriginated(result)
	}
	if err != nil || generation == "" {
		return nil, originated
	}
	result, ok := rpcResult(msgs[1])
	if !ok {
		return nil, originated
	}
	digest, answered := (codex.Codex{}).DaemonLoginDigest(result)
	if !answered {
		return nil, originated
	}
	return &state.CodexAdoptionProbe{At: started, Generation: generation, Login: digest}, originated
}

// adoptionRow is a row's `adoption` object; adoptionSummary is the report's.
type adoptionRow struct {
	State      string     `json:"state"`
	Reason     string     `json:"reason,omitempty"`
	EvidenceAt *time.Time `json:"evidence_at,omitempty"`
}

type adoptionSummary struct {
	Account    string    `json:"account"`
	SwitchedAt time.Time `json:"switched_at"`
	State      string    `json:"state"`
}

func rowOf(d sessionadoption.Decision) *adoptionRow {
	row := &adoptionRow{State: string(d.State), Reason: string(d.Reason)}
	if !d.EvidenceAt.IsZero() {
		at := d.EvidenceAt.UTC()
		row.EvidenceAt = &at
	}
	return row
}

func summaryOf(account string, switchedAt time.Time, rows []*adoptionRow) *adoptionSummary {
	states := []sessionadoption.State{}
	for _, row := range rows {
		if row != nil {
			states = append(states, sessionadoption.State(row.State))
		}
	}
	return &adoptionSummary{Account: account, SwitchedAt: switchedAt.UTC(), State: sessionadoption.Report(states)}
}

// adoptionReceipts reads the receipts without a lock; an unreadable state has
// none.
func (app *App) adoptionReceipts() state.SessionAdoption {
	st, err := app.loadState()
	if err != nil || st.SessionAdoption == nil {
		return state.SessionAdoption{}
	}
	return *st.SessionAdoption
}

func claudeFingerprint(five, week int64) sessionadoption.Fingerprint {
	f := sessionadoption.Fingerprint{}
	if five > 0 {
		f.FiveHour = &sessionadoption.Window{ResetsAt: five}
	}
	if week > 0 {
		f.SevenDay = &sessionadoption.Window{ResetsAt: week}
	}
	return f
}

// claudeTargetWindows is the target account's windows from its account-owned
// statusline record, read offline: the saved identity digest from the account
// metadata only, never the secret store.
func (app *App) claudeTargetWindows(name string) sessionadoption.Fingerprint {
	if !config.ValidName(name) {
		return sessionadoption.Fingerprint{}
	}
	dir := app.Paths.AccountDir(constants.ToolClaude, name)
	acc, found, err := account.Load(dir)
	if err != nil || !found || acc.Tool != constants.ToolClaude || acc.Name != name || acc.ClaudeIdentityDigest == "" {
		return sessionadoption.Fingerprint{}
	}
	reading, ok := (claudeadapter.Claude{}).LocalStatuslineUsage(dir, acc.ClaudeIdentityDigest, acc.CapturedAt, app.Now())
	if !ok {
		return sessionadoption.Fingerprint{}
	}
	var five, week int64
	for _, w := range reading.Windows {
		if w.ResetsAt.IsZero() {
			continue
		}
		switch w.ID {
		case constants.UsageWindowFiveHour:
			five = w.ResetsAt.Unix()
		case constants.UsageWindowSevenDay:
			week = w.ResetsAt.Unix()
		}
	}
	return claudeFingerprint(five, week)
}

// claudeSessionAdoption decides each recorded session the receipt covers.
// A value counts as evidence once it was first seen after the switch: the
// previous distinct value, then the last one.
func claudeSessionAdoption(receipt *state.ClaudeAdoptionReceipt, record claudeadapter.SessionRecord, target sessionadoption.Fingerprint) *adoptionRow {
	i := slices.IndexFunc(receipt.Sessions, func(s state.ClaudeAdoptionSession) bool { return s.SessionID == record.SessionID })
	if i < 0 {
		return nil
	}
	before := receipt.Sessions[i]
	outgoing := claudeFingerprint(before.FiveHourResetsAt, before.SevenDayResetsAt).Open(receipt.SwitchedAt)
	var callbacks []sessionadoption.Callback
	if p := record.Previous; p != nil {
		callbacks = append(callbacks, sessionadoption.Callback{
			SessionID: record.SessionID, At: p.ChangedAt,
			Windows: claudeFingerprint(p.FiveHourResetsAt, p.SevenDayResetsAt),
		})
	}
	callbacks = append(callbacks, sessionadoption.Callback{
		SessionID: record.SessionID, At: record.ChangedAt,
		Windows: claudeFingerprint(record.FiveHourResetsAt, record.SevenDayResetsAt),
	})
	slices.SortStableFunc(callbacks, func(a, b sessionadoption.Callback) int { return cmp.Compare(a.At.UnixNano(), b.At.UnixNano()) })
	return rowOf(sessionadoption.ClaudeSession(record.SessionID, receipt.SwitchedAt, outgoing, target, callbacks, sessionadoption.ClaudeTolerance))
}

// codexProbeOf converts a receipt probe for the decision.
func codexProbeOf(p *state.CodexAdoptionProbe) *sessionadoption.Probe {
	if p == nil {
		return nil
	}
	return &sessionadoption.Probe{Generation: p.Generation, At: p.At, Login: sessionadoption.Login(p.Login)}
}

func codexTurnsOf(turns []codex.SessionTurn) []sessionadoption.Turn {
	out := make([]sessionadoption.Turn, 0, len(turns))
	for _, t := range turns {
		out = append(out, sessionadoption.Turn{StartedAt: t.StartedAt, CompletedAt: t.CompletedAt, Status: t.Status})
	}
	return out
}
