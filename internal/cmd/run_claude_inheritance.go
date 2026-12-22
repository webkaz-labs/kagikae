package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	claudeRunConfigName      = ".claude.json"
	claudeRunInheritanceName = ".kae-inherited-settings.json"

	claudeRunServerPrefix   = "/mcpServers/"
	claudeRunApprovalPrefix = "/approvedAccountMoves/"
)

// inheritClaudeRunSettings makes home's private configuration hold what it inherits
// from the shared one, withdrawals included. The caller holds the exclusive side of
// the account's leases, so no Claude runs from home.
func (app *App) inheritClaudeRunSettings(ctx context.Context, home string) error {
	source, local, journal, err := app.readClaudeRunInheritanceInputs(ctx, home)
	if err != nil {
		return err
	}
	desired := claudeRunSettings(source, claudeRunWorkspaces(ctx), journal)
	updated, pending, final, err := mergeClaudeRunSettings(local, desired, journal)
	if err != nil {
		return errClaudeRunInheritance()
	}
	return saveClaudeRunSettings(home, local, updated, journal, pending, final)
}

func errClaudeRunInheritance() error {
	return errf(constants.ExitUnsafeRefused, "cannot inherit settings into the private Claude configuration")
}

// claudeRunUpdate is what a launch beside a running Claude changes in the private
// configuration: the inherited settings it adds or replaces and the notice
// acknowledgements it adds (added, their kinds). withheld are the kinds of the
// settings it leaves out.
type claudeRunUpdate struct {
	local, updated          []byte
	journal, pending, final claudeRunInheritance
	added, withheld         message
}

// writes reports whether the update changes the private configuration or closes a record,
// one of two digests, that an earlier launch left open: until then a value removed from
// the configuration counts as never delivered. Other records alone are not worth a write,
// and writing one for a value changed here would let a later removal of it come back.
func (u claudeRunUpdate) writes() bool {
	if !bytes.Equal(u.updated, u.local) {
		return true
	}
	for pointer, digests := range u.journal {
		if len(digests) > 1 && !slices.Equal(digests, u.final[pointer]) {
			return true
		}
	}
	return false
}

// planClaudeRunUpdate reads the shared source, home's private configuration and its
// inheritance records, and refuses with lock_busy an update that takes a value back:
// a running Claude may still act on it. It runs under Claude's save lock, so it only
// reads files.
func (app *App) planClaudeRunUpdate(ctx context.Context, home string, workspaces []string) (claudeRunUpdate, error) {
	source, local, journal, err := app.readClaudeRunInheritanceInputs(ctx, home)
	if err != nil {
		return claudeRunUpdate{}, err
	}
	desired := claudeRunSettings(source, workspaces, journal)
	withheld, err := withholdClaudeRunServers(source, local, desired, journal)
	if err != nil {
		return claudeRunUpdate{}, errClaudeRunInheritance()
	}
	update := claudeRunUpdate{local: local, journal: journal, withheld: claudeRunSettingKinds(withheld, 0)}
	if update.updated, update.pending, update.final, err = mergeClaudeRunSettings(local, desired, journal); err != nil {
		return claudeRunUpdate{}, errClaudeRunInheritance()
	}
	changed, removed, err := claudeRunSettingChanges(local, update.updated, desired, journal)
	if err != nil {
		return claudeRunUpdate{}, errClaudeRunInheritance()
	}
	if len(removed) > 0 {
		return claudeRunUpdate{}, errf(constants.ExitLockBusy, claudeSettingsWithdrawn, claudeRunSettingKinds(removed, 0))
	}
	acknowledgements, _, err := claudeAcknowledgementGaps(source, local)
	if err != nil {
		return claudeRunUpdate{}, errClaudeRunInheritance()
	}
	update.added = claudeRunSettingKinds(changed, len(acknowledgements))
	if update.updated, err = addClaudeAcknowledgements(update.updated, acknowledgements); err != nil {
		return claudeRunUpdate{}, errClaudeRunInheritance()
	}
	return update, nil
}

