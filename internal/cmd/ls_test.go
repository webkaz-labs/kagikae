package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestLsListsAccountsAndProfiles(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	app.Config.Profiles = map[string]config.Profile{
		"main": {Accounts: map[string]string{constants.ToolClaude: "main", constants.ToolCodex: "main"}},
		"side": {Accounts: map[string]string{constants.ToolClaude: "side"}},
	}
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// Capture two claude accounts; main is active.
	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture main: %s", out)
	}
	seedClaude(t, app, sideToken, "side-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") }); code != constants.ExitOK {
		t.Fatalf("capture side: %s", out)
	}
	// Record main as the active profile.
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	st.ActiveProfile = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}

	// JSON contract.
	code, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[bareLsReport](t, out, "ls_report")
	if len(report.Accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d: %s", len(report.Accounts), out)
	}
	var activeAccount, activeProfile bool
	for _, a := range report.Accounts {
		if a.Account == "side" && a.Active {
			t.Fatalf("side must not be active: %s", out)
		}
		if a.Account == "main" && a.Active {
			activeAccount = true
			if a.Identity != "main-uuid@example.com" { // raw identity carried in --json
				t.Fatalf("main identity = %q, want main-uuid@example.com: %s", a.Identity, out)
			}
		}
	}
	if !activeAccount {
		t.Fatalf("claude/main must be marked active: %s", out)
	}
	if len(report.Profiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d: %s", len(report.Profiles), out)
	}
	for _, p := range report.Profiles {
		if p.Name == "main" && p.Active {
			activeProfile = true
		}
	}
	if !activeProfile {
		t.Fatalf("profile main must be marked active: %s", out)
	}

	// Text view shows both sections with active markers.
	code, out = captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatText}) })
	mustExit(t, constants.ExitOK, code, out)
	for _, want := range []string{"Accounts:", "Profiles:", "claude:main codex:main", "(active)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("ls text missing %q: %s", want, out)
		}
	}
}

// mustCwdAbs is cwdAbs with the error turned into a test failure.
func mustCwdAbs(t *testing.T) string {
	t.Helper()
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLsOrdinaryClaudeDeadlineDispatch(t *testing.T) {
	chdirTemp(t)
	for _, tc := range []struct {
		name  string
		args  []string
		flags lsFlags
		json  bool
		optIn string
		want  bool
	}{
		{name: "bare text", want: true},
		{name: "account text", args: []string{"account"}, want: true},
		{name: "tool text", args: []string{"claude"}, want: true},
		{name: "legacy JSON date", json: true, optIn: "1", want: true},
		{name: "JSON estimate", json: true, optIn: "2", want: true},
		{name: "default JSON", json: true},
		{name: "cached only", args: []string{"account"}, flags: lsFlags{cachedOnly: true}, json: true, optIn: "2"},
		{name: "places only", args: []string{"claude"}, flags: lsFlags{placesOnly: true}, json: true, optIn: "2"},
		{name: "other tool", args: []string{"codex"}, json: true, optIn: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.optIn != "" {
				env[constants.ClaudeOrdinaryStoreDeadlineEnv] = tc.optIn
			}
			app := testApp(t, env)
			for _, name := range []string{"main", "side"} {
				row := account.Account{Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now()}
				if err := account.Save(app.Paths.AccountDir(row.Tool, row.Name), row); err != nil {
					t.Fatal(err)
				}
			}
			st := state.New()
			st.Active[constants.ToolClaude] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}

			deadline := app.Now().Add(24 * time.Hour)
			calls := 0
			original := observeLsOrdinaryClaudeDeadline
			t.Cleanup(func() { observeLsOrdinaryClaudeDeadline = original })
			observeLsOrdinaryClaudeDeadline = func(*App, context.Context) ordinaryClaudeLoginEstimate {
				calls++
				return ordinaryClaudeLoginEstimate{OrdinaryStoreDeadline: deadline, OrdinaryStoreAccount: "main", OrdinaryStoreGeneration: app.Now()}
			}
			req, code := parseLsRequest(tc.flags, tc.args)
			mustExit(t, constants.ExitOK, code, "")
			opts := commonOpts{Format: formatText, NoColor: true}
			if tc.json {
				opts.Format = formatJSON
			}
			code, out := captureStdout(t, func() int { return runLsRequest(t.Context(), app, opts, req) })
			mustExit(t, constants.ExitOK, code, out)
			if calls > 1 || (calls == 1) != tc.want {
				t.Fatalf("deadline reader called %d times, want deadline %v", calls, tc.want)
			}
			if strings.Contains(out, "claude auth login") != (tc.want && !tc.json) || strings.Contains(out, "kae relogin") {
				t.Fatalf("the due ordinary estimate should point to the official login only in the text table: %s", out)
			}
			if tc.json {
				var top map[string]json.RawMessage
				if err := json.Unmarshal([]byte(out), &top); err != nil {
					t.Fatal(err)
				}
				if (len(top["ordinary_store_deadline"]) != 0) != tc.want ||
					strings.Count(out, `"ordinary_store_deadline"`) != calls ||
					(string(top["ordinary_store_account"]) == `"main"`) != (tc.want && tc.optIn == "2") ||
					(len(top["ordinary_store_generation"]) != 0) != (tc.want && tc.optIn == "2") {
					t.Fatalf("unexpected deadline in listing: %s", out)
				}
			} else {
				if strings.Count(out, deadline.Local().Format("2006-01-02 15:04")) != calls ||
					strings.Contains(out, "(ordinary launch)") != tc.want || strings.Contains(out, "Ordinary Claude login deadline:") {
					t.Fatalf("matched deadline should appear once on the account row: %s", out)
				}
			}
		})
	}
}

