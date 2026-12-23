package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/picker"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const resumeSynopsis = "resume codex [<account>] [--json]"

// resumeReport is `kae resume codex --json`.
type resumeReport struct {
	SchemaVersion int    `json:"schema_version"`
	OK            bool   `json:"ok"`
	Tool          string `json:"tool"`
	// Account is the one a choice would go on with, or null for a login that is none
	// of the registered accounts.
	Account       *string                               `json:"account"`
	Folder        string                                `json:"folder"`
	Conversations reportschema.List[resumeConversation] `json:"conversations"`
}

type resumeConversation struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Folder          string    `json:"folder"`
	InCurrentFolder bool      `json:"in_current_folder"`
	UpdatedAt       time.Time `json:"updated_at"`
	// StartedAccount is null when the conversation has no creator or one that is none
	// of the registered accounts.
	StartedAccount *string `json:"started_account"`

	path string
}

// cmdResume lists the conversations of a tool and goes on with the one the user picks
// (docs/CLI.md § kae resume Semantics).
func cmdResume(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positional := splitArgs(args)
	opts, ok := parseCommon("resume", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positional) == 0 || len(positional) > 2 {
		return usageLine(resumeSynopsis)
	}
	tool, err := resolveToolArg(positional[0])
	if err == nil {
		err = validateTool(tool)
	}
	switch {
	case err != nil:
		return finish(opts, err)
	case tool == constants.ToolClaude:
		return finish(opts, errf(constants.ExitUsage, "kae resume does not list Claude conversations yet. Choose one in Claude with: claude --resume"))
	case tool != constants.ToolCodex:
		return finish(opts, errf(constants.ExitUsage, "kae resume supports codex only"))
	}
	name := ""
	if len(positional) == 2 {
		name = positional[1]
		if err := validateToolAccount(tool, name); err != nil {
			return finish(opts, err)
		}
	}
	return newApp(opts.ConfigPath).resumeCodex(ctx, opts, name)
}

// resumeCodex goes on with a conversation under name, or with "" under the account that
// a Codex started in this shell has.
func (app *App) resumeCodex(ctx context.Context, opts commonOpts, name string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	if name != "" {
		registered, err := app.readAccountMetadata(ctx, constants.ToolCodex, name)
		if err != nil || registered.Tool != constants.ToolCodex || registered.Name != name {
			return finish(opts, app.errAccountRecord(constants.ToolCodex, name, err))
		}
	}
	if opts.Format != formatJSON {
		tty, ok := app.terminal()
		if !ok {
			return finish(opts, errf(constants.ExitUsage, "kae resume codex needs a terminal to choose a conversation in. To print the list instead, run: kae resume codex --json"))
		}
		tty.Close()
		if err := app.checkCodexResumeHome(name); err != nil {
			return finish(opts, err)
		}
	}
	found, err := app.listCodexConversations(ctx)
	if err != nil {
		return finish(opts, err)
	}
	report := app.codexResumeReport(ctx, found, name)
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if len(report.Conversations) == 0 {
		reportf("There are no Codex conversations yet.")
		return constants.ExitOK
	}
	choice, code := app.chooseConversation(ctx, opts, report, name)
	if code != constants.ExitOK {
		return code
	}
	at := slices.IndexFunc(report.Conversations, func(c resumeConversation) bool { return c.ID == choice.Value })
	if at < 0 || !codex.ConversationExists(report.Conversations[at].path) {
		return finish(opts, errf(constants.ExitNotFound, "that conversation is no longer there; it may have been archived or deleted. Run kae resume codex again to see the current list"))
	}
	code = app.continueCodexConversation(ctx, opts, name, report.Conversations[at], choice.Alternate)
	if code != constants.ExitOK && app.codexConversationOpen(choice.Value) {
		warnf("Another Codex has this conversation open. Close it there, then run kae resume codex again.")
	}
	return code
}