// withholdClaudeRunServers takes out of desired, and returns, the MCP servers that the
// merge would add while some workspace turns them off in the shared source. The private
// configuration serves every workspace, and once a running Claude has such a server, a
// launch from that workspace cannot take it back.
func withholdClaudeRunServers(source, local []byte, desired map[string]json.RawMessage, journal claudeRunInheritance) ([]string, error) {
	doc, err := patch.ParseJSONPointerDocument(local)
	if err != nil {
		return nil, err
	}
	var withheld []string
	for name := range claudeRunDisabledServers(source, func(string) bool { return true }) {
		pointer := claudeRunServerPrefix + claudeRunPointerEscape.Replace(name)
		if _, wanted := desired[pointer]; !wanted || claudeRunDeletedHere(journal[pointer]) {
			continue
		}
		if _, held, err := doc.Get(pointer); err != nil {
			return nil, err
		} else if held {
			continue
		}
		delete(desired, pointer)
		withheld = append(withheld, pointer)
	}
	return withheld, nil
}

// carryClaudeRunSettings brings home's private configuration up to the shared one
// for a launch of account under the shared side of its lease, while another Claude of
// the account may run and save the same file (docs/ADAPTERS.md § Claude shared-config
// launch). It writes under Claude Code's own save lock and plans again under it, so
// neither that Claude's save nor another launch's is lost. An error stops the launch;
// what could not be written is a warning, and the launch goes on.
func (app *App) carryClaudeRunSettings(ctx context.Context, account, home string) error {
	workspaces := claudeRunWorkspaces(ctx) // runs git, so before the lock
	update, err := app.planClaudeRunUpdate(ctx, home, workspaces)
	if err != nil {
		return err
	}
	if update.writes() {
		if update, err = app.writeClaudeRunUpdate(ctx, account, home, workspaces, update); err != nil {
			return err
		}
	}
	if !update.withheld.Empty() {
		warnf("kae did not add settings the real home turns off in another workspace (%s) to claude/%s; to add them, close this account's other Claude conversations, then start Claude again", update.withheld, account)
	}
	return nil
}

// writeClaudeRunUpdate plans planned again under Claude's save lock, writes it and
// returns it; when it cannot take the lock it warns and returns planned.
func (app *App) writeClaudeRunUpdate(ctx context.Context, account, home string, workspaces []string, planned claudeRunUpdate) (claudeRunUpdate, error) {
	target := filepath.Join(home, claudeRunConfigName)
	release, held, err := acquireClaudeConfigLock(ctx, target)
	if err != nil {
		planned.warnUnwritten(account, fileFailureReason(err))
		return planned, nil
	}
	if !held {
		planned.warnUnwritten(account, msgf("Claude's save lock stayed held, by a save in progress or a lock left behind"))
		return planned, nil
	}
	defer release()
	claudeConfigLockHeld(target)
	update, err := app.planClaudeRunUpdate(ctx, home, workspaces)
	if err != nil || !update.writes() {
		return update, err
	}
	if err := saveClaudeRunSettings(home, update.local, update.updated, update.journal, update.pending, update.final); err != nil {
		// With the settings in place only the closing record failed; the next launch
		// closes it.
		if got, readErr := readClaudeRunConfig(target); readErr != nil || !bytes.Equal(got, update.updated) {
			update.warnUnwritten(account, fileFailureReason(err))
		}
	}
	return update, nil
}

// fileFailureReason is the system's reason for the failed file operation err; the rest
// of err names paths.
func fileFailureReason(err error) message {
	if errno := syscall.Errno(0); errors.As(err, &errno) {
		return l10n.Of(errno)
	}
	return msgf("the write failed")
}

// warnUnwritten warns that Claude starts without what the update adds, if anything.
func (u claudeRunUpdate) warnUnwritten(account string, reason message) {
	if u.added.Empty() {
		return
	}
	warnf("kae could not add what changed in the real home's Claude configuration (%s) to claude/%s: %s; Claude starts without it, and the next kae run claude %s tries again", u.added, account, reason, account)
}

// claudeRunSettingChanges compares the settings kae inherits in local with updated,
// the merge of desired and journal into it.
func claudeRunSettingChanges(local, updated []byte, desired map[string]json.RawMessage, journal claudeRunInheritance) (changed, removed []string, err error) {
	before, err := patch.ParseJSONPointerDocument(local)
	if err != nil {
		return nil, nil, err
	}
	after, err := patch.ParseJSONPointerDocument(updated)
	if err != nil {
		return nil, nil, err
	}
	pointers := make(map[string]struct{}, len(desired)+len(journal))
	for pointer := range desired {
		pointers[pointer] = struct{}{}
	}
	for pointer := range journal {
		pointers[pointer] = struct{}{}
	}
	for _, pointer := range slices.Sorted(maps.Keys(pointers)) {
		old, held, err := before.Get(pointer)
		if err != nil {
			return nil, nil, err
		}
		value, holds, err := after.Get(pointer)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case held && !holds:
			removed = append(removed, pointer)
		case held != holds || !bytes.Equal(old, value):
			changed = append(changed, pointer)
		}
	}
	return changed, removed, nil
}

