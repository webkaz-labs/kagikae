package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// freshnessOf reads the freshness of a captured payload for tool by dispatching
// to the tool's adapter.Fresher: per-tool credential knowledge lives on the
// adapter, not a central switch. A tool with no Fresher — or an unknown id —
// is not-datable (Known=false), matching the previous default branch.
func freshnessOf(tool string, payload []byte) freshness.Info {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return freshness.Info{}
	}
	if f, ok := ad.(adapter.Fresher); ok {
		return f.Freshness(payload)
	}
	return freshness.Info{}
}

// toolIsDatable reports whether tool's adapter can read an expiry out of a
// credential payload at all (adapter.Fresher). Callers use it to skip reads whose
// result is already determined.
func toolIsDatable(tool string) bool {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return false
	}
	_, ok := ad.(adapter.Fresher)
	return ok
}

// accountFreshness reads acc's stored credential and reports its expiry and
// refresh-token presence. It returns the first artifact whose payload parses as
// the tool's known credential format; a not-datable account (copilot pointer)
// yields Known=false. Shared by the switch-time stale warning
// and doctor credential-health.
func (app *App) accountFreshness(ctx context.Context, be secret.Backend, acc account.Account) (freshness.Info, error) {
	// A tool with no Fresher (copilot's pointer) can never produce
	// a Known reading, so reading its payloads is guaranteed-wasted work — and on
	// darwin each one is a `security` subprocess, now paid by `kae ls` and
	// `kae status` too, for an answer fixed in advance.
	if !toolIsDatable(acc.Tool) {
		return freshness.Info{}, nil
	}
	for _, name := range acc.ArtifactNames() {
		art := acc.Artifacts[name]
		if !art.Present {
			continue
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil {
			return freshness.Info{}, err
		}
		if !found {
			continue
		}
		if info := freshnessOf(acc.Tool, data); info.Known {
			return info, nil
		}
	}
	return freshness.Info{}, nil
}

// reloginLeadTime is how far ahead of the deadline kae reports that a credential
// will need an interactive re-login (doctor's credential_expiring, and the
// switch-time notice).
//
// The threshold applies to the estimate from the stored credential. For Claude,
// `refreshTokenExpiresAt` records the sign-in estimate and routine token refresh
// advances the separate `expiresAt`. See the Claude row of docs/VALIDATION.md
// § Upstream Behaviour Assumptions for the measured lifetimes.
//
// Seven days, and the number is a judgement rather than a constant kae measured.
// Upstream's own warning window is shorter, and short is right for the account you
// are *using* — you look at that tool every day, so a few days is a few chances to
// act. A kae account that is not the active one is different: nothing shows it to you
// until you run kae or switch to it, which may be twice a week, so a few days can pass
// unseen. One week is the shortest horizon that still contains a working day for
// anyone who does not run kae daily, and against a login lifetime of roughly a month
// it stays silent for most of a credential's life — a window covering most of it would
// make the notice wallpaper.
const reloginLeadTime = 7 * 24 * time.Hour

// snapshotFreshnessWarning returns the switch-time warning acc's snapshot
// credential deserves: the stale message once it can no
// longer open a session without an interactive re-login, the expiring notice while
// that deadline is still ahead but within reloginLeadTime, and "" when the
// credential is fine, undated, or not-datable. active says whether acc is the
// tool's active account once the switch is done, which picks the remedy
// (globalLoginRemedy): a dry-run makes nothing active.
//
// It returns the state token rather than a "was it stale" bool so the caller reads
// the same vocabulary every other freshness surface uses, and a third band would
// add a case rather than change this signature. Only a credential that cannot log
// in at all makes the switch unusable, and that is the one the caller's roll-up
// line counts; a switch to an account with five days left works today.
func (app *App) snapshotFreshnessWarning(ctx context.Context, be secret.Backend, acc account.Account, active bool) (msg message, state constants.CredentialState, err error) {
	info, err := app.accountFreshness(ctx, be, acc)
	if err != nil {
		return message{}, "", err
	}
	now := app.Now()
	cred := credentialStateAt(info, now)
	switch cred.State {
	case constants.CredentialStale:
		return msgf("snapshot credential is stale: %s", staleCredentialDetail(info, acc.Tool, acc.Name, app.loginRoute(acc.Tool, active))), cred.State, nil
	case constants.CredentialExpiring:
		return msgf("snapshot credential %s", expiringCredentialDetail(cred.ReloginBy, now, acc.Tool, acc.Name, app.loginRoute(acc.Tool, active))), cred.State, nil
	}
	return message{}, cred.State, nil
}

// credentialState is one account's snapshot freshness as the inventory commands
// report it: a state token from the JSON vocabulary plus, when kae knows it, the
// deadline that state was decided against. The zero value means kae could not
// judge (an opaque payload, an unreadable backend), and every consumer renders
// that as "unknown" rather than as "fine".
type credentialState struct {
	State     constants.CredentialState
	ReloginBy time.Time
}

// credentialStates reads the snapshot freshness of every captured account, for the
// inventory commands (`kae ls`, `kae accounts`, `kae status`). Accounts kae cannot
// judge are simply absent from the map.
//
// It exists because the freshness a user needs — "which of my accounts needs
// attention" — was only reachable through `kae doctor`, while the commands that
// list the accounts showed none of it.
//
// The payload is the single source of truth, deliberately: an expiry copied into
// account.toml at capture time would be a second record of the same fact, and this
// repo has paid for that twice (a snapshot's recorded keychain account overriding
// the adapter's, a pin registry drifting from the store tree). A recapture path
// that forgot to refresh the copy would make `kae ls` report a healthy account
// that is dead. The snapshot bytes only change when kae rewrites them, so reading
// them is exactly as accurate and cannot go out of step.
//
// The reads run concurrently. On darwin each one is a `security` invocation, so a
// sequential loop would put the sum of them in front of the most-run commands —
// the same reason detectTools fans out. A backend error for one account leaves
// that account unjudged instead of failing the listing: `kae ls` answers from
// metadata and must keep working when the secret store does not.
func (app *App) credentialStates(ctx context.Context, be secret.Backend, captured []account.Account) map[toolAccount]credentialState {
	states := make([]credentialState, len(captured))
	now := app.Now()
	var wg sync.WaitGroup
	for i, acc := range captured {
		wg.Add(1)
		go func(i int, acc account.Account) {
			defer wg.Done()
			info, err := app.accountFreshness(ctx, be, acc)
			if err != nil {
				return
			}
			states[i] = credentialStateAt(info, now)
		}(i, acc)
	}
	wg.Wait()
	out := map[toolAccount]credentialState{}
	for i, acc := range captured {
		if states[i].State != "" {
			out[toolAccount{acc.Tool, acc.Name}] = states[i]
		}
	}
	return out
}

// capturedCredentialStates is what the read-only inventory commands call: it
// resolves the secret backend itself and reports nothing at all when that fails.
//
// Best-effort is the contract here, not a shortcut. `kae ls`, `kae accounts` and
// `kae status` answer from metadata and must keep listing the inventory when the
// secret store is unavailable — turning a freshness column into a reason those
// commands exit non-zero would be a regression in the commands a user reaches for
// when something is already wrong.
func (app *App) capturedCredentialStates(ctx context.Context, captured []account.Account) map[toolAccount]credentialState {
	be, err := app.secretBackend()
	if err != nil {
		return nil
	}
	// credentialStates reads each account's key once. The listings call this
	// through accountReadings, whose read cache lets the usage veto reuse what it
	// read; without that cache, secret.Cached delegates unchanged.
	return app.credentialStates(ctx, secret.Cached(be), captured)
}

// credentialStateAt classifies one freshness reading into the three states every
// freshness surface reports. It is the **only** place that decides which of them a
// credential is in: doctor's two checks, the bound-directory sweep, the switch-time
// warning, the inventory column and the active account's live login (status and
// doctor, live_freshness.go) all route through it, so none of them can
// disagree with another about the same credential — the same reason it and
// needsRelogin are both defined on one reloginDeadline. Three copies of this branch
// existed briefly and that is exactly how a boundary drifts.
//
// It reads the deadline once and compares, rather than asking the two predicates
// (which would each re-derive it), and takes now as a parameter so one report
// cannot straddle two clock readings.
//
// The zero credentialState means kae cannot judge: an unparseable payload, or one
// it parses that records no deadline it can trust (codex stores a refresh token
// without publishing its expiry; an api-key-only auth.json has no expiry at all).
// That is never rendered as "ok" — claiming a credential is fine is knowledge kae
// does not have here.
func credentialStateAt(info freshness.Info, now time.Time) credentialState {
	if !info.Known {
		return credentialState{}
	}
	if info.Revoked {
		// A tombstone is past every deadline with no timestamp to name, which is why
		// this state can carry no ReloginBy.
		return credentialState{State: constants.CredentialStale}
	}
	deadline, ok := reloginDeadline(info)
	if !ok {
		return credentialState{}
	}
	return credentialStateBefore(deadline, now)
}

// staleAt reports whether the credential is known stale at now, including a
// classification whose deadline has passed since it was made.
func (c credentialState) staleAt(now time.Time) bool {
	return c.State == constants.CredentialStale || !c.ReloginBy.IsZero() && !c.ReloginBy.After(now)
}

// credentialStateBefore places a known sign-in deadline in the three states.
// A managed login's dated observation uses the same bands as a snapshot.
func credentialStateBefore(deadline, now time.Time) credentialState {
	switch {
	case !deadline.After(now):
		return credentialState{State: constants.CredentialStale, ReloginBy: deadline}
	case !deadline.After(now.Add(reloginLeadTime)):
		return credentialState{State: constants.CredentialExpiring, ReloginBy: deadline}
	default:
		return credentialState{State: constants.CredentialOK, ReloginBy: deadline}
	}
}

// reloginDeadline returns the instant at which info stops being able to open a
// session without the tool's interactive login, and whether kae can know it.
//
// It is the one place that decides where that line falls, so the "is it past?"
// question (needsRelogin) and the "which band is it in?" question
// (credentialStateAt) cannot disagree about it. Those were separate predicates once
// and a credential expiring exactly on the tick read as usable to one and unusable
// to the other.
//
// ok is false in three cases, and all three mean *unknown*, never "never":
//   - a payload kae cannot parse (Known=false),
//   - a tombstone (Revoked) — already past every deadline, with no timestamp to
//     name, which is why needsRelogin answers that case before asking here,
//   - a refresh token whose own expiry the payload does not publish
//     (RefreshExpiresAt zero with HasRefresh). Only claude publishes one; codex
//     and opencode do not, so for them the deadline is genuinely unknowable and
//     kae says nothing rather than guessing that the access-token expiry is it.
//     Reading that zero as "never expires" is the mistake this comment exists for.
//   - a known format that records no access-token expiry at all (an api-key-only
//     codex auth.json). That is "no expiry", so nothing here can move it: the
//     refresh expiry must not be promoted into a deadline the access token does
//     not have.
//
// The refresh expiry extends the deadline only when a refresh token is actually
// there. HasRefresh and RefreshExpiresAt are read from the payload independently
// — claude takes one from `refreshToken` and the other from
// `refreshTokenExpiresAt` — so a blanked refresh token can sit next to a leftover
// future expiry, and folding that in ungated made an expired credential with no
// way to recover read as good for another month. That is the exact false negative
// this whole file exists to prevent, so the gate is not defensive.
//
// Where a refresh token *is* present the deadline is the *later* of the two: one
// that died before the access token it backs still leaves the access token good
// until its own expiry.
func reloginDeadline(info freshness.Info) (time.Time, bool) {
	if !info.Known || info.Revoked {
		return time.Time{}, false
	}
	if info.HasRefresh && info.RefreshExpiresAt.IsZero() {
		return time.Time{}, false
	}
	if info.ExpiresAt.IsZero() {
		return time.Time{}, false
	}
	deadline := info.ExpiresAt
	if info.HasRefresh && info.RefreshExpiresAt.After(deadline) {
		deadline = info.RefreshExpiresAt
	}
	return deadline, true
}

// needsRelogin is the shared predicate of the switch-time stale warning
// and doctor's credential_stale: the credential cannot
// produce a session again without the tool's interactive login. Either the tool
// revoked it itself (a tombstone written after a failed refresh), or its
// re-login deadline has passed. A not-datable or still-valid credential is false.
//
// What it deliberately does not assume: that a refresh *string* means
// recoverable. Refresh tokens now expire in days, so a stored one is routinely
// dead too, and treating its mere presence as recovery silenced the warning
// exactly when the user needed it. That, and the treatment of an unpublished
// refresh expiry, are reloginDeadline's business.
//
// A deadline landing exactly on now counts as passed.
func needsRelogin(info freshness.Info, now time.Time) bool {
	if !info.Known {
		return false
	}
	if info.Revoked {
		return true
	}
	deadline, ok := reloginDeadline(info)
	return ok && !deadline.After(now)
}

// staleCredentialDetail combines the observed deadline with global login guidance.
// route picks the login command (globalLoginRemedy).
func staleCredentialDetail(info freshness.Info, tool, accountName string, route loginRoute) message {
	return msgf("%s; %s", staleCredentialReason(info, tool), globalLoginRemedy(tool, accountName, route))
}

// staleCredentialReason states why a credential can no longer open a session,
// without naming a remedy. It is split out because the *reason* is a property of
// the credential while the remedy is a property of where it lives: an account
// snapshot is fixed by a login plus a re-capture, and the copy inside a bound
// directory by a login performed in that directory (pinCredentialChecks). Writing
// the three-way explanation twice is how the two would drift apart.
//
// Callers only reach it for a credential that is actually past its deadline, so
// the dated branches always have the timestamp they print.
func staleCredentialReason(info freshness.Info, tool string) message {
	switch {
	case info.Revoked:
		return msgf("%s emptied it after a failed token refresh", tool)
	case info.HasRefresh:
		return msgf("it expired %s and its refresh token expired %s",
			utcStamp(info.ExpiresAt), utcStamp(info.RefreshExpiresAt))
	default:
		return msgf("it expired %s and has no refresh token", utcStamp(info.ExpiresAt))
	}
}

// expiringCredentialDetail uses the same target and login prerequisites as a stale snapshot.
func expiringCredentialDetail(deadline, now time.Time, tool, accountName string, route loginRoute) message {
	when := msgf("needs an interactive re-login in %s (%s)", leadTimeMessage(deadline.Sub(now)), utcStamp(deadline))
	return msgf("%s; %s", when, globalLoginRemedy(tool, accountName, route))
}

// leadTimeMessage is the lead time as a fragment ("2 day(s)") that another message
// embeds. It is read the way a human reads a deadline: under a day it counts hours,
// because "in 0 days" is worse than useless on the last day, and a fraction of a
// unit is rounded down so the number never overstates the time left. Each unit is a
// constant format of its own, so a translation can word a count as its language needs.
func leadTimeMessage(d time.Duration) message {
	if days := int(d / (24 * time.Hour)); days >= 1 {
		return msgf("%d day(s)", days)
	}
	if hours := int(d / time.Hour); hours >= 1 {
		return msgf("%d hour(s)", hours)
	}
	return msgf("under an hour")
}

// leadTimeLeft is the lead time as a table cell ("2 day(s) left").
func leadTimeLeft(d time.Duration) string {
	return l10n.Sprintf("%s left", leadTimeMessage(d))
}

// utcStamp formats a credential timestamp for a human-readable warning.
func utcStamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// recaptureActiveBeforeSwitch refreshes each switched tool's currently-active
// account snapshot from the live store before kae use switches away, so a later
// switch back applies a live token (symmetric with run -s). It rewrites the
// snapshot only when the live store and the snapshot diverge, so a no-op switch
// costs no write; the divergence read is coalesced with the switch's other
// keychain reads. Best-effort: a logged-out or
// unreadable active account is left untouched with a warning, never aborting
// the switch. Only kae use / bare use reach here — use -i / pin / run -i write
// kae-owned isolation dirs and never the real store.
// backupID names the backup this switch already took of the live state; it is what
// makes a refusal non-destructive, so the caller must pass the real one. skip names
// the tools whose live login recaptureTargetBeforeSwitch already filed under the
// switch target, or failed to save there and named the backup of: it is not the
// active account's to take.
func (app *App) recaptureActiveBeforeSwitch(ctx context.Context, be secret.Backend, st *state.State,
	plans []toolPlan, backupID string, skip map[string]bool,
) {
	for _, plan := range plans {
		if skip[plan.Tool] || app.globalLoginUnread(plan) {
			continue
		}
		active := st.Active[plan.Tool]
		if active == "" {
			continue // nothing previously active for this tool
		}
		// A reference plan leaves the live store as it is, so a declined copy stays
		// live and no backup holds it: say only that the snapshot is unchanged.
		declined := func(why message, kind declinedKind) {
			if plan.Reference != "" {
				warnSnapshotUnchanged(plan.Tool, active, why)
				return
			}
			warnRecaptureDeclined(plan.Tool, active, why, backupID, declinedByUse, kind)
		}
		acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, active))
		if err != nil || !found {
			continue // never captured: nothing to refresh
		}
		// plan.Specs are account-agnostic for a given tool, so they read the live
		// store regardless of which account is the switch target.
		values, anyPresent, err := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
		if err != nil {
			warnf("could not read live %s state to refresh %s/%s: %v",
				plan.Tool, plan.Tool, active, err)
			continue
		}
		if !anyPresent {
			warnLoggedOutUnchanged(plan.Tool, active)
			continue
		}
		if why := keepSnapshotIdentity(ctx, be, plan.Specs, plan.Tool, active, acc, values); !why.Empty() {
			// Recapturing here would file a credential kae cannot attribute under this
			// account's name and identity, and after that no offline check can tell the
			// two apart (see keepSnapshotIdentity).
			//
			// backupID is this switch's own backup, and naming it is only honest because
			// of where it sits: createBackup runs *before* this recapture and before
			// applySnapshot, so it holds exactly the live copy being declined. `run -s`
			// has to create one of its own for the same sentence to be true there.
			declined(why, declinedOneAccount)
			continue
		}
		if liveOwnerDiffers(ctx, be, plan.Tool, plan.Specs, acc, values) {
			// The same refusal from the credential's own owner (claude, codex): another
			// account's login, so declined and kept in this switch's backup like the one
			// above. It comes before the ordering guard, which cannot compare two
			// accounts (see supersedes).
			declined(outsideLoginReason(plan.Tool, active), declinedOneAccount)
			continue
		}
		if why, kind := app.recaptureWouldDowngrade(ctx, be, plan.Tool, active, acc, values); !why.Empty() {
			declined(why, kind)
			continue
		}
		if !valuesDiverge(ctx, be, plan.Specs, acc, values) {
			continue // live already matches the snapshot: skip the write
		}
		if credentialConflicted(plan.Tool, plan.Specs, values) {
			// One account's tokens under another's account record: filing it under
			// active would hand this account a login that is partly another's, and no
			// account owns it whole. Declined like an unattributable copy, and kept
			// in this switch's backup for the same reason as above.
			declined(credentialConflictReason(plan.Tool, active), declinedMixed)
			continue
		}
		if holdsOtherLogins(plan.Tool, plan.Specs, values) {
			// A switch refuses such a live login before it gets here, so this is the
			// window in which one appeared after that check; both recaptures decline it.
			declined(otherLoginsReason(plan.Tool, active), declinedOtherLogins)
			continue
		}
		// Same tool/driver/specs as the target plan; only the account differs
		// (copy so a future toolPlan field is not silently dropped). Carry the
		// existing snapshot's identity so a recapture refreshes the credential
		// without blanking the identity field.
		activePlan := plan
		activePlan.Account = active
		activePlan.Identity = acc.Identity
		if _, err := app.persistSnapshot(ctx, be, activePlan, values); err != nil {
			if rotatesSingleUse(plan.Tool) {
				declined(recaptureFailed(plan.Tool, active, err), unsavedKind(err))
				continue
			}
			warnRecaptureFailed(plan.Tool, active, err)
			continue
		}
		infof("refreshed %s/%s snapshot from the live store before switching away", plan.Tool, active)
	}
}

