// Package constants holds the JSON contract vocabulary: tool ids, drivers,
// artifact kinds, status tokens, error codes, and exit codes. Commands and
// adapters must use these constants instead of inline literals.
//
// It also holds the few tables that are not contract vocabulary but have nowhere
// else to live: two packages need the same answer and cannot import each other, so
// the shared low layer owns the one copy. PrivateBindItems is the case to compare a
// new one against — internal/cmd builds a bind's symlink denylist from it while
// internal/config refuses a user from re-listing any of it, and config cannot import
// cmd. Do not put anything here that a single package could own.
package constants

// SchemaVersion is the integer schema version of all stable JSON reports.
const SchemaVersion = 1

// Refusal reasons for checking managed Codex turns before a switch.
const (
	CodexTurnWaitTimeout       = "codex_turn_wait_timeout"
	CodexTurnStatusUnavailable = "codex_turn_status_unavailable"
	CodexTurnWaitCanceled      = "codex_turn_wait_canceled"
	CodexTurnStarted           = "codex_turn_started"
)

// SwitchReasonClaudeAccountChoice refuses a switch that open Claude
// conversations may stop after, at Claude's account choice.
const SwitchReasonClaudeAccountChoice = "claude_account_choice"

// Tool identifiers.
const (
	ToolClaude   = "claude"
	ToolCodex    = "codex"
	ToolAgy      = "agy"
	ToolOpencode = "opencode"
	ToolCursor   = "cursor"
	ToolCopilot  = "copilot"
)

// Tools is the canonical tool ordering for reports and iteration.
var Tools = []string{ToolClaude, ToolCodex, ToolAgy, ToolOpencode, ToolCursor, ToolCopilot}

// RemovedTools maps tools kae no longer supports to their successor, for
// error messages and for config tolerance; docs/DATA-MODEL.md § Config Schema
// owns the tolerance rule.
var RemovedTools = map[string]string{
	"gemini": ToolAgy, // upstream retired Gemini CLI for Antigravity (2026-05)
}

// Companion identifiers. Companions are auth-lockstep targets (git, gh, cloud
// CLIs) whose identity kae binds per profile by driving env/config — it does
// not capture their credentials the way it does Tools. The normative
// switched/preserved contract is docs/ADAPTERS-COMPANION.md.
const (
	CompanionGit        = "git"
	CompanionGH         = "gh"
	CompanionCloudflare = "cloudflare"
	CompanionKubectl    = "kubectl"
)

// Companions is the canonical companion ordering for reports and iteration.
var Companions = []string{CompanionGit, CompanionGH, CompanionCloudflare, CompanionKubectl}

// CompanionKnobExpectedLogin is the reserved, non-secret companion knob holding
// the login a token companion's stored token must resolve to. kae fills it in at
// `kae companion add` time from the token's live identity (via the spec's
// LoginProbe), and doctor's companion_token_drift check compares the live login
// against it. It is deliberately not a Spec.Knob, so users cannot set it
// directly and it is never delivered as an environment variable.
const CompanionKnobExpectedLogin = "expected_login"

// The git companion's identity knobs: the user.* keys its generated config sets.
const (
	CompanionGitKnobName  = "name"
	CompanionGitKnobEmail = "email"
)

// Companion override kinds: how a companion's identity is delivered.
//   - OverrideGitConfig: render a kae-owned git config file, point an env var
//     (GIT_CONFIG_GLOBAL) at it; the file [include]s the user's own config.
//   - OverrideToken: secret env var(s) resolved at mise eval time via an
//     exec() lookup against the secret backend (never written to disk).
//   - OverrideConfigDir: env var(s) point at a user-provided config path.
const (
	OverrideGitConfig = "git-config"
	OverrideToken     = "token"
	OverrideConfigDir = "config-dir"
)

// Switch modes / isolation kinds. The mechanism vocabulary is unified on
// shared/isolated/tree (docs/CONTEXT.md § Mechanism terms): the per-directory bind kinds
// match the user-facing -s/-i/-t flags and the on-disk path segments.
const (
	ModeAuth     = "auth"     // global shared (real home; bare use, run -s)
	ModeEnv      = "env"      // env-profile injection (run --env)
	ModeShared   = "shared"   // per-directory shared (kae pin --shared)
	ModeIsolated = "isolated" // per-directory isolated (kae pin --isolated)
	ModeTree     = "tree"     // per-directory tree (kae pin --tree)
	ModeSync     = "sync"     // global isolated (kae use --isolated)
)

// EnvKaeCompanionTokenWithhold, set to "1", makes the hidden companion token
// helper print nothing and open no secret backend: `kae companion show` sets it
// while mise evaluates a directory, so the judgment never reads a token.
const EnvKaeCompanionTokenWithhold = "KAE_COMPANION_TOKEN_WITHHOLD"

