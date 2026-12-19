# kagikae vocabulary

This file is the authority on **naming** for the vocabulary below: the words this
repository uses for the things it switches, and the words that look like synonyms
and are not. It is a glossary and nothing else — it decides no behaviour, and an
entry that starts to read like a rule belongs in the document that owns the rule.

It is not the only place a name is settled, and saying it was cost this file a
correction: the **JSON contract tokens** are an enum whose home is
`internal/constants`, so they are named there and documented in
[DATA-MODEL.md](DATA-MODEL.md) § Status Vocabulary, and nothing about a status, an
error code, an artifact kind or a driver id belongs in the tables below. The
numeric **exit** codes are a third thing again, and theirs is
[CLI.md](CLI.md) § Exit Codes.

That constraint is not stylistic. Where a glossary carries a rule, a mismatch
between it and the code stops being a bug in the code and becomes a document
with the standing to license the bug — the shape `docs/CLI.md` recorded an
instance of when its § `kae rollback --json` paragraph quoted a string the
binary did not contain, while two files that stated the rule correctly cited
that paragraph as their authority.
So where a term names something a predicate decides, the entry says which
predicate, and stops.

Where the answers live:

| question | authority |
|----------|-----------|
| what a decision does | the predicate named in the entry |
| where something lives on disk | [DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG) |
| what a mode switches | [PRODUCT.md](PRODUCT.md) § Switching Surface |
| what one tool switches and preserves | [ADAPTERS.md](ADAPTERS.md) |
| what may happen to a credential copy | [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) |
| what a JSON status, code, artifact kind or driver id is called | `internal/constants`, described in [DATA-MODEL.md](DATA-MODEL.md) § Status Vocabulary |
| how a term is written in Japanese output, and which characters Japanese strings may use | [L10N-JA.md](L10N-JA.md) |

When a term in either table below is added or renamed, update the table in [L10N-JA.md](L10N-JA.md) in the same change.

## Surface terms

The words a user types or reads. The first five are the ones this file inherited
from `PRODUCT.md § Terminology`, which now points here so that there is one place
to change a name.