// claudeRunKindNames name the kinds of inherited and carried settings by their
// pointers' prefix and suffix, in the order a message lists them.
var claudeRunKindNames = []struct {
	prefix, suffix string
	kind           constants.ReloginSettingKind
	name           message
}{
	{"/theme", "", constants.ReloginSettingTheme, msgf("theme")},
	{"/hasCompletedOnboarding", "", constants.ReloginSettingOnboarding, msgf("onboarding")},
	{"/lastOnboardingVersion", "", constants.ReloginSettingOnboardingVersion, msgf("onboarding version")},
	{claudeRunServerPrefix, "", constants.ReloginSettingMCPServers, msgf("MCP servers")},
	{"/projects/", "/disabledMcpServers", constants.ReloginSettingDisabledServers, msgf("MCP servers turned off in a workspace")},
	{"/projects/", "/hasTrustDialogAccepted", constants.ReloginSettingWorkspaceTrust, msgf("workspace trust")},
	{claudeRunApprovalPrefix, "", constants.ReloginSettingApprovals, msgf("account-move approvals")},
}

// claudeRunKindCounts counts pointers by kind, in the order of claudeRunKindNames.
func claudeRunKindCounts(pointers []string) []int {
	counts := make([]int, len(claudeRunKindNames))
	for i, kind := range claudeRunKindNames {
		for _, pointer := range pointers {
			if strings.HasPrefix(pointer, kind.prefix) && strings.HasSuffix(pointer, kind.suffix) {
				counts[i]++
			}
		}
	}
	return counts
}

// claudeRunSettingKinds names the kinds of pointers and of a number of notice
// acknowledgements for a message, with a count when several share one: a pointer embeds
// a workspace path or an MCP server name. Empty without any.
func claudeRunSettingKinds(pointers []string, acknowledgements int) message {
	var kinds message
	add := func(name message, count int) {
		if count == 0 {
			return
		}
		if count > 1 {
			name = msgf("%s (%d)", name, count)
		}
		if !kinds.Empty() {
			name = msgf("%s, %s", kinds, name)
		}
		kinds = name
	}
	for i, count := range claudeRunKindCounts(pointers) {
		add(claudeRunKindNames[i].name, count)
	}
	add(msgf("notice acknowledgements"), acknowledgements)
	return kinds
}

func (app *App) readClaudeRunInheritanceInputs(ctx context.Context, home string) (source, local []byte, journal claudeRunInheritance, err error) {
	target := filepath.Join(home, claudeRunConfigName)
	if source, err = app.claudeRunSource(ctx, target); err != nil {
		return nil, nil, nil, err
	}
	if local, err = readClaudeRunConfig(target); err != nil {
		return nil, nil, nil, errf(constants.ExitUnsafeRefused, "cannot read the private Claude configuration")
	}
	if journal, err = readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName)); err != nil {
		return nil, nil, nil, errf(constants.ExitUnsafeRefused, "cannot read Claude shared-settings inheritance records")
	}
	return source, local, journal, nil
}

// claudeRunApprovals is the account-move approvals a shared-config launch from
// home would see after inheritClaudeRunSettings, if the real home also held
// added; it writes nothing. Unknown when that cannot be computed or either side
// is not in the observed form.
func (app *App) claudeRunApprovals(ctx context.Context, home string, added ...claudeadapter.AccountMove) claudeadapter.AccountMoveApprovals {
	source, local, journal, err := app.readClaudeRunInheritanceInputs(ctx, home)
	if err != nil || !claudeadapter.ParseAccountMoveApprovals(source).Known {
		return claudeadapter.AccountMoveApprovals{}
	}
	// The workspaces decide no approval.
	desired := claudeRunSettings(source, nil, journal)
	for _, move := range added {
		if pointer, ok := claudeRunApprovalPointer(move); ok {
			desired[pointer] = json.RawMessage("true")
		}
	}
	updated, _, _, err := mergeClaudeRunSettings(local, desired, journal)
	if err != nil {
		return claudeadapter.AccountMoveApprovals{}
	}
	return claudeadapter.ParseAccountMoveApprovals(updated)
}