// When the official ordinary estimate placed on the matching registration has
// passed or ends within seven days, the account table points to the official
// sign-in without naming an account: the attribution is not a verified grant.
// An estimate the table cannot place adds nothing.
func TestLsOrdinaryClaudeEstimatePointsToTheOfficialLogin(t *testing.T) {
	const hint = "Ordinary Claude sign-in due. In the same shell, run claude auth login"
	app := testApp(t, nil)
	now := app.Now()
	for _, tc := range []struct {
		name       string
		deadline   time.Duration
		generation time.Time
		full       bool
		want       bool
	}{
		{name: "later", deadline: reloginLeadTime + time.Hour, generation: now},
		{name: "within seven days", deadline: reloginLeadTime - time.Hour, generation: now, want: true},
		{name: "at seven days", deadline: reloginLeadTime, generation: now, want: true},
		{name: "elapsed", deadline: -time.Hour, generation: now, want: true},
		{name: "full view", deadline: -time.Hour, generation: now, full: true, want: true},
		{name: "other registration", deadline: -time.Hour, generation: now.Add(time.Nanosecond)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []accountItem{
				{Tool: constants.ToolClaude, Account: "main", Active: true, capturedAt: now, Credential: constants.CredentialOK},
				{Tool: constants.ToolClaude, Account: "side", Credential: constants.CredentialOK},
			}
			estimate := ordinaryClaudeLoginEstimate{
				OrdinaryStoreDeadline: now.Add(tc.deadline), OrdinaryStoreAccount: "main", OrdinaryStoreGeneration: tc.generation,
			}
			_, out := captureStdout(t, func() int {
				printAccountItems(t.Context(), app, rows, "kae add <tool>", estimate, commonOpts{NoColor: true, Full: tc.full})
				return constants.ExitOK
			})
			if got := strings.Count(out, hint); got != map[bool]int{false: 0, true: 1}[tc.want] {
				t.Fatalf("re-login hint appeared %d times:\n%s", got, out)
			}
			if strings.Contains(out, "kae relogin") {
				t.Fatalf("an unverified estimate named a registered account:\n%s", out)
			}
		})
	}
}