| term | names |
|------|-------|
| `account` | a tool-specific login snapshot, e.g. `claude/main`, `codex/side` |
| `profile` | a named bundle mapping each tool to one account, e.g. `main` = claude:main + codex:main + copilot:main |
| `driver` | the platform/tool-specific mechanism that captures and applies auth artifacts |
| `artifact` | one captured unit of authentication state (a JSON pointer value, a file, or a keychain item) |
| `companion` | a non-AI tool (git, gh, a cloud CLI) whose auth kae binds to a profile by driving env/config — not captured like an account; see [ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md) |
| effective identity | the git author and committer and the gh login that take effect in a bound directory, each with its source: `kae` (the companion binding), `other` (anything kae does not write) or `unset`. This source is not a credential source; how it is judged is [ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md) § Effective identity (`kae companion show`) |
| `place` | a directory a user wants to reach: where a tool reads its settings and sessions (not only what kae created), a bound directory, a repository root, or kae's own directories. `kae ls` lists them; which directories count is [CLI.md](CLI.md) § kae ls Semantics. Not an account row, and not a file such as `CLAUDE.md` |
| `thread` (Codex observation) | one conversation identified by the observed server's thread ID; not an account or Claude's session-directory row |
| `session row` | claude's place under its user level, `projects/<name>`, holding the transcripts of sessions started in the current directory; the naming rule and reachability are in [CLI.md](CLI.md) § kae ls Semantics |
| `active` | the account kae's own record (`state.json`) says a tool is switched to. A record of what kae did, not a reading of what the tool uses: `kae accounts` marks it, and inside a bound directory the directory's binding, not this record, decides what the tool uses |
| `live` | the login a tool reads right now from its credential store (the real home's outside a bound directory, the directory's store inside one, the isolated home's under `kae use -i`). It can differ from `active` after a login outside kae, an expiry or a rollback |
| `global` | the real home (or, under `kae use -i`, the global isolated home) and kae's own state, which `kae use` changes for every terminal; the contrast is a bound directory, which `kae pin` sets up |

## Mechanism terms

| term | names | naming note |
|------|-------|-------------|
| **bound directory** | a directory `kae pin` has bound, so that working in it selects the accounts the binding names | Preferred over **pinned directory**; § Naming audit distinguishes references to that spelling from names for the concept |
| **binding** | what a bound directory records: which tool gets which account, in which mode | |
| **pin-id** | the name kae files a bound directory's state under — `paths.PinID`, a hex prefix of the sha256 of the absolute path. Not user-facing, and not stable across a move | |
| **breadcrumb** | the file recording which absolute path a pin-id hashes from; [DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG) calls it the bound-directory record | Not the **fragment** below, which is the other file a bound directory has; what each of the two settles, and what removes which, is [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A store tree is history; a fragment is the binding |
| **fragment** | the kae-owned mise config file inside a bound directory | What it settles, rather than what this file may state: [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A store tree is history; a fragment is the binding, and `readFragmentAt` is where a caller asks |
| **store link** | the symlink a bind leaves in the bound directory: `./.config/<tool>` → the store that tool's isolation variable is pointed at | Not the **fragment** above, the other kae-owned path a bound directory has. What a bind does with one is [CLI.md](CLI.md) § kae pin and mise init Semantics; what a program that follows one reaches is [SECURITY.md](SECURITY.md) § Store links in a bound directory |
| **mode** (`shared`, `isolated`, `tree`) | which of the three per-directory mechanisms a binding uses | These three words are the whole vocabulary. Four earlier *mode* names (`home`, `overlay`, `bond`, `pin`) are retired and must not come back as mode names — `bond dir` below is a survivor of one of them and is not a mode |
| **tree** (mode) | the mode in which a bound directory's tree shares one store whichever account runs there (`kae pin -t`); which directories the tree covers is [CLI.md](CLI.md) § kae pin and mise init Semantics, and what it switches is [ADAPTERS.md](ADAPTERS.md) § Per-directory tree bind (`kae pin -t`) | Not the **store tree** ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A store tree is history; a fragment is the binding), and not git's **working tree**, a checkout |
| **bond dir** | the directory a shared-mode binding materializes: symlinks to the real tool home's entries, minus a denylist, plus a private credential. `prepareBond` builds it | The same directory the attribution code calls the **shared config dir** — one thing, two aspects, not a good/bad pair. `bond` survives from the retired mode name; the path segment is `shared` |
| **credential store** | the per-account directory a bind points a tool's credential variable at, so directories sharing an account share one credential | |
| **reader** | a config dir currently reading a credential store — `credStoreReaders` enumerates them | Never **witness**. The two were used interchangeably, with the same qualifier on each ("every witness that can speak" beside "a reader that cannot speak"), so no distinction was lost by converging them |
| **snapshot** | kae's own stored copy of one account's artifacts | |
| **identity cache** | the tool's own record of which account is logged in (claude's `/oauthAccount`) | Evidence *about* an account, never a credential — and the two are compared by different predicates, which [ARCHITECTURE.md](ARCHITECTURE.md) § Adapter Interface owns |
| **harvest** | copying an existing credential somewhere it survives, before a write or a delete would lose it | |
| **preservation record** | credential bytes retained with original-store and binding evidence, without account adoption | Recovery and retention are defined in [CLI.md](CLI.md) § kae preservation Semantics |
| **target recapture** | a switch's refresh of the target account's snapshot from a live login that is that account's own and later; `targetRecaptureValues` decides when, under [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Recapturing the switch target's own live login | Not **session adoption** ([CLI.md](CLI.md) § Session adoption after a switch), which a switch also performs; the **switch-away recapture** refreshes the *active* account's snapshot instead |
| **capture back** | **narrower than harvest**: the single harvest `kae relogin` runs after the tool's own login flow ([CLI.md](CLI.md) § kae relogin Semantics) | Not a synonym for harvest, and the only place the phrase is correct |
| **tombstone** | a credential the tool itself overwrote to record that its own login is dead | What kae may conclude from one is [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § What kae observed is not what the tool can do |
| **resident process** | an upstream process that outlives a switch and keeps the account it started with: codex's managed daemon, the ChatGPT desktop app's embedded codex server, a long-running codex session | Not a **child process**, which kae starts and waits for. What kae may do to one is [SECURITY.md](SECURITY.md) § Resident processes; which ones codex has is [ADAPTERS.md](ADAPTERS.md) § Resident processes |
| **managed daemon** | codex's background app-server for one codex home, controlled by `codex app-server daemon` | Upstream's own word (`--managed-daemon`). Not kae: kae runs no daemon |
| **app home** | the place of one codex account's ChatGPT app that `kae app open` started: a Codex home and the app's browser data. Its files are in [DATA-MODEL.md](DATA-MODEL.md) § ChatGPT app homes | Not a **bound directory**'s store and not an isolated home. Output says "the ChatGPT app of codex/side"; the app on the real home is the **shared ChatGPT app** |
| **shared ChatGPT app** | the ChatGPT app on the real Codex home, whose account follows the shared `kae use`; what kae can say about its account is [CLI.md](CLI.md) § List and remove | Not shared-config, and not an app home. Japanese output says `共通の ChatGPT`. Dated evidence in [ACCEPTANCE.md](ACCEPTANCE.md) calls it the regular app |
| **login copy** | the account's login as an app home or a further Codex of the account gets it, without its refresh token; what may happen to it is [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies | Not a **snapshot**, and never harvested into one |
| **claude entry** | the `claude` script in `run-entry/` under the data directory that a claude `kae run -s` puts first on its child's `PATH`, so a `claude` the child or a descendant starts by name runs on the run's login; what it does is [CLI.md](CLI.md) § kae run Semantics | Japanese docs say `claude の入口`. Not the real `claude` it starts |
| **supersedes**, **orderable** | the two predicates deciding whether one copy of a credential is newer than another (`internal/cmd/freshness.go`) | `orderable` is `supersedes`'s precondition. The normative text is [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Ordering two copies of one credential; do not restate either predicate as a word-list here, because a *subset* of one of them is this repository's most-repeated defect |

## Naming audit

Count both spellings with this derivation rather than recording a total:

```bash
git ls-files | xargs grep -oihE '(bound|pinned) director[a-z]*' | sort | uniq -c
```

The result is an inventory of text matches, not a count of naming violations.
Read each match in context: the naming note above mentions the older spelling,
`docscan` tests use it as a synthetic input, and “freshly pinned directory” names
the operation just performed. The pattern also matches inside “unpinned directory”,
which describes a directory without a binding.
