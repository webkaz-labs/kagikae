# Credential rules

Rules about a credential **copy** — where one lives, and who may overwrite,
harvest, attribute, order or delete one, in what order. Read this file before
touching any of that. Do not trust a list of the call sites; find them:
`git grep -ln 'dirCredential\|supersedes\|harvest\|Attribut\|unintendedLinks\|buildLsPins\|EnvConflict\|codexApp' internal/`
— `EnvConflict` is the only term that reaches `internal/adapter/`, so a rule about
adapter-level code is silently missing without it.

**This is not every credential rule.** [AGENTS.md](../AGENTS.md) § Implementation
Boundaries routes credential work here, so **this file is the normative text** and a
code comment citing `AGENTS.md` for one of these rules means the section here. That
section also keeps the credential rules an ordinary task does consult, so a question
this file does not answer may still have an answer there.

An observation a rule rests on stays beside the rule, with its version and date.

## Resolving a credential's location

Where a credential lives can be a **rule, not a constant**, and only the
adapter may evaluate it. claude derives its keychain service name from
`CLAUDE_CONFIG_DIR` (`Claude Code-credentials-<sha8>` over the env string
**NFC-normalized**, with no path cleaning at all — so a trailing slash is a
different item, and a decomposed non-ASCII component must be normalized before
hashing or kae writes an item claude never reads), and kae's own isolation modes
are what set that variable. A name modelled as a constant makes every bound
directory on macOS run the previous account with every offline guard green,
because the tool reads the keychain first and its first token refresh creates the
per-directory item and deletes the file kae wrote. So: resolve a credential's location by asking the adapter with an env
built for the target directory (`dirCredentialSpec`), never by recomputing a
path or a service name at the call site; and when a write to the authoritative
store fails, return the error — a fallback to the secondary store reports
success while the tool reads something else.

### Exact Keychain address for an unattended read

The adapter supplies the verified macOS file-backed Keychain path and the
explicit service and account. Select the path from the verified credential
route and its trusted directory. The reader requires a canonical, singly
linked, user-owned regular file and a user-owned parent directory, both
protected from group and other writes. It checks the path reported by
Security.framework, verifies that the store is unlocked and readable, and
rechecks the file and parent identities before returning.

Claude managed renewal restricts that route to the effective login user's
exact `~/Library/Keychains/login.keychain-db`. With interaction disabled,
the reader verifies the current user preference domain, the designated
login Keychain, the default and the sole entry in the user-domain search
list. All must refer to that exact login route. The effective search list can additionally include the
standard System Keychain after the login Keychain. Password lookups stay
within the login Keychain. The reader rechecks the reported route before
returning a result.

The managed-store quota read hands this route to Claude Code through a
private HOME whose only entry links `Library/Keychains/login.keychain-db` to
the exact path. The link is the client's route alone. Kae's own reader
still requires the canonical path and refuses the link as an alias.