// `kae ls --pins` answers "what is bound right now", from anywhere — the question
// `kae status` cannot answer when every worktree is a separate binding. The two
// negative cases are the whole risk: pinnedDirs deliberately keeps a store that
// nothing points at any more, so listing a store as a bound directory would name
// a directory that is not bound and a re-bind that lands where nothing reads.
func TestLsPinsListsOnlyLiveBindings(t *testing.T) {
	app := overlayTestApp(t)
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	// Two live bindings. The documented contract is "ordered by directory
	// ascending, so sibling worktrees sort together", and with a single binding the
	// sort is unreachable — dropping or reversing it passed every assertion here.
	// pinnedDirs yields pin-id (path-hash) order, which is arbitrary and differs
	// per run because each path contains a fresh t.TempDir() component; that is
	// precisely why the published *path* order has to be asserted rather than
	// assumed, and why this guard is worth having even though a single run has
	// even odds of passing by luck.
	bound := filepath.Join(root, "bbb-bound")
	second := filepath.Join(root, "aaa-second")
	unpinned := filepath.Join(root, "unpinned") // store kept by `kae unpin`; no fragment
	gone := filepath.Join(root, "gone")         // deleted or moved after being bound
	for _, dir := range []string{bound, second, unpinned} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chdir(second); err != nil {
		t.Fatal(err)
	}
	secondAbs, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	if code, out := captureStdout(t, func() int {
		return runPin(context.Background(), app, commonOpts{Format: formatText}, "main", modeIsolated, false)
	}); code != constants.ExitOK {
		t.Fatalf("runPin second: %s", out)
	}
	if err := os.Chdir(bound); err != nil {
		t.Fatal(err)
	}
	boundAbs, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	if code, out := captureStdout(t, func() int {
		return runPin(context.Background(), app, commonOpts{Format: formatText}, "main", modeIsolated, false)
	}); code != constants.ExitOK {
		t.Fatalf("runPin: %s", out)
	}
	for _, dir := range []string{unpinned, gone} {
		if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
			t.Fatal(err)
		}
	}

	code, out := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[pinsReport](t, out, "ls_pins_report")
	if len(report.BoundDirectories) != 2 {
		t.Fatalf("expected the two live bindings, got %d: %s", len(report.BoundDirectories), out)
	}
	// Ascending by directory, which is the published ordering. Only the path order
	// is a contract; neither bind order nor hash order is.
	if report.BoundDirectories[0].Directory != secondAbs || report.BoundDirectories[1].Directory != boundAbs {
		t.Fatalf("bound_directories must be sorted by directory ascending, got %s then %s",
			report.BoundDirectories[0].Directory, report.BoundDirectories[1].Directory)
	}
	got := report.BoundDirectories[1]
	if got.Directory != boundAbs {
		t.Fatalf("directory = %q, want %q", got.Directory, boundAbs)
	}
	if got.Profile != "main" || got.Mode != constants.ModeIsolated {
		t.Fatalf("profile/mode = %q/%q, want main/%s", got.Profile, got.Mode, constants.ModeIsolated)
	}
	if got.Accounts[constants.ToolClaude] != "main" {
		t.Fatalf("accounts = %v, want claude:main", got.Accounts)
	}
	if !got.Current {
		t.Fatalf("the cwd's own binding must be marked current: %s", out)
	}

	// Text view, and the current marker from outside every bound directory.
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	code, text := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatText}) })
	mustExit(t, constants.ExitOK, code, text)
	for _, want := range []string{"Bound directories:", "Directory", "claude:main", constants.ModeIsolated} {
		if !strings.Contains(text, want) {
			t.Fatalf("ls --pins text missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, unpinned) || strings.Contains(text, gone) {
		t.Fatalf("a store without a live binding must not be listed:\n%s", text)
	}
	code, outside := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, outside)
	elsewhere := decodeReport[pinsReport](t, outside, "ls_pins_report")
	if elsewhere.BoundDirectories[0].Current {
		t.Fatalf("nothing is current outside every bound directory: %s", outside)
	}
}