// declinedScope says whose backup warnRecaptureDeclined names, which decides what
// restoring it puts back besides the login being named.
type declinedScope int

const (
	// declinedByUse: `kae use`'s backup is the switch's own and covers every tool it switched.
	declinedByUse declinedScope = iota
	// declinedByRun: `kae run -s` backs up only the tools whose recapture it declined.
	declinedByRun
)

// declinedKind says what the declined login is, which decides the remedy
// warnRecaptureDeclined gives; it is a separate axis from declinedScope.
type declinedKind int

const (
	// declinedWorthless: a tombstone, or a copy that is provably older and can no
	// longer refresh; nothing keeps it.
	declinedWorthless declinedKind = iota
	// declinedOneAccount: the login is one account's, kae just cannot tell which
	// or order it, so keeping it as its own account is a sound remedy.
	declinedOneAccount
	// declinedOlder: an older login of the snapshot's owner that may still refresh
	// (laterLogin). kae add refuses it, so the remedy only goes back to it.
	declinedOlder
	// declinedMixed: the login carries one account's tokens under another's
	// account record, so adopting it under any name files a mixed login
	// (docs/CREDENTIAL-RULES.md); the remedy keeps it and never adds it.
	declinedMixed
	// declinedOtherLogins: the login holds a second saved login, so no account
	// owns it whole; the remedy keeps it and never adds it.
	declinedOtherLogins
	// declinedUnsaved: the login is the snapshot's own account's, and the save failed.
	declinedUnsaved
)

