package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/companion"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// fragmentRelPath is the kae-owned mise fragment written by `kae pin`, relative
// to the bound directory. mise loads .config/mise/conf.d/*.toml and merges it,
// so kae owns this whole file and never touches the user's mise.toml.
var fragmentRelPath = filepath.Join(".config", "mise", "conf.d", "kagikae.toml")

// kae: comment-record prefixes embedded in the fragment header and parsed back
// by `kae status` (the [env] block is for mise; these carry kae's own
// per-directory metadata, including the bound account for each tool).
const (
	fragProfilePrefix = "# kae:profile="
	fragModePrefix    = "# kae:mode="
	fragAccountPrefix = "# kae:account:" // # kae:account:<tool>=<account>
)

// renderDirFragment renders the kae-owned mise fragment for a per-directory
// bind: machine-readable kae: records (parsed by status) followed by the [env]
// block mise exports. scope is the user-facing environment (shared/isolated).
func renderDirFragment(profileName, scope string, entries []isolationEntry, companionLines, redactions []string) string {
	var b strings.Builder
	fmt.Fprintln(&b, "# kagikae-managed mise fragment — do not edit by hand.")
	fmt.Fprintln(&b, "# Written by `kae pin`, removed by `kae unpin`; your mise.toml is never touched.")
	fmt.Fprintf(&b, "%s%s\n", fragProfilePrefix, profileName)
	fmt.Fprintf(&b, "%s%s\n", fragModePrefix, scope)
	for _, e := range entries {
		if e.Warning == "" {
			fmt.Fprintf(&b, "%s%s=%s\n", fragAccountPrefix, e.Tool, e.Account)
		}
	}
	// redactions is a top-level key, so it must precede the [env] table.
	if rl := redactionsLine(redactions); rl != "" {
		fmt.Fprintln(&b, rl)
	}
	writeEnvEntries(&b, profileName, entries, companionLines)
	return b.String()
}

// redactionsLine renders the top-level mise redactions array (the env var names
// whose values mise masks in task output), or "" when there is nothing to
// redact. Shared by the full render and the re-bind's companion-section rewrite.
func redactionsLine(redactions []string) string {
	if len(redactions) == 0 {
		return ""
	}
	return fmt.Sprintf("redactions = [%s]", quoteList(redactions))
}

// quoteList renders a TOML string array body ("a", "b") for an inline array.
func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(quoted, ", ")
}

// writeMiseFragment creates the conf.d parent dir and atomically writes a
// kae-owned mise fragment (0644). Shared by the per-directory writer
// (writeDirFragment) and the global writer (regenGlobalFragment).
func writeMiseFragment(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return l10n.Errorf("create mise conf.d dir: %w", err)
	}
	return patch.WriteFileAtomic(path, []byte(content), 0o644)
}

// writeDirFragment writes the kae-owned mise fragment in the current directory,
// creating .config/mise/conf.d/ as needed. The fragment holds machine-specific
// absolute paths and account names, so it must never be committed — but telling
// git to ignore it belongs to the caller (runPin, the only one): one
// ensureGitExcluded call records the fragment and this directory's store links
// together, and the links are not known until the fragment is written.
func writeDirFragment(content string) error {
	return writeMiseFragment(fragmentRelPath, content)
}