// checkCodexResumeHome refuses a choice that the Codex to start could not open, before
// the user makes it: one whose home does not have the shared conversations.
func (app *App) checkCodexResumeHome(name string) error {
	if name != "" {
		if app.codexConversationsApart() {
			return errf(constants.ExitUnsupported, "the codex accounts keep their conversations apart, so codex/%s cannot open one of this list. For the current account, run: kae resume codex. For those of codex/%s, run: kae run codex %s -- codex resume", name, name, name)
		}
		return nil
	}
	if err := app.refuseInsideLoginCopy(constants.ToolCodex); err != nil {
		return err
	}
	shared, err := app.codexSharedSourceHome()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if home := app.shellCodexHome(); !samePath(filepath.Join(home, codex.HistoryItem), filepath.Join(shared, codex.HistoryItem)) && !samePath(home, shared) {
		return errf(constants.ExitUnsupported, "Codex in this shell keeps its conversations in %s, apart from this list. For those, run: codex resume. To open one of this list, name an account: kae resume codex <account>", app.displayPath(home))
	}
	return nil
}

// shellCodexHome is the home of a Codex that the user starts in this shell.
func (app *App) shellCodexHome() string {
	getenv := app.Env.Getenv
	if app.shellEnv != nil {
		getenv = app.shellEnv.Getenv
	}
	if home := getenv(isolationEnvVar(constants.ToolCodex)); home != "" {
		return home
	}
	return filepath.Join(app.Env.Home, ".codex")
}

// shellCodexLogin is the login of that Codex, or nil when kae cannot read one.
func (app *App) shellCodexLogin(ctx context.Context) []byte {
	env := app.Env
	if app.shellEnv != nil {
		env = *app.shellEnv
	}
	specs, err := codex.Codex{}.Artifacts(ctx, env)
	if err != nil {
		return nil
	}
	values, present, err := readLiveValues(ctx, app.Env.Keychain(), specs)
	if err != nil || !present {
		return nil
	}
	for i, value := range values {
		if value.Present && !specs[i].IdentityOnly {
			return value.Data
		}
	}
	return nil
}

// listCodexConversations is the conversations in the shared history.
func (app *App) listCodexConversations(ctx context.Context) ([]codex.Conversation, error) {
	binary, err := app.resolveCodexIndexer(ctx, []string{constants.ToolCodex})
	if err != nil {
		return nil, err
	}
	shared, err := app.codexSharedSourceHome()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	databases, err := app.codexSharedDatabases(ctx, shared)
	if err != nil {
		return nil, err
	}
	if app.unsafeCodexConversations() == "" {
		// The list is that of the shared history also where the accounts keep theirs apart.
		app = app.withCodexConversations(false)
	}
	if existing, err := filepath.Glob(filepath.Join(databases, codex.DatabasePattern)); err != nil {
		return nil, err
	} else if len(existing) == 0 {
		// Codex would make a database, and only a Codex of the user is to do that.
		root, err := openCodexRoot(shared)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if _, err := root.Stat(codex.HistoryItem); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if threads, _, err := codexConversationFiles(root, []string{codex.HistoryItem}); err != nil || len(threads) == 0 {
			return nil, err
		}
		return nil, errf(constants.ExitError, "Codex has not made its list of conversations yet. Start codex resume once, then retry")
	}
	if !app.codexConversationsApart() {
		warnMessages(app.indexCodexConversations(ctx, databases, []string{binary}))
	}
	defer app.waitForLocks()()
	left := app.lockWait.tools
	var index codexIndex
	if _, err := app.retryBusy(ctx, &left, func() (err error) {
		index, err = app.openCodexIndex()
		return err
	}); err != nil {
		return nil, err
	}
	defer index.close()
	ctx, cancel := context.WithTimeout(ctx, codexIndexTimeout)
	defer cancel()
	indexer, sharedRoot, err := app.prepareCodexIndexer(ctx, index, []string{binary})
	if err != nil {
		return nil, err
	}
	defer sharedRoot.Close()
	found, err := indexer.Conversations(ctx, databases)
	if err != nil {
		return nil, errf(constants.ExitError, "kae could not get the list of conversations from Codex. To choose one in Codex, run: codex resume")
	}
	return found, nil
}

