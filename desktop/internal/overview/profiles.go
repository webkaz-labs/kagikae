package overview

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// The Profiles page lists kae's profiles from kae profile list --json and
// changes them only through kae profile set|unset|rm|default, each
// checked with --dry-run before the person applies it. docs/CLI.md
// § kae profile Semantics owns what a change does to bound directories.

// profileNamePattern is the CLI's profile, tool and account name rule.
var profileNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

// validProfileName is a name the page passes to the CLI as a positional: the
// CLI's rule, without a leading hyphen the CLI would read as a flag.
func validProfileName(name string) bool {
	return profileNamePattern.MatchString(name) && !strings.HasPrefix(name, "-")
}

// profileChoice is one profile as kae profile list reports it. The Project
// page's binding choice reads the same list.
type profileChoice struct {
	Name, Label string
	Accounts    map[string]string
	Default     bool
}

// profileList is one reading of kae profile list --json.
type profileList struct {
	Default    string
	Profiles   []profileChoice
	ObservedAt time.Time
}

// find returns the profile named name.
func (l *profileList) find(name string) (profileChoice, bool) {
	if l == nil {
		return profileChoice{}, false
	}
	for _, profile := range l.Profiles {
		if profile.Name == name {
			return profile, true
		}
	}
	return profileChoice{}, false
}