// An unreadable fragment is not an unbound directory. Collapsing the two into one
// silent skip makes a live, genuinely bound directory vanish from the only command
// that says which account it runs — so the row goes, but a warning names it and the
// exit code does not move. Without this test nothing fails if the two branches are
// merged back together, which is the whole point of the fix.
//
// The fragment path is made a *directory* rather than chmod'd: ReadFile gets EISDIR
// deterministically, including as root.
func TestLsPinsWarnsOnAnUnreadableFragment(t *testing.T) {
	app := overlayTestApp(t)
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.MkdirAll(filepath.Join(broken, fragmentRelPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.recordPinnedDir(paths.PinID(broken), broken); err != nil {
		t.Fatal(err)
	}

	code, stderr := captureStderr(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, stderr)
	if !strings.Contains(stderr, "is bound but its fragment could not be read") {
		t.Fatalf("an unreadable fragment must be reported, not silently dropped:\n%s", stderr)
	}
	if !strings.Contains(stderr, broken) {
		t.Fatalf("the warning must name the directory:\n%s", stderr)
	}
	_, out := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
	report := decodeReport[pinsReport](t, out, "ls_pins_report")
	if len(report.BoundDirectories) != 0 {
		t.Fatalf("a directory kae could not read must not be reported as bound: %s", out)
	}
}

// `kae ls --pins` is a new output path, and AGENTS.md requires one redaction test
// per output path — a secret must never reach stdout, stderr or JSON. It reads a
// bound directory's mise fragment, which is a file that also carries the
// companion [env] block, so "it only parses kae: comment records" is exactly the
// kind of claim that needs a canary rather than an argument.
func TestLsPinsNeverCarriesACredential(t *testing.T) {
	const canary = "sk-ant-oat01-PINS-CANARY-cccc"
	app := overlayTestApp(t)
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	// A real captured credential, so the bound directory's store holds the canary
	// and the fixture cannot pass vacuously.
	captureClaude(t, app, "main", canary)
	dropClaudeManagedLogins(t, app, "main")
	if code, out := captureStdout(t, func() int {
		return runPin(context.Background(), app, commonOpts{Format: formatText}, "main", modeIsolated, false)
	}); code != constants.ExitOK {
		t.Fatalf("runPin: %s", out)
	}
	// Prove the canary is actually inside the tree this row names, or the test
	// passes for the wrong reason the day captureClaude stops writing it.
	pinID := paths.PinID(mustCwdAbs(t))
	stored := dirCredFile(app, constants.ToolClaude, "main",
		app.Paths.IsolatedConfigDir(pinID, constants.ToolClaude, "main"))
	if !strings.Contains(readFile(t, stored), canary) {
		t.Fatalf("fixture does not place the canary in the bound store (%s); this test would pass vacuously", stored)
	}
	for _, format := range []string{formatText, formatJSON} {
		code, stdout, stderr := captureBoth(t, func() int {
			return runLsPins(app, commonOpts{Format: format})
		})
		mustExit(t, constants.ExitOK, code, stdout+stderr)
		if !strings.Contains(stdout, "main") {
			t.Fatalf("%s: the binding must actually be reported, or this canary proves nothing:\n%s", format, stdout)
		}
		if strings.Contains(stdout+stderr, canary) {
			t.Fatalf("ls --pins (%s) leaked a credential value:\n%s\n%s", format, stdout, stderr)
		}
	}
}

func TestLsAccountGlobalSelection(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	for _, name := range []string{"main", "side"} {
		acc := account.Account{Version: 1, Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now()}
		if err := account.Save(app.Paths.AccountDir(acc.Tool, name), acc); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"ls", "account", "--json"}
	code, out := captureStdout(t, func() int { return root(args, testNewApp) })
	mustExit(t, constants.ExitOK, code, out)
	empty := decodeReport[lsReport](t, out, "ls_account_report")
	if len(empty.GlobalIsolated) != 0 ||
		!slices.Equal(empty.GlobalSelection, []globalSelection{{Tool: constants.ToolClaude, Mode: constants.GlobalSelectionUnknown}}) {
		t.Fatalf("missing state must report known empty isolation and unknown account selection: %s", out)
	}

	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	st.Synced = map[string]string{constants.ToolClaude: "side"}
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"account", args, true},
		{"cached account", append(slices.Clone(args), "--cached-only"), true},
		{"account text", []string{"ls", "account"}, false},
		{"bare ls", []string{"ls", "--json"}, false},
		{"tool ls", []string{"ls", "claude", "--json"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureStdout(t, func() int { return root(tc.args, testNewApp) })
			mustExit(t, constants.ExitOK, code, out)
			if !tc.want {
				if strings.Contains(out, "global_isolated") || strings.Contains(out, "global_selection") || strings.Contains(out, "relogin_warning_store") {
					t.Fatalf("unexpected account selection metadata: %s", out)
				}
				return
			}
			report := decodeReport[lsReport](t, out, "ls_account_report")
			want := []globalIsolatedStatus{{Tool: constants.ToolClaude, Account: "side", Home: filepath.Join(app.Paths.DataDir, "isolation", "global", "claude", "side")}}
			selection := []globalSelection{{Tool: constants.ToolClaude, Mode: constants.GlobalSelectionIsolated, Account: "side"}}
			if !slices.Equal(report.GlobalIsolated, want) || !slices.Equal(report.GlobalSelection, selection) {
				t.Fatalf("wrong global isolation: %s", out)
			}
			if len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || !report.Accounts[0].Active || report.Accounts[1].Account != "side" || report.Accounts[1].Active {
				t.Fatalf("wrong shared selection: %s", out)
			}
			for _, row := range report.Accounts {
				if row.ReloginWarningStore != constants.ReloginWarningStoreSaved {
					t.Fatalf("missing saved-store decision: %s", out)
				}
			}
		})
	}

	writeFile(t, app.Paths.StateFile(), "{")
	code, out = captureStdout(t, func() int { return root(args, testNewApp) })
	mustExit(t, constants.ExitError, code, out)
	if failure := decodeReport[errorReport](t, out, "error_report"); failure.ErrorCode != constants.ErrorCode(constants.ExitError) {
		t.Fatalf("malformed state must remain an error: %s", out)
	}
}

