package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

const (
	mainToken = "sk-ant-oat01-MAIN-TOKEN-aaaa"
	sideToken = "sk-ant-oat01-SIDE-TOKEN-bbbb"
)

// testApp builds an isolated App with a temp home, the file secret backend,
// a linux Claude driver, and a fixed clock.
func testApp(t *testing.T, envVars map[string]string) *App {
	t.Helper()
	return testAppAtHome(t.TempDir(), envVars)
}

func testAppAtHome(home string, envVars map[string]string) *App {
	getenv := func(key string) string { return envVars[key] }
	p := paths.Resolve(getenv, home)
	cfg := config.Default()
	cfg.Security.SecretBackend = secret.BackendFile
	return &App{
		Paths:      p,
		Config:     cfg,
		ConfigPath: p.ConfigFile(),
		Env: adapter.Env{
			GOOS:   "linux",
			Home:   home,
			Getenv: getenv,
			// Injected because production does (internal/cmd/app.go), and because
			// leaving it nil makes `Env.IsSet` degrade to a non-empty test on Getenv —
			// which silently hides every defect that lives in the difference between
			// "absent" and "set to empty". One shipped that way: the global-scope
			// masking covered Getenv only, and no fixture here could reach it.
			LookupEnv: func(key string) (string, bool) { value, ok := envVars[key]; return value, ok },
			LookPath:  func(string) (string, error) { return "", errors.New("not found") },
			// The test's directory when the App is built, as production's is the
			// command's directory resolved at its entry.
			WorkDir: callerDir(),
			Proc:    newTestProc(),
		},
		Now: func() time.Time { return time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC) },
		// No codex managed daemon runs: `daemon version` exits 1 as codex does then
		// (codex 0.160.1, 2026-10-06). daemonVersionFixture replaces it.
		daemonStatusQuery: func(context.Context, []string, string, ...string) (string, int) { return "", 1 },
		// One retry, so that a test of a busy lock does not wait for the production limit.
		lockWaitForTest: &lockWait{tools: lockRetryInterval, state: lockRetryInterval},
	}
}

// testNewApp is the App factory the tests hand to a command in place of
// productionApp: the same App, with a fresh testProc as its Env.Proc.
func testNewApp(configPath string) *App {
	app := newAppWithProc(configPath, newTestProc())
	// The developer's own codex terminals are no fixture.
	app.codexProcessFiles = nil
	return app
}

// testProc is the Env.Proc of cmd's test Apps, so no test asks the real Keychain.
// It answers the login Keychain's question (security show-keychain-info) itself:
// usable, unless stubLoginKeychain gave it another answer. Every other call goes
// to next, the double a test installs with useProc, and refuses loudly when there
// is none: no call reaches runner.Default.
type testProc struct {
	next proc.Runner
	// login, when set, is the Result for show-keychain-info.
	login func(ctx context.Context) proc.Result
}

func newTestProc() *testProc { return &testProc{} }

func (p *testProc) Run(ctx context.Context, req proc.Request) proc.Result {
	if req.Name == "security" && len(req.Args) == 1 && req.Args[0] == "show-keychain-info" {
		if p.login != nil {
			return p.login(ctx)
		}
		return proc.Result{}
	}
	if p.next == nil {
		panicUnstubbedRunner("Env.Proc", req.Name, req.Args)
	}
	return p.next.Run(ctx, req)
}

// useProc makes next answer app's calls that go through Env.Proc, other than the
// login Keychain check. Apps a command builds itself share it through the
// testProc: newApp.
func useProc(app *App, next proc.Runner) *testProc {
	p := app.Env.Proc.(*testProc)
	p.next = next
	return p
}

// newApp is the App factory, like testNewApp, whose Apps all use p.
func (p *testProc) newApp(configPath string) *App { return newAppWithProc(configPath, p) }