func claudeRunApprovalPointer(move claudeadapter.AccountMove) (string, bool) {
	key, ok := move.Key()
	return claudeRunApprovalPrefix + claudeRunPointerEscape.Replace(key), ok
}

// claudeRunApprovalHelps is whether kae approve claude can write move and a
// shared-config launch from home would then inherit it.
func (app *App) claudeRunApprovalHelps(ctx context.Context, home string, move claudeadapter.AccountMove) bool {
	path, err := app.claudeApprovalsPath(ctx)
	if err != nil {
		return false
	}
	approvals, err := claudeadapter.CheckAccountMoveApprovals(path)
	return err == nil && !approvals.Approved(move) && app.claudeRunApprovals(ctx, home, move).Approved(move)
}

func (app *App) claudeRunSource(ctx context.Context, target string) ([]byte, error) {
	specs, err := (claudeadapter.Claude{}).Artifacts(ctx, app.realHomeEnv())
	if err != nil {
		return nil, err
	}
	sourceSpec, ok := specByName(specs, claudeadapter.OAuthIdentityArtifact)
	if !ok {
		return nil, errf(constants.ExitUnsafeRefused, "cannot locate the shared Claude configuration")
	}
	source, err := app.readClaudeRunSource(sourceSpec.Target, target)
	if err != nil {
		return nil, errf(constants.ExitUnsafeRefused, "cannot read unambiguous shared Claude configuration")
	}
	return source, nil
}

func saveClaudeRunSettings(home string, local, updated []byte, journal, pending, final claudeRunInheritance) error {
	journalPath := filepath.Join(home, claudeRunInheritanceName)
	if !bytes.Equal(updated, local) {
		if err := writeClaudeRunInheritance(journalPath, journal, pending); err != nil {
			return err
		}
		if err := patch.WriteFileAtomic(filepath.Join(home, claudeRunConfigName), updated, patch.CredentialFileMode); err != nil {
			return err
		}
		journal = pending
	}
	return writeClaudeRunInheritance(journalPath, journal, final)
}

func verifyClaudeRunTrust(ctx context.Context, home string) error {
	doc, err := readClaudeRunConfig(filepath.Join(home, claudeRunConfigName))
	if err != nil {
		return errf(constants.ExitUnsafeRefused, "cannot read the private Claude configuration")
	}
	onboarded, _, err := patch.GetPointer(doc, "/hasCompletedOnboarding")
	if err != nil || string(onboarded) != "true" {
		refusal := errf(constants.ExitUnsafeRefused, "Claude onboarding has not been completed; run Claude interactively first")
		refusal.reason = constants.RunSetupRequired
		return refusal
	}
	for _, workspace := range claudeRunWorkspaces(ctx) {
		accepted, _, err := patch.GetPointer(doc, claudeRunTrustPointer(workspace))
		if err == nil && string(accepted) == "true" {
			return nil
		}
	}
	refusal := errf(constants.ExitUnsafeRefused, "the current workspace has no accepted Claude trust record; run Claude interactively here first")
	refusal.reason = constants.RunWorkspaceUntrusted
	return refusal
}

func (app *App) readClaudeRunSource(path, target string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return readClaudeRunConfig(path)
	}
	if err != nil {
		return nil, err
	}
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if samePath(resolved, target) || (dataRoot != "" && pathWithin(resolved, dataRoot)) {
		return nil, l10n.Errorf("shared configuration resolves to private storage")
	}
	return readClaudeRunConfig(resolved)
}