// EnvKaeProfile is the environment variable that pins a kae profile to a
// directory (rendered by kae mise init / kae pin, read by bare kae use).
const EnvKaeProfile = "KAE_PROFILE"

// The store whose health decides an account row's re-login warning.
// ReloginWarningStore names the store whose credential decides a warning.
type ReloginWarningStore string

func (ReloginWarningStore) Tokens() []string {
	return Strings(ReloginWarningStoreSaved, ReloginWarningStoreManaged)
}

const (
	ReloginWarningStoreSaved   ReloginWarningStore = "saved_credential"
	ReloginWarningStoreManaged ReloginWarningStore = "managed_login"
)

// The recorded global selection a switch starts from.
// GlobalSelectionMode is how a tool is selected globally.
type GlobalSelectionMode string

func (GlobalSelectionMode) Tokens() []string {
	return Strings(GlobalSelectionShared, GlobalSelectionIsolated, GlobalSelectionUnknown)
}

const (
	GlobalSelectionShared   GlobalSelectionMode = "shared"
	GlobalSelectionIsolated GlobalSelectionMode = "isolated"
	GlobalSelectionUnknown  GlobalSelectionMode = "unknown"
)

// EnvKaeClaudeDriver overrides the claude credential driver. Set to
// DriverValueFile to force the file-patch driver (.credentials.json under
// CLAUDE_CONFIG_DIR) even on darwin, so smoke/container checks never touch
// the real login keychain. It is an ephemeral escape hatch: a live macOS
// claude reads the keychain, not the file, so persisting it would break a
// real login. See docs/ADAPTERS.md and docs/VALIDATION.md.
const EnvKaeClaudeDriver = "KAE_CLAUDE_DRIVER"

const EnvKaeClaudeRunAccount = "KAE_CLAUDE_RUN_ACCOUNT"

// EnvKaeClaudeRunLogin, EnvKaeClaudeRunExecutable and EnvKaeClaudeRunPID mark
// the child of a claude kae run -s for kae's claude entry: the managed login a
// claude it starts runs on, the real claude the run resolved, and the run's
// process, without which the mark no longer applies (docs/CLI.md § kae run
// Semantics).
const (
	EnvKaeClaudeRunLogin      = "KAE_CLAUDE_RUN_LOGIN"
	EnvKaeClaudeRunExecutable = "KAE_CLAUDE_RUN_EXECUTABLE"
	EnvKaeClaudeRunPID        = "KAE_CLAUDE_RUN_PID"
)

// EnvKaeAccount labels an explicit kae run target for the child process.
// It is informational and must not be used to authorize or attribute a read.
const EnvKaeAccount = "KAE_ACCOUNT"

const (
	RunAuthMissing        = "login_missing"
	RunAuthExpired        = "login_expired"
	RunAuthUnverified     = "login_unverified"
	RunSetupRequired      = "setup_required"
	RunWorkspaceUntrusted = "workspace_untrusted"
)

// DriverValueFile is the only accepted value for EnvKaeClaudeDriver (and the
// [tools.claude] driver config option): force the file-patch driver.
const DriverValueFile = "file"

// Driver identifiers.
const (
	DriverClaudeFilePatch     = "claude-file-patch"
	DriverClaudeKeychainPatch = "claude-keychain-patch"
	DriverCodexAuthJSON       = "codex-auth-json"
	DriverCodexKeyring        = "codex-keyring"
	// DriverAgyFileSnapshot and DriverAgyKeychain are only read from accounts
	// captured before agy switching stopped; no adapter reports them now
	// (docs/DATA-MODEL.md).
	DriverAgyFileSnapshot = "agy-file-snapshot"
	DriverAgyKeychain     = "agy-keychain"
	// DriverOpencodeFilePatch is only read from accounts captured before opencode
	// switching stopped; no adapter reports it now (docs/DATA-MODEL.md).
	DriverOpencodeFilePatch    = "opencode-file-patch"
	DriverCursorKeychain       = "cursor-keychain"
	DriverCopilotConfigPointer = "copilot-config-pointer"
)

// Artifact kinds.
const (
	KindJSONPointer = "json-pointer"
	KindFile        = "file"
	KindKeychain    = "keychain"
)

// PrivateBindItem is one file a per-directory bind must keep private instead of
// sharing with the real tool home, and what that file is.
//
// Kind is not decoration: the two reasons are different and a single message
// would be wrong for one of them. An auth credential must stay private so the
// directory *authenticates* as its own account; claude's `.claude.json` must stay
// private so the directory can *name* its own account, since it holds the
// `/oauthAccount` cache and a link back to the real home makes every bound
// directory display whatever that home displays.
type PrivateBindItem struct {
	Tool string
	Name string
	Kind string
}