// removeDirFragment deletes the kae-owned mise fragment in the current
// directory. ok reports whether a fragment was present (so `kae unpin` can
// distinguish a real removal from a no-op). Empty parent dirs are left in
// place: conf.d may hold other fragments and .config is shared.
func removeDirFragment() (ok bool, err error) {
	if err := os.Remove(fragmentRelPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// excludeBannerLine heads the block of entries one ensureGitExcluded call
// appends, so a reader of the exclude file can tell whose rules those are. One
// per call, which is why a bind records the fragment and its store links
// together.
const excludeBannerLine = "# kagikae per-directory files (machine-specific; do not commit)"

// ensureGitExcluded records an ignore rule for each path (relative to the
// current directory) in the repository's shared exclude file, so the kae-owned
// files a bind writes do not sit in `git status` as untracked. It returns the
// file it recorded the rules in, or "" when it recorded none. Idempotent on the
// entry line.
//
// It takes the whole set in one call rather than one path at a time because each
// call asks git where the exclude file is and appends its own comment line: a
// bind records the fragment and this directory's per-tool store links
// (storeLinkRelPath) in one call, so both cost one `git rev-parse` and one
// comment line between them. With no paths it asks git nothing — `kae unpin`
// removes links and records none, and a removal needs no rule.
//
// **It never fails.** An ignore rule is cosmetic, and it is the last step of
// `kae pin`: by the time it runs the stores are materialized, the credential is
// written and the fragment is in place, so the directory *is* bound. Returning an
// error there would skip `pruneDirCredentials` — leaving the superseded
// per-directory keychain item holding a credential nothing points at, the exact
// state that sweep exists to prevent — and would swallow the export fallback a
// non-mise shell needs, on every re-run, since the cause does not go away. So a
// problem here is a warning on stderr and an empty return, which the caller
// reports by simply not claiming the fragment was ignored.
//
// This matters more than it did for `./.gitignore`, which lived *inside* the
// directory being pinned. The exclude file is outside it: pinning a linked
// worktree writes into the **main checkout's** `.git`, which can be unwritable
// while the worktree is perfectly writable (a repository cloned by another user,
// `.git` on a read-only mount, a locked-down `info/exclude`).
//
// It writes $GIT_COMMON_DIR/info/exclude rather than a tracked ./.gitignore
// because kae binds *directories*, and a git worktree is one more directory:
// pinning main plus three worktrees used to leave four dirty working trees, each
// waiting for the user to commit a line about their own machine. The exclude file
// is untracked, and one entry there covers the whole repository — the two facts
// that make this work are measured in docs/VALIDATION.md: a linked worktree's own
// $GIT_DIR/info/exclude is *not* consulted, while the common one is honoured by
// the main checkout and by every worktree.
//
// Both halves of the answer come from git, and neither is guessable:
//   - --git-common-dir is relative to the current directory in an ordinary
//     checkout (".git", "../.git") and absolute in a linked worktree, so it is
//     resolved against the cwd either way.
//   - an entry in info/exclude is anchored at the *repository root*, unlike a
//     .gitignore entry, which is anchored at its own directory. kae is run from
//     the directory being bound, which may be any depth below the root, so the
//     entry needs --show-prefix in front of it. Without that, pinning a
//     subdirectory writes a rule that matches nothing.
func ensureGitExcluded(ctx context.Context, dir string, paths ...string) string {
	if len(paths) == 0 {
		return "" // nothing to record: do not even ask git where to record it
	}
	return recordGitExclude(locateGitExclude(ctx, dir), paths...)
}

// gitExcludeLocation is where the ignore rules of the directory git was asked
// about go: the shared exclude file and the directory's repository-relative
// pattern prefix. ran is false outside a repository (or without git); err is why
// an answer git did give cannot be used.
type gitExcludeLocation struct {
	file, prefix string
	ran          bool
	err          error
}

// locateGitExclude asks git once where dir's ignore rules belong. It writes
// nothing, so a preview can show the file a bind records in (plannedGitExclude).
func locateGitExclude(ctx context.Context, dir string) gitExcludeLocation {
	// One call for both values; the prefix keeps its trailing slash, and is
	// empty at the repository root.
	first, prefixLine, out, ran, ok := gitRevParsePair(ctx, dir, "--git-common-dir", "--show-prefix")
	if !ran {
		return gitExcludeLocation{} // no repository here, or no git to ask: nothing to tell
	}
	if !ok {
		// kae would otherwise create `…/we/info/exclude` somewhere unrelated for a
		// repository at `…/we<LF>ird/repo`, while reporting the fragment ignored.
		return gitExcludeLocation{ran: true, err: l10n.Errorf("git rev-parse returned %q", out)}
	}
	commonDir, err := filepath.Abs(first)
	if err != nil {
		return gitExcludeLocation{ran: true, err: l10n.Errorf("resolve git common dir %q: %w", first, err)}
	}
	// The answer must name a directory that already exists. git just reported this
	// as its own common dir, so it does — and requiring it keeps kae from acting on
	// an answer it could not verify: a `git` on PATH that exits 0 with a shape-valid
	// but wrong first value (a wrapper, a stub, a shell function) otherwise had kae
	// MkdirAll that path and report `ignored via`, creating a tree inside the
	// working tree that nothing reads. Measured 2026-08-04 with a stub printing
	// "junk\n\n": `<repo>/junk/info/exclude` created and `?? junk/` left in
	// `git status`. Never declare an artifact for a location you could not measure
	// (AGENTS.md); failing closed here lands in the warning path above.
	if info, serr := os.Stat(commonDir); serr != nil || !info.IsDir() {
		return gitExcludeLocation{ran: true, err: l10n.Errorf("git named %q as its common dir, but that is not an existing directory", commonDir)}
	}
	// ponytail: a bare repository answers this too (common dir ".", empty
	// prefix), so the rule lands in its info/exclude with no worktree to apply
	// to. Harmless — it is that repository's real exclude file — and reaching it
	// means having pinned a bare repo, so it is not guarded.
	return gitExcludeLocation{
		file: filepath.Join(commonDir, "info", "exclude"), prefix: "/" + escapeGitPattern(prefixLine), ran: true,
	}
}

// recordGitExclude records an ignore rule for each path at loc, the rest of
// ensureGitExcluded: the file it recorded them in, or "" (after a warning when
// loc could not be used, or a write failed).
func recordGitExclude(loc gitExcludeLocation, paths ...string) string {
	if len(paths) == 0 || !loc.ran {
		return ""
	}
	if loc.err != nil {
		return warnGitExclude(paths, loc.err)
	}
	excludeFile, prefix := loc.file, loc.prefix
	data, err := os.ReadFile(excludeFile)
	if err != nil && !os.IsNotExist(err) {
		// *PathError already names the operation and the file.
		return warnGitExclude(paths, err)
	}
	recorded := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		recorded[strings.TrimSpace(line)] = true
	}
	var missing []string
	for _, path := range paths {
		entry := prefix + filepath.ToSlash(path)
		if !recorded[entry] {
			// Marked as it is queued, so one call naming the same path twice
			// appends it once.
			recorded[entry] = true
			missing = append(missing, entry)
		}
	}
	if len(missing) == 0 {
		return excludeFile // already ignored
	}
	// Append rather than rewrite. This file is the one thing kae writes that is
	// shared by *sibling bindings* — every worktree of the repository records its
	// rule here — and the pin lock is per directory, so two `kae pin` runs in two
	// worktrees are deliberately not serialized against each other. A
	// read-modify-write would let the second rename discard the first one's entry;
	// an O_APPEND write cannot, and at worst a lost idempotency race duplicates a
	// line, which git does not mind. It also leaves the file's existing mode and
	// ownership alone, which a temp-file-and-rename would not.
	var b strings.Builder
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		b.WriteByte('\n')
	}
	fmt.Fprintln(&b, excludeBannerLine)
	for _, entry := range missing {
		fmt.Fprintln(&b, entry)
	}
	if err := os.MkdirAll(filepath.Dir(excludeFile), 0o755); err != nil {
		return warnGitExclude(paths, err)
	}
	f, err := os.OpenFile(excludeFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return warnGitExclude(paths, err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return warnGitExclude(paths, err)
	}
	if err := f.Close(); err != nil {
		return warnGitExclude(paths, err)
	}
	return excludeFile
}

// gitRevParsePair runs `git rev-parse` for two values and parses them strictly.
// ran is false when git exited non-zero (no repository, or no git); ok is false
// when the answer is not exactly the measured shape — two values and the
// trailing newline's empty tail, with a non-empty first value. Not "at least
// two": `git rev-parse` prints both values raw, with no quoting and no -z, and a
// newline is a legal byte in a path component, so a path containing one would
// otherwise be read truncated. Only the line ending is trimmed: a leading space
// is a legal first character of a path component, and TrimSpace would eat it.
// out is git's raw answer, for a caller's diagnostic. git runs in dir, the
// caller's working directory.
func gitRevParsePair(ctx context.Context, dir string, flags ...string) (first, second, out string, ran, ok bool) {
	out, _, code := runner.Run(ctx, runner.Command(dir, "git", append([]string{"rev-parse"}, flags...)...))
	if code != 0 {
		return "", "", out, false, false
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 || strings.TrimRight(lines[0], "\r") == "" {
		return "", "", out, true, false
	}
	return strings.TrimRight(lines[0], "\r"), strings.TrimRight(lines[1], "\r"), out, true, true
}

// warnGitExclude reports why kae could not record the ignore rule, on stderr and
// without changing the exit code (AGENTS.md). It names the remedy because what
// it failed to ignore is machine-specific and must not be committed: the user
// has to ignore it some other way, and kae will not silently leave that unsaid.
//
// It returns the empty string so every caller is one line — ensureGitExcluded has
// many ways to give up and none of them may return an error.
func warnGitExclude(paths []string, err error) string {
	// Name what was actually being ignored: the fragment, this directory's store
	// links, or both. Naming the fragment unconditionally would send a user
	// looking at a file that is already ignored when it is a link that is not.
	what := l10n.List(paths)
	warnf("could not tell git to ignore %s: %v", what, err)
	infof("the binding is in place; ignore %s yourself (machine-specific; must not be committed)", what)
	return ""
}

// escapeGitPattern backslash-escapes the wildmatch metacharacters in a literal
// path component so it matches itself in a gitignore/exclude *pattern*. The
// directory kae was run in is a user path, and an unescaped one is a rule that
// matches nothing while `kae pin` reports the fragment as ignored: measured
// 2026-08-04, a repository subdirectory named `[wip]-feature` produced
// `/[wip]-feature/…`, which git read as a character class and did not ignore.
// `#` and `!` need no escaping here — the entry always starts with `/`, so they
// are never the first character of a line.
func escapeGitPattern(s string) string { return gitPatternEscaper.Replace(s) }

// Replace scans left to right without reprocessing its own output, so the pair
// order cannot double-escape, and every target is a single ASCII byte. That last
// property is also why this is a Replacer and not a `range`-over-runes loop:
// ranging decodes, so an invalid UTF-8 byte — legal in a Unix path, e.g. a
// Latin-1-named directory — became U+FFFD and the rule matched nothing while
// `kae pin` reported success. Measured 2026-08-04: `latin1-\xe9-dir/` survives
// byte-for-byte here and did not through the loop; every valid-UTF-8 input is
// identical either way.
var gitPatternEscaper = strings.NewReplacer(
	`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`,
)

// miseActivated reports whether mise's shell activation is in effect: `mise
// activate` sets MISE_SHELL. When false, a freshly written fragment will not
// take effect until the shell re-activates, so kae prints the export fallback.
func (app *App) miseActivated() bool {
	return app.Env.Getenv("MISE_SHELL") != ""
}

// exportFallback renders the `export VAR=value` lines that reproduce the
// fragment's [env] block in the current shell, for when mise activation is not
// detected. Warning entries (tools that keep the real home) are skipped.
func exportFallback(profileName string, entries []isolationEntry, companionExports []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "export %s=%s\n", constants.EnvKaeProfile, shellSingleQuote(profileName))
	for _, e := range entries {
		if e.Warning != "" {
			continue
		}
		fmt.Fprintf(&b, "export %s=%s\n", e.EnvVar, shellSingleQuote(e.Dir))
		if e.CredEnvVar != "" {
			fmt.Fprintf(&b, "export %s=%s\n", e.CredEnvVar, shellSingleQuote(e.CredDir))
		}
	}
	for _, line := range companionExports {
		fmt.Fprintln(&b, line)
	}
	return b.String()
}

// shellSingleQuote single-quotes s for POSIX shells (paths may contain spaces
// when HOME does), escaping embedded single quotes.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fragmentInfo is the kae-owned metadata parsed back from a per-directory
// fragment: the bound profile, the user-facing environment, and the bound
// account for each isolated tool. It is the source of truth for `kae status`
// (the real per-tool account) and `kae pin <tool> <account>` re-binds.
type fragmentInfo struct {
	Profile string
	Mode    string // userScopeMode: shared|isolated
	// Accounts maps each tool this directory binds to its account — **every** bound
	// tool, in either mode, because renderDirFragment writes the record for any
	// entry without a Warning and both mode planners build entries the same way. A
	// tool is absent only when it could not be bound at all (no isolation env var),
	// which is what pinChecks and boundStoreDir both read it as. This said
	// "isolated tools only" for several releases while every consumer relied on the
	// opposite, and it sent a reviewer looking for a bug that was not there.
	Accounts map[string]string
	// CredDirs maps a tool to the credential store its env entry points at, for
	// the tools that can separate a credential from a home (credentialEnvVar).
	// **Absent means the credential lives inside the config dir** — the layout
	// every directory bound before v0.17.0 still has — which is a different
	// statement from "this tool is not bound" and must not be answered by
	// re-deriving the per-account path (storeDirs).
	//
	// Read from the `[env]` line rather than from a `# kae:` record because it is
	// the line the tool's environment actually gets: a fragment whose record and
	// env entry disagreed would otherwise be read as bound to a store no process
	// ever sees.
	CredDirs map[string]string
	// HomeDirs contains literal exports verified by guarded re-bind parsing.
	HomeDirs map[string]string
}

// readDirFragment reads and parses the kae-owned fragment in the current
// directory. exists is false when no fragment is present (not an error).
func readDirFragment() (info fragmentInfo, exists bool, err error) {
	return readFragmentAt("")
}

// errBoundMappingUnconfirmed refuses a login or restore for dir, whose binding does
// not name its store the way kae writes it. Binding the profile again writes the whole
// fragment; re-binding one tool edits the existing one, which keeps the problem.
func (app *App) errBoundMappingUnconfirmed(dir string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"cannot confirm the original bound credential mapping of %s (%s); to write the binding again, run there: kae pin <profile> (with the -i or -t it was bound with)",
		app.displayPath(dir), fragmentRelPath)
}