func readClaudeRunConfig(path string) ([]byte, error) {
	const flags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(path, flags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	const limit = 32 << 20
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, l10n.Errorf("invalid config file")
	}
	doc, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(doc)
	if len(doc) > limit || len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, l10n.Errorf("invalid config object")
	}
	if _, err := patch.ParseJSONPointerDocument(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

var claudeRunPointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

func claudeRunTrustPointer(workspace string) string {
	return "/projects/" + claudeRunPointerEscape.Replace(workspace) + "/hasTrustDialogAccepted"
}

func claudeRunSettings(source []byte, workspaces []string, inherited claudeRunInheritance) map[string]json.RawMessage {
	settings := make(map[string]json.RawMessage)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(source, &fields)
	if string(fields["hasCompletedOnboarding"]) == "true" {
		settings["/hasCompletedOnboarding"] = fields["hasCompletedOnboarding"]
	}
	var version string
	if json.Unmarshal(fields["lastOnboardingVersion"], &version) == nil && version != "" {
		settings["/lastOnboardingVersion"] = fields["lastOnboardingVersion"]
	}
	var theme string
	if json.Unmarshal(fields["theme"], &theme) == nil {
		switch theme {
		case "auto", "dark", "light", "light-daltonized", "dark-daltonized", "light-ansi", "dark-ansi":
			settings["/theme"] = fields["theme"]
		}
	}
	var projects map[string]json.RawMessage
	_ = json.Unmarshal(fields["projects"], &projects)
	for workspace, raw := range projects {
		pointer := claudeRunTrustPointer(workspace)
		current := slices.Contains(workspaces, workspace)
		if !current && inherited[pointer] == nil {
			continue
		}
		var project map[string]json.RawMessage
		if json.Unmarshal(raw, &project) != nil {
			continue
		}
		if string(project["hasTrustDialogAccepted"]) == "true" {
			settings[pointer] = project["hasTrustDialogAccepted"]
		}
	}
	// Account-move approvals are inherited member by member, and only from a
	// reading in the observed form (docs/SECURITY.md § Claude conversation
	// owner and account-move approvals), so a conversation the real home may
	// move between accounts can move the same way in a shared-config run.
	if approvals := claudeadapter.ParseAccountMoveApprovals(source); approvals.Known {
		for _, move := range approvals.Moves() {
			if pointer, ok := claudeRunApprovalPointer(move); ok {
				settings[pointer] = json.RawMessage("true")
			}
		}
	}
	disabledServers := claudeRunDisabledServers(source, func(workspace string) bool { return slices.Contains(workspaces, workspace) })
	var servers map[string]json.RawMessage
	_ = json.Unmarshal(fields["mcpServers"], &servers)
	for name, server := range servers {
		if name != "" && !disabledServers[name] && server[0] == '{' {
			settings[claudeRunServerPrefix+claudeRunPointerEscape.Replace(name)] = server
		}
	}
	return settings
}

// claudeRunDisabledServers are the MCP servers that a workspace of source for which in
// holds turns off.
func claudeRunDisabledServers(source []byte, in func(workspace string) bool) map[string]bool {
	var fields, projects map[string]json.RawMessage
	_ = json.Unmarshal(source, &fields)
	_ = json.Unmarshal(fields["projects"], &projects)
	servers := make(map[string]bool)
	for workspace, raw := range projects {
		var project map[string]json.RawMessage
		if !in(workspace) || json.Unmarshal(raw, &project) != nil {
			continue
		}
		var disabled []string
		_ = json.Unmarshal(project["disabledMcpServers"], &disabled)
		for _, name := range disabled {
			servers[name] = true
		}
	}
	return servers
}

// The pending record retains the old and proposed digests until the atomic
// configuration write succeeds. An interrupted write can then be retried on
// either version without mistaking an inherited value for a local override.
type claudeRunInheritance map[string][]string

const claudeRunAbsent = "-"

// claudeRunDeletedHere reports whether digests, the record of a value the private
// configuration lacks, tell of a deletion made there: the value is missing after a
// completed inheritance, not in the middle of one.
func claudeRunDeletedHere(digests []string) bool {
	return len(digests) == 1 || len(digests) != 0 && !slices.Contains(digests, claudeRunAbsent)
}

func readClaudeRunInheritance(path string) (claudeRunInheritance, error) {
	doc, err := readClaudeRunConfig(path)
	if err != nil {
		return nil, err
	}
	var journal claudeRunInheritance
	if err := json.Unmarshal(doc, &journal); err != nil {
		return nil, err
	}
	for pointer, digests := range journal {
		if !isClaudeRunInheritancePointer(pointer) || len(digests) == 0 || len(digests) > 2 {
			return nil, l10n.Errorf("invalid inheritance record")
		}
		for _, digest := range digests {
			if digest == claudeRunAbsent {
				continue
			}
			decoded, err := hex.DecodeString(digest)
			if err != nil || len(decoded) != sha256.Size {
				return nil, l10n.Errorf("invalid inheritance digest")
			}
		}
	}
	return journal, nil
}

func isClaudeRunInheritancePointer(pointer string) bool {
	switch pointer {
	case "/theme", "/hasCompletedOnboarding", "/lastOnboardingVersion":
		return true
	}
	parts := strings.Split(pointer, "/")
	return strings.HasPrefix(pointer, "/") &&
		((len(parts) == 3 && parts[1] == "mcpServers" && parts[2] != "") ||
			(len(parts) == 3 && parts[1] == "approvedAccountMoves" && claudeadapter.IsAccountMoveKey(parts[2])) ||
			(len(parts) == 4 && parts[1] == "projects" &&
				strings.HasPrefix(parts[2], "~1") && parts[3] == "hasTrustDialogAccepted"))
}

func sameClaudeRunRecords(a, b claudeRunInheritance) bool {
	return maps.EqualFunc(a, b, slices.Equal[[]string])
}

// writeClaudeRunInheritance is a variable so tests can fail one of its writes.
var writeClaudeRunInheritance = func(path string, previous, next claudeRunInheritance) error {
	if sameClaudeRunRecords(previous, next) {
		return nil
	}
	doc, err := patch.EncodeJSON(next)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(path, doc, patch.CredentialFileMode)
}

func mergeClaudeRunSettings(local []byte, desired map[string]json.RawMessage, journal claudeRunInheritance) ([]byte, claudeRunInheritance, claudeRunInheritance, error) {
	editor, err := patch.ParseJSONPointerDocument(local)
	if err != nil {
		return nil, nil, nil, err
	}
	desired, journal, held := holdClaudeRunApprovals(local, desired, journal)
	pointerSet := make(map[string]struct{}, len(desired)+len(journal))
	for pointer := range desired {
		pointerSet[pointer] = struct{}{}
	}
	for pointer := range journal {
		pointerSet[pointer] = struct{}{}
	}
	pending := make(claudeRunInheritance)
	final := make(claudeRunInheritance)
	for _, pointer := range slices.Sorted(maps.Keys(pointerSet)) {
		previous := journal[pointer]
		original, exists, err := editor.Get(pointer)
		if err != nil {
			return nil, nil, nil, err
		}
		if exists {
			digest := claudeRunValueDigest(original)
			if !slices.Contains(previous, digest) {
				continue
			}
			pending[pointer] = []string{digest}
		}
		value, inherit := desired[pointer]
		if !exists && claudeRunDeletedHere(previous) {
			final[pointer] = []string{claudeRunAbsent}
			pending[pointer] = final[pointer]
			continue
		}
		if !inherit {
			if exists {
				if err := editor.Edit(pointer, nil); err != nil {
					return nil, nil, nil, err
				}
				pending[pointer] = append(pending[pointer], claudeRunAbsent)
			}
			continue
		}
		if !bytes.Equal(original, value) {
			if err := editor.Edit(pointer, value); err != nil {
				return nil, nil, nil, err
			}
			value, _, err = editor.Get(pointer)
			if err != nil {
				return nil, nil, nil, err
			}
		}
		digest := claudeRunValueDigest(value)
		final[pointer] = []string{digest}
		if !exists {
			pending[pointer] = []string{claudeRunAbsent}
		}
		if !slices.Contains(pending[pointer], digest) {
			pending[pointer] = append(pending[pointer], digest)
		}
	}
	maps.Copy(pending, held)
	maps.Copy(final, held)
	updated, err := editor.Bytes()
	return updated, pending, final, err
}

// holdClaudeRunApprovals leaves the account-move approvals of a private
// configuration alone when they are not in the observed form (a false member,
// an array): nothing is inherited into them, and their inheritance records are
// held back unchanged (held) so the merge neither adds nor removes a member.
// The launch goes on.
func holdClaudeRunApprovals(local []byte, desired map[string]json.RawMessage, journal claudeRunInheritance) (map[string]json.RawMessage, claudeRunInheritance, claudeRunInheritance) {
	if claudeadapter.ParseAccountMoveApprovals(local).Known {
		return desired, journal, nil
	}
	approval := func(pointer string) bool { return strings.HasPrefix(pointer, claudeRunApprovalPrefix) }
	kept := make(map[string]json.RawMessage, len(desired))
	for pointer, value := range desired {
		if !approval(pointer) {
			kept[pointer] = value
		}
	}
	rest, held := make(claudeRunInheritance, len(journal)), make(claudeRunInheritance)
	for pointer, digests := range journal {
		if approval(pointer) {
			held[pointer] = digests
		} else {
			rest[pointer] = digests
		}
	}
	return kept, rest, held
}

func claudeRunValueDigest(value json.RawMessage) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func claudeRunWorkspaces(ctx context.Context) []string {
	cwd, err := cwdAbs()
	if err != nil {
		return nil
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil
	}
	root := claudeRunWorkspaceRoot(cwd)
	if root == "" {
		return nil
	}
	paths := []string{norm.NFC.String(root)}
	if primary := claudeRunPrimaryWorktree(ctx, cwd, root); primary != "" {
		paths = append(paths, norm.NFC.String(primary))
	}
	return paths
}

// Claude treats a filesystem Git marker as the workspace boundary even when
// Git cannot open the checkout. Never fall back to a broader Git root.
func claudeRunWorkspaceRoot(cwd string) string {
	for dir := cwd; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(filepath.Join(dir, ".git"))
		switch {
		case err == nil && (info.IsDir() || info.Mode().IsRegular()):
			return dir
		case err == nil || !errors.Is(err, os.ErrNotExist):
			return ""
		case filepath.Dir(dir) == dir:
			return cwd
		}
	}
}