// warningsDetail renders an adapter's Detect warnings as a parenthesised suffix, or the
// zero message (which renders "") when there are none. Two messages carry them — captureSnapshot's auth_missing error and the
// logged-out-during-a-run warning — and they are the same sentence-shape, so a change to the
// separator or the wrapping has one place to happen.
func warningsDetail(warnings []message) message {
	if len(warnings) == 0 {
		return message{}
	}
	// Adapter warnings are whole sentences when a check shows one alone, so each
	// gives up its closing stop here (Japanese only) rather than double it.
	unstopped := make([]message, len(warnings))
	for i, w := range warnings {
		unstopped[i] = l10n.Unstopped(w)
	}
	return msgf(" (%s)", joinMessages(unstopped))
}

// warnSnapshotUnchanged is the one sentence for a snapshot a recapture left alone: the
// reason, then which snapshot was not written. Both recapture paths call it directly where
// the declined copy is not worth keeping — a tombstone, or one provably older — and
// warnRecaptureDeclined builds on it for the case that *is* worth keeping, so the pair
// cannot drift into two hand-written literals.
func warnSnapshotUnchanged(tool, accountName string, why message) {
	warnf("%s; snapshot %s/%s left unchanged", why, tool, accountName)
}

// warnLoggedOutUnchanged is warnSnapshotUnchanged for a live store with no login in it.
func warnLoggedOutUnchanged(tool, accountName string) {
	warnf("%s is logged out; snapshot %s/%s left unchanged", tool, tool, accountName)
}

