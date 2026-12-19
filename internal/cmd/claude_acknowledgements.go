package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// Claude Code records that a person accepted or dismissed one of its screen
// notices as a top-level true member of .claude.json, such as Code Mode's
// codeModeCaveatsAcceptedV1. A shared-config launch gives the private
// configuration of another account the members of that shape the real home holds
// (docs/ADAPTERS.md § Claude shared-config launch): the rule is a name shape, so
// a notice Claude adds later reaches every account without a change here, and a
// deny list keeps out consents that stay per account.

// claudeAcknowledgementEndings are the last words (before an optional V<n>
// version) of an acknowledgement's name.
var claudeAcknowledgementEndings = []string{"Accepted", "Acknowledged", "Dismissed", "Seen", "Shown"}

// claudeAcknowledgementDeniedWords keep a name out whatever its shape: dangerous
// modes, billing, organizations, data use, migrations, caches and identifiers.
// Compared word by word, ignoring case and a plural s.
var claudeAcknowledgementDeniedWords = []string{
	"org", "organization", "account", "subscription", "plan", "billing", "cost", "usage",
	"pricing", "credit", "overage",
	"migration", "migrated", "reset", "cache", "cached", "uuid", "id", "bypass", "permission",
	"dangerous", "trust", "data", "privacy", "terms", "grove", "policy", "consent", "training", "upload",
}

// claudeAcknowledgementDeniedNames keep out consents of the acknowledgement
// shape that no denied word names: claudeInChromeAccepted lets Claude operate
// the browser, a permission.
var claudeAcknowledgementDeniedNames = []string{"claudeInChromeAccepted"}

// claudeAcknowledgementName reports whether name, a top-level member of Claude's
// configuration, has the shape of a screen notice's acknowledgement: camelCase
// ASCII whose last word is one of claudeAcknowledgementEndings, optionally
// followed by V and digits, or which starts with hasSeen, or has the form
// hasCompleted…Onboarding; and no denied word or name.
func claudeAcknowledgementName(name string) bool {
	words := claudeCamelWords(name)
	if len(words) < 2 || slices.Contains(claudeAcknowledgementDeniedNames, name) {
		return false
	}
	for _, word := range words {
		lower := strings.ToLower(word)
		if slices.Contains(claudeAcknowledgementDeniedWords, lower) ||
			slices.Contains(claudeAcknowledgementDeniedWords, strings.TrimSuffix(lower, "s")) {
			return false
		}
	}
	end := words[len(words)-1]
	if claudeVersionWord(end) {
		end = words[len(words)-2]
	}
	switch {
	case slices.Contains(claudeAcknowledgementEndings, end):
		return true
	case words[0] == "has" && words[1] == "Seen" && len(words) > 2:
		return true
	case words[0] == "has" && words[1] == "Completed" && end == "Onboarding" && len(words) > 3:
		return true
	}
	return false
}

// claudeCamelWords splits a camelCase ASCII name into its words, keeping digits
// with the word before them and an acronym as one word ("hasSeenUUIDNotice" is
// has, Seen, UUID, Notice). A name that is not camelCase ASCII has no words.
func claudeCamelWords(name string) []string {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return nil
	}
	var words []string
	start := 0
	for i := 1; i < len(name); i++ {
		c := rune(name[i])
		if c > unicode.MaxASCII || !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return nil
		}
		if !unicode.IsUpper(c) {
			continue
		}
		prev := rune(name[i-1])
		nextLower := i+1 < len(name) && unicode.IsLower(rune(name[i+1]))
		if !unicode.IsUpper(prev) || nextLower {
			words = append(words, name[start:i])
			start = i
		}
	}
	return append(words, name[start:])
}

// claudeVersionWord reports a V<digits> word, the version suffix of a name.
func claudeVersionWord(word string) bool {
	if len(word) < 2 || word[0] != 'V' {
		return false
	}
	for _, c := range word[1:] {
		if !unicode.IsDigit(c) {
			return false
		}
	}
	return true
}

// claudeAcknowledgementGaps compares the top-level members of the real
// configuration source that hold exactly true with the private configuration
// local: carry are the acknowledgements local lacks, which a launch adds, and
// others the true members local lacks that kae does not carry, which kae doctor
// names. Members kae inherits through its records are in neither.
func claudeAcknowledgementGaps(source, local []byte) (carry, others []string, err error) {
	var shared, private map[string]json.RawMessage
	if err := json.Unmarshal(source, &shared); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(local, &private); err != nil {
		return nil, nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(shared)) {
		if _, held := private[name]; held || string(shared[name]) != "true" || isClaudeRunInheritancePointer("/"+name) {
			continue
		}
		if claudeAcknowledgementName(name) {
			carry = append(carry, name)
		} else {
			others = append(others, name)
		}
	}
	return carry, others, nil
}