// dirCredFile is where a per-directory bind puts a tool's credential file:
// the account's own credential store for a tool that can separate the two
// (claude), the store directory itself otherwise.
//
// Tests go through it rather than joining a path, so the layout lives in one
// place — and so a test cannot keep asserting a location production has stopped
// writing to. It applies production's own rule (credStoreDir), which is what
// makes it safe to seed *and* assert through: seeding somewhere the tool does not
// read is exactly the mistake this file's fixtures are prone to.
func dirCredFile(app *App, tool, account, storeDir string) string {
	if dir := app.credStoreDir(tool, account); dir != "" {
		return filepath.Join(dir, ".credentials.json")
	}
	return filepath.Join(storeDir, ".credentials.json")
}

// makePreSplit rewrites an existing binding into the shape a kae from before the
// credential split left behind: no credential entry in the fragment, and the
// credential inside the store directory. It moves the file rather than copying it,
// so nothing is left in the new location to make an assertion pass by accident.
//
// It exists because this state cannot be produced by running kae any more, and it
// is the state every migration path has to keep working against — a directory bound
// by an older release keeps its per-directory credential until it is re-pinned, and
// the sweeps must still find *that* one rather than the account's shared store.
func makePreSplit(t *testing.T, app *App, tool, account, boundDir, storeDir string) {
	t.Helper()
	fragment := filepath.Join(boundDir, fragmentRelPath)
	data, err := os.ReadFile(fragment)
	if err != nil {
		t.Fatal(err)
	}
	kept := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, credentialEnvVar(tool)+" = ") {
			kept = append(kept, line)
		}
	}
	if len(kept) == len(strings.Split(string(data), "\n")) {
		t.Fatalf("fragment already has no %s entry; this fixture would assert nothing", credentialEnvVar(tool))
	}
	if err := os.WriteFile(fragment, []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	from := dirCredFile(app, tool, account, storeDir)
	if from == filepath.Join(storeDir, ".credentials.json") {
		return // this tool never split them
	}
	if payload, err := os.ReadFile(from); err == nil {
		writeFile(t, filepath.Join(storeDir, ".credentials.json"), string(payload))
		if err := os.Remove(from); err != nil {
			t.Fatal(err)
		}
	}
}

func seedClaude(t *testing.T, app *App, token, accountUUID string) {
	t.Helper()
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"`+token+`","subscriptionType":"max"}}`)
	// The /oauthAccount object comes from claudeOAuthAccount, so this live cache and
	// every fixture a test compares it against carry the same keys. The rest of the
	// file is deliberately richer than the artifact kae patches — the point of the
	// mixed-state file is that a pointer write leaves it alone.
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
		`{"oauthAccount":`+claudeOAuthAccount(accountUUID, accountUUID+"@example.com")+`,`+
			`"projects":{"/repo":{"allowedTools":["Bash"]}},"firstStartTime":"2024-01-01T00:00:00Z"}`)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"theme":"dark"}`)
}

func seedCodex(t *testing.T, app *App, token string) {
	t.Helper()
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"),
		`{"tokens":{"access_token":"`+token+`"}}`)
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "model = \"gpt-5.4\"\n")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readFileOrAbsent is readFile with "<absent>" for a file that does not exist.
func readFileOrAbsent(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "<absent>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustExit(t *testing.T, want, got int, output string) {
	t.Helper()
	if got != want {
		t.Fatalf("expected exit %d, got %d (output: %s)", want, got, output)
	}
}