// warnLoggedOutDuringRunUnchanged is the same for a login that vanished while `kae run -s`
// ran; detail is the adapter's own warnings from warningsDetail, empty when there are none.
func warnLoggedOutDuringRunUnchanged(tool, accountName string, detail message) {
	warnf("%s logged out during the run%s; snapshot %s/%s left unchanged",
		tool, detail, tool, accountName)
}

// warnRecaptureFailed reports a recapture that could not be completed, as opposed to one kae
// declined: a live read that errored, or a snapshot write that did. Both are honestly the
// same sentence — the cause is in the error — and it is emitted from three places.
func warnRecaptureFailed(tool, accountName string, err error) {
	warnMessage(recaptureFailed(tool, accountName, err))
}

func recaptureFailed(tool, accountName string, err error) message {
	return msgf("recapture of %s/%s failed: %v", tool, accountName, err)
}

// warnRecaptureDeclined reports a recapture kae declined and, unless the copy is
// declinedWorthless, where that copy went. Both paths that recapture route through it, so
// that half cannot drift apart.
//
// **Refusing here destroys the copy unless something else holds it**, which is the
// asymmetry that makes this guard different from the two siblings it shares a
// predicate with (dirIdentityConfirms, liveLoginMatchesBackup): for those, refusing
// means declining to overwrite or delete, so refusal is the conservative answer. Here
// the caller goes on to overwrite the live store from a backup, so a refusal that
// names nowhere is a logout reported as success — measured on `run -s`, where the only
// backup predated the child. So backupID is not decoration: it is the whole reason the
// refusal is safe, and a caller that cannot name one must say so rather than imply the
// copy survives. An earlier version told the user to "import it first", naming a
// moment that does not exist inside a single non-interactive command.
// scope says what restoring backupID puts back besides the login being named, because
// that differs by caller and the remedy is otherwise over-precise (see declinedScope);
// each scope has its own constant sentence. kind picks the remedy: a mixed login
// is never offered for `kae add`, whatever the scope, so it has one sentence.
func warnRecaptureDeclined(tool, accountName string, why message, backupID string, scope declinedScope, kind declinedKind) {
	warnSnapshotUnchanged(tool, accountName, why)
	if kind == declinedWorthless {
		return
	}
	if backupID == "" {
		infof("kae could not preserve the live %s login it declined to adopt; it is lost once the "+
			"previous state is restored", tool)
		return
	}
	if kind == declinedOlder || kind == declinedUnsaved {
		infoLoginInBackup(tool, accountName, backupID, scope, kind)
		return
	}
	if kind == declinedMixed {
		infof("the live %s login kae declined to adopt is kept in backup %s, but it mixes two accounts, "+
			"so do not add it as an account; an account whose login was overwritten may need a fresh %s login",
			tool, backupID, tool)
		return
	}
	if kind == declinedOtherLogins {
		infof("the live %s login kae declined to adopt is kept in backup %s, but it holds other saved logins, "+
			"so do not add it as an account; it is no longer live, so if the saved login of %s/%s stops refreshing, run: kae add %s %s",
			tool, backupID, tool, accountName, tool, accountName)
		return
	}
	switch scope {
	case declinedByRun:
		infof("the live %s login kae declined to adopt is preserved only in backup %s (that backup covers only the tools whose recapture kae declined) — "+
			"to keep it as its own account, run: kae rollback --to %s, then kae add --no-login %s <account>",
			tool, backupID, backupID, tool)
	default:
		infof("the live %s login kae declined to adopt is preserved only in backup %s (restoring it reverts this whole switch) — "+
			"to keep it as its own account, run: kae rollback --to %s, then kae add --no-login %s <account>",
			tool, backupID, backupID, tool)
	}
}

// infoLoginInBackup says how to get back a live login that backupID holds: one older than
// the snapshot, which kae add refuses, or one whose save as tool/accountName failed.
// The backup of a switch (declinedByUse) holds more than the login.
func infoLoginInBackup(tool, accountName, backupID string, scope declinedScope, kind declinedKind) {
	switch older := kind == declinedOlder; {
	case older && scope == declinedByUse:
		infof("the older live %s login is kept in backup %s (restoring it reverts this whole switch); to go back to it, run: kae rollback --to %s", tool, backupID, backupID)
	case older:
		infof("the older live %s login is kept in backup %s; to go back to it, run: kae rollback --to %s", tool, backupID, backupID)
	case scope == declinedByUse:
		infof("the live %s login is kept in backup %s (restoring it reverts this whole switch); to save it as %s/%s, run: kae rollback --to %s, then kae add --no-login %s %s",
			tool, backupID, tool, accountName, backupID, tool, accountName)
	default:
		infof("the live %s login is kept in backup %s; to save it as %s/%s, run: kae rollback --to %s, then kae add --no-login %s %s",
			tool, backupID, tool, accountName, backupID, tool, accountName)
	}
}

// unsavedKind is the kind of a live login that persistSnapshot refused to save with err.
func unsavedKind(err error) declinedKind {
	var refusal *cmdError
	if errors.As(err, &refusal) && refusal.laterSaved {
		return declinedOlder
	}
	return declinedUnsaved
}

// snapshotArtifactDiffers reports whether one live artifact value differs from
// its stored snapshot: a presence change, or — when present — a missing,
// unreadable, or byte-different stored payload. It is the shared core of the
// switch-away recapture decision (valuesDiverge) and the post-login change
// check (loginChangedAuth), which differ only in where the stored side comes
// from (account snapshot vs backup record), how the live value is read, and the
// backend-read error policy. err is the raw backend read error; the caller
// chooses whether to propagate it or treat it as a difference.
func snapshotArtifactDiffers(ctx context.Context, be secret.Backend, storedRef string, storedPresent bool, live artifact.Value) (differs bool, err error) {
	if storedPresent != live.Present {
		return true, nil
	}
	if !live.Present {
		return false, nil
	}
	stored, found, err := be.Get(ctx, storedRef)
	if err != nil {
		return false, err
	}
	return !found || !bytes.Equal(stored, live.Data), nil
}