// PrivateBindItems is the **one** literal for that set, and it is deliberately
// here rather than beside either consumer. Three sites need it and they sit in
// two packages that cannot both own it: `internal/cmd` builds the shared bind's
// symlink denylist from it, and `internal/config` refuses a user from re-listing
// any of these in `shared_denylist_extra` (already denied) or
// `isolated_shared_items` (must never be shared) — and config cannot import cmd.
// Three hand-kept copies is what this was before, and v0.16.0 added `.claude.json`
// to two of them and missed the third, in the mode that promises more isolation.
//
// docs/ADAPTERS.md "Per-directory shared bind" is the normative description; this
// is the code it must match.
var PrivateBindItems = []PrivateBindItem{
	// .credentials.json is Linux-only for claude (macOS uses the keychain), but
	// listing it on every platform is harmless: absent means the link step is a no-op.
	{Tool: ToolClaude, Name: ".credentials.json", Kind: "auth credential"},
	{Tool: ToolClaude, Name: ".claude.json", Kind: "identity cache"},
	{Tool: ToolCodex, Name: "auth.json", Kind: "auth credential"},
}

// PrivateBindNames returns the file names a bind must keep private for one tool.
func PrivateBindNames(tool string) []string {
	names := []string{}
	for _, item := range PrivateBindItems {
		if item.Tool == tool {
			names = append(names, item.Name)
		}
	}
	return names
}

// PrivateBindKind reports what a file name is, for any tool that has it, and
// whether it is on the list at all.
//
// Tool-agnostic on purpose, because the two config fields it serves are: they are
// validated per `[tools.<tool>]` table but the answer does not depend on which,
// so `auth.json` is refused under `[tools.claude]` too. That over-refuses by one
// name per tool and misleads nobody; keying it per tool would let a user list
// another tool's credential file and be told it is fine.
func PrivateBindKind(name string) (string, bool) {
	for _, item := range PrivateBindItems {
		if item.Name == name {
			return item.Kind, true
		}
	}
	return "", false
}

// CheckStatus is a doctor check's status.
type CheckStatus string

func (CheckStatus) Tokens() []string {
	return Strings[CheckStatus](StatusOK, StatusWarn, StatusError, StatusSkipped)
}

// Check status tokens for doctor and warnings.
const (
	StatusOK      = "ok"
	StatusWarn    = "warn"
	StatusError   = "error"
	StatusSkipped = "skipped"
)

// CheckCode is a doctor check's code. checkCodes lists every one; a test
// fails a Check constant it leaves out.
type CheckCode string

func (CheckCode) Tokens() []string { return Strings(checkCodes...) }

var checkCodes = []CheckCode{
	CheckBinaryPresent,
	CheckAuthPresent,
	CheckDriver,
	CheckEnvConflict,
	CheckCredentialStore,
	CheckSecretBackend,
	CheckConfigValid,
	CheckUnsupported,
	CheckFileMode,
	CheckCredentialStale,
	CheckCredentialExpiring,
	CheckCredentialSuperseded,
	CheckSecretOrphan,
	CheckAccountUnreadable,
	CheckSecretMissing,
	CheckCompanionMissing,
	CheckCompanionBinary,
	CheckCompanionDrift,
	CheckCompanionTokenDrift,
	CheckIdentityDrift,
	CheckIdentityRecordInvalid,
	CheckUpstreamVersion,
	CheckPinStale,
	CheckPinIndexIncomplete,
	CheckActiveOrphan,
	CheckCredentialUnsplit,
	CheckResidentDrift,
	CheckCredentialAccountConflict,
	CheckCredentialOwnerMismatch,
	CheckPlaintextFallback,
	CheckKeychainInteraction,
	CheckManagedBinding,
	CheckManagedLoginMissing,
	CheckManagedLoginRejected,
	CheckLoginMaintenanceStopped,
	CheckClaudeAcknowledgement,
	CheckCurrentLoginOtherAccount,
	CheckChatGPTApp,
	CheckLoginNotRenewed,
}