// readFragmentAt is readDirFragment for a directory kae is not standing in:
// the bound directories a breadcrumb names (pinindex.go). An empty dir means
// the current one.
func readFragmentAt(dir string) (info fragmentInfo, exists bool, err error) {
	return readFragmentWith(dir, func(content string) (fragmentInfo, error) {
		return parseDirFragment(content), nil
	})
}

func readFragmentWith(dir string, parse func(string) (fragmentInfo, error)) (fragmentInfo, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, fragmentRelPath))
	if os.IsNotExist(err) {
		return fragmentInfo{Accounts: map[string]string{}, CredDirs: map[string]string{}}, false, nil
	}
	if err != nil {
		return fragmentInfo{}, false, err
	}
	info, err := parse(string(data))
	return info, true, err
}

// reportedPinMode is a fragment's recorded mode as a report publishes it: one of
// the modes kae writes, or "" (the field left out) for a missing or unrecognized
// record, so no report echoes a token outside its contract (docs/CLI.md
// § `kae ls --pins --json`).
func reportedPinMode(mode string) constants.PinMode {
	if _, ok := bindModeFor(mode); !ok {
		return ""
	}
	return constants.Must[constants.PinMode](mode)
}

// parseDirFragment extracts the kae: comment records from a fragment. The [env]
// block is mise's; kae's own metadata lives in the # kae: header lines.
func parseDirFragment(content string) fragmentInfo {
	info := fragmentInfo{Accounts: map[string]string{}, CredDirs: map[string]string{}}
	// The credential half is the one thing kae reads back out of mise's own [env]
	// block, keyed by the variable name each tool's credential follows.
	credVars := map[string]string{}
	for _, tool := range constants.Tools {
		if envVar := credentialEnvVar(tool); envVar != "" {
			credVars[envVar] = tool
		}
	}
	for _, line := range strings.Split(content, "\n") {
		switch {
		case strings.HasPrefix(line, fragProfilePrefix):
			info.Profile = strings.TrimPrefix(line, fragProfilePrefix)
		case strings.HasPrefix(line, fragModePrefix):
			info.Mode = strings.TrimPrefix(line, fragModePrefix)
		case strings.HasPrefix(line, fragAccountPrefix):
			if tool, account, ok := strings.Cut(strings.TrimPrefix(line, fragAccountPrefix), "="); ok {
				info.Accounts[tool] = account
			}
		default:
			if key, value, ok := strings.Cut(line, " = "); ok {
				if tool, isCred := credVars[key]; isCred {
					// Unquoted the same way it was written (writeEnvEntries uses %q). A
					// value that does not unquote is left out rather than stored raw: a
					// half-parsed path would send a sweep at a directory nobody exported.
					if dir, err := strconv.Unquote(value); err == nil {
						info.CredDirs[tool] = dir
					}
				}
			}
		}
	}
	return info
}