// keepSnapshotIdentity replaces the freshly-read value of every identity-only
// artifact with what acc's snapshot already holds, so a recapture refreshes the
// credential without touching the identity it recorded.
//
// This matters because claude's /oauthAccount self-heal is TTL-gated (§6): the
// live cache can name a different account than the live credential — exactly the
// state kae fixes — and importing that mismatch here would pin the wrong identity
// onto this account permanently, long after the credential is right. An
// unreadable stored payload degrades to absent, which a later switch treats as
// "remove it and let claude refetch": stale-but-wrong is never kept.
//
// It returns a non-empty reason when the caller must not recapture at all, framed
// around accountName rather than acc.Name for the reason recaptureWouldDowngrade
// gives. Two shapes, and they are deliberately not one:
//
// (1) **The live identity names a different account.** Keeping the snapshot's
// identity is right when the live cache is merely stale, but a live identity that
// changed is the one case where it is authoritative: `claude /login` rewrites
// accountUuid/emailAddress unconditionally, so a changed one means the live
// credential belongs to someone else. Overwriting this snapshot's credential with
// it would file account B's token under account A's name *and* A's identity, and
// nothing offline can detect that afterwards — the access token is opaque, so live,
// snapshot and doctor all agree on a label that is simply wrong.
//
// (2) **The two differ and kae cannot read them as records** (identityComparable).
// Same consequence as (1) — the caller declines — and only the claim is weaker, because
// kae has observed a change and not an account. That is the whole of the difference:
// do not read this as a safeguard that (1) has and (2) lacks. Its two sibling guards
// (dirIdentityConfirms, liveLoginMatchesBackup) apply the same gate to the same
// predicate, and the ordering matters here in the opposite direction from theirs — see
// the comment at the switch, which is normative for why the gate may not decide.
//
// Only the **first** reason is kept, so a spec yielding (1) after one yielding (2) is
// reported as (2). Under-claiming, and unobservable today: claude declares the only
// IdentityOnly spec there is, and exactly one (measured — a mutation swapping first-wins
// for last-wins cannot be killed).
//
// accountName is used rather than acc.Name deliberately (recaptureWouldDowngrade says
// why), and that choice is **not** observable either: no fixture builds a snapshot whose
// recorded name disagrees with the name it was resolved under.
//
// The loop finishes either way, so the value substitution above is complete for a
// caller that reads values regardless of the reason. Today none does.
func keepSnapshotIdentity(ctx context.Context, be secret.Backend, specs []artifact.Spec,
	tool, accountName string, acc account.Account, values []artifact.Value,
) message {
	reason := message{}
	for i, sp := range specs {
		if !sp.IdentityOnly {
			continue
		}
		live := values[i]
		values[i] = artifact.Value{}
		data, ok := storedPayload(ctx, be, acc, sp.Name)
		if !ok {
			continue
		}
		values[i] = artifact.Value{Data: data, Present: true}
		// An absent live identity says nothing (the tool may not have rebuilt it
		// yet); only a present one is evidence of anything.
		if !live.Present || !reason.Empty() {
			continue
		}
		// The gate decides the **wording**, never the decision. Getting that backwards
		// shipped a logout: refusing on "kae cannot compare" also refused the shape kae
		// itself produces — applySnapshot writes a recorded non-record into the live
		// cache, so both sides are that same non-record, byte for byte — and on `run -s`
		// the refusal then discarded the child's refreshed credential. No login can
		// produce that shape, because `/login` rewrites accountUuid/emailAddress
		// unconditionally (docs/VALIDATION.md, claude assumptions), so the pair kae
		// cannot read *and* that are identical is evidence that nothing happened.
		// docs/ROADMAP.md carries the measurement and why its own earlier prescription
		// was withdrawn.
		if !identityDiffers(sp, data, live.Data) {
			continue
		}
		if !identityComparable(data, live.Data) {
			reason = msgf(
				"kae cannot read the %s identity records it would compare for %s/%s, so it cannot tell "+
					"whose login is live", tool, tool, accountName,
			)
			continue
		}
		reason = outsideLoginReason(tool, accountName)
	}
	return reason
}

// outsideLoginReason is why a recapture declined a live login that provably
// belongs to another account than the snapshot it would overwrite: claude's
// identity record (keepSnapshotIdentity) and the credential owner comparison of
// claude and codex (liveOwnerDiffers) give the same reason.
func outsideLoginReason(tool, accountName string) message {
	return msgf(
		"the live %s identity is not the one kae applied for %s/%s; %s was probably logged in "+
			"again outside kae", tool, tool, accountName, tool,
	)
}

// recordedIdentityDiffers reports whether a live identity record names another
// account than the identity record acc's snapshot holds: keepSnapshotIdentity's
// attribution question without its "kae cannot tell" case for a recorded payload
// that is not a record. Such a payload names no account (identityComparable), so it
// counts as no recorded identity, which is what `kae doctor`'s
// identity_record_invalid remedy (`kae add --no-login`) needs in order to repair it.
// A recorded record against a live payload that is not one still differs: the live
// side then cannot be shown to be this account. An absent live identity says
// nothing, as in keepSnapshotIdentity.
func recordedIdentityDiffers(ctx context.Context, be secret.Backend, specs []artifact.Spec,
	acc account.Account, values []artifact.Value,
) bool {
	for i, sp := range specs {
		if !sp.IdentityOnly || !values[i].Present {
			continue
		}
		stored, ok := storedPayload(ctx, be, acc, sp.Name)
		if !ok {
			continue
		}
		if _, isRecord := freshness.DecodeObject(stored); !isRecord {
			continue
		}
		if identityDiffers(sp, stored, values[i].Data) {
			return true
		}
	}
	return false
}

// captureRefusal is why a capture into an existing account snapshot was refused
// (captureIntoExistingRefusal): another account's login when downgrade is empty,
// otherwise recaptureWouldDowngrade's reason for a worse copy.
type captureRefusal struct {
	tool, account string
	owner         message // why it is another account's
	byEmail       bool    // recordedElsewhereDiffers
	downgrade     message
	// remedy is the login the refusal names. A downgrade names accountLogin's, or with
	// recapture, for a Claude capture that records no identity, claudeRecaptureRemedy's.
	// Without a downgrade it is the one step that brings a credential and an identity
	// record of different accounts together, and the message names no other.
	remedy    message
	recapture *claudeRecapture
}

// err is the refusal as a command error. outcome says what kae did with the live
// state; afterLogin says a login flow ran, so the other account may have been
// picked in it. The message names no identity value: the tool, the account name
// and the commands are enough to act on.
func (r *captureRefusal) err(outcome message, afterLogin bool) *cmdError {
	if !r.downgrade.Empty() {
		err := errf(constants.ExitUnsafeRefused,
			"kae did not capture the %s login as %s/%s: %s; %s; check that the login you meant is in the intended global store; %s",
			r.tool, r.tool, r.account, r.downgrade, outcome, r.remedy)
		err.recapture = r.recapture
		return err
	}
	if !r.remedy.Empty() {
		return errf(constants.ExitUnsafeRefused, "kae did not capture the %s login as %s/%s: %s; %s; %s",
			r.tool, r.tool, r.account, r.owner, outcome, r.remedy)
	}
	if afterLogin {
		outcome = msgf("another account may have been selected in the login flow; %s", outcome)
	}
	if r.byEmail {
		outcome = msgf("%s; if it is the same account, first run: kae account set-identity %s %s <its address>", outcome, r.tool, r.account)
	}
	return errf(constants.ExitUnsafeRefused,
		"kae did not capture the %s login as %s/%s: %s; %s; to add that login as another account, run: kae add %s <account>; to reuse the name %s for it on purpose, first run: kae account rename %s %s <new-name> or kae account rm %s %s",
		r.tool, r.tool, r.account, r.owner, outcome, r.tool, r.account, r.tool, r.account, r.tool, r.account)
}