// addClaudeAcknowledgements writes each of names as true into doc, keeping any
// value doc already holds and everything else in it.
func addClaudeAcknowledgements(doc []byte, names []string) ([]byte, error) {
	editor, err := patch.ParseJSONPointerDocument(doc)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		pointer := "/" + claudeRunPointerEscape.Replace(name)
		if _, exists, err := editor.Get(pointer); err != nil {
			return nil, err
		} else if exists {
			continue
		}
		if err := editor.Edit(pointer, json.RawMessage("true")); err != nil {
			return nil, err
		}
	}
	return editor.Bytes()
}

// claudeConfigLockSuffix names the lock Claude Code takes beside its
// configuration file for each save of it: a directory, made with mkdir, that
// the saving process removes afterwards. Claude Code 2.1.346 re-reads the file
// under that lock before it writes, and leaves the file alone while the lock is
// held (docs/ADAPTERS.md § Claude shared-config launch).
const claudeConfigLockSuffix = ".lock"

// claudeConfigLockWait bounds how long kae waits for Claude's save lock before
// it leaves the acknowledgements to a later launch. A variable so tests need
// not wait it out.
var claudeConfigLockWait = time.Second

// claudeConfigLockHeld runs right after kae takes Claude's save lock of the
// configuration file target; tests use it to write the file as a Claude save
// that finished before the lock was taken would.
var claudeConfigLockHeld = func(target string) {}

// carryClaudeAcknowledgements adds to home's private configuration the
// acknowledgements the real configuration holds and it lacks. It runs at every
// shared-config launch, under the shared side of the account's lease too, and
// so writes the file under Claude Code's own lock, reading it again under the
// lock so a running Claude's save is neither lost nor overwritten. pending are
// the acknowledgements left out because the lock stayed held past
// claudeConfigLockWait, by a save in progress or a lock a stopped Claude left
// behind; the launch goes on either way.
func (app *App) carryClaudeAcknowledgements(ctx context.Context, home string) (pending []string, err error) {
	target := filepath.Join(home, claudeRunConfigName)
	source, err := app.claudeRunSource(ctx, target)
	if err != nil {
		return nil, err
	}
	local, err := readClaudeRunConfig(target)
	if err != nil {
		return nil, err
	}
	carry, _, err := claudeAcknowledgementGaps(source, local)
	if err != nil || len(carry) == 0 {
		return nil, err
	}
	release, held, err := acquireClaudeConfigLock(ctx, target)
	if err != nil {
		return nil, err
	}
	if !held {
		return carry, nil
	}
	defer release()
	claudeConfigLockHeld(target)
	if local, err = readClaudeRunConfig(target); err != nil {
		return nil, err
	}
	if carry, _, err = claudeAcknowledgementGaps(source, local); err != nil || len(carry) == 0 {
		return nil, err
	}
	updated, err := addClaudeAcknowledgements(local, carry)
	if err != nil {
		return nil, err
	}
	return nil, patch.WriteFileAtomic(target, updated, patch.CredentialFileMode)
}

// acquireClaudeConfigLock takes Claude Code's save lock of the configuration
// file target, in the resolved directory Claude names it from, waiting up to
// claudeConfigLockWait while it is held. held is false when the wait ran out.
// kae never removes a lock it did not make: release removes the lock only while
// it is still the directory kae made. kae keeps that directory open until then,
// so a Claude that removes it as stale and makes its own cannot be given the
// same inode number, as ext4 does for a directory made right after one is
// removed, and pass for kae's.
func acquireClaudeConfigLock(ctx context.Context, target string) (release func(), held bool, err error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, filepath.Base(target)+claudeConfigLockSuffix)
	wait, cancel := context.WithTimeout(ctx, claudeConfigLockWait)
	defer cancel()
	err = retryWhile(wait, os.ErrExist, func() error { return os.Mkdir(path, 0o700) })
	switch {
	case errors.Is(err, os.ErrExist):
		return nil, false, ctx.Err()
	case err != nil:
		return nil, false, err
	}
	opened, err := os.Open(path)
	if err != nil {
		_ = os.Remove(path)
		return nil, false, err
	}
	made, err := opened.Stat()
	if err != nil {
		_ = os.Remove(path)
		_ = opened.Close()
		return nil, false, err
	}
	return func() {
		if current, err := os.Lstat(path); err == nil && os.SameFile(made, current) {
			_ = os.Remove(path)
		}
		_ = opened.Close()
	}, true, nil
}