// decodeProfileList accepts a schema-1 report whose names follow the CLI's
// name rule and whose default flags agree with default_profile. A label with
// a control character is dropped rather than shown.
func decodeProfileList(raw []byte) (profileList, bool) {
	var wire struct {
		Version  int    `json:"schema_version"`
		Default  string `json:"default_profile"`
		Profiles []struct {
			Name     string            `json:"name"`
			Label    string            `json:"label"`
			Accounts map[string]string `json:"accounts"`
			Default  bool              `json:"default"`
		} `json:"profiles"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Version != 1 || wire.Profiles == nil ||
		wire.Default != "" && !validProfileName(wire.Default) {
		return profileList{}, false
	}
	list := profileList{Default: wire.Default, Profiles: make([]profileChoice, 0, len(wire.Profiles))}
	defaultFound := wire.Default == ""
	for _, item := range wire.Profiles {
		if !validProfileName(item.Name) || item.Default != (item.Name == wire.Default) ||
			slices.ContainsFunc(list.Profiles, func(p profileChoice) bool { return p.Name == item.Name }) {
			return profileList{}, false
		}
		defaultFound = defaultFound || item.Default
		accounts := make(map[string]string, len(item.Accounts))
		for tool, account := range item.Accounts {
			if !validProfileName(tool) || !validProfileName(account) {
				return profileList{}, false
			}
			accounts[tool] = account
		}
		label := item.Label
		if len(label) > 200 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			label = ""
		}
		list.Profiles = append(list.Profiles, profileChoice{Name: item.Name, Label: label, Accounts: accounts, Default: item.Default})
	}
	if !defaultFound {
		return profileList{}, false
	}
	sort.Slice(list.Profiles, func(i, j int) bool { return list.Profiles[i].Name < list.Profiles[j].Name })
	return list, true
}

// errProfilesUnsupported is a CLI too old to have kae profile list: it
// answers with its usage error.
var errProfilesUnsupported = errors.New("kae profile list is not supported")

// profiles reads kae profile list --json. It opens no secret store and takes
// no lock.
func (r *Reader) profiles(ctx context.Context) (profileList, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := r.read(ctx, r.dir, "profile", "list", "--json")
	if err != nil {
		if ctx.Err() == nil && result.ExitCode == 64 {
			return profileList{}, errProfilesUnsupported
		}
		return profileList{}, errRead
	}
	list, ok := decodeProfileList(result.Stdout)
	if !ok {
		return profileList{}, errRead
	}
	return list, nil
}

// profilesReading is the app's latest profile list and the read in flight.
type profilesReading struct {
	list   *profileList
	failed bool
	// unsupported: the CLI is too old to list profiles.
	unsupported bool
	cancel      context.CancelFunc
	// stale asks the visible Profiles page to read again.
	stale bool
}

// ensureProfilesRead reads the profile list while a page that shows it is
// visible and the list is missing or marked stale. The Profiles page and the
// Project page's binding form read the same list.
func (a *App) ensureProfilesRead(c *ui.Context) {
	read := &a.profilesReading
	if a.managementReadVisible(c) && read.cancel == nil && !a.profileBusy() && (read.stale || read.list == nil && !read.failed) {
		a.readProfiles()
	}
}

// readProfiles starts a read of the profile list unless one is running.
func (a *App) readProfiles() {
	read := &a.profilesReading
	if read.cancel != nil || !a.canReadManagement() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	read.cancel, read.stale = cancel, false
	reader, publish, clock := a.Reader, a.Publish, a.Now
	go func() {
		list, err := reader.profiles(ctx)
		observedAt := clock()
		publish(func() {
			if read.cancel == nil || ctx.Err() != nil {
				return
			}
			cancel()
			read.cancel = nil
			if err != nil {
				read.failed, read.unsupported = true, errors.Is(err, errProfilesUnsupported)
				return
			}
			list.ObservedAt = observedAt
			read.list, read.failed, read.unsupported = &list, false, false
			a.reconcileProfileEditor()
			// A binding plan was checked against the list read before.
			a.invalidatePinCreatePlan()
		})
	}()
}

// cancelProfilesRead drops a read in flight; its result is discarded.
func (a *App) cancelProfilesRead() {
	if cancel := a.profilesReading.cancel; cancel != nil {
		cancel()
		a.profilesReading.cancel = nil
	}
}

// profileEditor is the form that creates a profile or changes one's accounts.
type profileEditor struct {
	create bool
	name   string
	// choice maps a tool to the chosen account, "" for none.
	choice, original map[string]string
}

func (a *App) openProfileEditor(profile *profileChoice) {
	if a.profileBusy() {
		return
	}
	editor := &profileEditor{create: profile == nil, choice: map[string]string{}, original: map[string]string{}}
	if profile != nil {
		editor.name = profile.Name
		for tool, account := range profile.Accounts {
			editor.choice[tool], editor.original[tool] = account, account
		}
	}
	a.profileEdit, a.profileOperation = editor, nil
	a.managementFocusTarget = profileEditorFocus
}

func (a *App) closeProfileEditor() {
	if a.profileBusy() {
		return
	}
	edit := a.profileEdit
	a.profileEdit, a.profileOperation = nil, nil
	a.managementFocusTarget = profileNewFocus
	if edit != nil && !edit.create {
		a.managementFocusTarget = profileEditFocus(edit.name)
	}
}

// reconcileProfileEditor closes an edit of a profile the new reading lacks.
// A creation that stopped partway made the profile, so its form becomes a
// change of what the reading shows.
func (a *App) reconcileProfileEditor() {
	edit := a.profileEdit
	if edit == nil || a.profileBusy() {
		return
	}
	found, ok := a.profilesReading.list.find(edit.name)
	if edit.create {
		if op := a.profileOperation; ok && op != nil && op.create && op.name == edit.name &&
			(op.state == profileApplyStopped || op.state == profileApplyUnknown) {
			edit.create, edit.original = false, maps.Clone(found.Accounts)
		}
		return
	}
	if !ok {
		a.profileEdit = nil
		a.managementFocusTarget = profileNewFocus
	}
}

// profileEditorTools are the tools the form offers: those of the loaded
// accounts in their order, then any other tool the profile maps.
func (a *App) profileEditorTools(edit *profileEditor) []string {
	var tools []string
	for _, row := range a.Accounts {
		if !slices.Contains(tools, row.Tool) {
			tools = append(tools, row.Tool)
		}
	}
	extra := []string{}
	for tool := range edit.original {
		if !slices.Contains(tools, tool) && !hiddenTools[tool] {
			extra = append(extra, tool)
		}
	}
	sort.Strings(extra)
	return append(tools, extra...)
}

// profileAccountOptions are the accounts the form offers for tool: the loaded
// accounts, and the one the profile maps when it is not among them.
func (a *App) profileAccountOptions(edit *profileEditor, tool string) []string {
	var accounts []string
	for _, row := range a.Accounts {
		if row.Tool == tool && validProfileName(row.Name) && !slices.Contains(accounts, row.Name) {
			accounts = append(accounts, row.Name)
		}
	}
	if current := edit.original[tool]; current != "" && !slices.Contains(accounts, current) {
		accounts = append(accounts, current)
	}
	return accounts
}

// profileEditProblem is the message key of why the form cannot be checked,
// or "" when it can.
func (a *App) profileEditProblem(edit *profileEditor) string {
	if edit.create {
		switch {
		case edit.name == "":
			return "profileNameNeeded"
		case !validProfileName(edit.name):
			return "profileNameInvalid"
		}
		if _, exists := a.profilesReading.list.find(edit.name); exists {
			return "profileNameUsed"
		}
	}
	chosen := 0
	for _, account := range edit.choice {
		if account != "" {
			chosen++
		}
	}
	switch {
	case chosen == 0 && edit.create:
		return "profileAccountNeeded"
	case chosen == 0:
		return "profileKeepOne"
	case len(profileChanges(edit)) == 0:
		return "profileNoChange"
	}
	return ""
}

// profileChange is one tool's account before and after a change; "" is none.
type profileChange struct{ tool, from, to string }

func profileChanges(edit *profileEditor) []profileChange {
	tools := map[string]bool{}
	for tool := range edit.choice {
		tools[tool] = true
	}
	for tool := range edit.original {
		tools[tool] = true
	}
	var changes []profileChange
	for tool := range tools {
		if edit.choice[tool] != edit.original[tool] {
			changes = append(changes, profileChange{tool: tool, from: edit.original[tool], to: edit.choice[tool]})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].tool < changes[j].tool })
	return changes
}

// The kinds of profile operation.
const (
	profileEditKind    = "edit"
	profileRemoveKind  = "rm"
	profileDefaultKind = "default"
	profileClearKind   = "clear"
)

// The states of a profile operation.
const (
	profileChecking     = "checking"
	profileReview       = "review"
	profileCheckFailed  = "checkFailed"
	profileApplying     = "applying"
	profileApplied      = "applied"
	profileApplyStopped = "stopped"
	profileApplyUnknown = "unknown"
)

// profileOperation is one change to a profile: the CLI steps that make it,
// what checking them found, and how far Apply got.
type profileOperation struct {
	kind, name string
	// create: the form created the profile rather than changed it.
	create  bool
	changes []profileChange
	steps   [][]string
	state   string
	// reason is the message key of a refusal.
	reason   string
	findings profileFindings
	// changed: Apply found the change no longer does what was reviewed and
	// returned to the review with the new findings.
	changed bool
	applied int
}

// profileBound is one bound directory that records the profile, with the
// mode it was bound in.
type profileBound struct{ dir, mode string }

// pinAgain is the kae pin that re-binds the directory to profile in its mode;
// without the flag kae pin would bind it shared.
func (b profileBound) pinAgain(profile string) string {
	flag := map[string]string{"isolated": " -i", "tree": " -t"}[b.mode]
	return "kae pin" + flag + " " + profile
}

// profileFindings is what checking a change found: the profile and the
// default in a fresh reading of the list, and what the steps' dry runs report.
// Apply checks again and compares.
type profileFindings struct {
	exists         bool
	accounts       map[string]string
	defaultProfile string
	// bound are the bound directories the CLI found recording the profile.
	bound           []profileBound
	boundIncomplete bool
	clearsDefault   bool
	// removesProfile: a step deletes the profile (rm, or unset of its last
	// account), and companions are the companion settings deleted with it.
	removesProfile bool
	companions     []string
}

func (f profileFindings) equal(g profileFindings) bool { return reflect.DeepEqual(f, g) }

func (a *App) profileBusy() bool {
	op := a.profileOperation
	return op != nil && (op.state == profileChecking || op.state == profileApplying)
}

// profileReviewOpen reports a change waiting for Apply or Cancel; the list's
// actions wait for it.
func (a *App) profileReviewOpen() bool {
	return a.profileOperation != nil && a.profileOperation.state == profileReview
}

func (a *App) profileApplyRunning() bool {
	return a.profileOperation != nil && a.profileOperation.state == profileApplying
}

// profileEditsAvailable reports whether this app can run profile changes.
func (a *App) profileEditsAvailable() bool {
	return a.live && a.Switcher != nil && a.Reader != nil && a.profilesReading.list != nil
}

// checkProfileEdit checks the form's change with --dry-run. Sets come before
// unsets, so a failure partway never empties the profile.
func (a *App) checkProfileEdit() {
	edit := a.profileEdit
	if edit == nil || a.profileEditProblem(edit) != "" {
		return
	}
	op := &profileOperation{kind: profileEditKind, name: edit.name, create: edit.create, changes: profileChanges(edit)}
	for _, change := range op.changes {
		if change.to != "" {
			op.steps = append(op.steps, []string{"profile", "set", edit.name, change.tool, change.to})
		}
	}
	for _, change := range op.changes {
		if change.to == "" {
			op.steps = append(op.steps, []string{"profile", "unset", edit.name, change.tool})
		}
	}
	a.checkProfileOperation(op)
}

// requestProfileRemove checks removing profile; the default needs --force.
func (a *App) requestProfileRemove(profile profileChoice) {
	args := []string{"profile", "rm", profile.Name}
	if profile.Default {
		args = append(args, "--force")
	}
	a.profileEdit = nil
	a.checkProfileOperation(&profileOperation{kind: profileRemoveKind, name: profile.Name, steps: [][]string{args}})
}

// requestProfileDefault checks making profile the default, or clearing the
// default when it already is.
func (a *App) requestProfileDefault(profile profileChoice) {
	op := &profileOperation{kind: profileDefaultKind, name: profile.Name, steps: [][]string{{"profile", "default", profile.Name}}}
	if profile.Default {
		op.kind, op.steps = profileClearKind, [][]string{{"profile", "default", "--clear"}}
	}
	a.profileEdit = nil
	a.checkProfileOperation(op)
}

func (a *App) checkProfileOperation(op *profileOperation) {
	if !a.profileEditsAvailable() || a.profileBusy() || a.mutationRunning() || len(op.steps) == 0 {
		return
	}
	op.state = profileChecking
	a.profileOperation = op
	a.managementFocusTarget = profileReviewFocus
	reader, switcher, publish := a.Reader, a.Switcher, a.Publish
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		findings, reason := gatherProfileFindings(ctx, reader, switcher, op)
		publish(func() {
			if a.profileOperation != op || op.state != profileChecking {
				return
			}
			if reason != "" {
				op.state, op.reason = profileCheckFailed, reason
				return
			}
			op.findings, op.state = findings, profileReview
		})
	}()
}

// gatherProfileFindings reads the list and dry-runs op's steps. reason is the
// message key of why the change cannot be applied as it stands, or "".
func gatherProfileFindings(ctx context.Context, reader *Reader, switcher *Switcher, op *profileOperation) (profileFindings, string) {
	list, err := reader.profiles(ctx)
	if err != nil {
		return profileFindings{}, "profileResultUnknown"
	}
	profile, exists := list.find(op.name)
	findings := profileFindings{exists: exists, accounts: profile.Accounts, defaultProfile: list.Default}
	if reason := op.mismatch(findings); reason != "" {
		return profileFindings{}, reason
	}
	for _, step := range op.steps {
		reply, exit, ok := runProfileStep(ctx, switcher, step, true)
		if !ok {
			return profileFindings{}, profileRefusalReason(exit)
		}
		for _, dir := range reply.Bound {
			bound := profileBound{dir: dir.Directory, mode: dir.Mode}
			if !slices.Contains(findings.bound, bound) {
				findings.bound = append(findings.bound, bound)
			}
		}
		findings.boundIncomplete = findings.boundIncomplete || reply.BoundIncomplete
		findings.clearsDefault = findings.clearsDefault || reply.ClearedDefault
		findings.removesProfile = findings.removesProfile || reply.RemovedProfile
		for _, companion := range reply.Companions {
			if !slices.Contains(findings.companions, companion) {
				findings.companions = append(findings.companions, companion)
			}
		}
	}
	slices.SortFunc(findings.bound, func(a, b profileBound) int { return strings.Compare(a.dir, b.dir) })
	sort.Strings(findings.companions)
	return findings, ""
}

// mismatch is the message key of how the list contradicts what op was built
// from, or "": a creation of a profile that exists, a change or removal of one
// that does not, a change whose accounts moved, or a clear of a default that
// is no longer this profile.
func (op *profileOperation) mismatch(f profileFindings) string {
	switch {
	case op.kind == profileEditKind && op.create && f.exists:
		return "profileNameUsed"
	case op.kind != profileClearKind && !op.create && !f.exists:
		return "profileRefusedMissing"
	case op.kind == profileClearKind && f.defaultProfile != op.name:
		return "profileListChanged"
	}
	for _, change := range op.changes {
		if !op.create && f.accounts[change.tool] != change.from {
			return "profileListChanged"
		}
	}
	return ""
}

// applyProfileOperation checks the reviewed change again, like switch Apply:
// when the list or a dry run no longer says what the review showed, it
// applies nothing and returns to the review with what it found. Otherwise it
// runs the steps without --dry-run, stopping at the first that does not
// succeed, then rereads the list.
func (a *App) applyProfileOperation() {
	op := a.profileOperation
	if op == nil || op.state != profileReview || a.mutationRunning() || !a.profileEditsAvailable() {
		return
	}
	op.state = profileApplying
	a.cancelProfilesRead()
	reader, switcher, publish := a.Reader, a.Switcher, a.Publish
	steps := slices.Clone(op.steps)
	go func() {
		checkCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		findings, reason := gatherProfileFindings(checkCtx, reader, switcher, op)
		cancel()
		if reason != "" || !findings.equal(op.findings) {
			publish(func() {
				if a.profileOperation != op {
					return
				}
				if reason != "" {
					op.state, op.reason = profileCheckFailed, reason
				} else {
					op.state, op.findings, op.changed = profileReview, findings, true
				}
				a.managementFocusTarget = profileReviewFocus
			})
			return
		}
		applied, state, reason := 0, profileApplied, ""
		for _, step := range steps {
			// Like switch Apply, the write runs without a deadline: a profile
			// edit only rewrites the config, and the CLI refuses at once (exit 4)
			// rather than waiting when another kae holds the config lock, so
			// a deadline would only cut a write off with its result unknown.
			_, exit, ok := runProfileStep(context.Background(), switcher, step, false)
			if !ok {
				state, reason = profileApplyStopped, profileRefusalReason(exit)
				if exit < 0 {
					state = profileApplyUnknown
				}
				break
			}
			applied++
		}
		publish(func() {
			if a.profileOperation != op {
				return
			}
			op.state, op.reason, op.applied = state, reason, applied
			if state == profileApplied {
				a.profileEdit = nil
			}
			a.managementFocusTarget = profileReviewFocus
			a.readProfiles()
		})
	}()
}

// dismissProfileOperation closes a review or an outcome.
func (a *App) dismissProfileOperation() {
	op := a.profileOperation
	if op == nil || a.profileBusy() {
		return
	}
	a.profileOperation = nil
	switch {
	case a.profileEdit != nil:
		a.managementFocusTarget = profileEditorFocus
	case op.kind == profileRemoveKind:
		a.managementFocusTarget = profileNewFocus
	default:
		a.managementFocusTarget = profileEditFocus(op.name)
	}
}

// profileStepReply is the part of a profile_report the page reads.
type profileStepReply struct {
	Version        int    `json:"schema_version"`
	OK             bool   `json:"ok"`
	DryRun         bool   `json:"dry_run"`
	Action         string `json:"action"`
	Profile        string `json:"profile"`
	DefaultProfile string `json:"default_profile"`
	ClearedDefault bool   `json:"cleared_default"`
	Bound          []struct {
		Directory string `json:"directory"`
		Mode      string `json:"mode"`
	} `json:"bound_directories"`
	BoundIncomplete bool     `json:"bound_directories_incomplete"`
	RemovedProfile  bool     `json:"removed_profile"`
	Companions      []string `json:"removed_companions"`
}

// runProfileStep runs one kae profile command with --json. exit is the CLI's
// exit code, or -1 when no exit was observed. A report that does not match
// the step is not a success.
func runProfileStep(ctx context.Context, switcher *Switcher, step []string, dryRun bool) (profileStepReply, int, bool) {
	args := slices.Clone(step)
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	result, err := switcher.run(ctx, runner.ReadRequest{Binary: switcher.binary, Dir: filepath.Dir(switcher.binary), Args: args})
	if err != nil || ctx.Err() != nil {
		return profileStepReply{}, -1, false
	}
	if result.ExitCode != 0 {
		return profileStepReply{}, result.ExitCode, false
	}
	var reply profileStepReply
	if json.Unmarshal(result.Stdout, &reply) != nil || reply.Version != 1 || !reply.OK || reply.DryRun != dryRun ||
		len(step) < 3 || reply.Action != step[1] {
		return profileStepReply{}, -1, false
	}
	switch {
	case step[1] == "default" && step[2] == "--clear":
		if reply.DefaultProfile != "" {
			return profileStepReply{}, -1, false
		}
	case step[1] == "default":
		if reply.DefaultProfile != step[2] {
			return profileStepReply{}, -1, false
		}
	case reply.Profile != step[2]:
		return profileStepReply{}, -1, false
	}
	for _, dir := range reply.Bound {
		if !absolutePath(dir.Directory) || !slices.Contains([]string{"", "shared", "isolated", "tree"}, dir.Mode) {
			return profileStepReply{}, -1, false
		}
	}
	for _, companion := range reply.Companions {
		if !validProfileName(companion) {
			return profileStepReply{}, -1, false
		}
	}
	return reply, 0, true
}

// profileRefusalReason is the message key for a step that did not succeed.
func profileRefusalReason(exit int) string {
	switch exit {
	case 4:
		return "profileRefusedBusy"
	case 7:
		return "profileRefusedMissing"
	case 10:
		return "profileRefusedUnsafe"
	case -1:
		return "profileResultUnknown"
	}
	return "profileRefused"
}

// Focus keys of the Profiles page.
const (
	profileNewFocus    = "profile-new"
	profileEditorFocus = "profile-editor-name"
	profileReviewFocus = "profile-review"
)

func profileEditFocus(name string) string { return "profile-edit:" + name }