// captureIntoExistingRefusal returns the refusal for capturing the live login into
// plan.Account's existing snapshot, or nil when the capture may proceed. active
// says whether plan.Account is the tool's active account. Both `kae add` forms ask
// it under the tool lock, before captureSnapshot.
//
// It first refuses a claude login whose credential and identity record name
// different accounts (liveClaudeRecordOfAnother), then asks the switch-away
// recapture's questions, through the same guards:
//   - **another login**: recordedIdentityDiffers for an identity record beside the
//     credential, liveOwnerDiffers for the owner the credential names. An account
//     never captured, a recorded identity that is absent or not a record and an
//     absent live identity all allow the capture here; the owner comparison can
//     still refuse on the credential's own ids, and recordedElsewhereDiffers on
//     another record of a snapshot without an identity record.
//   - **a worse copy**: recaptureWouldDowngrade, which orders the two through
//     supersedes. Nothing backs up an account snapshot (docs/CREDENTIAL-RULES.md),
//     so overwriting a usable or later copy with a dead or older one is
//     unrecoverable.
//
// With no live credential at all there is nothing to refuse: captureSnapshot
// reports auth_missing, as it does for a new name.
func (app *App) captureIntoExistingRefusal(ctx context.Context, be secret.Backend, plan toolPlan, active bool) (*captureRefusal, error) {
	acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, plan.Account))
	if err != nil || !found {
		return nil, err
	}
	values, anyPresent, err := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
	if err != nil || !anyPresent {
		return nil, err
	}
	return app.captureValuesRefusal(ctx, be, plan, active, acc, values, false), nil
}

// captureValuesRefusal is captureIntoExistingRefusal for values already read.
// ownerCheckedAgainstProfile skips liveClaudeRecordOfAnother, liveOwnerDiffers and
// recordedElsewhereDiffers. The named global claude re-login sets it only when claudeReloginProfile confirmed the credential's owner
// against the registered profile; that confirmation may replace a saved credential
// that names another account (docs/CLI.md § Named Claude relogin).
func (app *App) captureValuesRefusal(ctx context.Context, be secret.Backend, plan toolPlan, active bool,
	acc account.Account, values []artifact.Value, ownerCheckedAgainstProfile bool,
) *captureRefusal {
	// The guards read the same snapshot payloads; read each once.
	ctx = secret.WithReadCache(ctx)
	be = secret.Cached(be)
	refusal := &captureRefusal{
		tool: plan.Tool, account: plan.Account,
		owner: msgf("kae cannot confirm it is the account that snapshot records"),
	}
	if !ownerCheckedAgainstProfile && plan.Tool == constants.ToolClaude && liveClaudeRecordOfAnother(plan, values) {
		refusal.owner = msgf("the login's credential and its identity record name different accounts")
		_, refusal.remedy = app.claudeRecaptureRemedy(plan.Account)
		return refusal
	}
	if recordedIdentityDiffers(ctx, be, plan.Specs, acc, values) ||
		!ownerCheckedAgainstProfile && liveOwnerDiffers(ctx, be, plan.Tool, plan.Specs, acc, values) {
		return refusal
	}
	if !ownerCheckedAgainstProfile {
		if why, byEmail := app.recordedElsewhereDiffers(ctx, be, plan, acc, values); !why.Empty() {
			refusal.owner, refusal.byEmail = why, byEmail
			return refusal
		}
	}
	if why, _ := app.recaptureWouldDowngrade(ctx, be, plan.Tool, plan.Account, acc, values); !why.Empty() {
		refusal.downgrade = why
		if route := app.loginRoute(plan.Tool, active); route.managedClaude && !claudeRecordHasIdentity(acc) {
			// The managed re-login would stop for want of that identity.
			recapture, remedy := app.claudeRecaptureRemedy(plan.Account)
			refusal.recapture, refusal.remedy = &recapture, remedy
		} else {
			refusal.remedy = accountLoginRemedy(plan.Tool, plan.Account, route)
		}
		return refusal
	}
	return nil
}

// supersedes reports whether copy a of one account's credential is provably the
// later of the two — which, for a tool whose refresh token rotates single-use
// (rotatesSingleUse), means b can no longer refresh at all, so writing b over a is
// a logout rather than a regression.
//
// `expiresAt` and nothing else orders them: a successful refresh always moves it
// forward, a failed one tombstones the copy, and a fresh login sorts ahead of an
// older chain because it sets the field to now plus the access token's life. What
// the field cannot do is compare two *different* accounts, so every caller owes an
// attribution guard of its own before acting on the answer (the harvest's is
// dirIdentityConfirms, a backup restore's is liveLoginMatchesBackup, the
// switch-away and `run -s` recaptures' are keepSnapshotIdentity and
// liveOwnerDiffers, applied by each caller, and the switch's target recapture's are
// liveIdentityConfirms and liveClaudeCredentialAgrees).
//
// The a-side guard is `orderable`, the one docs/ADAPTERS.md prescribes. b degrading to
// the zero cutoff is deliberate and *not* the same test: a copy kae cannot order has no
// deadline worth comparing and loses to any copy that has one.
func supersedes(a, b freshness.Info) bool {
	if !orderable(a) {
		return false
	}
	cutoff := time.Time{}
	if b.Known && !b.Revoked {
		cutoff = b.ExpiresAt
	}
	return a.ExpiresAt.After(cutoff)
}

// loginDater reads whose login a credential is and when it was last refreshed.
type loginDater interface {
	adapter.OwnerComparer
	NamesWorkspace(payload []byte) bool
	RefreshedAt(payload []byte) time.Time
}

func loginDaterFor(tool string) (loginDater, bool) {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return nil, false
	}
	reader, ok := ad.(loginDater)
	return reader, ok
}

// laterLogin reports whether later is provably a later login than earlier, of the same
// owner, for a tool whose credential names its owner and its last refresh (codex). It is
// what such a tool has in place of rotatesSingleUse: it says which copy to keep, never
// that the other one can no longer refresh (docs/CREDENTIAL-RULES.md § Ordering two
// copies of one credential). Any other tool, an unknown owner and a login that names no
// workspace answer false.
func laterLogin(tool string, later, earlier []byte) bool {
	reader, ok := loginDaterFor(tool)
	if !ok {
		return false
	}
	a, b := freshnessOf(tool, later), freshnessOf(tool, earlier)
	if !a.HasRefresh || !orderable(b) || !supersedes(a, b) || reader.CompareOwner(earlier, later) != adapter.OwnerSame ||
		!reader.NamesWorkspace(later) || !reader.NamesWorkspace(earlier) {
		return false
	}
	refreshed, before := reader.RefreshedAt(later), reader.RefreshedAt(earlier)
	return refreshed.IsZero() || before.IsZero() || !refreshed.Before(before)
}