// A claude switch applies by reference (docs/CLI.md § kae use Semantics): it points
// the user settings at the target's managed login and writes the snapshot's identity,
// and leaves the global login alone. A rollback writes the recorded reference back.
func TestCaptureSwitchRollbackClaude(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	seedClaude(t, app, sideToken, "side-uuid")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	generations := enrollClaudeManagedLogins(t, app, "main", "side")

	credsBefore := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"))
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{}, "the fixture's user settings already name a login")

	// switch back to main
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true, Value: generations["main"]}, "the user settings do not name main's managed login")
	// The reference is one entry of the user settings; every other key survives.
	if settings := readFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json")); !strings.Contains(settings, `"theme":"dark"`) {
		t.Fatalf("the user settings lost a key: %s", settings)
	}
	// The global login is neither written nor needed: the reference selects the login.
	if creds := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); creds != credsBefore {
		t.Fatalf("the switch wrote the global login: %s", creds)
	}
	// /oauthAccount travels with the switch: claude's self-heal of it is
	// TTL-gated (no profile refetch while the cache is under 24h old), so the
	// last-seeded side-uuid must be replaced by main's. Only that pointer moves;
	// every other key of the mixed-state file survives.
	identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json"))
	if !strings.Contains(identity, "main-uuid") || strings.Contains(identity, "side-uuid") {
		t.Fatalf("/oauthAccount not switched: %s", identity)
	}
	for _, preserved := range []string{`"projects"`, `"/repo"`, `"firstStartTime"`} {
		if !strings.Contains(identity, preserved) {
			t.Fatalf("mixed-state key lost: %s missing in %s", preserved, identity)
		}
	}

	// state reflects the switch
	st, err := app.loadState()
	if err != nil || st.Active["claude"] != "main" {
		t.Fatalf("state not updated: %+v %v", st, err)
	}

	// backups exist and rollback restores the side login: the entry the switch found
	// absent comes back as the empty value, which selects the ordinary login.
	code, out = captureStdout(t, func() int { return runBackupList(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "20260611T012345Z") {
		t.Fatalf("backup list missing entry: %s", out)
	}
	code, out = captureStdout(t, func() int { return runRollback(ctx, app, opts, "") })
	mustExit(t, constants.ExitOK, code, out)
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true}, "rollback did not restore the absent reference as the empty value")
	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); !strings.Contains(identity, "side-uuid") {
		t.Fatalf("rollback did not restore /oauthAccount: %s", identity)
	}
	st, _ = app.loadState()
	if st.Active["claude"] != "side" {
		t.Fatalf("rollback did not restore state: %+v", st)
	}

	// rollback is itself reversible: it created a "rollback" backup of the
	// pre-rollback (main) state, so rolling back again returns to main.
	code, out = captureStdout(t, func() int { return runBackupList(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "rollback") {
		t.Fatalf("expected a rollback-reason backup: %s", out)
	}
	code, out = captureStdout(t, func() int { return runRollback(ctx, app, opts, "") })
	mustExit(t, constants.ExitOK, code, out)
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true, Value: generations["main"]}, "rollback of rollback did not restore main's reference")
	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); !strings.Contains(identity, "main-uuid") {
		t.Fatalf("rollback of rollback did not restore main's /oauthAccount: %s", identity)
	}
}

// A backup's active_before keeps the name it had at capture time, so a rollback
// across a `kae account rm` used to record an account that is gone: state named a
// snapshot nothing could load (doctor's active_orphan) and the next `kae use`
// failed with "is not captured yet". The pointer is dropped instead — and the
// credential rollback, which is the part that was never broken, still happens.
// codex carries it: a claude switch no longer copies a credential to roll back.
func TestRollbackDropsActivePointerWhoseSnapshotIsGone(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedCodex(t, app, "codex-side-token")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "side") })
	mustExit(t, constants.ExitOK, code, out)
	seedCodex(t, app, "codex-main-token")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "main") })
	mustExit(t, constants.ExitOK, code, out)

	// Make side active, then switch away: the backup that switch takes is the one
	// recording side as the account to restore.
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "side") })
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "main") })
	mustExit(t, constants.ExitOK, code, out)

	if _, err := buildAccountRm(ctx, app, opts, "codex", "side", false); err != nil {
		t.Fatalf("account rm side: %v", err)
	}

	code, stderr := captureStderr(t, func() int {
		code, _ := captureStdout(t, func() int { return runRollback(ctx, app, opts, "") })
		return code
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if !strings.Contains(stderr, "side") || !strings.Contains(stderr, "no active account") {
		t.Fatalf("rollback must say which pointer it dropped and that it dropped it: %q", stderr)
	}

	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := st.Active["codex"]; ok {
		t.Fatalf("state kept an active account whose snapshot is gone: %q", name)
	}
	if creds := readFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json")); !strings.Contains(creds, "codex-side-token") {
		t.Fatalf("rollback did not restore the credential: %s", creds)
	}
}