// Doctor check codes.
const (
	CheckBinaryPresent   CheckCode = "binary_present"
	CheckAuthPresent     CheckCode = "auth_present"
	CheckDriver          CheckCode = "driver"
	CheckEnvConflict     CheckCode = "env_conflict"
	CheckCredentialStore CheckCode = "credential_store"
	CheckSecretBackend   CheckCode = "secret_backend"
	CheckConfigValid     CheckCode = "config_valid"
	CheckUnsupported     CheckCode = "unsupported"
	CheckFileMode        CheckCode = "file_mode"
	CheckCredentialStale CheckCode = "credential_stale"
	// CheckCredentialExpiring: a captured snapshot still works but will need an
	// interactive re-login within the lead time. Deliberately its own code rather
	// than a second band of credential_stale: that code means "cannot open a
	// session", and a consumer filtering on it to find broken accounts must not
	// start matching accounts that are fine for another five days.
	CheckCredentialExpiring CheckCode = "credential_expiring"
	// CheckCredentialSuperseded: another copy of one account's credential refreshed
	// later than the copy in a bound directory, and for a tool whose refresh token
	// rotates single-use that means the one in the directory can no longer refresh.
	// Its own code and not a band of credential_stale for the reason above and one
	// more: the two read *different* fields, so a superseded copy reports `ok` on
	// every freshness surface — the deadline they judge by (refreshTokenExpiresAt)
	// is exactly what invalidation does not move.
	CheckCredentialSuperseded CheckCode = "credential_superseded"
	CheckSecretOrphan         CheckCode = "secret_orphan"
	// CheckAccountUnreadable: a stored secret item belongs to an account whose
	// account.toml cannot be read, whose snapshot directory is there without one, or
	// whose snapshot directory cannot be checked, so whether it is an orphan is not
	// known.
	CheckAccountUnreadable CheckCode = "account_unreadable"
	// CheckSecretMissing: the mirror of secret_orphan — a snapshot declares a
	// stored payload the secret backend does not have, so applying that account
	// cannot restore the artifact. Its own code because it needs no enumeration:
	// it looks up the refs one snapshot names, so unlike secret_orphan it works on
	// the darwin keychain too.
	CheckSecretMissing    CheckCode = "secret_missing"
	CheckCompanionMissing CheckCode = "companion_missing" // a bound token knob has no stored secret
	CheckCompanionBinary  CheckCode = "companion_binary"  // a bound companion's CLI is not in PATH
	CheckCompanionDrift   CheckCode = "companion_drift"   // live git identity differs from the bound one
	// CheckCompanionTokenDrift: the live login a bound token resolves to differs
	// from the companion's expected_login. opt-in (it needs a network call).
	CheckCompanionTokenDrift CheckCode = "companion_token_drift"
	// CheckIdentityDrift: a tool's live identity-only artifact no longer names the
	// account kae applied — someone or something outside kae rewrote it. Offline:
	// stored against live, compared on the spec's IdentityKeys (the keys that name
	// the account) and not byte-wise, since the tool renews the rest on its own.
	CheckIdentityDrift CheckCode = "identity_drift"
	// CheckIdentityRecordInvalid: a recorded identity payload is not an account record.
	CheckIdentityRecordInvalid CheckCode = "identity_record_invalid"
	// CheckUpstreamVersion: the installed tool is a newer major/minor than the
	// version its adapter's behaviour assumptions were verified against.
	CheckUpstreamVersion CheckCode = "upstream_version"
	// CheckPinStale: a directory bound with `kae pin` no longer exists, or binds
	// an account that no longer does.
	CheckPinStale CheckCode = "pin_stale"
	// CheckPinIndexIncomplete: one or more bound directories could not be
	// enumerated, so absence from the index is not evidence of no readers.
	CheckPinIndexIncomplete CheckCode = "pin_index_incomplete"
	// CheckActiveOrphan: kae cannot confirm the account state.json records as
	// active — no snapshot by that name, one whose metadata will not parse, or a
	// state file it cannot read at all.
	CheckActiveOrphan CheckCode = "active_orphan"
	// CheckCredentialUnsplit: a bound directory still keeps its own copy of an
	// account's credential, because it was bound before kae gave each account one
	// shared credential store. Every such copy is invalidated the moment any other
	// binding of that account refreshes, so this is the migration prompt: re-run
	// `kae pin` in that directory.
	CheckCredentialUnsplit CheckCode = "credential_unsplit"
	// CheckResidentDrift: a tool's managed daemon for the real home holds another
	// account than the live credential, or kae cannot read which one it holds.
	// A local probe of the daemon's socket, not an offline comparison.
	CheckResidentDrift CheckCode = "resident_drift"
	// CheckCredentialAccountConflict: the live login or a saved snapshot carries
	// one account's tokens under another account's record (codex today). Offline:
	// it reads the payload, never the network.
	CheckCredentialAccountConflict CheckCode = "credential_account_conflict"
	// CheckCredentialOwnerMismatch: a claude snapshot's saved credential names
	// another account than the snapshot's own identity record, so the owner
	// comparison declines that account's own later logins. Offline.
	CheckCredentialOwnerMismatch CheckCode = "credential_owner_mismatch"
	// CheckCurrentLoginOtherAccount: the account the real home's Claude
	// configuration records as signed in is not kae's current Claude account,
	// as after a /login as another account. Offline; reads no credential.
	CheckCurrentLoginOtherAccount CheckCode = "current_login_other_account"
	// CheckPlaintextFallback: Claude's plaintext fallback beside its Keychain store.
	CheckPlaintextFallback CheckCode = "plaintext_fallback"
	// CheckKeychainInteraction: kae's read of Claude's Keychain item got exit 36.
	CheckKeychainInteraction CheckCode = "keychain_interaction"
	// CheckManagedBinding: a binding on an account's managed Claude login names
	// a generation that is no longer selected, or the account has none selected.
	CheckManagedBinding CheckCode = "managed_binding"
	// CheckManagedLoginMissing: a registered Claude account has no managed login
	// yet, so a claude switch to it is refused until its re-login enrolls one.
	CheckManagedLoginMissing CheckCode = "managed_login_missing"
	// CheckManagedLoginRejected: the provider rejected an account's selected
	// managed Claude login, and it has not changed since.
	CheckManagedLoginRejected CheckCode = "managed_login_rejected"
	// CheckLoginMaintenanceStopped: automatic login maintenance is on for a
	// tool, but its background job does not run.
	CheckLoginMaintenanceStopped CheckCode = "login_maintenance_stopped"
	// CheckClaudeAcknowledgement: the real home's Claude configuration holds a
	// true top-level member that an account's shared-config configuration lacks:
	// a notice acknowledgement the next launch adds, or a member kae does not
	// carry. Names only; offline.
	CheckClaudeAcknowledgement CheckCode = "claude_acknowledgement"
	// CheckChatGPTApp: the app home of an account (kae app) needs attention: files
	// open to other users, a login made inside the app, an old copy in an open
	// app, or a removal that did not finish. Offline.
	CheckChatGPTApp CheckCode = "chatgpt_app"
	// CheckLoginNotRenewed: automatic login maintenance is on, but its last check
	// could not renew an account's Codex login, or its Claude checks keep failing.
	CheckLoginNotRenewed CheckCode = "login_not_renewed"
)