// orderable reports whether a freshness reading can take part in an ordering at all:
// known to the tool's parser, not a tombstone, and carrying an actual deadline. It is
// docs/ADAPTERS.md's `Known && !Revoked && !ExpiresAt.IsZero()`, named because
// `supersedes` is not the only place that needs it — a caller asking "is the copy I am
// about to write older than the live one" must apply the same test to *its* side, and
// getting that subset wrong is how a copy with no deadline came to read as superseded
// by anything, and it shipped that way once.
//
// All three conditions are load-bearing together and none is redundant, which is easy
// to misjudge from one tool: claude sets `Known` on the mere *presence* of `expiresAt`
// and parses a non-numeric one to the zero time, so a payload whose `expiresAt` changed
// type upstream — the shape an upstream format change actually takes — is `Known`,
// un-`Revoked` and undated at once.
//
// What it does **not** and cannot check is that the deadline is *meaningful*. The zero
// value is the only implausible one it can name; a small positive number — what the same
// field would hold if upstream moved from an absolute epoch to a relative duration —
// passes here and orders arbitrarily. That is a unit assumption, not a predicate, so it
// lives where assumptions are re-measured (docs/VALIDATION.md § Upstream Behaviour
// Assumptions, the claude row on `expiresAt`) rather than as a guessed floor here.
func orderable(info freshness.Info) bool {
	return info.Known && !info.Revoked && !info.ExpiresAt.IsZero()
}

// liveValuesFreshness reads the credential freshness out of freshly-read live
// values: the first artifact whose payload parses as tool's credential format,
// which is the rule accountFreshness applies to the snapshot side.
func liveValuesFreshness(tool string, values []artifact.Value) freshness.Info {
	_, info := liveValuesCredential(tool, values)
	return info
}

// liveValuesCredential is liveValuesFreshness with the payload it read.
func liveValuesCredential(tool string, values []artifact.Value) ([]byte, freshness.Info) {
	for _, v := range values {
		if !v.Present {
			continue
		}
		if info := freshnessOf(tool, v.Data); info.Known {
			return v.Data, info
		}
	}
	return nil, freshness.Info{}
}

// recaptureWouldDowngrade reports why writing the live values into acc's snapshot
// would leave that account worse off than leaving it alone, or "" when the write
// may proceed. The caller frames the reason into its warning.
//
// Two refusals, decided together because they compare the same two readings — and
// on darwin the snapshot side is a `security` subprocess, so asking twice is the
// cost the switch's read coalescing exists to avoid.
//
// (1) **The live copy needs a re-login and the snapshot's does not.**
// readLiveValues proves only that the artifact *exists*: claude's tombstone (the
// blanked payload a failed refresh leaves behind) is a fully-formed one, so it
// passes the logged-out guard and would otherwise overwrite a snapshot that was
// still good — irrecoverably, since the backup taken for this switch reads the
// same dead live store.
//
// (2) **The snapshot already holds a later copy of this account's credential.**
// Both copies are usable there, so (1) cannot see it: they differ only in order,
// and for a tool whose refresh token rotates single-use the later one is the only
// one that can still refresh (supersedes). A live copy *older* than the snapshot is
// not something normal operation produces — kae applies the snapshot and the tool
// refreshes forward from it — it is what `kae rollback` leaves behind by design, so
// without this guard the next `kae use` of that account launders the rolled-back
// copy into the snapshot and destroys the last one that works.
//
// A tool whose rotation is not measured has laterLogin in place of supersedes here.
//
// One-directional like (1): it never prefers the live copy, it only refuses to
// overwrite a later one. Preferring the live store still holds for every
// credential that is actually the newest; what is dropped is
// the unstated assumption that whatever is live is the newest.
//
// **(2) splits, and the split is the whole point of the kind.** `supersedes` lets an
// un-orderable b-side lose to anything, deliberately, because its usual caller asks "may
// I overwrite this copy" — where a copy with no comparable deadline is nothing to lose.
// The refusal here also *tells the user* the live copy is finished, which is the opposite
// question, and a live payload that is `Known`, un-`Revoked` and **undated** (what an
// upstream `expiresAt` type change produces) is one kae cannot judge at all. So the two
// are separated: only an `orderable` live copy is declared superseded, and an
// un-orderable one is reported as unorderable and marked declinedOneAccount, because the caller
// may be about to overwrite it. `pinSupersededChecks` in dircred_checks.go is the worked example
// of the same asymmetry; taking `supersedes`' subset here destroyed a refreshed token on
// `run -s` (measured 2026-08-07), which is the same defect one guard over from the one
// that commit was fixing.
//
// kind means nothing without a reason. A caller that overwrites the live store owes any
// kind but declinedWorthless somewhere to survive.
// accountName names the account in the reason rather than acc.Name: account.toml's
// recorded name and the name the caller resolved the snapshot under are not
// guaranteed to agree, and it is the caller's name the user typed.
func (app *App) recaptureWouldDowngrade(ctx context.Context, be secret.Backend,
	tool, accountName string, acc account.Account, values []artifact.Value,
) (reason message, kind declinedKind) {
	now := app.Now()
	payload, live := liveValuesCredential(tool, values)
	liveNeedsRelogin := needsRelogin(live, now)
	if _, ok := loginDaterFor(tool); ok && !liveNeedsRelogin {
		if saved, ok := storedPayload(ctx, be, acc, credentialArtifactName(tool)); ok && laterLogin(tool, saved, payload) {
			return msgf("snapshot %s/%s holds a later %s login of the same account than the live store",
				tool, accountName, tool), declinedOlder
		}
	}
	ordered := rotatesSingleUse(tool)
	if !liveNeedsRelogin && !ordered {
		return message{}, declinedWorthless
	}
	stored, err := app.accountFreshness(ctx, be, acc)
	if err != nil || !stored.Known {
		return message{}, declinedWorthless
	}
	if liveNeedsRelogin && !needsRelogin(stored, now) {
		return msgf(
			"the live %s credential needs a re-login while snapshot %s/%s still holds a usable one",
			tool, tool, accountName,
		), declinedWorthless
	}
	if ordered && supersedes(stored, live) {
		if !orderable(live) {
			return msgf(
				"kae cannot order the live %s credential against snapshot %s/%s, so it cannot tell which "+
					"of the two can still refresh",
				tool, tool, accountName,
			), declinedOneAccount
		}
		return msgf(
			"snapshot %s/%s holds a later %s credential than the live store, and %s's refresh token "+
				"rotates single-use, so the live copy can no longer refresh",
			tool, accountName, tool, tool,
		), declinedWorthless
	}
	return message{}, declinedWorthless
}

// valuesDiverge reports whether freshly-read live values differ from acc's
// stored snapshot: a missing artifact record, a presence mismatch, or any
// payload difference. An unreadable stored payload is treated as divergence so
// recapture errs toward refreshing rather than silently keeping a stale token.
func valuesDiverge(ctx context.Context, be secret.Backend, specs []artifact.Spec, acc account.Account, values []artifact.Value) bool {
	for i, sp := range specs {
		art, ok := acc.Artifacts[sp.Name]
		if !ok {
			// An identity-only artifact absent from an older snapshot is not a
			// divergence — it is simply not tracked yet. Counting it as one
			// would recapture (and rewrite) on every single switch.
			if sp.IdentityOnly {
				continue
			}
			return true
		}
		// The recapture path treats any backend-read error as divergence, so it
		// refreshes rather than silently keeping a possibly-stale token.
		if differs, err := snapshotArtifactDiffers(ctx, be, art.SecretRef, art.Present, values[i]); err != nil || differs {
			return true
		}
	}
	return false
}