func claudeRunPrimaryWorktree(ctx context.Context, cwd, root string) string {
	if info, err := os.Lstat(filepath.Join(root, ".git")); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	common, gitDir, _, _, ok := gitRevParsePair(ctx, cwd, "--path-format=absolute", "--git-common-dir", "--absolute-git-dir")
	if !ok || !filepath.IsAbs(common) || !filepath.IsAbs(gitDir) ||
		!samePath(filepath.Dir(gitDir), filepath.Join(common, "worktrees")) {
		return ""
	}
	out, _, code := runner.Run(ctx, runner.Command(cwd, "git", "worktree", "list", "--porcelain", "-z"))
	first, _, _ := strings.Cut(out, "\x00")
	primary, found := strings.CutPrefix(first, "worktree ")
	if code != 0 || !found || !filepath.IsAbs(primary) || !dirExists(primary) ||
		!samePath(common, filepath.Join(primary, ".git")) {
		return ""
	}
	fields := strings.Split(out, "\x00\x00")
	for _, field := range fields[1:] {
		first, _, _ := strings.Cut(field, "\x00")
		worktree, ok := strings.CutPrefix(first, "worktree ")
		if ok && filepath.IsAbs(worktree) && samePath(worktree, root) {
			resolved, err := filepath.EvalSymlinks(primary)
			if err == nil {
				return resolved
			}
		}
	}
	return ""
}