// Credential freshness states, the `credential` field of a `kae ls` /
// `kae accounts` account row and a `kae status` tool row. Absent (omitempty)
// means kae could not judge the snapshot: an opaque payload, one that records no
// usable deadline, or a secret store it could not read. The two non-ok states
// mirror the credential_stale / credential_expiring doctor checks exactly — they
// read the same predicates, so a row and a check can never disagree.
// CredentialState is a saved credential's freshness.
type CredentialState string

func (CredentialState) Tokens() []string {
	return Strings(CredentialOK, CredentialExpiring, CredentialStale)
}

const (
	CredentialOK       CredentialState = "ok"
	CredentialExpiring CredentialState = "expiring"
	CredentialStale    CredentialState = "stale"
)

// Subscription-window ids and where a listing's `usage` object came from.
// Absent `usage` means kae has no reading for that account, never that the
// account is under its limit.
const (
	UsageWindowFiveHour = "five_hour"
	UsageWindowSevenDay = "seven_day"
)

// UsageSource is where a listing's usage reading came from.
type UsageSource string

func (UsageSource) Tokens() []string {
	return Strings(UsageSourceLocal, UsageSourceCache, UsageSourceAppServer)
}

const (
	UsageSourceLocal     UsageSource = "local"
	UsageSourceCache     UsageSource = "cache"
	UsageSourceAppServer UsageSource = "app_server"
)

const (
	// UsageOriginLocal / UsageOriginRemote are how a cache entry was filled.
	// The listing reports UsageSourceCache for either once the file, not a
	// fresh local read, is what answered.
	UsageOriginLocal  = "local"
	UsageOriginRemote = "remote"
)

// UsageDelivery is how a usage reading reached kae.
type UsageDelivery string

func (UsageDelivery) Tokens() []string {
	return Strings(UsageDeliveryLocalFile, UsageDeliveryCacheReplay, UsageDeliveryRemoteResponse)
}

const (
	UsageDeliveryLocalFile      UsageDelivery = "local_file"
	UsageDeliveryCacheReplay    UsageDelivery = "cache_replay"
	UsageDeliveryRemoteResponse UsageDelivery = "remote_response"
)

// UsageTimeBasis is the clock a usage reading's time is measured by.
type UsageTimeBasis string

func (UsageTimeBasis) Tokens() []string {
	return Strings(UsageTimeBasisUnknown, UsageTimeBasisClientResponse)
}

const (
	UsageTimeBasisUnknown        UsageTimeBasis = "unknown"
	UsageTimeBasisClientResponse UsageTimeBasis = "client_response"
)

// What the probe of a resident daemon observed, the `observed` field of a
// switch report's `residents` entry for the `daemon` kind (docs/CLI.md
// § kae use Semantics, **Resident processes (codex)**): no socket, the daemon
// holds the compared account, it holds another one, kae could not read it, or,
// without connecting, its socket exists.
const (
	ResidentObservedAbsent  = "absent"
	ResidentObservedMatches = "matches"
	ResidentObservedDiffers = "differs"
	ResidentObservedUnknown = "unknown"
	// ResidentObservedPresent is a daemon whose socket exists, read by a run that
	// cannot restart it and so does not connect to it, or, on a `session` entry, a
	// terminal that keeps its account.
	ResidentObservedPresent = "present"
	// ResidentObservedRunning is the `observed` of a `desktop_app` entry: the
	// app is running. A desktop app kae could not tell about reads
	// ResidentObservedUnknown; one that is not running has no entry.
	ResidentObservedRunning = "running"
)