// codexLogins is whose the saved logins are.
func (app *App) codexLogins(ctx context.Context) map[string]codex.LoginIdentity {
	captured, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		warnf("kae could not read the registered accounts, so the list does not say who started a conversation: %v", err)
		return nil
	}
	captured = slices.DeleteFunc(captured, func(acc account.Account) bool { return acc.Tool != constants.ToolCodex })
	logins, read := map[string]codex.LoginIdentity{}, map[string]bool{}
	for name, payload := range app.capturedPayloads(ctx, captured, constants.ToolCodex) {
		read[name] = true
		if login, ok := codex.ReadLoginIdentity(payload); ok {
			logins[name] = login
		}
	}
	for _, acc := range captured {
		if !read[acc.Name] {
			warnf("kae could not read the saved login of codex/%s, so its conversations show no account.", acc.Name)
		}
	}
	return logins
}

// codexResumeReport is found with what the list says of each conversation.
func (app *App) codexResumeReport(ctx context.Context, found []codex.Conversation, name string) resumeReport {
	logins := app.codexLogins(ctx)
	active := ""
	if st, err := app.loadState(); err == nil {
		active = st.Active[constants.ToolCodex]
	}
	// Two names can have one login. The active one says more then.
	named := func(is func(codex.LoginIdentity) bool) *string {
		var names []string
		for name, login := range logins {
			if is(login) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return nil
		}
		slices.Sort(names)
		if slices.Contains(names, active) {
			return &active
		}
		return &names[0]
	}
	var current *string
	if name != "" {
		current = &name
	} else if login, ok := codex.ReadLoginIdentity(app.shellCodexLogin(ctx)); ok {
		current = named(func(other codex.LoginIdentity) bool { return other == login })
	} else if active != "" {
		current = &active
	}
	cwd := callerDir()
	here := map[string]bool{}
	report := resumeReport{
		SchemaVersion: constants.SchemaVersion, OK: true, Tool: constants.ToolCodex, Account: current,
		Folder: plainText(cwd), Conversations: make([]resumeConversation, len(found)),
	}
	creators := readConversationCreators(found)
	for i, conversation := range found {
		if _, known := here[conversation.Folder]; !known {
			here[conversation.Folder] = conversation.Folder != "" && samePath(conversation.Folder, cwd)
		}
		title := plainText(conversation.Name)
		if title == "" {
			title = plainText(conversation.Preview)
		}
		report.Conversations[i] = resumeConversation{
			ID: conversation.ID, Name: title, Folder: plainText(conversation.Folder), InCurrentFolder: here[conversation.Folder],
			UpdatedAt: conversation.Updated.UTC(), StartedAccount: named(creators[i].StartedBy), path: conversation.Path,
		}
	}
	return report
}

// readConversationCreators reads the start of each file, several at a time. A file that
// kae cannot read or that is of another conversation has no creator.
func readConversationCreators(found []codex.Conversation) []codex.ConversationCreator {
	creators := make([]codex.ConversationCreator, len(found))
	next := make(chan int)
	var readers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(found)) {
		readers.Go(func() {
			for i := range next {
				creators[i], _ = codex.ReadConversationCreator(found[i].Path, found[i].ID)
			}
		})
	}
	for i := range found {
		next <- i
	}
	close(next)
	readers.Wait()
	return creators
}

// plainTextLimit is how many characters of a text the list has.
const plainTextLimit = 300

// plainText is text on one line and without a character that a terminal acts on or that
// is not seen, because anything can be in the name of a conversation.
func plainText(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > plainTextLimit {
		text = string(runes[:plainTextLimit])
	}
	return text
}

// chooseConversation puts the list to the user.
func (app *App) chooseConversation(ctx context.Context, opts commonOpts, report resumeReport, name string) (picker.Choice, int) {
	tty, ok := app.terminal()
	if !ok {
		return picker.Choice{}, finish(opts, errf(constants.ExitUsage, "kae resume codex needs a terminal to choose a conversation in. To print the list instead, run: kae resume codex --json"))
	}
	defer tty.Close()
	table, options := app.conversationTable(report, name), picker.Options{NoColor: noColorRequested(opts.NoColor)}
	choose := app.pickTable
	if choose == nil {
		choose = func(ctx context.Context, table picker.Table, options picker.Options) (picker.Choice, bool, error) {
			return picker.RunTable(ctx, tty.TTY, tty.TTY, table, options)
		}
	}
	choice, cancelled, err := choose(ctx, table, options)
	switch {
	case err != nil:
		return choice, finish(opts, errf(constants.ExitError, "%v", l10n.Of(err)))
	case cancelled:
		return choice, constants.ExitCancelled
	}
	return choice, constants.ExitOK
}