// verifiedCaptureRemedy qualifies capture when the live account needs verification.
// A snapshot name alone does not establish which account the live store contains.
// It is a message value, so an error that ends in it renders it in its own language.
//
// An empty accountName is a capture whose name kae detects from the login: the
// clause then asks the same verification of "the account you mean to add".
func verifiedCaptureRemedy(tool, accountName string) message {
	if adapter.SwitchingStopped(tool) {
		return msgf("%s switching is stopped, so kae captures no %s account; no command re-captures it (see docs/ADAPTERS.md)", tool, tool)
	}
	if accountName == "" {
		return msgf("first verify the live %s login is the account you mean to add and uses the intended global store; only then, to snapshot it, run: kae add --no-login %s; if logged out or uncertain, see docs/CLI.md Recovery guidance before capture", tool, tool)
	}
	return msgf("first verify the live %s login belongs to account %s and uses the intended global store; only then, to re-capture, run: kae add --no-login %s %s; if logged out or uncertain, see docs/CLI.md Recovery guidance before capture", tool, accountName, tool, accountName)
}

// errNoSnapshot is the not-found error for an account kae cannot read a snapshot
// of. Only an account kae has a record of gets the re-capture remedy: for a name it
// never registered, a mistyped one above all, that remedy would save the current
// login under the wrong name.
func (app *App) errNoSnapshot(tool, accountName string) *cmdError {
	if app.accountOnRecord(tool, accountName) {
		return errf(constants.ExitNotFound, "account %s/%s is registered, but its snapshot is missing; %s",
			tool, accountName, verifiedCaptureRemedy(tool, accountName))
	}
	if adapter.SwitchingStopped(tool) {
		return errAccountNotRegistered(tool, accountName)
	}
	return errf(constants.ExitNotFound, "account %s/%s is not registered; %s; to register a new one, run: kae add %s <account>",
		tool, accountName, listAccountsRemedy(), tool)
}

// accountOnRecord reports whether something of kae's names the account although
// its snapshot does not load: its directory is still there, or state.json has it as
// the active or global isolated account. An unreadable state names nothing.
func (app *App) accountOnRecord(tool, accountName string) bool {
	if app.accountDirListed(tool, accountName) {
		return true
	}
	st, err := app.loadState()
	return err == nil && (st.Active[tool] == accountName || st.Synced[tool] == accountName)
}

// accountDirListed reports whether tool has an account directory of exactly this
// name. A stat would also find one that differs in case, on macOS by default.
func (app *App) accountDirListed(tool, accountName string) bool {
	entries, err := os.ReadDir(filepath.Dir(app.Paths.AccountDir(tool, accountName)))
	return err == nil && slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == accountName })
}

// isActive reports whether acc is its tool's active account in active (a state's
// Active map), which picks the login command a remedy names (globalLoginRemedy).
func isActive(active map[string]string, acc account.Account) bool {
	return active[acc.Tool] == acc.Name
}

// reloginRemedy is the active account's global re-login, as a remedy clause.
func reloginRemedy(tool string) message {
	return msgf("to log in again as the active account outside a bound directory, run: kae relogin %s (captures the new login and keeps it live)", tool)
}

// loginRoute is what picks the login command a remedy names for one account.
type loginRoute struct {
	// active: the account is its tool's active one (globalLoginRemedy).
	active bool
	// managedClaude: the named Claude relogin selects the account's managed
	// login here (claudeNamedReloginSelectsManaged). Without it a Claude
	// remedy names the global login, as every other tool's does.
	managedClaude bool
	// moveOrdinary: the account is active and its managed relogin is named,
	// but the real user settings hold the empty value a restore writes, so
	// ordinary terminals read the global login and the relogin leaves them
	// there. The remedy then adds kae use claude, which points them at the
	// managed login the relogin renewed; the command it names stays the one
	// re-login. With no entry at all the relogin points them itself
	// (pointUnsetClaudeUserSettings).
	moveOrdinary bool
}

// loginRoute is the route of a tool's account whose active-ness the caller
// knows (loginRoutes).
func (app *App) loginRoute(tool string, active bool) loginRoute {
	return app.loginRoutes()(tool, active)
}

// loginRoutes returns the route of an account by its tool and active-ness.
// Only a Claude route looks up the managed relogin, once, on the first Claude
// route, so a caller without one leaves the Claude home unread.
func (app *App) loginRoutes() func(tool string, active bool) loginRoute {
	claude := sync.OnceValues(func() (managed, ordinaryGlobal bool) {
		managed = app.claudeNamedReloginSelectsManaged()
		return managed, managed && claudeUserSettingsEmptyAt(app.claudeUserSettingsPath())
	})
	return func(tool string, active bool) loginRoute {
		if tool != constants.ToolClaude {
			return loginRoute{active: active}
		}
		managed, ordinaryGlobal := claude()
		return loginRoute{active: active, managedClaude: managed, moveOrdinary: active && ordinaryGlobal}
	}
}

// accountLoginRemedy is the login for accountName as a remedy clause
// (accountLogin).
func accountLoginRemedy(tool, accountName string, route loginRoute) message {
	_, clause := accountLogin(tool, accountName, route)
	return clause
}

// accountLogin is the login for accountName, chosen by route as
// globalLoginRemedy says, as an argument vector and as a remedy clause from one
// branch, so the command a report carries and the one its message names stay
// the same. Only for a tool with a login command.
func accountLogin(tool, accountName string, route loginRoute) ([]string, message) {
	switch {
	case tool == constants.ToolClaude && route.managedClaude:
		return claudeReloginArgv(accountName), claudeManagedReloginGuide(accountName, route.moveOrdinary)
	case route.active:
		return []string{"kae", "relogin", tool}, reloginRemedy(tool)
	}
	return []string{"kae", "add", "--restore", tool, accountName},
		msgf("to log in as that account, run: kae add --restore %s %s (captures the new login and restores the previous live state)", tool, accountName)
}

// globalLoginRemedy names the login for one account snapshot. A Claude account
// whose managed relogin runs here names that relogin (loginRoute). Otherwise the
// command depends on whether the account is the tool's active one: `kae add --restore` puts
// the previous live login back after capturing, and for the active account that
// previous login is the same account's older copy, so its re-login is
// `kae relogin <tool>`, which keeps the new login live (docs/CLI.md § Recovery
// guidance).
func globalLoginRemedy(tool, accountName string, route loginRoute) message {
	if tool == constants.ToolClaude && route.managedClaude {
		// The managed login is the one every Claude using the account reads,
		// and its relogin checks the account itself (docs/CLI.md § Recovery
		// guidance).
		return claudeManagedReloginGuide(accountName, route.moveOrdinary)
	}
	if adapter.SwitchingStopped(tool) {
		// No kae command logs it in or restores it.
		return msgf("%s switching is stopped, so kae cannot log account %s in again (see docs/ADAPTERS.md)", tool, accountName)
	}
	return msgf("confirm account %s and the intended global store outside a bound directory; stop other sessions using that credential, then, %s",
		accountName, accountLoginRemedy(tool, accountName, route))
}