// carryClaudeAcknowledgementsForLaunch is carryClaudeAcknowledgements for a
// launch of account: what it could not add is a warning, and the launch goes
// on with its exit code unchanged (decision 3 of the 2026-12-18 approval in
// docs/ROADMAP.md).
func (app *App) carryClaudeAcknowledgementsForLaunch(ctx context.Context, account, home string) {
	pending, err := app.carryClaudeAcknowledgements(ctx, home)
	switch {
	case err != nil:
		warnf("kae could not add the real home's Claude notice acknowledgements to claude/%s; Claude may show those notices, and kae doctor names them", account)
	case len(pending) > 0:
		warnf("Claude's save lock of the configuration of claude/%s stayed held (a save in progress or a lock left behind), so kae added no notice acknowledgement this time (%d left for a later launch); Claude may show those notices, and kae doctor names them", account, len(pending))
	}
}

// claudeAcknowledgementChecks reports, for each Claude account whose
// shared-config home or selected managed login has a private configuration,
// the true top-level members of the real configuration it lacks: the
// acknowledgements the next launch adds (warn), and the members kae does not
// carry (ok, for a person to notice a new kind of notice), with several such
// accounts in one line for the names every one lacks and one per account for
// the rest. Names only, never a value; offline.
func (app *App) claudeAcknowledgementChecks(ctx context.Context, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude || !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil
	}
	native, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		native = app
	}
	type uncarried struct {
		account string
		names   []string
	}
	var (
		checks []adapter.Check
		rest   []uncarried
		source []byte
	)
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		home := app.Paths.ClaudeSharedRunDir(acc.Name)
		if _, selected, err := native.selectedClaudeLoginHome(acc.Name); err == nil && selected != "" {
			home = selected
		}
		target := filepath.Join(home, claudeRunConfigName)
		if _, err := os.Lstat(target); err != nil {
			continue
		}
		if source == nil {
			// The real file is read once; its checks against private storage
			// hold for every account's target under the data directory.
			if source, err = app.claudeRunSource(ctx, target); err != nil {
				return checks
			}
		}
		local, err := readClaudeRunConfig(target)
		if err != nil {
			continue
		}
		carry, others, err := claudeAcknowledgementGaps(source, local)
		if err != nil {
			continue
		}
		if len(carry) > 0 {
			checks = append(checks, adapter.Check{
				Tool: constants.ToolClaude, Code: constants.CheckClaudeAcknowledgement, Status: constants.StatusWarn,
				Message: msgf("the Claude configuration of claude/%s lacks notice acknowledgements the real home holds (%s); the next kae run claude %s adds them",
					acc.Name, l10n.List(carry), acc.Name),
			})
		}
		rest = append(rest, uncarried{acc.Name, others})
	}
	if len(rest) == 0 {
		return checks
	}
	// One account's names keep its own line, which names the account.
	var common []string
	if len(rest) > 1 {
		common = rest[0].names
	}
	for _, r := range rest[1:] {
		common = slices.DeleteFunc(slices.Clone(common), func(name string) bool { return !slices.Contains(r.names, name) })
	}
	if len(common) > 0 {
		checks = append(checks, adapter.Check{
			Tool: constants.ToolClaude, Code: constants.CheckClaudeAcknowledgement, Status: constants.StatusOK,
			Message: msgf("the real Claude configuration holds true members that kae does not carry into the accounts' Claude configurations (%s); one that records an answered notice may let that notice appear there",
				l10n.List(common)),
		})
	}
	for _, r := range rest {
		own := slices.DeleteFunc(slices.Clone(r.names), func(name string) bool { return slices.Contains(common, name) })
		if len(own) > 0 {
			checks = append(checks, adapter.Check{
				Tool: constants.ToolClaude, Code: constants.CheckClaudeAcknowledgement, Status: constants.StatusOK,
				Message: msgf("the real Claude configuration holds true members that kae does not carry into claude/%s (%s); one that records an answered notice may let that notice appear there",
					r.account, l10n.List(own)),
			})
		}
	}
	return checks
}