// The inventory commands are where a user looks to see what needs attention, and
// they showed no freshness at all — `kae doctor` was the only way to learn that an
// account had died. Every listing surface now carries the same state, and the
// text cell carries the number that decides whether to act.
func TestInventoryCommandsReportCredentialFreshness(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// Three bands against the login deadline: dying (past it), soon (3 days out, no
	// refresh token so the access expiry is that deadline), healthy (a month out).
	seedClaudeOAuth(t, app, refreshBackedClaudeCred(app.Now(), -time.Hour))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "dying") })
	seedClaudeOAuth(t, app, endOfLifeClaudeCred(app.Now(), 3*24*time.Hour, "a"))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "soon") })
	seedClaudeOAuth(t, app, refreshBackedClaudeCred(app.Now(), 30*24*time.Hour))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "healthy") })

	code, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[bareLsReport](t, out, "ls_report")
	want := map[string]string{
		"dying":   string(constants.CredentialStale),
		"soon":    string(constants.CredentialExpiring),
		"healthy": string(constants.CredentialOK),
	}
	for _, a := range report.Accounts {
		if got := a.Credential; got != constants.CredentialState(want[a.Account]) {
			t.Errorf("%s: credential = %q, want %q", a.Account, got, want[a.Account])
		}
		if a.ReloginBy == "" {
			t.Errorf("%s: a judged account must publish the deadline it was judged against", a.Account)
		} else if _, err := time.Parse(time.RFC3339, a.ReloginBy); err != nil {
			t.Errorf("%s: relogin_by is not RFC3339: %q", a.Account, a.ReloginBy)
		}
	}

	opts.Full = true
	_, text := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	for _, want := range []string{"Saved credential", "saved login stale", "3 day(s) left", string(constants.CredentialOK)} {
		if !strings.Contains(text, want) {
			t.Errorf("ls table missing %q:\n%s", want, text)
		}
	}
	// `kae accounts` shares the row shape, so it must show the same thing.
	_, accountsText := captureStdout(t, func() int { return runAccounts(ctx, app, opts) })
	if !strings.Contains(accountsText, "Credential") || !strings.Contains(accountsText, "3 day(s) left") || !strings.Contains(accountsText, "saved login stale") {
		t.Errorf("kae accounts lost the credential column:\n%s", accountsText)
	}
}