// The switch report's session_adoption (docs/CLI.md § `kae use ... --json`
// (the switch report)): open sessions are observed and wait for a later
// request, the check failed, or no route observes them.
const (
	SwitchSessionAdoptionPending    = AdoptionPending
	SwitchSessionAdoptionUnknown    = AdoptionUnknown
	SwitchSessionAdoptionUnverified = "unverified"
)

// The `kind` of a switch report's `residents` entry: codex's managed daemon, the
// ChatGPT desktop app, and codex on a terminal outside the managed daemon
// (docs/CLI.md § `kae use ... --json` (the switch report)). A session entry's
// `observed` is ResidentObservedPresent, ResidentObservedUnknown (kae could not
// tell, or did not count) or ResidentObservedAbsent.
const (
	ResidentKindDaemon  = "daemon"
	ResidentKindSession = "session"
	// ResidentKindDesktopApp is the ChatGPT desktop app (macOS).
	ResidentKindDesktopApp = "desktop_app"
)

// The `outcome` of a `residents` entry: nothing to do, what --dry-run would do,
// the four results of a restart (restart_pending: kae stopped waiting for the
// command at its limit and left it running), --no-restart, and a warning in place
// of an action (docs/CLI.md § `kae use ... --json` (the switch report)).
const (
	ResidentOutcomeNone              = "none"
	ResidentOutcomePlanned           = "planned"
	ResidentOutcomeRestarted         = "restarted"
	ResidentOutcomeRestartUnverified = "restart_unverified"
	ResidentOutcomeRestartFailed     = "restart_failed"
	ResidentOutcomeRestartPending    = "restart_pending"
	ResidentOutcomeOptedOut          = "opted_out"
	ResidentOutcomeWarned            = "warned"
)

// The `outcome` of a `desktop_app` entry beyond the shared ones above: the
// confirmation answered no, and how a consented quit and relaunch ended
// (docs/CLI.md § kae use Semantics, **Resident processes (codex)**, step 5).
const (
	ResidentOutcomeDeclined       = "declined"
	ResidentOutcomeRelaunched     = "relaunched"
	ResidentOutcomeRelaunchFailed = "relaunch_failed"
	ResidentOutcomeQuitTimeout    = "quit_timeout"
	ResidentOutcomeQuitDenied     = "quit_denied"
	ResidentOutcomeQuitFailed     = "quit_failed"
)

// RebindOutcome is how a guarded directory re-bind ended (docs/CLI.md § kae pin).
type RebindOutcome string

func (RebindOutcome) Tokens() []string {
	return Strings(RebindOutcomeRefused, RebindOutcomeApplied, RebindOutcomeIndeterminate)
}

const (
	RebindOutcomeRefused       RebindOutcome = "refused"
	RebindOutcomeApplied       RebindOutcome = "applied"
	RebindOutcomeIndeterminate RebindOutcome = "indeterminate"
)

// Backup reasons, the `reason` field of a backup's metadata and of every
// `kae backup list --json` row. They are a JSON contract vocabulary, so they live
// here rather than as literals at the five createBackup call sites — where they
// were, and where the hand-written enumeration in docs/DATA-MODEL.md went stale the
// first time one was added (`BackupReasonRunUnattributable`). That doc now points
// here instead of restating them; to see the whole set, read this block.
//
// Four of them record "the live state before kae changed it", which is what makes a
// rollback a rollback. RunUnattributable does not: it records the post-child state
// `kae run -s` **declined to adopt**, or the new Claude login `kae add --restore` could
// not save, kept only so a refusal is not a deletion (docs/CLI.md § kae run Semantics). A consumer that treats every backup as an undo
// target has to reckon with that difference.
const (
	BackupReasonSwitch            = "switch"
	BackupReasonRollback          = "rollback"
	BackupReasonRun               = "run"
	BackupReasonLogin             = "login"
	BackupReasonRunUnattributable = "run-unattributable"
)

// Exit codes and their stable error-code tokens.
const (
	ExitOK             = 0
	ExitError          = 1
	ExitInvalidConfig  = 2
	ExitAuthMissing    = 3
	ExitLockBusy       = 4
	ExitUnsupported    = 5
	ExitCLIMissing     = 6
	ExitNotFound       = 7
	ExitPermission     = 8
	ExitSecretStore    = 9
	ExitUnsafeRefused  = 10
	ExitAuthUnchanged  = 11
	ExitConfigConflict = 12
	ExitUsage          = 64
	ExitCancelled      = 130
)

// Error-code tokens used in JSON error reports.
// ReportErrorCode is an error report's error_code.
type ReportErrorCode string