func TestSwitchAllProfileAndDivergence(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{"claude": "main", "codex": "main"}}
	app.Config.Profiles["side"] = config.Profile{Accounts: map[string]string{"claude": "side", "codex": "side"}}

	seedClaude(t, app, mainToken, "main-uuid")
	seedCodex(t, app, "codex-main-token")
	for _, args := range [][]string{{"claude", "main"}, {"codex", "main"}} {
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, args[0], args[1]) })
		mustExit(t, constants.ExitOK, code, out)
	}
	seedClaude(t, app, sideToken, "side-uuid")
	seedCodex(t, app, "codex-side-token")
	for _, args := range [][]string{{"claude", "side"}, {"codex", "side"}} {
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, args[0], args[1]) })
		mustExit(t, constants.ExitOK, code, out)
	}

	enrollClaudeManagedLogins(t, app, "main", "side")
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "all", "main") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "Active profile: main") {
		t.Fatalf("profile not reported: %s", out)
	}
	if got := readFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json")); !strings.Contains(got, "codex-main-token") {
		t.Fatalf("codex not switched: %s", got)
	}
	if got := readFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml")); !strings.Contains(got, "gpt-5.4") {
		t.Fatalf("codex config must be preserved: %s", got)
	}
	st, _ := app.loadState()
	if st.ActiveProfile != "main" {
		t.Fatalf("active profile not set: %+v", st)
	}

	// single-tool divergence clears the profile match
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	report, err := buildStatus(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	if report.ActiveProfile != nil {
		t.Fatalf("diverged active set should match no profile: %+v", report.ActiveProfile)
	}
}

func TestSwitchUnknownAccountAndProfile(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "nope") })
	mustExit(t, constants.ExitNotFound, code, out)
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "all", "nope") })
	mustExit(t, constants.ExitNotFound, code, out)
}