// conversationTable is the list of the current folder and that of every folder.
func (app *App) conversationTable(report resumeReport, name string) picker.Table {
	unknown := l10n.Sprintf("unknown")
	account := unknown
	if report.Account != nil {
		account = *report.Account
	}
	enter, with := l10n.Sprintf("Enter resume with the current account"), l10n.Sprintf("current account: %s", account)
	if name != "" {
		enter, with = l10n.Sprintf("Enter resume with %s", name), l10n.Sprintf("account to resume with: %s", name)
	}
	title := func(place string) string {
		return strings.Join([]string{l10n.Sprintf("Codex conversations"), place, with}, usagelimit.Separator)
	}
	keys := func(tab string) []string {
		// The arrows are the names of the keys (docs/L10N-JA.md).
		return []string{"↑↓ " + l10n.Sprintf("select"), enter, l10n.Sprintf("Ctrl-F continue in a copy"), "Tab " + tab, l10n.Sprintf("Esc close")}
	}
	updated := picker.Column{Title: l10n.Sprintf("Updated"), Drop: 3}
	started := picker.Column{Title: l10n.Sprintf("Started by"), Gap: 3, Drop: 2}
	folder := picker.Column{Title: l10n.Sprintf("Folder"), FromLeft: true, Drop: 1}
	conversation := picker.Column{Title: l10n.Sprintf("Conversation")}
	here := picker.List{
		Title: title(app.displayPath(report.Folder)), Columns: []picker.Column{updated, started, conversation},
		Empty:   l10n.Sprintf("No conversations in this folder. Tab shows those of all folders."),
		NoMatch: l10n.Sprintf("No conversation matches."), Keys: keys(l10n.Sprintf("all folders")),
	}
	all := picker.List{
		Title: title(l10n.Sprintf("all folders")), Columns: []picker.Column{updated, started, folder, conversation},
		NoMatch: here.NoMatch, Keys: keys(l10n.Sprintf("this folder")),
	}
	now := app.Now()
	for _, c := range report.Conversations {
		text, by, place := c.Name, unknown, app.displayPath(c.Folder)
		if text == "" {
			text = l10n.Sprintf("(no name)")
		}
		if c.StartedAccount != nil {
			by = *c.StartedAccount
		}
		item := picker.Item{Value: c.ID, Parent: -1, Filter: text + " " + place + " " + c.Folder}
		when := conversationTime(c.UpdatedAt, now)
		if c.InCurrentFolder {
			item.Cells = []string{when, by, text}
			here.Items = append(here.Items, item)
		}
		item.Cells = []string{when, by, place, text}
		all.Items = append(all.Items, item)
	}
	return picker.Table{Prompt: l10n.Sprintf("Search: "), Lists: []picker.List{here, all}}
}

// conversationTime is when at was, seen from now, in the zone of now.
func conversationTime(at, now time.Time) string {
	at = at.In(now.Location())
	day := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	}
	ago := now.Sub(at)
	switch {
	case ago < time.Minute && ago > -time.Minute:
		return l10n.Sprintf("just now")
	case ago >= 0 && ago < time.Hour:
		return l10n.Sprintf("%dm ago", int(ago/time.Minute))
	case ago >= 0 && day(at).Equal(day(now)):
		return l10n.Sprintf("%dh ago", int(ago/time.Hour))
	case day(at).Equal(day(now).AddDate(0, 0, -1)):
		return l10n.Sprintf("yesterday %s", at.Format("15:04"))
	case at.Year() == now.Year():
		return at.Format("01/02")
	}
	return at.Format("2006/01/02")
}