func (ReportErrorCode) Tokens() []string {
	return Strings[ReportErrorCode](CodeOK, CodeError, CodeInvalidConfig, CodeAuthMissing, CodeLockBusy, CodeUnsupported,
		CodeCLIMissing, CodeNotFound, CodePermission, CodeSecretStore, CodeUnsafeRefused, CodeAuthUnchanged, CodeConfigConflict, CodeUsage, CodeCancelled)
}

const (
	CodeOK             ReportErrorCode = "ok"
	CodeError          ReportErrorCode = "error"
	CodeInvalidConfig  ReportErrorCode = "invalid_config"
	CodeAuthMissing    ReportErrorCode = "auth_missing"
	CodeLockBusy       ReportErrorCode = "lock_busy"
	CodeUnsupported    ReportErrorCode = "unsupported"
	CodeCLIMissing     ReportErrorCode = "cli_missing"
	CodeNotFound       ReportErrorCode = "not_found"
	CodePermission     ReportErrorCode = "permission"
	CodeSecretStore    ReportErrorCode = "secret_store"
	CodeUnsafeRefused  ReportErrorCode = "unsafe_refused"
	CodeAuthUnchanged  ReportErrorCode = "auth_unchanged"
	CodeConfigConflict ReportErrorCode = "config_conflict"
	CodeUsage          ReportErrorCode = "usage"
	CodeCancelled      ReportErrorCode = "cancelled"
)

// LiveState is what a failed shared switch left, an error report's live_state.
type LiveState string

func (LiveState) Tokens() []string {
	return Strings[LiveState](LiveStateUnchanged, LiveStateRestored)
}

const (
	LiveStateUnchanged LiveState = "unchanged" // failed before the first write to a current login
	LiveStateRestored  LiveState = "restored"  // every current login is back from the backup
)

// ErrorCode returns the stable token for an exit code.
func ErrorCode(exit int) ReportErrorCode {
	switch exit {
	case ExitOK:
		return CodeOK
	case ExitInvalidConfig:
		return CodeInvalidConfig
	case ExitAuthMissing:
		return CodeAuthMissing
	case ExitLockBusy:
		return CodeLockBusy
	case ExitUnsupported:
		return CodeUnsupported
	case ExitCLIMissing:
		return CodeCLIMissing
	case ExitNotFound:
		return CodeNotFound
	case ExitPermission:
		return CodePermission
	case ExitSecretStore:
		return CodeSecretStore
	case ExitUnsafeRefused:
		return CodeUnsafeRefused
	case ExitAuthUnchanged:
		return CodeAuthUnchanged
	case ExitConfigConflict:
		return CodeConfigConflict
	case ExitUsage:
		return CodeUsage
	case ExitCancelled:
		return CodeCancelled
	default:
		return CodeError
	}
}

// IsTool reports whether name is a known tool id.
func IsTool(name string) bool {
	for _, t := range Tools {
		if t == name {
			return true
		}
	}
	return false
}

// IsCompanion reports whether name is a known companion id.
func IsCompanion(name string) bool {
	for _, c := range Companions {
		if c == name {
			return true
		}
	}
	return false
}

// Preservation record states describe persistence, not credential validity.
const (
	PreservationStatePending    = "pending"
	PreservationStateReady      = "ready"
	PreservationStateDeleting   = "deleting"
	PreservationIdentityUnknown = "unknown"
	// PreservationModeClaudePlaintext is the origin mode of a plaintext Claude
	// credential a launch moved (docs/DATA-MODEL.md § Preservation records).
	PreservationModeClaudePlaintext = "claude-plaintext"
	// PreservationRealHomeAccount is the account label of a record from the real
	// home's ~/.claude, which no account store owns.
	PreservationRealHomeAccount = "-"
)

// The outcomes state.json keeps for a plaintext Claude credential a launch left
// in place (docs/DATA-MODEL.md § State, claude_plaintext_kept).
const (
	// ClaudePlaintextKeptNewer holds a registered account's newer login.
	ClaudePlaintextKeptNewer = "newer"
	// ClaudePlaintextKeptUnconfirmed is a file kae could not confirm it may
	// move: no Keychain item, or a comparison it could not complete.
	ClaudePlaintextKeptUnconfirmed = "unconfirmed"
	// ClaudePlaintextKeptFailed is a file kae could not copy.
	ClaudePlaintextKeptFailed = "failed"
)

// The outcome of each claude_plaintext_moves entry a quota watch reports
// (docs/CLI.md § Watch plaintext moves).
// ClaudePlaintextMoveOutcome is what a plaintext Claude credential move did.
type ClaudePlaintextMoveOutcome string