Every read of the selected managed login item that the managed renewal
decision makes, and the owner check of that item for a person-started
`kae run -i --managed-login` launch, uses
`/usr/bin/security find-generic-password -s <service> -a <account> -w <path>`
at this same address, after the in-process metadata search verified the
route and a unique match ([SECURITY.md](SECURITY.md#unattended-keychain-reads)).
The item revision must match before and after the command. The owner check
passes only when the stored provider user and organization equal those the
selected directory records in the same read of its identity, and that
identity names the saved account.

A relogin reads two items the same way: the selected managed login item, to see
whether it is signed out, and the staged login it is about to move there
([below](#moving-an-approved-login-into-a-signed-out-one)).

A search of that one store must yield exactly one matching generic password
before any payload is read. An empty legacy search can also indicate a
database activation failure, so it leaves the lookup unverified. An address
mismatch, ambiguous match, unavailable or locked store, or native read
failure likewise leaves the lookup unverified.

For managed renewal, use the verified data root for snapshot and managed
file access and the verified generation for the selected Keychain address.
Keep the configured path spelling separately. Derive each legacy comparison
service from the literal credential base used by that route, including
recorded binding exports. Two spellings of the same directory can hash to
different services. Require complete binding evidence and a verified
lookup or verified absence at every comparison address before judging the
grant independent.
The global binding check reads the invoking process's state and mise
configuration. Coverage of historical global bindings under other
configurations remains unresolved.

## When a store's rule is not knowable from the environment

**Some of a store's rule is not knowable from the environment, and there the
answer is never a guess.** Three shapes, all live. Two leave a proxy in the
environment, so they **warn** (`env_conflict`, and the adapter keeps its own
path): kae and the tool read the *same* variable differently (a **relative**
`XDG_DATA_HOME` / `COPILOT_HOME` resolves against the *tool's* cwd, and kae is
invoked from anywhere in the project — so following it verbatim is not by itself
the fix), and a store chosen by something outside the variable that still has an
env-visible trigger (agy's pre-stop model: it skipped the keychain on an ssh/wsl
detector, which reads variables, though its sibling container detector read
`/.dockerenv` and its 1s keyring timeout had no proxy at all; that model is in
[ADAPTERS.md](ADAPTERS.md) at commit 946336dc). The third leaves **no proxy at all** — a
flag outranks the variable (copilot's deprecated `--config-dir` beats
`COPILOT_HOME`) — and an unobservable branch must not be turned into a warning
on the observable one; record it in `docs/ADAPTERS.md` and move on. In every
shape: **never declare an artifact for a location you could not measure** — a
guessed path is a write nothing reads, which is the defect this whole section
exists for.

## A credential that belongs to an account, not a directory

**A credential can belong to an account rather than to a directory, and then the
rules invert.** claude's `CLAUDE_SECURESTORAGE_CONFIG_DIR` moves the credential
without moving the sessions, so a bind exports **two** variables and every
per-directory resolution takes a pair (`bindDirs`) — the config dir and the
credential store. `docs/ADAPTERS.md` § Per-account credential store is normative;
three traps that outlive the code. The pair is swappable at a call site and getting
it backwards is silent: attribution reads the identity cache, which stays in the
**config** dir, so handing it the credential store makes every identity look like
one that escapes its store and the harvest refuses every time — overwriting the
copy it came to preserve. A store's credential location is read from the recorded
binding and **never derived from the account**: the store walk returns stores of
older bindings forever, so a leftover store bound to one account would otherwise be
handed another account's credential to harvest, and a matching identity cache files
one account's token under the other's name. And deleting inverts: a per-account
store is not one directory's to remove, so a bind's sweep leaves it and only
`unpin --purge` may take it, after counting every fragment **and** `state.synced` —
where a source kae could not read has to mean keep, since "no reference found" and
"kae could not look" differ by one logged-out sibling.

## Removing a per-directory credential

**A per-directory credential has to be removed when nothing points at it any
more.** `removeDirCredential` is normative for *which* ones — how a keychain item is
addressed at all (service **and** account, never service alone before a write) stays
in [ADAPTERS.md](ADAPTERS.md) § Keyring item contract — and the rule is two
rules over two kinds, not one: a **keychain item** where the adapter declares it
`KeychainDirBindable`, and a **file** credential only where it is no longer the
copy its own store reads (the account's own store, or a store a migration just
moved the credential out of). Do not restate that anywhere; link to it. A gate of
keychain items only would leave a full plaintext copy of a live account behind.
The item is still the case that most needs the sweep: it lives under a per-directory
service name that appears nowhere in kae's data dir, so kae cannot *address* one
without already knowing the string it hashes from.
Such items can be enumerated on darwin: `security dump-keychain` lists item
attributes (service, account, dates) with no prompt (2026-08-04; it found five stale
per-directory items on a real machine). **The sweep's design does not change**: an
enumeration tells you an item exists, never whether another directory still reads
it, and only a fragment says that (§ A store tree is history; a fragment is the
binding). Two caveats. Never pass `-d` — it prompts per item and prints the secret.
And an empty enumeration is not proof of nothing: it reads only file-based keychains,
so a future move to the Data Protection keychain would make this silently return
zero, the same trap as comparing two empty greps.
Things that must move in lockstep with it — not a closed list: a **new**
per-directory mechanism is a row in `bindModes` (`internal/cmd/modes.go`), and the
row covers both: the `dirCredentialStores`
walk visits every row (its `perAccount` picks the per-account layout), so its stores
are swept, and `modeLabelStale` derives label polarity from `perAccount` — a per-account store's label is
evidence, an account-agnostic one's a leftover that would otherwise be kept and then
destroyed on the next run. A mode with no row is *not stale*. The sweep must
run **after** the new binding is written, or a mid-sequence failure leaves the live
binding pointing at a store whose credential is already gone.

## Harvesting before a write or a delete

**The copy in a per-directory store can be newer than the snapshot, so every
write and delete of one harvests first.** claude's refresh token rotates
single-use, which turns "kae overwrote the directory's credential with an older
one" from a regression into a logout — reported as success, green in `kae doctor`,
failing up to 8h later inside the tool (`docs/VALIDATION.md` owns the measurement,
`docs/ROADMAP.md` the design). Order two copies by `expiresAt` and nothing else,
guarded `Known && !Revoked && !ExpiresAt.IsZero()` — a tombstone is a fully-formed
payload, so presence proves nothing — and keep it **claude-only** until another
tool's rotation is measured. Adding a tool needs a
measurement **and** an identity-only artifact for attribution to read; `docs/ROADMAP.md`
§ Rotation is measured for claude only owns that rule.

## One writer per snapshot

**When kae offers a Claude login to its account's snapshot, the copy may be deleted or overwritten
only once that login, or a later one, is saved or in a backup that the command names, and whether it
is saved is decided under the account's snapshot lock.** A comparison made before the lock is stale: another kae can save a later login from another copy in between. `saveLaterLogin` is the
one function that saves a login from a copy. Under the lock it reads the account and its saved login
again, past the command's read cache, and answers one of three things:

- *saved*: the copy was later and is now the snapshot;
- *already later*: the snapshot holds this login or a later one. The caller uses that login, not the
  copy, for the store it writes;
- *failed*: the lock stayed busy, the account is gone, the name now belongs to another login, or the
  write failed. The caller keeps the copy, or first puts it in a backup. A command after which no kae
  command would read the copy stops before that point: a bind that leaves the store, and
  `kae unpin --purge`.

A capture (`persistSnapshot`) replaces the record as well, so it writes for itself, under the same
lock, and refuses when the saved login is later than the live one. A rename carries a login saved under
the old name meanwhile to the new one before it deletes the old snapshot. A new path that writes a
snapshot goes through one of these; `TestEveryCredentialWriteSiteIsClassified` fails until it is
classified. A delete reads the copy afresh just before, since Claude may have refreshed it after the
command's first read.

What this does not cover: Claude itself takes no kae lock, so a refresh between that last read and the
delete or overwrite is lost; and two logins with the same `expiresAt` have no order, so the saved one
stays. The lock order, the wait and what each command does with a busy lock are in
[ARCHITECTURE.md](ARCHITECTURE.md) § Locking.

## A chokepoint is not complete coverage

**A chokepoint is not the same as complete coverage.** `writeDirCredential` is where
the harvest belongs for the store it writes — in a separate "repair" step the overwrite
paths stay unconditional, which fixes a login and then destroys it. But it cannot see
a **sibling** store of the same bound directory, which is what a re-bind to a different
**account** moves the credential to, so `kae pin` and `kae pin <tool> <account>` also
run a pin-level pass **before** materializing while the delete sweep still runs
**after** the new binding (`docs/ADAPTERS.md` § Per-directory credential store is
normative for all of it). **A `-s` ↔ `-i` toggle is not one of those cases**: both
modes read the *account's* store, so a toggle moves the sessions and leaves the
credential exactly where it was (`TestRunPinModeToggleRemovesTheOldModesItem`). What a
toggle can still strand is the per-directory credential a binding from **before** the
split left in the store it moves off, which is what makes a re-pin a migration.
**One of these sites is not a chokepoint kae controls at all — `kae relogin`'s flow,
where the write that replaces the copy is the *tool's*.** A pass placed after it sees
only what the login wrote, never what the login destroyed, so "capture the result
back" is not the same requirement as "keep what was there" and that command harvests
on both sides. The copy at risk is the **account's**, so it can be a login the acting
directory's binding says nothing about, and this command is what every bound-credential
refusal names as its remedy.
**And the chokepoint's refusal is not free either: for the account's own credential
store it skips the write rather than overwriting.** That store is read by every
directory bound to the account, so a bind is not entitled to spend it, and the refusal
is reachable whenever nothing can say whose the copy is — without it, binding a second
worktree to an account in use logs out both.
**Who can say is not the directory being bound**, and reading its cache as evidence
about the account's store is the same defect one level up: a shared bind's config dir
belongs to the pin-id, so it still carries the *previous* binding's label, and a re-bind
between two accounts would read that as `Conflicting` — the arm that overwrites — about
a store the label says nothing about. The evidence is the directories **currently
reading that store**, read from the fragments before a bind rewrites them; so a first
bind with a sibling reader that agrees harvests and writes, and only a store with no
reader at all is kept. **`Conflicting` needs the acting directory to be one of the
readers that disagree** — a majority of the readers would let a sibling that had been
logged in as somebody else make an unrelated first bind destroy the only copy of that
login. **And no caller outvotes a disagreeing reader, including `kae relogin`, which ran
the login itself**: the evidence such an override would rest on does not exist offline
(`docs/ADAPTERS.md` § Per-directory credential store, with the rest of the reader
model), so when this refusal is in somebody's way, reach for the message rather than the
predicate. Two corollaries that are easy to miss: the delete path erases its own
evidence (`unpin --purge` may only delete once nothing points at the store, which is
exactly when no reader is left to attribute it), so a caller that has just torn a binding
down has to say so; and a reader is not an independent observer, because a bind writes
kae's own label into it. `docs/ADAPTERS.md` § Per-directory credential store is normative
for the condition; three things about it are easy to get wrong. It is keyed on the
*attribution* refusal alone (`Unattributed`) — the `Conflicting` refusal from
`dirIdentityConfirms` must still overwrite, or a re-bind silently does not switch.
**Nothing of kae's is written when the copy is kept**, and the label is the half that
matters: kae's own label is exactly what a later bind's attribution reads, so writing it
would let `kae pin` confirm against a cache kae had planted and harvest the copy the first
bind refused, filing another account's token under this one's name. Skipping it keeps
the rule the rest of that function states, that the identity follows a *successful*
credential write. **A keep must also retract a label it can show is stale** — not writing
one is only half of it. Leaving the previous binding's label behind is how a keep
destroys what it kept: the next run's fragment names the new account, so the directory
is one of the store's readers and that label is its only reading. What separates a stale
label from a live one is the **mode** — a shared config dir is one per pin×tool, an
isolated one and the globally isolated home are keyed by the account, so a disagreement
in *those* is a login as somebody else and deleting it destroys the only record of whose
the credential is. Neither the label alone nor reader membership (which reads every
directory as a stranger when the walk is incomplete) separates them. What it costs is
that the acceptance block must seed the cache the **tool** would have written wherever it
expects a harvest, which is the honest fixture anyway. And the pass words its consequence
as *this bind leaves it in place* only where the write keeps, rather than predicting the
write from its own store's dirs.
Two more traps that outlive the specific code. Harvesting is not deleting — they belong
on opposite sides of the write, so do not "simplify" them into one pass. And a
suppression that keeps two speakers from repeating each other must be keyed on **what
was actually reported**, not on which store *kind* a pass would have looked at: keyed on
kind it silences precisely the cases where the pass had nothing to say, which are the
destructive ones.

## Never harvest a copy you cannot attribute

**Never harvest an unattributed copy into an account snapshot.** A `-s` store is account-agnostic, so
a re-bind finds the previous account's (usually newer) credential there, and filing
it under this account's name is undetectable afterwards — the token is opaque, so
live, snapshot and doctor all agree on a label that is simply wrong. The evidence is
the identity cache beside the credential, and **absence is not agreement**
(no recorded identity, no live cache, unreadable, or a target that resolves outside
the store, which labels the real home instead). Where a store's own path does not
name its account, only the fragment being *replaced* does — read it before
overwriting or removing it, and only trust it for the mechanism it describes. For a
delete, an account kae cannot name at all is a reason to keep the item; so is a
payload kae cannot read **or date**, which may be a working login in a shape kae has not
been taught. Two exceptions, and both turn on **what the user asked for**, not on
the state — a housekeeping sweep keeps, `kae unpin --purge` takes.
A usable copy whose account no longer exists is deleted by `kae unpin --purge`
(refusing would strand a live token nothing can address) and **kept** by the sweep a
bind runs — deleting there would destroy the newest copy of a renamed account's
credential, which is why the two answer differently. That pair is reached for a store holding **its
own** credential (`TestRunRebindSweepKeepsALostAccountsCredential`); where the credential
is the account's, a bind's sweep returns earlier still and keeps the copy without
reporting it.
**Neither of those is where a rename is caught**: re-binding repoints the fragment, so the store it leaves behind has no
reader and the harvest can only refuse. So `kae account rename` harvests for itself,
**into the name it is renaming from, before its first write** — that ordering is what
keeps the copy attributable, since the readers still name the old account, and the
rename's own copy stage carries the result to the new name. `kae account rm` has no such
destination and must not do it. Both the account's own credential store and a
per-directory one are in scope, and the readers of the first include a globally isolated
home with no binding at all, which a walk of the bound directories does not reach
(`TestAccountRenameHarvestsWhatTheBoundDirectoryIsReading` and
`TestAccountRenameHarvestsWhatAGloballyIsolatedHomeReads` re-run the pair). A rename
while `state.synced` still selects that home is refused; after the documented
shared-mode teardown, the retained home must remain a reader **from disk**, not from
`state.synced`, so the retried rename can still attribute and harvest it for claude —
currently the only tool whose rotating credential harvest is enabled. Changing that
enumeration to the state map would make following kae's own remedy lose claude's newest
copy. Other tools retain the home but do not harvest it.
A payload kae could not read or date is deleted by `--purge` too, for the first exception's
reason rather than as a rule of its own: keeping it strands a secret **nothing kae offers
can remove**, since a per-directory item is addressable only from the string kae hashes
its service name from and that sweep is the only path to it — so it reaches only what that
sweep reaches (`removeDirCredential`'s kinds), and a file still sitting in a store `unpin`
keeps needs no escape because the user can name its path. Both exceptions say what they
are destroying — and the second says kae could not tell **whose** it was, since it runs
before any attribution. Neither lets a housekeeping bind do it.

An independent preservation record is not account adoption. It may retain
unattributed bytes under an original-store record and restore only through
[CLI.md](CLI.md) § kae preservation Semantics. Its approved latest-three retention
uses capture history, not token expiry or an inferred credential owner. These
records do not relax the account-harvest attribution rules above.
One use is a second login of a codex account at the first path of a shared-config home that
moved ([ADAPTERS.md](ADAPTERS.md) § Codex conversations): kae records it whole, removes the
file and names the record, and orders the two by nothing. A file with the same bytes as the login in
use is no second login, and kae only removes it.

## Moving Claude's plaintext fallback into preservation

**kae deletes Claude Code's own plaintext fallback only after preserving it, and
keeps a newer login of a registered account.** On macOS under the
Keychain driver, a Claude process without Keychain access (under ssh or mosh)
writes `.credentials.json` in a store kae keeps in the Keychain alone
([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution). A kae launch of
Claude, or a quota watch tick of the menu-bar app, from a session that can use
the Keychain copies the whole file into an
independent preservation record, reads the copy back, and only then deletes the
file; [CLI.md](CLI.md) § kae run Semantics owns the conditions. Three rules keep
that consistent with the rest of this file.

- **It is not a harvest.** The record is independent preservation (§ Never
  harvest a copy you cannot attribute), so an unattributed file is moved without
  being filed under any account, and `kae preservation restore` puts the bytes
  back at the same path.
- **A registered account's login newer than kae's snapshot of that account is
  kept** (§ Harvesting before a write or a delete). Deleting it would leave the
  snapshot on a refresh token the file's chain may already have spent. kae does
  not import it yet: whether the file holds the bytes in the Keychain item's
  format is unmeasured, and Claude rejects a re-serialized item
  ([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution).
  [ROADMAP.md](ROADMAP.md) § Account attribution and switch clarity tracks the
  import. The file is ordered against each matching snapshot with `supersedes`,
  and a comparison kae cannot complete also keeps the file.
- **kae never writes Claude's Keychain item for this**, neither when it moves the
  file nor when `kae preservation restore` puts it back. The move is safe because
  the item exists: Claude reads the Keychain first, so a Claude process with
  Keychain access does not read the file while the item is there. kae confirms the
  item from its attributes alone and never reads its secret, so an item holding a
  tombstone or a damaged payload counts as present. Whether Claude then falls back
  to the file is unmeasured.

## Moving an approved login into a signed-out one

A relogin may write the item of the selected managed login only when that item is
signed out: `accessToken` and `refreshToken` are empty strings and `expiresAt` is 0.
Such an item has no refresh token, so nothing is lost by replacing it. The item alone
decides: a recorded rejection is not needed and not enough. kae checks, in this order:

1. Before the approval, the item reads as signed out, no `.credentials.json` lies
   beside it, and the directory's recorded identity is the registered account's.
2. After the approval, the staged item reads as a complete, unexpired login whose stored user
   and organization equal the identity of both the staged and the selected directory
   (`OwnerSame`). Unknown is not the same.
3. Claude Code's renewal lock of the selected directory is free.
4. Immediately before the write, the selection and the directory are those of step 1 and
   the item still reads as signed out. A client may have written it again since; its
   revision may differ. Nothing runs between this read and the write.

An item that is missing, unreadable or partly empty, or a read that ends in a dialog or
the time limit, fails its step. Then kae writes no byte there, and the login goes
into a new generation. A scheduled relogin that finds the item repaired discards the approval instead,
because a person is using it.

The write replaces the `claudeAiOauth` member alone. A client that had the old login in
memory can write it back empty, so kae reads the item again once its modification second has
ended, and writes once more if it is empty again. Kae then deletes the staged item and
directory, without a provider logout: one login lives in one store, because two stores
that renew it end it for each other.

What the item holds after the write decides, and kae reads it for up to about 20 seconds
until a read succeeds:

- the approved login: the relogin is done, whatever the command reported;
- still signed out, and the write failed or was overwritten twice: the approved login is
  in no other store, and goes into a new generation. A write stopped at its time limit
  can still arrive, so kae waits for the end of that time first;
- unknown: kae deletes the staged login too, rather than select a second store with a
  login that may already be in the first.

Before the first write kae marks the staged generation durably as one to remove
([DATA-MODEL.md](DATA-MODEL.md#directory-layout-xdg)), and removes the mark before that
generation can be selected. A kae that stops in between, or that cannot delete the staged
login, therefore leaves a copy that the account's next relogin finds and deletes. That is
safe: the clients that signed the copy in have ended when the mark is written, only a
selection starts others, and the next relogin holds the account's exclusive relogin lease,
so the one that wrote the mark has ended. It never deletes the selected generation or one
without a mark. When it fails again, the warning names the Keychain item and the directory
to delete by hand.

## Ordering two copies of one credential

**Two copies of one credential are ordered in exactly one place.** `supersedes` is the
only comparator — `expiresAt`, with the side claiming to be newer gated by `orderable`
(`Known && !Revoked && !ExpiresAt.IsZero()`) and the other side degrading to a zero
cutoff. Every consumer shares it (today the harvest, `run -s`, `kae rollback`, the
target recapture, and the switch-away recapture, which without it launders a
rolled-back copy over the snapshot that still worked); a new one calls it rather than re-deriving the cutoff, and
`readLiveCredential` is the one deliberate variant, splitting the same predicate three
ways because a delete must tell "nothing to lose" from "kae cannot tell". **A caller
comparing against its own copy owes that copy the same `orderable` test.** And the
asymmetry runs both ways: a caller may owe `orderable` to the **losing** side too,
which `supersedes` deliberately does not require of it. Neither direction is the safe
default — read which question the caller is asking ("may I overwrite this copy" and
"may I tell the user it is dead" take opposite answers), and `pinSupersededChecks` and
`recaptureWouldDowngrade`'s `preserve` carry the worked examples; treat a **new**
consumer as owing the question rather than as covered by the rule. Taking a subset of
it makes a copy with no deadline read as superseded by anything:
claude sets `Known` on the mere *presence* of `expiresAt` and parses a non-numeric one
to the zero time, so an upstream type change yields a payload that is `Known`,
un-`Revoked` and undated at once.

**Codex does not join `rotatesSingleUse`, and one narrower judgement orders its
copies.** A refresh can replace codex's refresh token (read in its source,
[ROADMAP.md](ROADMAP.md) § Rotation is measured for claude only); whether the server
then rejects the old one is unmeasured. So kae never writes the older login over the
newer one of the same owner, and it does not harvest codex stores. `laterLogin` holds
only when every one of these does, and otherwise the caller acts as it would without it:

- `CompareOwner` answers Same and both copies name a workspace, so an unknown owner, an
  API key and a mixed login never qualify, and neither do two copies that agree only
  because neither names a workspace;
- both copies are `orderable`, and `supersedes` puts the one claiming to be later after
  the other;
- the later one has a refresh token, so a copy made without one never wins;
- when both carry a readable `last_refresh`, the later one's is not before the other's.

Everything that writes one codex copy over another of the same owner, or warns before
doing so, asks it. The messages say
that the other copy is older or later, never that the older one can no longer refresh, and
an older login that the post-child recapture declines is kept in a backup like any other
refusal (§ When a refusal destroys instead of preserving).

## Recapturing the switch target's own live login

**A switch to account T refreshes T's snapshot from the live store, instead of
applying the snapshot over it, when the live login is T's own and later than T's
snapshot.** For claude, whose refresh token rotates single-use, applying the older copy
over the newer one is a logout, and the switch-away recapture cannot prevent it: it
asks only whether the live login is the *active* account's. The target recapture asks
the recaptures' questions with T as the account, and every one must hold:

- claude only, as in § Harvesting before a write or a delete;
- the user settings select the global item (the entry is absent or empty): once
  they name a managed login, ordinary claude does not read the item and the
  identity record names the account the reference selects, not the item's owner
  ([CLI.md](CLI.md) § kae use Semantics);
- T's snapshot is judgeable: known, and a tombstone or dated. The write replaces the
  one copy nothing backs up, and kae cannot order an undated snapshot;
- no plaintext fallback in the real home: Claude without Keychain access logs in to
  that file, so the identity record can name a login the Keychain item does not hold;
- attribution on two pieces of evidence, positive on both sides: the identity records
  confirm T, and the credential's own account and organization ids match the live
  identity record and, when T's snapshot credential carries ids, those too. The
  identity record is a separate file from the credential, so it alone does not say
  whose credential is live;
- the live identity does not also confirm the active account, which is the switch-away
  recapture's case;
- the live copy does not need a re-login while T's snapshot still holds a usable one,
  the switch-away recapture's first downgrade refusal;
- `supersedes` orders the live copy after T's snapshot.

For codex the credential names its own owner, so the conditions are fewer: T is not the
active account, the live login is the later one by `laterLogin` (§ Ordering two copies
of one credential) and does not hold other saved logins, and the active account's snapshot
is not of the same owner.

Any other case leaves the live copy to the switch's backup, taken before, and the
switch-away recapture decides about it. A refreshed tool, and a Claude login of T that
could not be saved, are left out of that recapture: its refusal would name a backup and a
remedy for a login that kae has kept, or a second remedy beside the one already given. Every form of `kae use` that applies a snapshot shares this
seam, `--auto` included. `kae run -s` does not recapture its target: it leaves the
global login as it is and runs its child on T's managed login (§ Checking the switch
target's account store).

## Checking the switch target's account store

**On macOS a switch to claude account T, and `kae run -s` of T, read T's own credential
store before they act and file a later login of T into T's snapshot; neither stops on it.**
Every directory bound to T and T's isolated homes read that store, and Claude
refreshes it in place, so it can overtake the snapshot at any time. The harvest keeps
the snapshot current for recovery.

**On macOS no claude route copies the snapshot into the global login.** `kae use` points the
global login at T's managed login by reference ([CLI.md](CLI.md) § kae use Semantics),
and `kae run -s` points its child alone at that managed login ([CLI.md](CLI.md)
§ kae run Semantics); both are independently issued logins. A later login in the store
mattered only to a copy: the global login and the store would then hold one login, and
the first of them to refresh signs the other out. So a later login stops nothing and
leaves no mark, and `kae use -i`, `kae run -i` and bound directories, which read the
store itself, have nothing to check.

The harvests above are safe because the store they read is the one about to be written
or one about to lose its readers. A switch's store is neither: its readers keep reading
it. Filing its later login into the snapshot is safe on macOS for another reason: neither a
switch nor `kae run -s` applies a claude snapshot to the global login there, so the
snapshot holding the store's login puts no second live copy anywhere.

**Elsewhere a claude switch and `kae run -s` neither read nor harvest T's store.**
Off macOS, Linux included, kae cannot enroll a managed login, so they copy T's snapshot
into the global login as every other tool's do ([CLI.md](CLI.md) § kae use Semantics).
They copy it as it is: filing the store's later login into the snapshot first would
put that one login in the global login and the store, and the first of them to refresh
would sign the other out. The store's readers keep their own login.

The check follows the rules above: the readers come from the bindings and the isolated
homes, an enumeration kae could not complete is reported rather than guessed, the readers
attribute the copy (§ Never harvest a copy you cannot attribute), and `supersedes` orders
it. The credential's own owner, where both copies record one, must also match the
snapshot's (`CompareOwner`, as § Recapturing the switch target's own live login checks
it), because a reader's identity cache can be a label kae itself wrote at a bind. A later
copy kae cannot attribute, or whose recorded owner differs, is reported and left in
place; a copy that the readers attribute to another account is not reported.
The account's managed login is an independently issued login and is not harvested.

## Login copies

**A login copy has no refresh token, and nothing takes it back.** There are two, for an app
home and for a further Codex of an account. The second has the rules of the first except where
§ The copy for a further Codex says otherwise.

`kae app open` ([CLI.md](CLI.md) § kae app Semantics) writes the account's login
into the app home with `tokens.refresh_token` emptied and every other byte as it
was. An empty token, rather than a missing one or another `auth_mode`, is what the app
accepts (observed 2026-12-17 with the ChatGPT app 26.1212.32238). With the token the
app and the saved login would be two live copies of one grant. A refresh can replace the
refresh token, and whether the server then rejects the old one is unmeasured
(§ Ordering two copies of one credential).

- **What can be copied.** Only a login kae can describe in full: ChatGPT mode, one
  user and workspace, a readable expiry, `last_refresh`, no API key and no
  `other_sessions`. The last can hold another account's refresh token, so emptying
  one field would not be enough. The source is the one that lasts longest
  among logins of the saved login's own user and workspace. Expiry alone may order them
  here, unlike § Ordering two copies of one credential, because the copy is never
  stored as anyone's login.
- **What kae may overwrite.** Only a login of that shape without a refresh token and
  with the account's own user and workspace, replaced by one that lasts longer. Anything
  else in the app home, a file kae cannot read included, is the app's own login: kae
  neither replaces nor saves it. A home without a login was signed out, and only
  `kae app open` signs it in again.
- **What must not come back.** Every codex capture refuses a login without a refresh
  token while the account's saved login has one (`refuseLosingCodexRefreshToken`), since
  it would end the account's renewal. The commands that could read the app
  home through an inherited `CODEX_HOME` refuse first (`refuseInsideLoginCopy`). App
  homes lie outside `isolation/`, so no harvest, quota read or store walk meets one.
- **How it is written.** Under the account's app lock, then Codex's own two login locks,
  by rename, after reading again that the file is the one that was judged.

### The copy for a further Codex

`kae run codex` gives it to a launch while another process holds the account's shared-config
login ([CLI.md](CLI.md) § A second Codex on one account). It is the app's copy with `auth_mode`
`chatgptAuthTokens`, Codex's mode for tokens that another program supplies. In the app's shape a
Codex on a terminal asks for a renewal in the last five minutes and then shows its sign-in
screen, even while the access token still works; in this one it asks for none, and signing out
sends no token (observed 2026-12-17 with codex-cli 0.177.3 against a local provider). The app
does not accept this mode.

- kae reads each place in its own shape only. A login of the other shape there is one kae did not
  write, so it stays.
- It has one place per account, under the account's name. Removing or renaming the account deletes
  kae's copy there, so that no later account of that name meets it.
- It is written under that place's setup lock, in place of the app lock.
- The watch replaces it only while a Codex runs on it, and creates none.
- No path leads from it to a saved login: a capture refuses it, the commands that could read it
  through `CODEX_HOME` refuse first, and it lies outside `isolation/`.

## When a refusal destroys instead of preserving

**A refusal is conservative only where something else holds the copy; a recapture's is
not.** The attribution and ordering guards read the same predicates on both sides of a
seam whose consequences invert. `dirIdentityConfirms` and `liveLoginMatchesBackup`
decline to *overwrite* or *delete*, so refusing keeps what exists. The two recaptures
(`kae use`'s switch-away and `kae run -s`'s post-child pass, which copies codex, and claude off macOS, through
`keepSnapshotIdentity`, `liveOwnerDiffers`, `recaptureWouldDowngrade` and
`credentialConflicted`, and `holdsOtherLogins`) decline
to *preserve*, and their caller then overwrites
the live store — so refusing **destroys** the copy unless a backup holds it. The restore of
`kae add --restore` is a third such seam when writing the new Claude login to the snapshot fails, and
takes the same backup as `kae run -s`; a failure before that write takes none. `kae use`
gets that for free (`createBackup` runs before its recapture), and a claude switch by
reference does not overwrite the live store at all, so its refusal leaves the copy where
it was and names no backup; `kae run -s` does not (its
backup predates the child) and creates a second one, reason `run-unattributable`, whose
id every such refusal names. Three consequences that outlive the code: a message may not
imply a copy survives when kae could not back it up; a *new* refusal on either recapture
owes the same backup — **and so does widening an existing one**; and that backup is a
preserved artifact rather than an undo target, so a bare `kae rollback` must not target
it (`latestRestorable`). The question applies again to every seam that reuses these
predicates, on attribution and on ordering alike.
**A login that holds other saved logins is kept and never adopted either.** A codex
`auth.json` with `other_sessions` ([ADAPTERS.md](ADAPTERS.md) § Live auth locations) is
declined by the recaptures like a mixed login and refused by `kae add`, and a switch or
a bind refuses it on either side ([CLI.md](CLI.md) § kae use Semantics).
**A login that mixes two accounts is kept and never adopted.** A codex login whose
conflict verdict is a Conflict ([ADAPTERS.md](ADAPTERS.md) § Resident processes) holds
one account's tokens under another's account id, so no account owns it whole: filing it
under the active account, under the account its tokens name, or under a new name all
record a login that is partly another account's. The recaptures decline it into the
backup like any other refusal, `kae add` refuses it, and the remedy a refusal gives
never pairs that backup with `kae add` the way the other refusals do.
**Which side to keep is forced, not chosen**, and the fact that forces it is worth
knowing before re-deriving it: **nothing backs up an account snapshot.** `createBackup`
records live artifacts only (`artifact.ReadLive`), and no command archives a snapshot,
so "keep the snapshot and back up the live copy" is the only pairing where neither copy
is destroyed. Overwriting the snapshot with a payload kae cannot judge destroys the one
durable record of that account with nothing to recover it from — and the two causes of
that state (an upstream `expiresAt` type change, where the live copy really is newest;
a truncated payload, where it is worthless) want opposite answers and are
indistinguishable offline.
**`kae add` into an existing account asks the recaptures' attribution and ordering
questions before it captures** (the identity records `keepSnapshotIdentity` compares,
counting a recorded identity that is missing or not a record as none, and
`liveOwnerDiffers`, then `recaptureWouldDowngrade`; for a snapshot without an identity
record also `recordedElsewhereDiffers`, which asks the digest in its metadata, the
identity file of the account's managed login and the recorded address, and takes silence
as no evidence), after refusing a live identity record of another user than the ids the
live claude credential carries, because a login
flow lets the user pick any account, an auto-detected name can collide, and the one
copy that is never backed up is the snapshot it would overwrite. Its refusal restores
the pre-login backup and so discards the login it declined. That is not the loss this rule guards against: the
declined copy is a login minted moments earlier by that flow, so no earlier copy of any
account is destroyed, and the message says the login was not captured rather than kept
([CLI.md](CLI.md) § kae add Semantics).

## What kae observed is not what the tool can do

**What kae observed is not what the tool can do, and a message may only claim the
first.** `Revoked` means "no usable token in this payload", derived from fields that are
empty *or absent* — so a login whose token keys were renamed upstream reads the same as
a tombstone. The wider reading is deliberate, because the failure directions are not
symmetric: over-reading it makes every write path *decline* to touch the copy, while
under-reading it would adopt a logged-out payload as live. What it may not do is license
"cannot log in". Same one level up: a payload kae cannot parse at all may be a working
login in a shape kae has not been taught (`liveUnreadable` says exactly that), so the
strongest honest claim is that kae cannot *compare* it — and a weak claim takes a weak
consequence. Flattening these would tell a user to undo a rollback that has just
restored a credential which is probably fine. `docs/CLI.md` § `kae rollback --json` is normative
for the three wordings.

## A restore is not unconditional

**A rollback that puts an older copy over a newer one reports it; a `run -s` restore
skips a copy the child superseded.** For codex, a refresh can replace the refresh token,
and whether the server then rejects the old one is unmeasured (§ Ordering two copies of
one credential). So the restore leaves the live codex login as the child left it when
the target was already the active account, the post-child recapture filed that login into
the snapshot, and it is the later one of the recorded copy's owner by `laterLogin`. On macOS a claude child runs
on the managed login and leaves the global login as it is (§ Checking the switch
target's account store). Elsewhere, Linux included, `run -s` copies claude's saved login
too, and its restore leaves the live claude login as the child left it when the target
was already the active account, the post-child recapture filed that login into the
snapshot, the live copy supersedes an orderable recorded one and the live identity
matches the one the backup recorded: the recorded copy is the one the child's refresh
invalidated, so writing it back would log out the only copy of that account's login
that can still refresh. The recapture comes first because the identity record alone is
no evidence: claude repairs it lazily, so another account's credential can sit under a
record that still names this one, and the recapture's owner comparison is what declines
it. Any other claude copy is restored: one the recapture declined, one kae cannot order,
a backup that recorded none, or a live login of another account.
`kae rollback` reports a superseded or un-orderable recorded copy and restores anyway;
for codex it reports only a copy that `laterLogin` finds older.
Ordering never establishes *whose* login two copies are, so the report owes an
attribution guard: the rollback compares the live identity with the one its backup
recorded, and deliberately does *not* require the account label to agree, because both
identities are genuine reads and demanding it would silence exactly the case where it is
wrong. And when two places both hold a later copy, compare them **against each other**: the remedy
differs (a snapshot copy survives the rollback, a live one does not), so picking by
branch order names a copy that is not the newest.

## A new per-directory mechanism and the link reconcile

**A new per-directory mechanism also owes the link reconcile a statement of
intent.** `unintendedLinks` retracts every symlink a bind does not intend to share,
and there is no default to fall back on: the existing modes take that intent from
two deliberately different places, and one of them cannot always establish it at
all. `docs/ADAPTERS.md` (§ Per-directory shared bind (`kae pin -s`),
§ Per-directory isolated bind (`kae pin -i`), and § Per-directory tree bind
(`kae pin -t`), which takes the isolated bind's source) is normative for which
source each mode uses and what happens when the intent is unknown; do not restate
the rule anywhere else, including in a code comment.

## A store tree is history; a fragment is the binding

**A bound directory's store tree is history; its mise fragment is the binding.**
`dirCredentialStores` walks `isolation/<pinID>` and *deliberately* returns stores
nothing points at any more: `kae unpin` keeps a store so a re-pin restores its
sessions, and a single-tool re-bind leaves the previously bound tools' stores in
place. That is exactly right for the teardown sweep, whose job is finding
leftovers, and wrong for anything that reports on the **live** binding — a leftover
reported as `bound to <dir>` names a directory that is not bound and a remedy that
lands where nothing reads. For what is bound *now*, read the fragment
(`readFragmentAt` → `boundStoreDir`, which derives the store from its mode and
account). The two functions look interchangeable and are not; `pinChecks` skips an
unpinned directory. Every command that reports on bindings needs the same gate, so
the doctor consumers share one walk of it
(`boundDirStores`) — **use it rather than re-deriving the walk**; `kae ls --pins`
(`buildLsPins`) keeps its own display-shaped one and is not the last consumer.
Note also that `fragmentInfo.Accounts` covers **every** bound tool, shared mode
included.
Three of that walk's guards read like they must be load-bearing and are not — write
the reason in a comment rather than a test that cannot fail. In `boundDirStores` the
`!exists` arm, the unreadable-fragment arm and the `dirExists(<bound dir>)` gate all
**converge**: a missing or gone directory parses to an empty account map, which
`boundStoreDir` already answers "not bound" from, and all three arms `continue`
anyway. They are a statement of intent there; the place the same distinction has
consequences is `pinChecks`, which reports a *different* finding for each. Two
guards in the same walk **are** killable and must stay tested: the choice of source
(walking the tree instead of the fragment), and `dirExists(<store dir>)` — that last
one only bites on darwin, where a per-directory keychain **item** outlives its
deleted store directory, so a linux-only unit test sees both consumers decline for
an unrelated reason. Assert it on the walk's own output.