// claudeRunDocWorkspaces lists the workspaces of doc's projects object.
func claudeRunDocWorkspaces(doc []byte) ([]string, error) {
	var fields struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(doc, &fields); err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(fields.Projects)), nil
}

// claudeRunCarry is what a relogin carries from the outgoing store into the new one,
// by pointer (docs/CLI.md § Claude shared-config relogin).
type claudeRunCarry struct {
	own       map[string]json.RawMessage // set in the outgoing store itself; copied
	inherited []string                   // still the inherited value; the shared source decides
	deleted   []string                   // inherited, then deleted there; stays deleted
	uncopied  []string                   // unreadable, or an approval, which is never carried
	lost      []string                   // recorded, while the document that held them is gone
}

// claudeRunCarryRecords is claudeRunCarrySettings for an outgoing store whose document is
// gone, with only its inheritance records left. A missing file is not a deletion of each
// setting, so the shared source decides them, except workspace trust and account-move
// approvals: one taken back there must not return.
func claudeRunCarryRecords(oldJournal claudeRunInheritance) claudeRunCarry {
	carry := claudeRunCarry{lost: slices.Sorted(maps.Keys(oldJournal))}
	for _, pointer := range carry.lost {
		consent := strings.HasPrefix(pointer, "/projects/") || strings.HasPrefix(pointer, claudeRunApprovalPrefix)
		if consent && claudeRunDeletedHere(oldJournal[pointer]) {
			carry.deleted = append(carry.deleted, pointer)
		} else {
			carry.inherited = append(carry.inherited, pointer)
		}
	}
	return carry
}

