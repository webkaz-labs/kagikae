package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// switchAdoption is what an applied shared Claude or Codex switch keeps for
// session adoption (docs/CLI.md § Session adoption after a switch): the
// evidence read before the switch writes anything and the switch time. It
// never reaches the report.
type switchAdoption struct {
	switchedAt time.Time
	// claude is the sessions the bridge recorded before the switch.
	claude []state.ClaudeAdoptionSession
	// openSessions is how many sessions ran in the Claude session registry
	// when the bridge had recorded none; nil when it was not read or not
	// readable.
	openSessions *int
	// targetLogin is the target credential's Codex login digest, "" when it
	// has none.
	targetLogin string
	// check is true when the run may connect to the daemon (the act stance).
	// A run that may not reads a socket it cannot resolve as unknown without
	// connecting; that is not a failed check, so it stays unverified.
	check bool
}

// adoptionBeforeSwitch reads, per planned Claude or Codex tool, what the
// receipt needs from before the switch: the Claude sessions the statusline
// bridge saw recently (claudeadapter.RecentStatuslineSessions), newest
// first, with their values, or without any the count of running registry
// sessions, and the Codex target's login digest.
func (app *App) adoptionBeforeSwitch(ctx context.Context, be secret.Backend, plans []toolPlan, mode residentMode) map[string]*switchAdoption {
	adoption := map[string]*switchAdoption{}
	for _, plan := range plans {
		switch plan.Tool {
		case constants.ToolClaude:
			sessions := []state.ClaudeAdoptionSession{}
			for _, r := range claudeadapter.RecentStatuslineSessions(app.Paths.StateDir, app.Now()) {
				sessions = append(sessions, state.ClaudeAdoptionSession{
					SessionID: r.SessionID, FiveHourResetsAt: r.FiveHourResetsAt, SevenDayResetsAt: r.SevenDayResetsAt,
				})
			}
			a := &switchAdoption{claude: sessions}
			if len(sessions) == 0 {
				if registry := app.readClaudeRegistry(); registry.Complete() {
					a.openSessions = new(len(registry.Sessions))
				}
			}
			adoption[plan.Tool] = a
		case constants.ToolCodex:
			var digest string
			if payload, ok := snapshotCredential(be, plan)(ctx); ok {
				digest, _ = (codex.Codex{}).CredentialLoginDigest(payload)
			}
			adoption[plan.Tool] = &switchAdoption{targetLogin: digest, check: mode.stance() == stanceAct}
		}
	}
	return adoption
}

// adoptionReceipts stamps each adoption with switchedAt and returns the
// state edit that records their receipts; the switch makes it in the same
// state write as the active accounts (saveActiveWith), so a receipt exists
// exactly when its switch is recorded. switchedAt is taken before the switch
// writes the first credential store, so a Claude value of the new login can
// only be first seen after it; a Codex turn's lower bound is the later of it
// and the first probe, which is always after the writes. A Codex receipt
// starts without a probe: the post-switch check adds it
// (settleSessionAdoption).
func adoptionReceipts(adoption map[string]*switchAdoption, accounts map[string]string, switchedAt time.Time) func(*state.State) {
	for _, a := range adoption {
		a.switchedAt = switchedAt.UTC()
	}
	return func(st *state.State) {
		if len(adoption) == 0 {
			return
		}
		if st.SessionAdoption == nil {
			st.SessionAdoption = &state.SessionAdoption{}
		}
		if a := adoption[constants.ToolClaude]; a != nil {
			st.SessionAdoption.Claude = &state.ClaudeAdoptionReceipt{
				SwitchedAt: a.switchedAt, Account: accounts[constants.ToolClaude], Sessions: a.claude,
			}
		}
		if a := adoption[constants.ToolCodex]; a != nil {
			st.SessionAdoption.Codex = &state.CodexAdoptionReceipt{
				SwitchedAt: a.switchedAt, Account: accounts[constants.ToolCodex], TargetLogin: a.targetLogin,
			}
		}
	}
}