// rebindFragment rewrites the fragment in place for a one-tool re-bind: the
// tool's account record, its env entry (when dir != "", i.e. isolated), the
// recomputed profile (empty when the new account set matches no named profile),
// and the companion section. Companions are profile-scoped, so the whole
// companion block is replaced from the new profile's plan — companionLines and
// redactions come from companionPlan(profile), and are both empty for an ad-hoc
// re-bind, which clears the now-stale bindings. Every other line — other tools'
// isolation entries, warning comments, the header — is preserved.
//
// Precondition: tool is bound in the fragment (it has a # kae:account: record),
// and when dir != "" it has a non-empty isolationEnvVar. runRebind enforces
// both before calling, so a tool that keeps the real home never reaches here
// and cannot leave an account record without a matching env entry.
func rebindFragment(tool, account, dir, credDir, profile string, companionLines, redactions []string) error {
	data, err := os.ReadFile(fragmentRelPath)
	if err != nil {
		return err
	}
	updated, err := renderRebindFragment(string(data), tool, account, dir, credDir, profile, companionLines, redactions)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(fragmentRelPath, []byte(updated), 0o644)
}

func renderRebindFragment(content, tool, account, dir, credDir, profile string, companionLines, redactions []string) (string, error) {
	envVar, credVar := isolationEnvVar(tool), credentialEnvVar(tool)
	// Whether this fragment already carries the credential line decides between
	// rewriting it and adding one. A directory bound before the split has none, and
	// leaving it that way after a re-bind is the state that logs the directory out:
	// kae would write the new account's credential into the account's own store
	// while the tool went on reading the one named after the config dir.
	credWritten := credVar == "" || credDir == ""
	companionVars := make(map[string]bool)
	for _, v := range companion.EnvVars() {
		companionVars[v] = true
	}
	src := strings.Split(content, "\n")
	out := make([]string, 0, len(src)+len(companionLines)+1)
	for _, line := range src {
		switch {
		case strings.HasPrefix(line, fragAccountPrefix+tool+"="):
			out = append(out, fragAccountPrefix+tool+"="+account)
		case strings.HasPrefix(line, fragProfilePrefix):
			out = append(out, fragProfilePrefix+profile)
		case strings.HasPrefix(line, constants.EnvKaeProfile+" = "):
			out = append(out, fmt.Sprintf("%s = %q", constants.EnvKaeProfile, profile))
		case dir != "" && envVar != "" && strings.HasPrefix(line, envVar+" = "):
			out = append(out, fmt.Sprintf("%s = %q", envVar, dir))
			// Deliberately **no** credential line inserted here. It is the obvious place
			// — a bind writes the credential line directly after the home line — and it
			// is wrong, because this arm also fires for a fragment that already has one:
			// the insert would run first, the existing line would then miss the arm below
			// and be carried through verbatim, and the fragment would end with two. mise
			// rejects a duplicate key in one table, so the directory loses its whole
			// binding; kae's own parser takes the last, which is the previous account's
			// store. The pre-split case is handled once, after the loop, for both modes.
		case !credWritten && strings.HasPrefix(line, credVar+" = "):
			// The account selects the credential store, so this line moves on **every**
			// re-bind — including a shared-mode one, where the home line deliberately
			// does not (one account-agnostic store per pin×tool). That asymmetry is why
			// this arm is keyed on the variable rather than on dir.
			out = append(out, fmt.Sprintf("%s = %q", credVar, credDir))
			credWritten = true
		case strings.HasPrefix(line, "redactions = ["):
			// Drop: re-inserted before [env] from the new profile's plan.
		case isCompanionEnvLine(line, companionVars):
			// Drop: stale companion binding, re-appended at the [env] block end.
		default:
			out = append(out, line)
		}
	}
	if !credWritten {
		// Shared mode on a pre-split fragment: neither arm above fired, because the
		// home line is left alone and there is no credential line to rewrite. Put it
		// after this tool's home line, which the precondition guarantees exists.
		out = insertAfterPrefix(out, envVar+" = ", fmt.Sprintf("%s = %q", credVar, credDir))
	}
	rebuilt, err := applyCompanionSection(out, companionLines, redactions)
	if err != nil {
		return "", err
	}
	return strings.Join(rebuilt, "\n"), nil
}