// A payload kae parses but that records no deadline it can trust must be reported
// as *unknown*, never as "ok": codex stores a refresh token without publishing its
// expiry, and an auth.json holding only an API key has no expiry at all. Claiming
// those are fine is the failure mode that makes a freshness column worse than none.
func TestInventoryLeavesUndatableCredentialsUnjudged(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// A refresh token with no published expiry: the deadline is unknowable.
	seedClaudeOAuth(t, app, `{"accessToken":"a","refreshToken":"r","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "undatable") })

	_, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	report := decodeReport[bareLsReport](t, out, "ls_report")
	for _, a := range report.Accounts {
		if a.Credential != "" || a.ReloginBy != "" {
			t.Fatalf("an unknowable deadline must leave both fields absent, got %q/%q", a.Credential, a.ReloginBy)
		}
	}
	// omitempty, so the keys are gone rather than present-and-empty.
	if strings.Contains(out, "credential") || strings.Contains(out, "relogin_by") {
		t.Fatalf("unjudged rows must omit the fields entirely: %s", out)
	}
	_, text := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	if !strings.Contains(text, "Login deadline unverified") {
		t.Fatalf("no estimate must remain explicit when every row is unknown:\n%s", text)
	}
}

// A nil state map is what an unavailable secret backend produces. The listing
// commands answer from metadata and must keep working: they are what a user runs
// when something is already wrong, so a freshness column must never become a
// reason they fail.
func TestAccountItemsToleratesNoCredentialStates(t *testing.T) {
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	items := accountItems(st, []account.Account{
		{Tool: constants.ToolClaude, Name: "main", Driver: constants.DriverClaudeFilePatch},
	}, nil, nil)
	if len(items) != 1 {
		t.Fatalf("expected the row to survive, got %d", len(items))
	}
	if items[0].Credential != "" || items[0].ReloginBy != "" {
		t.Fatalf("no state map must mean no claim, got %q/%q", items[0].Credential, items[0].ReloginBy)
	}
	if !items[0].Active {
		t.Fatal("the rest of the row must be unaffected")
	}
	if got := credentialCell("", "", time.Now()); got != "-" {
		t.Fatalf("an unknown cell should read as unset, got %q", got)
	}
}

// The freshness column is built from a parsed credential, so it is a new output
// path for a token. AGENTS.md requires a redaction test for each one.
func TestInventoryFreshnessNeverCarriesTheToken(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	const canary = "sk-ant-oat01-LS-CANARY-hhhh"
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// No refresh token, so this really classifies as expiring — the state whose
	// rendering (the day count in the Credential column) is the one being canaried.
	// A refresh-backed payload would read ok and cover nothing.
	seedClaudeOAuth(t, app, endOfLifeClaudeCred(app.Now(), 2*24*time.Hour, canary))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "canary") })
	_, probe := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	probed := decodeReport[bareLsReport](t, probe, "ls_report")
	// Matched on the row's own field, not as a substring of the whole document: the
	// token would also match a future field or an account named for it.
	if len(probed.Accounts) != 1 || probed.Accounts[0].Credential != constants.CredentialExpiring {
		t.Fatalf("fixture no longer reaches the expiring state; this canary would pass vacuously: %s", probe)
	}

	for _, format := range []string{formatText, formatJSON} {
		for name, run := range map[string]func() int{
			"ls":       func() int { return runLs(ctx, app, commonOpts{Format: format}) },
			"accounts": func() int { return runAccounts(ctx, app, commonOpts{Format: format}) },
			"status":   func() int { return runStatus(ctx, app, commonOpts{Format: format}) },
		} {
			_, stdout, stderr := captureBoth(t, run)
			if strings.Contains(stdout+stderr, canary) {
				t.Fatalf("%s (%s) leaked a credential value:\n%s\n%s", name, format, stdout, stderr)
			}
		}
	}
}

// constants.Tools is a closed set and a fragment's account map is not: an older kae
// could have bound a tool since retired (gemini, dropped in v0.6.0), and that name is
// the one thing telling the user why the directory needs re-pinning. Both consumers
// render this walk — `kae ls --pins` through toolAccountList, and `kae relogin`'s
// refusal through boundToolList — and the unknowns half has now been got wrong once
// in each, which is why the ordering is shared and why this test sits on the shared
// function rather than on either caller.
func TestBoundToolsKeepsRetiredToolsAfterTheCanonicalOnes(t *testing.T) {
	// The known pair is codex + agy, not codex + claude, so **canonical order is not
	// alphabetical order** here: constants.Tools puts codex before agy, sorting puts
	// agy first. Without that, replacing the whole walk with a sort over every key
	// passes.
	//
	// The unknowns tail is the weaker half, and the strength is worth measuring rather
	// than implying — the way the sibling at the top of this file states its own odds.
	// The input is a map, so the literal's order buys nothing: Go randomizes the range,
	// and whether a dropped `sort.Strings` is caught depends on which of the two
	// unknowns comes out first. Measured on this tree, over 200k draws of this exact
	// map: `zeta-tool` first 75.1% (unsorted, so the mutation is caught), `gemini`
	// first 24.9% (already sorted, so it survives that draw). The 75/25 rather than
	// 50/50 is the iteration mechanism — a randomized start offset over a fixed slot
	// layout, not a reshuffle, so a rotation only reverses the pair when the start
	// lands in the gap between them. What it does **not** mean is that the two keys
	// hold their order within a build; they do not.
	//
	// This test renders the map three times, and fails if any draw comes out unsorted,
	// so the combined rate is 1 − 0.25³ ≈ 98%. That is why the whole test kills the
	// mutation on every run measured (24/24) while one rendering alone would not — the
	// run count is the three renderings, not stability. None of it is a language
	// guarantee. The test itself is **not** flaky: the product code sorts, so it passes
	// deterministically; only this kill-rate is probabilistic. The tail's other
	// failure — dropping it entirely — is caught on every draw.
	//
	// The single-rendering figure above is an instrument reading, not a case to add:
	// a test asserting only `boundTools` would fail about one run in four by
	// construction. Do not put it in the tree "for completeness".
	accounts := map[string]string{"zeta-tool": "a", "codex": "b", "gemini": "c", "agy": "d"}
	want := []string{"codex", "agy", "gemini", "zeta-tool"}
	if got := boundTools(accounts); !slices.Equal(got, want) {
		t.Fatalf("boundTools = %v, want %v", got, want)
	}
	// And the two renderings built on it, so the join and the separators are covered
	// at the same time as the walk.
	if got, want := toolAccountList(accounts), "codex:b agy:d gemini:c zeta-tool:a"; got != want {
		t.Errorf("toolAccountList = %q, want %q", got, want)
	}
	if got, want := boundToolList(fragmentInfo{Accounts: accounts}).Error(),
		"codex, agy, gemini, zeta-tool"; got != want {
		t.Errorf("boundToolList = %q, want %q", got, want)
	}
	// The empty case is boundToolList's own, and it is what a caller prints when a
	// fragment binds nothing kae recognizes at all.
	if got := boundToolList(fragmentInfo{Accounts: map[string]string{}}).Error(); got != "no tools" {
		t.Errorf("boundToolList(empty) = %q, want %q", got, "no tools")
	}
}

// A row names the accounts a directory binds; the store those accounts actually
// live in is under a directory named after a hash of the bound directory's
// absolute path (paths.PinID), so a reader that has not reimplemented that hash
// could not get from a row to the store. `stores` publishes the path the
// binding names, per tool and per mode — the two layouts differ (SharedDir is
// per pin×tool, IsolatedConfigDir is per account as well), and each row must
// carry its own directory's, not a sibling's.
//
// The expectation is read back out of each fragment's [env] block as text, not
// recomputed from modeStoreDir: deriving both sides from one expression would
// leave the pin-id mix-up this is here for invisible.
func TestLsPinsPublishesTheStoreEachBindingNames(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	// Two tools with a store, so a row that resolves only the first fails here.
	// agy — overlayTestApp's other tool — has no isolation env var and so has no
	// per-directory store at all, which is a different case from this one.
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{
		constants.ToolClaude: "main", constants.ToolCodex: "main",
	}}
	captureClaude(t, app, "main", mainToken)
	seedCodex(t, app, "codex-token")
	if code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, opts, constants.ToolCodex, "main")
	}); code != constants.ExitOK {
		t.Fatalf("capture codex/main: %s", out)
	}

	// One bound directory per mode, so both branches of the store layout are
	// published from the same listing. Through pinHere, which is where a pin in
	// a test gets the empty-keychain runner.
	modes := []string{modeShared, modeIsolated}
	dirs := map[string]string{}
	for _, mode := range modes {
		dirs[mode] = pinHere(t, app, mode)
	}
	// Listed from a directory that is bound to nothing: `--pins` answers from
	// anywhere, and neither row may depend on being the cwd.
	chdirTemp(t)

	code, out := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[pinsReport](t, out, "ls_pins_report")
	rows := map[string]boundDir{}
	for _, row := range report.BoundDirectories {
		rows[row.Directory] = row
	}
	if len(rows) != len(modes) {
		t.Fatalf("expected one row per bound directory, got %d: %s", len(rows), out)
	}
	for _, mode := range modes {
		row, ok := rows[dirs[mode]]
		if !ok {
			t.Fatalf("%s is bound but was not listed: %s", dirs[mode], out)
		}
		if len(row.Stores) != 2 {
			t.Fatalf("%s binds two tools; stores = %v", dirs[mode], row.Stores)
		}
		for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
			want := fragmentEnvValue(t, dirs[mode], isolationEnvVar(tool))
			if got := row.Stores[tool]; got != want {
				t.Errorf("%s (%s) stores[%s] = %q, want the store its fragment exports (%q)",
					dirs[mode], mode, tool, got, want)
			}
		}
	}
	// The sibling check the per-row comparison above already implies, stated
	// directly: two directories bound the same way must not share a store.
	if a, b := rows[dirs[modeShared]], rows[dirs[modeIsolated]]; a.Stores[constants.ToolClaude] == b.Stores[constants.ToolClaude] {
		t.Fatalf("each bound directory has its own store, got %q twice", a.Stores[constants.ToolClaude])
	}

	// JSON only: the table has its five columns, and a machine-specific path is
	// not one a human reading the listing asked for.
	_, text := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatText}) })
	if strings.Contains(text, rows[dirs[modeShared]].Stores[constants.ToolClaude]) {
		t.Fatalf("the store path belongs to --json, not the table:\n%s", text)
	}
}

// An account.toml whose tool differs from its directory, or is empty, is
// unreadable (docs/DATA-MODEL.md § Account Snapshot Metadata): the inventory
// commands fail with an error report instead of panicking in constants.Must or
// publishing a tool outside the schema.
func TestInventoryRefusesAnAccountFileForAnotherTool(t *testing.T) {
	for _, tool := range []string{"Claude", ""} {
		for _, tc := range []struct {
			args []string
			json bool
		}{{[]string{"ls", "--json"}, true}, {[]string{"status", "--json"}, true}} {
			t.Run(fmt.Sprintf("%q %s", tool, strings.Join(tc.args, " ")), func(t *testing.T) {
				chdirTemp(t)
				app := testApp(t, nil)
				isolateProcessEnv(t, app)
				writeFile(t, filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml"),
					fmt.Sprintf("version = 1\ntool = %q\naccount = \"main\"\ndriver = \"file\"\n", tool))
				code, out := captureStdout(t, func() int { return root(tc.args, testNewApp) })
				mustExit(t, constants.ExitError, code, out)
				if tc.json {
					validateReport(t, out, "error_report")
					if !strings.Contains(out, "does not match its directory") {
						t.Fatalf("the error must name the mismatch: %s", out)
					}
				}
			})
		}
	}
}

// reportedPinMode publishes each bind mode through constants.Must, so the bind
// modes and PinMode's tokens must be the same set.
func TestReportedPinModesAreTheBindModes(t *testing.T) {
	var names []string
	for _, mode := range bindModes() {
		names = append(names, mode.name)
	}
	tokens := constants.PinMode("").Tokens()
	slices.Sort(names)
	slices.Sort(tokens)
	if !slices.Equal(names, tokens) {
		t.Fatalf("bind modes %v, PinMode tokens %v", names, tokens)
	}
}

// A fragment's mode reaches a report only as a token kae writes: a missing or
// unrecognized `# kae:mode=` record leaves the field out of the pin listing, the
// pin group's place rows, `--current` and the tool's user level (docs/CLI.md
// § `kae ls --pins --json`).
func TestLsLeavesOutAnUnrecognizedPinMode(t *testing.T) {
	for _, tc := range []struct{ name, record, want string }{
		{"recognized", "# kae:mode=isolated\n", constants.ModeIsolated},
		{"empty", "# kae:mode=\n", ""},
		{"missing", "", ""},
		{"unknown", "# kae:mode=bogus\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			dir := chdirTo(t, t.TempDir())
			writeFile(t, filepath.Join(dir, fragmentRelPath), tc.record+"# kae:account:claude=main\n")
			if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
				t.Fatal(err)
			}
			code, out := captureStdout(t, func() int { return runLsPins(app, commonOpts{Format: formatJSON}) })
			mustExit(t, constants.ExitOK, code, out)
			pins := decodeReport[pinsReport](t, out, "ls_pins_report")
			if len(pins.BoundDirectories) != 1 || pins.BoundDirectories[0].Mode != constants.PinMode(tc.want) {
				t.Fatalf("pin listing mode: %s", out)
			}
			for _, req := range []lsRequest{
				{target: constants.PlaceGroupPin, at: 1},
				{target: constants.PlaceGroupPin, current: true},
				{target: constants.ToolClaude, current: true},
			} {
				code, out := captureStdout(t, func() int { return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, req) })
				mustExit(t, constants.ExitOK, code, out)
				// Only a recognized binding governs the tool's user level; the
				// others fall back to what applies globally, which the schema checks.
				place := decodeReport[placeReport](t, out, "ls_place_report").Place
				if (req.target == constants.PlaceGroupPin || tc.want != "") && (place.Source != constants.PlaceSourcePin || place.Mode != constants.PlaceMode(tc.want)) {
					t.Fatalf("%+v mode: %s", req, out)
				}
			}
		})
	}
}