// adoptionAfterApply starts each applied Claude or Codex result's adoption. A
// Claude switch with recorded sessions is pending; a Codex one stays
// unverified until settleSessionAdoption runs its post-switch check.
func adoptionAfterApply(results []switchResult, adoption map[string]*switchAdoption) {
	for i := range results {
		res := &results[i]
		a, ok := adoption[res.Tool]
		if !ok {
			continue
		}
		res.adoption = a
		res.SessionAdoption = constants.SwitchSessionAdoptionUnverified
		if res.Tool == constants.ToolClaude && len(a.claude) > 0 {
			res.SessionAdoption = constants.SwitchSessionAdoptionPending
		}
		if res.SessionAdoption == constants.SwitchSessionAdoptionUnverified {
			res.OpenSessions = a.openSessions
		}
	}
}

// settleSessionAdoption runs the Codex post-switch check (docs/CLI.md § kae
// use Semantics, step 4) right after the result's daemon restart, and adds
// its probe to the receipt the switch recorded. A probe that cannot be added
// leaves the switch unknown.
func (app *App) settleSessionAdoption(ctx context.Context, res *switchResult) {
	a := res.adoption
	if a == nil || res.Tool != constants.ToolCodex {
		return
	}
	probe, adoption := app.codexPostSwitchCheck(ctx, res)
	res.SessionAdoption = adoption
	if probe != nil && !app.recordCodexProbe(res.Account, a.switchedAt, probe) {
		res.SessionAdoption = constants.SwitchSessionAdoptionUnknown
	}
}

// recordCodexProbe adds probe to the Codex receipt of the switch to account at
// switchedAt while that receipt is still the applicable one. It reports
// whether it did.
func (app *App) recordCodexProbe(account string, switchedAt time.Time, probe *state.CodexAdoptionProbe) bool {
	recorded := false
	_, err := app.mutateState(func(st *state.State) {
		if st.SessionAdoption == nil || st.Active[constants.ToolCodex] != account {
			return
		}
		c := st.SessionAdoption.Codex
		if c == nil || c.Account != account || !c.SwitchedAt.Equal(switchedAt) {
			return
		}
		c.Probe = probe
		recorded = true
	})
	if err != nil {
		warnf("could not record the post-switch check of this switch; kae sessions codex reports its sessions unverified")
		return false
	}
	return recorded
}