// continueCodexConversation starts Codex on the conversation, or on a copy of it.
func (app *App) continueCodexConversation(ctx context.Context, opts commonOpts, name string, conversation resumeConversation, inCopy bool) int {
	child := []string{constants.ToolCodex, codexResumeCommand, conversation.ID}
	if inCopy {
		child[1] = codexForkCommand
	}
	if name != "" {
		// The launch of kae run --resume, which decides itself on a copy.
		if !inCopy {
			opts.RunResume = conversation.ID
		}
		return runRun(ctx, app, opts, runModeSharedConfig, constants.ToolCodex, name, codexChildWithoutDaemon(child))
	}
	if !inCopy {
		child = continueInCopy(ctx, child, conversation.path, conversation.ID, app.shellCodexLogin(ctx), nil)
	}
	return launchSharedConfigChild(ctx, opts, constants.ToolCodex, nil, nil, child)
}

// codexConversationOpen reports whether a Codex has the conversation open.
func (app *App) codexConversationOpen(id string) bool {
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return false
	}
	root, err := openCodexRoot(shared)
	if err != nil {
		return false
	}
	defer root.Close()
	held, free, err := lockCodexThreads(root, map[string][]string{id: nil})
	releaseLocks(held)
	return err == nil && !free
}

const (
	codexResumeCommand = "resume"
	codexForkCommand   = "fork"
)

// codexRefusesResume reports whether a Codex with login does not resume the
// conversation id, whose file is at path, if it checks accounts.
func codexRefusesResume(path, id string, login []byte) bool {
	if path == "" {
		return false
	}
	owner, ok := codex.ReadLoginIdentity(login)
	if !ok {
		return false
	}
	creator, err := codex.ReadConversationCreator(path, id)
	return err == nil && creator.DiffersFrom(owner)
}

// continueInCopy makes child, a codex resume, a codex fork where that Codex would refuse
// to resume the conversation of another account, and says so. env is that of child. Any
// doubt leaves child as it is, so that the user sees what Codex says.
func continueInCopy(ctx context.Context, child []string, path, id string, login []byte, env []string) []string {
	if !codexRefusesResume(path, id, login) || !codex.ChecksResumeAccount(ctx, child[0], callerDir(), env) {
		return child
	}
	notef("This conversation belongs to another account, so kae continues it in a copy. The original conversation stays.")
	child = slices.Clone(child)
	child[slices.Index(child, codexResumeCommand)] = codexForkCommand
	return child
}

// resumeInCopy is continueInCopy for the short form kae run --resume on home.
func resumeInCopy(ctx context.Context, opts commonOpts, child []string, home string, env []string) []string {
	if opts.RunResume == "" {
		return child
	}
	_, path := codex.ThreadRecord(home, opts.RunResume)
	return continueInCopy(ctx, child, path, opts.RunResume, readCodexHomeLogin(ctx, home), env)
}

func readCodexHomeLogin(ctx context.Context, home string) []byte {
	var file quotaSourceFile
	login, err := file.read(ctx, filepath.Join(home, codexSharedAuthFile), true)
	if err != nil {
		return nil
	}
	return login
}

// previewCodexAction is what continueInCopy would decide for registered. It leaves the
// home of the account alone, where Codex writes files as it starts: Codex answers on an
// empty home with the same settings. So it does not see the policies of a managed
// workspace, which come with the login.
func (app *App) previewCodexAction(ctx context.Context, registered account.Account, path, id string) constants.ResumeAction {
	login := app.readCodexSharedRunLogin(ctx, registered.Name)
	if login == nil {
		for _, payload := range app.capturedPayloads(ctx, []account.Account{registered}, constants.ToolCodex) {
			login = payload
		}
	}
	if !codexRefusesResume(path, id, login) {
		return constants.ResumeActionResume
	}
	home, err := os.MkdirTemp("", "kae-codex-preview-")
	if err != nil {
		return constants.ResumeActionResume
	}
	defer os.RemoveAll(home)
	settings := filepath.Join(app.codexSharedRunHome(registered.Name), codexSharedConfigFile)
	if _, err := os.Stat(settings); err != nil {
		settings = filepath.Join(app.realToolHome(constants.ToolCodex), codexSharedConfigFile)
	}
	if err := os.Symlink(settings, filepath.Join(home, codexSharedConfigFile)); err != nil {
		return constants.ResumeActionResume
	}
	if !codex.ChecksResumeAccount(ctx, constants.ToolCodex, callerDir(), codexOwnLoginEnv(home)) {
		return constants.ResumeActionResume
	}
	return constants.ResumeActionCopy
}