func TestSwitchDryRunWritesNothing(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	seedClaude(t, app, sideToken, "side-uuid")

	dryOpts := commonOpts{Format: formatText, DryRun: true}
	enrollClaudeManagedLogins(t, app, "main")
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, dryOpts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "claude -> main") || !strings.Contains(out, "patch") {
		t.Fatalf("dry-run plan missing: %s", out)
	}
	if got := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); !strings.Contains(got, sideToken) {
		t.Fatal("dry-run must not write")
	}
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{}, "dry-run must not write the user settings reference")
	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); !strings.Contains(identity, "side-uuid") {
		t.Fatalf("dry-run must not write the identity: %s", identity)
	}
	code, out = captureStdout(t, func() int { return runBackupList(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "no backups yet") {
		t.Fatalf("dry-run must not create backups: %s", out)
	}
}

// TestSecretsNeverInOutputOrMetadata runs in both languages
// (docs/VALIDATION.md § Output language in tests); the Japanese run selects it
// process-wide, so this test must not run in parallel.
func TestSecretsNeverInOutputOrMetadata(t *testing.T) {
	t.Run("English", assertSecretsNeverInOutputOrMetadata)
	t.Run("Japanese", func(t *testing.T) {
		l10ntest.UseJapanese(t)
		assertSecretsNeverInOutputOrMetadata(t)
	})
}

func assertSecretsNeverInOutputOrMetadata(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	jsonOpts := commonOpts{Format: formatJSON}

	seedClaude(t, app, mainToken, "main-uuid")
	code, captureOut := captureStdout(t, func() int { return runCapture(ctx, app, jsonOpts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, captureOut)
	seedClaude(t, app, sideToken, "side-uuid")
	code, _ = captureStdout(t, func() int { return runCapture(ctx, app, jsonOpts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, "")

	enrollClaudeManagedLogins(t, app, "main", "side")
	code, switchOut := captureStdout(t, func() int { return runSwitch(ctx, app, jsonOpts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, switchOut)
	code, statusOut := captureStdout(t, func() int { return runStatus(ctx, app, jsonOpts) })
	mustExit(t, constants.ExitOK, code, statusOut)
	code, rollbackOut := captureStdout(t, func() int { return runRollback(ctx, app, jsonOpts, "") })
	mustExit(t, constants.ExitOK, code, rollbackOut)

	validateReport(t, captureOut, "capture_report")
	validateReport(t, switchOut, "switch_report")
	validateReport(t, statusOut, "status_report")
	validateReport(t, rollbackOut, "rollback_report")
	for name, output := range map[string]string{
		"capture": captureOut, "switch": switchOut, "status": statusOut, "rollback": rollbackOut,
	} {
		for _, tok := range []string{mainToken, sideToken} {
			if strings.Contains(output, tok) {
				t.Fatalf("secret leaked in %s output: %s", name, output)
			}
		}
	}
	// metadata files must not contain secrets either
	metaData := readFile(t, filepath.Join(app.Paths.AccountDir("claude", "main"), "account.toml"))
	if strings.Contains(metaData, mainToken) {
		t.Fatalf("secret leaked into account.toml: %s", metaData)
	}
	entries, err := os.ReadDir(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		content := readFile(t, filepath.Join(app.Paths.BackupsDir(), entry.Name()))
		for _, tok := range []string{mainToken, sideToken} {
			if strings.Contains(content, tok) {
				t.Fatalf("secret leaked into backup metadata %s", entry.Name())
			}
		}
	}
}

func TestSwitchJSONReportShape(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	jsonOpts := commonOpts{Format: formatJSON}
	seedClaude(t, app, mainToken, "main-uuid")
	code, _ := captureStdout(t, func() int { return runCapture(ctx, app, jsonOpts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, "")
	enrollClaudeManagedLogins(t, app, "main")
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, jsonOpts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	report := decodeReport[switchReportWire](t, out, "switch_report")
	if report.DryRun || report.Profile != nil {
		t.Fatalf("a single-tool switch is no preview and has a null profile: %s", out)
	}
	result := report.Results[0]
	if result.Tool != "claude" || !result.Applied || result.Driver != "claude-file-patch" {
		t.Fatalf("unexpected result: %s", out)
	}
	// A claude switch applies by reference: it patches the identity cache and the
	// user settings entry that names the managed login, and not the global login.
	// Both are pointer patches and both report a home-relative target.
	if len(result.Actions) != 2 {
		t.Fatalf("expected 2 actions: %s", out)
	}
	for _, action := range result.Actions {
		if action.Kind != "json-pointer" || !strings.HasPrefix(action.Target, "~/") {
			t.Fatalf("unexpected action: %s", out)
		}
	}
	if result.Actions[0].Target != "~/.claude.json" || result.Actions[0].Pointer != "/oauthAccount" {
		t.Fatalf("identity cache missing from actions: %s", out)
	}
	if result.Actions[1].Target != "~/.claude/settings.json" || result.Actions[1].Pointer != claudeUserSettingsCredentialPointer {
		t.Fatalf("user settings reference missing from actions: %s", out)
	}
}

// A switch-away recapture refreshes the credential of the account being left, but
// must never import the live identity cache: claude maintains it only lazily (24h
// TTL), so it can name a different account than the live credential — the very
// drift this artifact exists to correct. Importing it would mislabel the account
// for good. A live identity that names another account is stronger evidence still
// (a login outside kae), and there the recapture is skipped altogether
// (TestSwitchAwaySkipsRecaptureAfterOutsideLogin); either way the snapshot keeps
// the identity it recorded.
func TestRecaptureKeepsSnapshotIdentity(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	seedClaude(t, app, sideToken, "side-uuid")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	enrollClaudeManagedLogins(t, app, "main", "side")
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	// The global item is live only while the user settings select it.
	pointClaudeSettingsAtTheOrdinaryLogin(t, app)

	// side is active. Its live identity still names side — so this is the keep
	// path, not the outside-login skip — but claude has refetched the profile and
	// renewed the volatile fields, and the credential rotated in-tool.
	const rotated = "sk-ant-oat01-SIDE-ROTATED-eeee"
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"`+rotated+`","subscriptionType":"max"}}`)
	// The identifying keys come from the same template the snapshot's did, or this is
	// the outside-login *skip* path instead of the keep path this test is about; only
	// the volatile field claude renews on its own is added.
	liveIdentity := strings.TrimSuffix(claudeOAuthAccount("side-uuid", "side-uuid@example.com"), "}") +
		`,"profileFetchedAt":9999}`
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
		`{"oauthAccount":`+liveIdentity+`,"projects":{}}`)

	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)

	// The rotated credential was recaptured (the point of switching away)...
	if snap := snapshotPayload(t, app, testBackend(t, app), "claude", "side"); !strings.Contains(snap, rotated) {
		t.Fatalf("recapture did not refresh the credential: %s", snap)
	}
	// ...while the identity stayed the one the snapshot recorded: same account, and
	// none of the volatile fields claude renewed on its own.
	identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json"))
	if !strings.Contains(identity, "side-uuid") {
		t.Fatalf("recapture lost the recorded identity: %s", identity)
	}
	if strings.Contains(identity, "profileFetchedAt") {
		t.Fatalf("recapture imported the volatile live identity: %s", identity)
	}
}

// An identity-only artifact whose payload has gone missing from the secret store must
// not block the switch: it proceeds, points the user settings at the managed login and
// clears the stale cache, which claude then refetches.
func TestSwitchSurvivesMissingIdentityPayload(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	// Capture side too, so side is the active account: switching away from main
	// would otherwise recapture main's snapshot from the live store first and
	// mask the missing payload.
	seedClaude(t, app, sideToken, "side-uuid")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)

	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := be.Delete(ctx, account.SecretRef("claude", "main", "oauth_account")); err != nil {
		t.Fatal(err)
	}

	generations := enrollClaudeManagedLogins(t, app, "main", "side")
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true, Value: generations["main"]}, "reference not applied")
	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); strings.Contains(identity, "oauthAccount") {
		t.Fatalf("stale identity cache survived: %s", identity)
	}
}

// A backup taken before the identity artifact existed has no record of it. The
// rollback must clear it, or the restored login would stay labelled with the
// account the rollback just left.
func TestRollbackClearsUnrecordedIdentityArtifact(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	seedClaude(t, app, sideToken, "side-uuid")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)

	enrollClaudeManagedLogins(t, app, "main", "side")

	// Switching to main backs up the live (side) state.
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	// Rewrite that backup without its identity record, as an older kae wrote it.
	meta, found, err := backup.Latest(app.Paths.BackupsDir())
	if err != nil || !found {
		t.Fatalf("latest backup: %v %v", found, err)
	}
	kept := meta.Artifacts[:0]
	for _, rec := range meta.Artifacts {
		if rec.Name != "oauth_account" {
			kept = append(kept, rec)
		}
	}
	meta.Artifacts = kept
	if err := backup.Save(app.Paths.BackupsDir(), meta); err != nil {
		t.Fatal(err)
	}

	code, out = captureStdout(t, func() int { return runRollback(ctx, app, opts, "") })
	mustExit(t, constants.ExitOK, code, out)

	// The backup recorded the entry as absent, so the rollback writes back the empty
	// value, which selects the ordinary login.
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true}, "rollback did not restore the reference")
	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); strings.Contains(identity, "oauthAccount") {
		t.Fatalf("rollback left an unrestorable identity cache in place: %s", identity)
	}
}

// Rollback restores global state, so a kae-managed CLAUDE_CONFIG_DIR must not
// steer it. Today's adapter specs (used for the pre-rollback backup and to clear
// an artifact the backup never recorded) would otherwise resolve into the
// isolation tree, leaving the real home's identity cache stale.
func TestRollbackIgnoresPinnedConfigDir(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	seedClaude(t, app, sideToken, "side-uuid")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	enrollClaudeManagedLogins(t, app, "main", "side")
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	// Rewrite the backup without its identity record, as an older kae did, then run the
	// rollback as if the shell were inside a bound directory.
	meta, found, err := backup.Latest(app.Paths.BackupsDir())
	if err != nil || !found {
		t.Fatalf("latest backup: %v %v", found, err)
	}
	kept := meta.Artifacts[:0]
	for _, rec := range meta.Artifacts {
		if rec.Name != "oauth_account" {
			kept = append(kept, rec)
		}
	}
	meta.Artifacts = kept
	if err := backup.Save(app.Paths.BackupsDir(), meta); err != nil {
		t.Fatal(err)
	}
	// A fresh App, as cmdRollback builds per process: the switch above already
	// normalized this app's scope, which would mask the env.
	pinnedConfig := app.Paths.SharedDir("pin-id", "claude")
	pinned := *app
	pinned.globalScope = false
	pinned.Env.Getenv = func(key string) string {
		if key == "CLAUDE_CONFIG_DIR" {
			return pinnedConfig
		}
		return ""
	}

	code, out = captureStdout(t, func() int { return runRollback(ctx, &pinned, opts, "") })
	mustExit(t, constants.ExitOK, code, out)

	if identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json")); strings.Contains(identity, "oauthAccount") {
		t.Fatalf("the real home's identity cache was not cleared: %s", identity)
	}
	if _, err := os.Stat(filepath.Join(pinnedConfig, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("rollback wrote into the isolation tree: %v", err)
	}
	// The reference is restored in the real home's user settings too.
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Present: true}, "the real home's user settings reference was not restored")
	if _, err := os.Stat(filepath.Join(pinnedConfig, "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("rollback wrote user settings into the isolation tree: %v", err)
	}
}

// claude rewrites /oauthAccount (at minimum its profileFetchedAt) on any login,
// so an identity-only difference must not read as "the login changed auth" —
// that would defeat the auth_unchanged guard for a re-login to the same account.
func TestLoginChangedAuthIgnoresIdentityArtifact(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()

	seedClaude(t, app, mainToken, "main-uuid")
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := app.planTool(ctx, "claude", "main")
	if err != nil {
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	meta, err := app.createBackup(ctx, be, []toolPlan{plan}, st, "login")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
		`{"oauthAccount":{"accountUuid":"main-uuid","profileFetchedAt":999},"projects":{}}`)

	changed, err := loginChangedAuth(ctx, app.Env.Keychain(), be, meta, plan)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an identity-only change must not count as an auth change")
	}
}

// The identity cache outlives a logout, so a ~/.claude.json carrying
// /oauthAccount with no credential is not a capturable login: capture must
// still refuse, or the snapshot would log the user out when applied.
func TestCaptureRefusesIdentityCacheWithoutCredential(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
		`{"oauthAccount":{"emailAddress":"you@example.com"},"projects":{}}`)
	code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, commonOpts{Format: formatText}, "claude", "main")
	})
	mustExit(t, constants.ExitAuthMissing, code, out)
}

// A snapshot captured before the oauth_account artifact existed still applies:
// the artifact is identity-only, so the switch removes the stale identity cache
// instead of failing, and Claude Code refetches the profile from the applied
// token. Removal must not disturb the other keys of the mixed-state file.
func TestSwitchAppliesSnapshotWithoutIdentityArtifact(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	dir := app.Paths.AccountDir("claude", "main")
	acc, found, err := account.Load(dir)
	if err != nil || !found {
		t.Fatalf("load snapshot: %v %v", found, err)
	}
	delete(acc.Artifacts, "oauth_account")
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}

	seedClaude(t, app, sideToken, "side-uuid")
	enrollClaudeManagedLogins(t, app, "main")
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	identity := readFile(t, filepath.Join(app.Env.Home, ".claude.json"))
	if strings.Contains(identity, "oauthAccount") {
		t.Fatalf("stale identity cache survived the switch: %s", identity)
	}
	if !strings.Contains(identity, `"projects"`) || !strings.Contains(identity, `"firstStartTime"`) {
		t.Fatalf("mixed-state keys lost: %s", identity)
	}
}

func TestStatusAccountsCurrentJSON(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	jsonOpts := commonOpts{Format: formatJSON}
	code, out := captureStdout(t, func() int { return runStatus(ctx, app, jsonOpts) })
	mustExit(t, constants.ExitOK, code, out)
	status := decodeReport[statusReportWire](t, out, "status_report")
	if status.ActiveProfile != nil || len(status.Tools) != len(constants.Tools) {
		t.Fatalf("unexpected status: %s", out)
	}
	if first := status.Tools[0]; first.Tool != "claude" || first.Account != nil {
		t.Fatalf("unexpected tool entry: %s", out)
	}

	code, out = captureStdout(t, func() int { return runAccounts(ctx, app, jsonOpts) })
	mustExit(t, constants.ExitOK, code, out)
	if accounts := decodeReport[accountsReport](t, out, "accounts_report"); len(accounts.Accounts) != 0 {
		t.Fatalf("no account is captured: %s", out)
	}
}

func TestDoctorReportsConfigError(t *testing.T) {
	app := testApp(t, nil)
	app.ConfigErr = errors.New("boom")
	ctx := context.Background()
	jsonOpts := commonOpts{Format: formatJSON}
	code, out := captureStdout(t, func() int { return runDoctor(ctx, app, jsonOpts, "") })
	mustExit(t, constants.ExitError, code, out)
	if report := decodeReport[doctorReportWire](t, out, "doctor_report"); report.OK {
		t.Fatalf("doctor should fail on config error: %s", out)
	}
}

func TestDoctorHealthy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	code, out := captureStdout(t, func() int { return runDoctor(ctx, app, commonOpts{Format: formatText}, "claude") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "claude") || !strings.Contains(out, "no blocking problems") {
		t.Fatalf("unexpected doctor output: %s", out)
	}
}

func TestCaptureWithoutLiveAuth(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitAuthMissing, code, out)
}

func TestSwitchLockBusy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, mainToken, "main-uuid")
	code, _ := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, "")

	enrollClaudeManagedLogins(t, app, "main")
	held, err := lock.Acquire(app.Paths.LocksDir(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitLockBusy, code, out)
}

func TestJSONErrorReport(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	jsonOpts := commonOpts{Format: formatJSON}
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, jsonOpts, "claude", "nope") })
	mustExit(t, constants.ExitNotFound, code, out)
	var report map[string]any
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("error report must be json: %v\n%s", err, out)
	}
	if report["ok"] != false || report["error_code"] != "not_found" {
		t.Fatalf("unexpected error report: %s", out)
	}
}

func TestInitCreatesConfigIdempotently(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int { return runInit(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "Created") {
		t.Fatalf("unexpected: %s", out)
	}
	marker := "# user marker"
	writeFile(t, app.ConfigPath, "version = 1\n"+marker+"\n")
	code, out = captureStdout(t, func() int { return runInit(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "already exists") {
		t.Fatalf("unexpected: %s", out)
	}
	if !strings.Contains(readFile(t, app.ConfigPath), marker) {
		t.Fatal("init must not overwrite an existing config")
	}
}

func TestRollbackUnknownID(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int { return runRollback(ctx, app, opts, "20000101T000000Z") })
	mustExit(t, constants.ExitNotFound, code, out)
}

func TestBackupPruneRetention(t *testing.T) {
	app := testApp(t, nil)
	app.Config.Security.BackupKeep = 1
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, mainToken, "main-uuid")
	code, _ := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, "")
	for i := 0; i < 3; i++ {
		enrollClaudeManagedLogins(t, app, "main")
		code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
		mustExit(t, constants.ExitOK, code, out)
	}
	entries, err := os.ReadDir(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected retention to keep 1 backup, got %d", len(entries))
	}
}

// The entries that build a production App refuse to run in a test binary, where
// they would start real programs.
func TestProductionAppEntriesPanicInATestBinary(t *testing.T) {
	for name, enter := range map[string]func(){
		"productionApp": func() { productionApp("") },
		"RootWithProc":  func() { RootWithProc([]string{"--version"}, newTestProc()) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic in a test binary", name)
				}
			}()
			enter()
		}()
	}
}

// writeExecutable writes script at path as a file its owner may run.
func writeExecutable(t *testing.T, path, script string) {
	t.Helper()
	writeFile(t, path, script)
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
}