// codexPostSwitchCheck is the session_adoption of an applied Codex switch and
// the probe its receipt records (nil for none), read from what the reconcile
// observed and did. It never connects to a daemon kae's own restart started,
// and connects only when step 1 connected, kae did not restart the daemon,
// and the target has a login to compare.
func (app *App) codexPostSwitchCheck(ctx context.Context, res *switchResult) (*state.CodexAdoptionProbe, string) {
	a := res.adoption
	var daemon *residentEntry
	for i := range res.Residents {
		if res.Residents[i].Kind == constants.ResidentKindDaemon {
			daemon = &res.Residents[i]
		}
	}
	if daemon == nil || !a.check || a.targetLogin == "" {
		// Without a target login no probe can be compared, so none is made.
		return nil, constants.SwitchSessionAdoptionUnverified
	}
	spec := (codex.Codex{}).ResidentDaemon(app.Env)
	switch daemon.Observed {
	case constants.ResidentObservedMatches, constants.ResidentObservedDiffers:
	case constants.ResidentObservedUnknown:
		return nil, constants.SwitchSessionAdoptionUnknown
	default:
		// absent: no managed daemon socket.
		return nil, constants.SwitchSessionAdoptionUnverified
	}
	var probe *state.CodexAdoptionProbe
	switch daemon.Outcome {
	case constants.ResidentOutcomeRestarted:
		// The new daemon read the login on disk when it started; connecting
		// would make kae its first client.
		generation := app.codexDaemonPIDGeneration(spec)
		if generation == "" {
			return nil, constants.SwitchSessionAdoptionUnknown
		}
		probe = &state.CodexAdoptionProbe{At: app.Now().UTC(), Generation: generation, Login: a.targetLogin}
	case constants.ResidentOutcomeNone:
		probe = app.codexAdoptionProbe(ctx, spec)
		if probe == nil {
			return nil, constants.SwitchSessionAdoptionUnknown
		}
		// The bracket's lower bound is the end of the exchange.
		probe.At = app.Now().UTC()
	default:
		// restart_pending, restart_unverified, restart_failed.
		return nil, constants.SwitchSessionAdoptionUnknown
	}
	if probe.Login == "" {
		// The daemon answered without a readable login: the reading reports
		// probe_failed for every conversation.
		return probe, constants.SwitchSessionAdoptionUnknown
	}
	return probe, constants.SwitchSessionAdoptionPending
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
		generation := codexPIDGeneration(socket, path)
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

// codexAdoptionProbe is one more credential-probe connection to the daemon
// behind spec: the fixed initialize and account/read sequence, then
// disconnect. It reads no credential. The probe carries the peer generation
// and the login digest of the answer ("" for a daemon without a readable
// login), and its At is when the connection started; nil is a probe without
// an answer or whose peer could not be identified. A probe that became the
// daemon's first client says so with the probe's warning.
func (app *App) codexAdoptionProbe(ctx context.Context, spec adapter.DaemonSpec) *state.CodexAdoptionProbe {
	socket, observed := socketOf(spec, app.euid())
	if observed != "" {
		return nil
	}
	started := app.Now().UTC()
	var generation string
	ctx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	reply := callDaemonProbe(ctx, runner.CaptureCodexAppServerPeer(app.unixDialer(), &generation), socket)
	if reply.originated {
		warnMessage(probeOriginatorMessage(app.residentRestartCommand(codex.Codex{}, spec)))
	}
	if !reply.answered || generation == "" {
		return nil
	}
	digest, ok := (codex.Codex{}).DaemonLoginDigest(reply.result)
	if !ok {
		return nil
	}
	return &state.CodexAdoptionProbe{At: started, Generation: generation, Login: digest}
}

// adoptionSummary is a session report's `adoption` object.
type adoptionSummary struct {
	Account    string                `json:"account"`
	SwitchedAt time.Time             `json:"switched_at"`
	State      sessionadoption.State `json:"state"`
}

func summaryOf(account string, switchedAt time.Time, rows []*sessionadoption.Row) *adoptionSummary {
	return &adoptionSummary{Account: account, SwitchedAt: switchedAt.UTC(), State: sessionadoption.Report(rows)}
}

// applicableReceipts reads the receipts without a lock and keeps each only
// while its account is still the tool's active account: a later rollback,
// login, capture, rename or removal makes it describe a switch that no longer
// holds. An unreadable state has none.
func (app *App) applicableReceipts() state.SessionAdoption {
	st, err := app.loadState()
	if err != nil || st.SessionAdoption == nil {
		return state.SessionAdoption{}
	}
	receipts := *st.SessionAdoption
	if c := receipts.Claude; c != nil && st.Active[constants.ToolClaude] != c.Account {
		receipts.Claude = nil
	}
	if c := receipts.Codex; c != nil && st.Active[constants.ToolCodex] != c.Account {
		receipts.Codex = nil
	}
	return receipts
}

// claudeTargetWindows is the target account's windows from its account-owned
// statusline record, read offline: the saved identity digest from the account
// metadata only, never the secret store. A disputed window still gives its
// reset time: the dispute withholds only the percentage.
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
	for _, c := range reading.Conflicts {
		if c.Reason != constants.QuotaStatuslineConflict || c.ResetsAt.IsZero() {
			continue
		}
		switch {
		case c.ID == constants.UsageWindowFiveHour && five == 0:
			five = c.ResetsAt.Unix()
		case c.ID == constants.UsageWindowSevenDay && week == 0:
			week = c.ResetsAt.Unix()
		}
	}
	return sessionadoption.Fingerprint{FiveHour: five, SevenDay: week}
}