func (ClaudePlaintextMoveOutcome) Tokens() []string {
	return Strings(ClaudePlaintextMoveMoved, ClaudePlaintextMoveKeptNewer, ClaudePlaintextMoveChanged,
		ClaudePlaintextMoveRenewing, ClaudePlaintextMoveFailed, ClaudePlaintextMoveLeftoverKept)
}

const (
	ClaudePlaintextMoveMoved        ClaudePlaintextMoveOutcome = "moved"
	ClaudePlaintextMoveKeptNewer    ClaudePlaintextMoveOutcome = "kept_newer"
	ClaudePlaintextMoveChanged      ClaudePlaintextMoveOutcome = "changed"
	ClaudePlaintextMoveRenewing     ClaudePlaintextMoveOutcome = "renewing"
	ClaudePlaintextMoveFailed       ClaudePlaintextMoveOutcome = "failed"
	ClaudePlaintextMoveLeftoverKept ClaudePlaintextMoveOutcome = "leftover_kept"
)

// Metadata-list diagnostics describe enumeration only, never payload validity.
const (
	ListIssueEnumeration = "enumeration_failed"
	ListIssueRead        = "metadata_unreadable"
	ListIssueInvalid     = "metadata_invalid"
	ListIssueEntry       = "unexpected_entry"
	ListWarningConfig    = "config_invalid"
)

// Place vocabulary: the rows `kae ls` lists as places (docs/CLI.md § kae ls
// Semantics). A tool group is named by the tool itself, so only the fixed groups
// have tokens here. The kinds deliberately do not reuse the companion override
// kind OverrideConfigDir: a place is a directory a user reaches, not a delivery
// mechanism.
const (
	PlaceGroupAccount = "account"
	PlaceGroupPin     = "pin"
	PlaceGroupRepo    = "repo"
	PlaceGroupKae     = "kae"
)

// PlaceGroups are the fixed target words, in the order bare `kae ls` shows their
// groups; the tool groups sit between pin and repo.
var PlaceGroups = []string{PlaceGroupAccount, PlaceGroupPin, PlaceGroupRepo, PlaceGroupKae}

// Place kinds. The four tool levels match the level selectors (`--project`,
// `--below`, `--home`); `user` is the effective user level, which is also the
// real home when nothing else applies. `session` is claude's per-working-directory
// transcript directory under the user level; no selector chooses it.
// PlaceKind is a place row's kind.
type PlaceKind string

func (PlaceKind) Tokens() []string {
	return Strings(PlaceKindUser, PlaceKindProject, PlaceKindBelow, PlaceKindHome, PlaceKindSession,
		PlaceKindBoundDirectory, PlaceKindRepositoryRoot, PlaceKindKaeConfig, PlaceKindKaeData, PlaceKindKaeState)
}

const (
	PlaceKindUser           PlaceKind = "user"
	PlaceKindProject        PlaceKind = "project"
	PlaceKindBelow          PlaceKind = "below"
	PlaceKindHome           PlaceKind = "home"
	PlaceKindSession        PlaceKind = "session"
	PlaceKindBoundDirectory PlaceKind = "bound-directory"
	PlaceKindRepositoryRoot PlaceKind = "repository-root"
	PlaceKindKaeConfig      PlaceKind = "config"
	PlaceKindKaeData        PlaceKind = "data"
	PlaceKindKaeState       PlaceKind = "state"
)

// Place sources: what decided a user level or bound-directory row.
// PlaceSource is what decides a user level.
type PlaceSource string

func (PlaceSource) Tokens() []string {
	return Strings(PlaceSourcePin, PlaceSourceGlobal, PlaceSourceExplicit)
}

const (
	PlaceSourcePin      PlaceSource = "pin"      // the nearest ancestor bound directory's binding
	PlaceSourceGlobal   PlaceSource = "global"   // what applies globally (kae use -i, else the real home)
	PlaceSourceExplicit PlaceSource = "explicit" // -s <tool> / -i <tool> <account> on the command line
)

// What claude reads from a project level `.claude/` (a place row's `applies`).
// PlaceApplies is what claude reads at a project level.
type PlaceApplies string

func (PlaceApplies) Tokens() []string {
	return Strings(PlaceAppliesSettings, PlaceAppliesLocalSettings, PlaceAppliesSkillsAgents, PlaceAppliesInstructions)
}

const (
	PlaceAppliesSettings      PlaceApplies = "settings"       // settings.json
	PlaceAppliesLocalSettings PlaceApplies = "local-settings" // settings.local.json
	PlaceAppliesSkillsAgents  PlaceApplies = "skills-agents"  // skills/, agents/, commands/
	PlaceAppliesInstructions  PlaceApplies = "instructions"   // CLAUDE.md, AGENTS.md
)

// Automatic login maintenance status.
const (
	ReloginAutomaticPending     = "pending"
	ReloginAutomaticEnabled     = "enabled"
	ReloginAutomaticDisabled    = "disabled"
	ReloginAutomaticUnsupported = "unsupported"
)