// claudeRunCarrySettings sorts the settings of the outgoing document by its
// inheritance records. A workspace need not exist or appear in the shared source. An
// error means the document itself cannot be read.
func claudeRunCarrySettings(oldDoc []byte, oldJournal claudeRunInheritance) (claudeRunCarry, error) {
	carry := claudeRunCarry{own: make(map[string]json.RawMessage)}
	editor, err := patch.ParseJSONPointerDocument(oldDoc)
	if err != nil {
		return carry, err
	}
	workspaces, err := claudeRunDocWorkspaces(oldDoc)
	if err != nil {
		return carry, err
	}
	var fields struct {
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(oldDoc, &fields); err != nil {
		return carry, err
	}
	pointers := []string{"/theme", "/hasCompletedOnboarding", "/lastOnboardingVersion"}
	var servers map[string]json.RawMessage
	serversUnreadable := len(fields.MCPServers) != 0 && json.Unmarshal(fields.MCPServers, &servers) != nil
	if serversUnreadable {
		carry.uncopied = append(carry.uncopied, claudeRunServerPrefix)
	}
	for name := range servers {
		pointers = append(pointers, claudeRunServerPrefix+claudeRunPointerEscape.Replace(name))
	}
	for _, workspace := range workspaces {
		pointers = append(pointers, "/projects/"+claudeRunPointerEscape.Replace(workspace)+"/disabledMcpServers", claudeRunTrustPointer(workspace))
	}
	pointers = slices.AppendSeq(pointers, maps.Keys(oldJournal))
	slices.Sort(pointers)
	for _, pointer := range slices.Compact(pointers) {
		digests := oldJournal[pointer]
		value, exists, err := editor.Get(pointer)
		switch {
		case err != nil:
			if !serversUnreadable || !strings.HasPrefix(pointer, claudeRunServerPrefix) {
				carry.uncopied = append(carry.uncopied, pointer)
			}
			if len(digests) != 0 {
				carry.deleted = append(carry.deleted, pointer)
			}
		case !exists:
			if claudeRunDeletedHere(digests) {
				carry.deleted = append(carry.deleted, pointer)
			}
		case slices.Contains(digests, claudeRunValueDigest(value)):
			carry.inherited = append(carry.inherited, pointer)
		case strings.HasPrefix(pointer, claudeRunApprovalPrefix):
			// The store changed an approval it inherited: neither its value nor the
			// shared one goes into the new store.
			carry.uncopied = append(carry.uncopied, pointer)
			carry.deleted = append(carry.deleted, pointer)
		default:
			carry.own[pointer] = value
		}
	}
	return carry, nil
}

// applyTo prepares doc, the new store's document, and journal, its inheritance
// records, for the merge of the shared settings. What the official login wrote there
// gives way: to the outgoing store's own value, and, unless a record already covers
// it, to the shared source's word on an inherited one. uncopied are the pointers doc
// has no place for, beside c.uncopied.
func (c claudeRunCarry) applyTo(doc []byte, journal claudeRunInheritance) (seeded []byte, records claudeRunInheritance, uncopied []string, err error) {
	editor, err := patch.ParseJSONPointerDocument(doc)
	if err != nil {
		return nil, nil, nil, err
	}
	records = make(claudeRunInheritance, len(journal)+len(c.deleted))
	maps.Copy(records, journal)
	for _, pointer := range c.inherited {
		value, exists, err := editor.Get(pointer)
		if err != nil || !exists || slices.Contains(journal[pointer], claudeRunValueDigest(value)) {
			continue
		}
		if err := editor.Edit(pointer, nil); err != nil {
			return nil, nil, nil, err
		}
	}
	for _, pointer := range c.deleted {
		if _, exists, err := editor.Get(pointer); err == nil && exists {
			if err := editor.Edit(pointer, nil); err != nil {
				return nil, nil, nil, err
			}
		}
		records[pointer] = []string{claudeRunAbsent}
	}
	for _, pointer := range slices.Sorted(maps.Keys(c.own)) {
		if err := editor.Edit(pointer, c.own[pointer]); err != nil {
			uncopied = append(uncopied, pointer)
		}
	}
	seeded, err = editor.Bytes()
	return seeded, records, uncopied, err
}