// claudeSessionAdoption decides each recorded session the receipt covers.
// A value counts as evidence once it was first seen after the switch: the
// previous distinct value, then the last one.
func claudeSessionAdoption(receipt *state.ClaudeAdoptionReceipt, record claudeadapter.SessionRecord, target sessionadoption.Fingerprint) *sessionadoption.Row {
	i := slices.IndexFunc(receipt.Sessions, func(s state.ClaudeAdoptionSession) bool { return s.SessionID == record.SessionID })
	if i < 0 {
		return nil
	}
	before := receipt.Sessions[i]
	outgoing := sessionadoption.Fingerprint{FiveHour: before.FiveHourResetsAt, SevenDay: before.SevenDayResetsAt}.Open(receipt.SwitchedAt)
	var callbacks []sessionadoption.Callback
	// The previous distinct value was first seen before the current one.
	if p := record.Previous; p != nil {
		callbacks = append(callbacks, sessionadoption.Callback{
			At: p.ChangedAt, Windows: sessionadoption.Fingerprint{FiveHour: p.FiveHourResetsAt, SevenDay: p.SevenDayResetsAt},
		})
	}
	callbacks = append(callbacks, sessionadoption.Callback{
		At: record.ChangedAt, Windows: sessionadoption.Fingerprint{FiveHour: record.FiveHourResetsAt, SevenDay: record.SevenDayResetsAt},
	})
	return sessionadoption.ClaudeSession(receipt.SwitchedAt, outgoing, target, callbacks, sessionadoption.ClaudeTolerance).Row()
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

// adoptionRowText is a row's adoption for human output; it names no account.
func adoptionRowText(row *sessionadoption.Row) string {
	switch row.State {
	case constants.AdoptionPending:
		if row.Reason == constants.AdoptionReasonAccountChoice {
			return l10n.Sprintf("new login: waiting for the next request; may be stopped at Claude's account choice")
		}
		return l10n.Sprintf("new login: waiting for the next request")
	case constants.AdoptionAdopted:
		return l10n.Sprintf("new login: used by a later request")
	case constants.AdoptionNotAdopted:
		return l10n.Sprintf("new login: not used; restart the daemon or resume the conversation")
	default:
		return l10n.Sprintf("new login: unknown (%s); check the account the conversation uses", adoptionReasonText(row.Reason))
	}
}

func adoptionReasonText(reason sessionadoption.Reason) string {
	switch reason {
	case constants.AdoptionReasonIndistinguishable:
		return l10n.Sprintf("both accounts show the same reset times")
	case constants.AdoptionReasonNoWindow:
		return l10n.Sprintf("an account has no usable window")
	case constants.AdoptionReasonServerReplaced:
		return l10n.Sprintf("another daemon process answered")
	case constants.AdoptionReasonLoginMoved:
		return l10n.Sprintf("the daemon's login changed between the checks")
	default:
		return l10n.Sprintf("a check had no answer")
	}
}

// printAdoptionSummary is the report-level adoption line: the target account
// the switch report already named, the switch time and the state.
func printAdoptionSummary(summary *adoptionSummary) {
	if summary == nil {
		return
	}
	var state string
	switch summary.State {
	case constants.AdoptionPending:
		state = l10n.Sprintf("waiting for the next request")
	case constants.AdoptionAdopted:
		state = l10n.Sprintf("used by later requests")
	case constants.AdoptionNotAdopted:
		state = l10n.Sprintf("a conversation still uses the previous login")
	case constants.AdoptionUnknown:
		state = l10n.Sprintf("unknown for a conversation")
	default:
		state = l10n.Sprintf("unverified: no observed conversation")
	}
	reportf("new login %s since the switch at %s: %s", summary.Account, summary.SwitchedAt.Format(time.RFC3339), state)
}