// isCompanionEnvLine reports whether a fragment [env] line sets one of the
// companion-owned env vars. KAE_PROFILE and per-tool isolation lines are handled
// by earlier rebindFragment switch cases, so only true companion lines reach
// here.
func isCompanionEnvLine(line string, companionVars map[string]bool) bool {
	key, _, ok := strings.Cut(line, " = ")
	return ok && companionVars[key]
}

// applyCompanionSection re-inserts the companion block into a fragment whose old
// companion lines and redactions line were already stripped: the redactions
// array goes top-level just before [env], and the companion env lines go at the
// end of the [env] block — which is end-of-file, since [env] is the last table
// renderDirFragment writes. The caller has already stripped the old companion
// lines and preserves the [env] block, so with nothing to place (an ad-hoc
// re-bind) this just restores the trailing newline. A companion section with no
// [env] block to anchor it is a corrupt fragment: failing loud beats silently
// floating a token line outside [env], where mise would never export it.
func applyCompanionSection(lines, companionLines, redactions []string) ([]string, error) {
	// strings.Split leaves a trailing "" for the file's final newline; drop it
	// so appends land at true end-of-content, then the join restores it.
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	if len(companionLines) == 0 && len(redactions) == 0 {
		return append(lines, ""), nil
	}
	envIdx := -1
	for i, line := range lines {
		if line == "[env]" {
			envIdx = i
			break
		}
	}
	if envIdx < 0 {
		return nil, l10n.Errorf("%s has no [env] block; cannot place companion bindings", fragmentRelPath)
	}
	// Rebuild once: redactions just before [env], the companion lines at the
	// [env] block's end (end-of-file), then the trailing newline restored.
	rebuilt := make([]string, 0, len(lines)+len(companionLines)+2)
	rebuilt = append(rebuilt, lines[:envIdx]...)
	if rl := redactionsLine(redactions); rl != "" {
		rebuilt = append(rebuilt, rl)
	}
	rebuilt = append(rebuilt, lines[envIdx:]...)
	rebuilt = append(rebuilt, companionLines...)
	return append(rebuilt, ""), nil
}

// insertAfterPrefix puts line directly after the first line starting with prefix,
// or appends it when there is none. The fallback cannot produce a valid [env]
// entry outside the block, so callers must only use it where the anchor is a
// precondition; it exists so a hand-edited fragment loses the setting rather than
// silently dropping it into another table.
// The append fallback is unobservable today — `[env]` is the last table a fragment
// has, so appending lands inside it either way — and it is written as the intent it
// is: a hand-edited fragment with a table after `[env]` would otherwise take the
// setting into that table (measured 2026-08-07).
func insertAfterPrefix(lines []string, prefix, line string) []string {
	for i, existing := range lines {
		if strings.HasPrefix(existing, prefix) {
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:i+1]...)
			out = append(out, line)
			return append(out, lines[i+1:]...)
		}
	}
	return append(lines, line)
}
