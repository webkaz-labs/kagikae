package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

const (
	plaintextAccessCanary  = "sk-ant-oat01-PLAINTEXT-ACCESS-CANARY"
	plaintextRefreshCanary = "sk-ant-ort01-PLAINTEXT-REFRESH-CANARY"
)

func removeIfPresent(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

// failingGetBackend fails every read, as the Keychain backend does in a session
// without Keychain access.
type failingGetBackend struct{ secret.Backend }

func (failingGetBackend) Get(context.Context, string) ([]byte, bool, error) {
	return nil, false, errors.New("security exit 36")
}

func envWith(inner func(string) string, key, value string) func(string) string {
	return func(name string) string {
		if name == key {
			return value
		}
		return inner(name)
	}
}

func plaintextClaudeCredential(uuid, organization string) string {
	return `{"claudeAiOauth":{"accessToken":"` + plaintextAccessCanary + `","refreshToken":"` + plaintextRefreshCanary +
		`","expiresAt":1893456000000,"scopes":["user:inference","user:profile"],"accountUuid":"` + uuid +
		`","organizationUuid":"` + organization + `"}}`
}

// plaintextFallbackApp captures main and side on linux, where the credential file
// is the primary store, then reads the same home as macOS under the Keychain
// driver, where a file at that path is Claude Code's own fallback.
func plaintextFallbackApp(t *testing.T, envVars map[string]string) *App {
	t.Helper()
	app := testApp(t, envVars)
	ctx := context.Background()
	capture := func(name string) {
		code, out := captureStdout(t, func() int {
			return runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	for _, name := range []string{"main", "side"} {
		seedClaude(t, app, name+"-token", name+"-uuid")
		capture(name)
	}
	// alt records no identity; only its saved credential names its account.
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), plaintextClaudeCredential("alt-uuid", "org-1"))
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"projects":{}}`)
	capture("alt")
	// beta's recorded identity has no organization.
	seedClaude(t, app, "beta-token", "beta-uuid")
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":{"accountUuid":"beta-uuid","emailAddress":"you@example.com"}}`)
	capture("beta")
	removeIfPresent(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"))
	app.Env.GOOS = "darwin"
	return app
}

func TestDoctorPlaintextFallbackNamesOnlyTheMatchingAccount(t *testing.T) {
	const noAttribution = "kae cannot attribute it to an account"
	for _, tc := range []struct {
		name, content, filter, want, store                      string
		envVars                                                 map[string]string
		linux, noBackend, failingGet, absent, statErr, disabled bool
	}{
		{name: "matches by the saved credential", content: plaintextClaudeCredential("alt-uuid", "org-1"), want: "it matches registered account alt"},
		{name: "saved credential of another organization", content: plaintextClaudeCredential("alt-uuid", "org-2"), want: "it matches no registered account"},
		{name: "recorded identity without an organization", content: plaintextClaudeCredential("beta-uuid", "org-9"), want: "it matches registered account beta"},
		{name: "external credential store", content: plaintextClaudeCredential("main-uuid", "org-1"), store: "-external"},
		{name: "explicit real-home config dir", content: plaintextClaudeCredential("main-uuid", "org-1"), store: "-realhome", want: "it matches registered account main"},
		{name: "unreadable store directory", content: plaintextClaudeCredential("main-uuid", "org-1"), statErr: true, want: noAttribution},
		{name: "claude disabled", content: plaintextClaudeCredential("main-uuid", "org-1"), disabled: true},
		{name: "a read the backend fails", content: plaintextClaudeCredential("main-uuid", "org-1"), failingGet: true, want: noAttribution},
		{name: "account credential store", content: plaintextClaudeCredential("side-uuid", "org-1"), store: "side", want: "it matches registered account side"},
		{name: "managed config home", content: plaintextClaudeCredential("main-uuid", "org-1"), store: "-managed"},
		{name: "matches main", content: plaintextClaudeCredential("main-uuid", "org-1"), want: "it matches registered account main"},
		{name: "matches side", content: plaintextClaudeCredential("side-uuid", "org-1"), want: "it matches registered account side"},
		{name: "another organization", content: plaintextClaudeCredential("main-uuid", "org-2"), want: "it matches no registered account"},
		{name: "unregistered account", content: plaintextClaudeCredential("zeta-uuid", "org-1"), want: "it matches no registered account"},
		{name: "no account fields", content: `{"claudeAiOauth":{"accessToken":"` + plaintextAccessCanary + `"}}`, want: noAttribution},
		{name: "not JSON", content: plaintextAccessCanary, want: noAttribution},
		{name: "no secret backend", content: plaintextClaudeCredential("main-uuid", "org-1"), noBackend: true, want: noAttribution},
		{name: "claude filter", content: plaintextClaudeCredential("main-uuid", "org-1"), filter: "claude", want: "it matches registered account main"},
		{name: "other tool filter", content: plaintextClaudeCredential("main-uuid", "org-1"), filter: "codex"},
		{name: "no file", absent: true},
		{name: "file is the primary store on linux", content: plaintextClaudeCredential("main-uuid", "org-1"), linux: true},
		{
			name: "file driver", content: plaintextClaudeCredential("main-uuid", "org-1"),
			envVars: map[string]string{constants.EnvKaeClaudeDriver: constants.DriverValueFile},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, tc.envVars)
			path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			wantPath := "~/.claude/.credentials.json"
			switch tc.store {
			case "-realhome":
				app.Env.Getenv = envWith(app.Env.Getenv, "CLAUDE_CONFIG_DIR", filepath.Join(app.Env.Home, ".claude"))
			case "-external":
				// A credential store outside kae's layout is not one kae keeps in the Keychain alone.
				dir := filepath.Join(app.Env.Home, "external-store")
				app.Env.Getenv = envWith(app.Env.Getenv, "CLAUDE_SECURESTORAGE_CONFIG_DIR", dir)
				path = filepath.Join(dir, ".credentials.json")
			case "-managed":
				// A config dir that is neither the real home nor an account store
				// may hold its own file login on purpose.
				dir := filepath.Join(app.Env.Home, "managed-home")
				app.Env.Getenv = envWith(app.Env.Getenv, "CLAUDE_CONFIG_DIR", dir)
				path = filepath.Join(dir, ".credentials.json")
			case "":
			default:
				dir := app.Paths.CredStoreDir(constants.ToolClaude, tc.store)
				app.Env.Getenv = envWith(app.Env.Getenv, "CLAUDE_SECURESTORAGE_CONFIG_DIR", dir)
				path = filepath.Join(dir, ".credentials.json")
				wantPath = app.displayPath(path)
			}
			if tc.absent {
				removeIfPresent(t, path)
			} else {
				writeFile(t, path, tc.content)
			}
			if tc.linux {
				app.Env.GOOS = "linux"
			}
			if tc.statErr {
				if os.Geteuid() == 0 {
					t.Skip("root reads a mode-0 directory")
				}
				// An entry kae cannot stat counts as present and cannot be read.
				dir := filepath.Dir(path)
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			}
			if tc.disabled {
				disabled := false
				app.Config.Tools = map[string]config.Tool{constants.ToolClaude: {Enabled: &disabled}}
			}
			var be secret.Backend
			if !tc.noBackend {
				var err error
				if be, err = app.secretBackend(); err != nil {
					t.Fatal(err)
				}
				if tc.failingGet {
					be = failingGetBackend{be}
				}
			}
			checks := app.claudePlaintextFallbackChecks(context.Background(), be, nil, tc.filter)
			if tc.want == "" {
				if len(checks) != 0 {
					t.Fatalf("expected no plaintext_fallback check, got %+v", checks)
				}
				return
			}
			if len(checks) != 1 || checks[0].Code != constants.CheckPlaintextFallback ||
				checks[0].Status != constants.StatusWarn || checks[0].Tool != constants.ToolClaude {
				t.Fatalf("expected one plaintext_fallback warning, got %+v", checks)
			}
			msg := checks[0].Message.Error()
			if !strings.Contains(msg, tc.want) || !strings.Contains(msg, wantPath) {
				t.Fatalf("message should name the displayed path and %q: %q", tc.want, msg)
			}
			// Redaction: the file's tokens and identity never reach the output.
			for _, secretValue := range []string{
				plaintextAccessCanary, plaintextRefreshCanary, "main-uuid", "side-uuid", "beta-uuid",
				"org-1", "org-2", "@example.com", app.Env.Home,
			} {
				if strings.Contains(msg, secretValue) {
					t.Errorf("plaintext_fallback message leaked %q: %q", secretValue, msg)
				}
			}
		})
	}
}

// Doctor run from a bound directory still finds the real home's fallback and
// every registered account's store, each as its own finding, and nothing in a
// store outside kae's layout.
func TestDoctorPlaintextFallbackScansEveryKeychainOnlyStore(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	mainStore := app.Paths.CredStoreDir(constants.ToolClaude, "main")
	app.Env.Getenv = envWith(envWith(app.Env.Getenv, "CLAUDE_CONFIG_DIR", filepath.Join(app.Env.Home, "pinned", "config")),
		"CLAUDE_SECURESTORAGE_CONFIG_DIR", mainStore)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), plaintextClaudeCredential("main-uuid", "org-1"))
	writeFile(t, filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, "side"), ".credentials.json"), plaintextClaudeCredential("side-uuid", "org-1"))
	writeFile(t, filepath.Join(app.Env.Home, "external-store", ".credentials.json"), plaintextClaudeCredential("main-uuid", "org-1"))
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	checks := app.claudePlaintextFallbackChecks(context.Background(), be, nil, "")
	var got []string
	for _, check := range checks {
		got = append(got, check.Message.Error())
	}
	want := []string{
		"~/.claude/.credentials.json", "registered account main",
		app.displayPath(filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, "side"), ".credentials.json")), "registered account side",
	}
	if len(got) != 2 || !strings.Contains(got[0], want[0]) || !strings.Contains(got[0], want[1]) ||
		!strings.Contains(got[1], want[2]) || !strings.Contains(got[1], want[3]) {
		t.Fatalf("expected the real home's and side's files, in that order: %q", got)
	}
}

// Two files attribute against the same accounts, and each payload is read once.
func TestDoctorPlaintextFallbackReadsEachPayloadOnce(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), plaintextClaudeCredential("zeta-uuid", "org-1"))
	writeFile(t, filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, "side"), ".credentials.json"), plaintextClaudeCredential("zeta-uuid", "org-1"))
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	counting := &countingBackend{Backend: be, gets: map[string]int{}}
	if checks := app.claudePlaintextFallbackChecks(context.Background(), counting, nil, ""); len(checks) != 2 {
		t.Fatalf("expected two findings, got %+v", checks)
	}
	if len(counting.gets) == 0 {
		t.Fatal("no payload was read")
	}
	for key, n := range counting.gets {
		if n != 1 {
			t.Errorf("%s read %d times", key, n)
		}
	}
}

// An unreadable account list leaves a file unattributed, never unmatched.
func TestDoctorPlaintextFallbackWithoutTheAccountList(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), plaintextClaudeCredential("main-uuid", "org-1"))
	accounts := app.Paths.AccountsDir()
	if err := os.RemoveAll(accounts); err != nil {
		t.Fatal(err)
	}
	writeFile(t, accounts, "not a directory")
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	checks := app.claudePlaintextFallbackChecks(context.Background(), be, nil, "")
	if len(checks) != 1 || !strings.Contains(checks[0].Message.Error(), "kae cannot attribute it to an account") {
		t.Fatalf("expected one unattributed finding, got %+v", checks)
	}
}

// The full report carries the warning without changing its verdict, and the JSON
// encoding carries no secret either.
func TestDoctorPlaintextFallbackLeavesTheVerdict(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	path := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	removeIfPresent(t, path)
	fake := &runnertest.Fake{Stderr: "security: The specified item could not be found in the keychain.\n", Code: 44}
	var without, with *doctorReport
	runner.With(fake, func() { without = buildDoctor(context.Background(), app, "", doctorOptIns{}) })
	writeFile(t, path, plaintextClaudeCredential("main-uuid", "org-1"))
	runner.With(fake, func() { with = buildDoctor(context.Background(), app, "", doctorOptIns{}) })
	if _, found := findCheck(without, constants.CheckPlaintextFallback); found {
		t.Fatalf("no file, yet plaintext_fallback: %+v", without.Checks)
	}
	msg, found := findCheck(with, constants.CheckPlaintextFallback)
	if !found || !strings.Contains(msg, "registered account main") {
		t.Fatalf("expected plaintext_fallback naming main: %+v", with.Checks)
	}
	if with.OK != without.OK {
		t.Fatalf("the warning changed the verdict: ok %v -> %v", without.OK, with.OK)
	}
	code, out := captureStdout(t, func() int { return encodeJSON(with) })
	mustExit(t, constants.ExitOK, code, out)
	for _, secretValue := range []string{plaintextAccessCanary, plaintextRefreshCanary, "main-uuid", "org-1"} {
		if strings.Contains(out, secretValue) {
			t.Errorf("doctor JSON leaked %q", secretValue)
		}
	}
}

// The account listing and every watch snapshot carry the paths of the doctor's
// plaintext_fallback files, found by lstat alone: nothing read from a file
// reaches either JSON report, and the caller's own CLAUDE_CONFIG_DIR, another
// configuration directory, is not one of the stores looked at.
func TestClaudePlaintextFallbackPathsInListingAndWatch(t *testing.T) {
	app := plaintextFallbackApp(t, nil)
	home := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	side := filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, "side"), ".credentials.json")
	external := filepath.Join(app.Env.Home, "external-store", ".credentials.json")
	app.Env.Getenv = envWith(app.Env.Getenv, "CLAUDE_CONFIG_DIR", filepath.Dir(external))
	fake := &runnertest.Fake{Stderr: "security: The specified item could not be found in the keychain.\n", Code: 44}
	for _, tc := range []struct {
		name  string
		files []string
		want  []string
	}{
		{name: "no plaintext file", want: []string{}},
		{name: "real home first, then an account store", files: []string{side, home, external}, want: []string{home, side}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, path := range []string{home, side, external} {
				removeIfPresent(t, path)
			}
			for _, path := range tc.files {
				writeFile(t, path, plaintextClaudeCredential("zeta-uuid", "org-9"))
			}
			var listing string
			var snapshot quotaSnapshot
			runner.With(fake, func() {
				var code int
				code, listing = captureStdout(t, func() int {
					return runLsAccountWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, true)
				})
				mustExit(t, constants.ExitOK, code, listing)
				var err error
				if snapshot, err = app.localQuotaSnapshot(t.Context(), &sharedUsageOwners{}); err != nil {
					t.Fatal(err)
				}
			})
			var report struct {
				Paths *[]string `json:"claude_plaintext_fallback"`
			}
			if err := json.Unmarshal([]byte(listing), &report); err != nil || report.Paths == nil || !slices.Equal(*report.Paths, tc.want) {
				t.Fatalf("listing paths = %v (%v), want %q", report.Paths, err, tc.want)
			}
			if got := snapshot.ClaudePlaintextFallback; got == nil || !slices.Equal(*got, tc.want) {
				t.Fatalf("watch snapshot paths = %v, want %q", got, tc.want)
			}
			encoded, err := json.Marshal(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			for _, secretValue := range []string{plaintextAccessCanary, plaintextRefreshCanary, "zeta-uuid", "org-9"} {
				if strings.Contains(listing, secretValue) || strings.Contains(string(encoded), secretValue) {
					t.Errorf("a report leaked %q", secretValue)
				}
			}
		})
	}
}

// A plaintext credential in the launch's credential base dir leaves every
// attributable scope unattributed on macOS under the Keychain driver, and only
// there.
func TestClaudeStatuslineLeavesAPlaintextFallbackUnattributed(t *testing.T) {
	home := t.TempDir()
	p := paths.Resolve(func(string) string { return "" }, home)
	identity := claudeOAuthAccount("fixture-main", "you@example.com")
	if err := account.Save(p.AccountDir("claude", "main"), account.Account{
		Tool: "claude", Name: "main",
		ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(identity)),
	}); err != nil {
		t.Fatal(err)
	}
	pinHome := p.SharedDir("0000000000000000", "claude")
	store := p.CredStoreDir("claude", "main")
	for _, tc := range []struct {
		name, goos, configDir, credDir, runAccount, fileDir, config, driverEnv, wantScope, wantReason string
	}{
		{"run -s", "darwin", "", "", "main", filepath.Join(home, ".claude"), "", "", "temporary_shared", "plaintext_credential_present"},
		{"run -s without a file", "darwin", "", "", "main", "", "", "", "temporary_shared", "identity_matches"},
		{"pin -s store", "darwin", pinHome, store, "", store, "", "", "account_store", "plaintext_credential_present"},
		{"file outside the store", "darwin", pinHome, store, "", filepath.Join(home, ".claude"), "", "", "account_store", "identity_matches"},
		{"direct shared launch", "darwin", "", "", "", filepath.Join(home, ".claude"), "", "", "direct_shared", "plaintext_credential_present"},
		{"linux file store", "linux", "", "", "main", filepath.Join(home, ".claude"), "", "", "temporary_shared", "identity_matches"},
		{"file driver from the environment", "darwin", "", "", "main", filepath.Join(home, ".claude"), "", "file", "temporary_shared", "identity_matches"},
		{"file driver from the configuration", "darwin", "", "", "main", filepath.Join(home, ".claude"), "[tools.claude]\ndriver = \"file\"\n", "", "temporary_shared", "identity_matches"},
		{"explicit real-home config dir", "darwin", filepath.Join(home, ".claude"), "", "", filepath.Join(home, ".claude"), "", "", "direct_shared", "plaintext_credential_present"},
		{"managed config home", "darwin", filepath.Join(home, "managed-home"), "", "main", filepath.Join(home, "managed-home"), "", "", "temporary_shared", "identity_matches"},
		{"unreadable configuration", "darwin", "", "", "main", filepath.Join(home, ".claude"), "[tools.claude\n", "", "temporary_shared", "plaintext_credential_present"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identityDir := tc.configDir
			if identityDir == "" {
				identityDir = home
			}
			writeFile(t, filepath.Join(identityDir, ".claude.json"), `{"oauthAccount":`+identity+`}`)
			for _, dir := range []string{filepath.Join(home, ".claude"), store} {
				removeIfPresent(t, filepath.Join(dir, ".credentials.json"))
			}
			if tc.fileDir != "" {
				writeFile(t, filepath.Join(tc.fileDir, ".credentials.json"), plaintextClaudeCredential("fixture-main", "org-1"))
			}
			removeIfPresent(t, p.ConfigFile())
			if tc.config != "" {
				writeFile(t, p.ConfigFile(), tc.config)
			}
			values := map[string]string{
				"CLAUDE_CONFIG_DIR": tc.configDir, "CLAUDE_SECURESTORAGE_CONFIG_DIR": tc.credDir,
				constants.EnvKaeClaudeDriver: tc.driverEnv,
			}
			env := adapter.Env{GOOS: tc.goos, Home: home, Getenv: func(key string) string { return values[key] }}
			if tc.runAccount != "" {
				values[constants.EnvKaeClaudeRunAccount] = claudeRunScope(tc.runAccount, env.Getenv)
			}
			report, held := claudeLaunchAttribution(t.Context(), p, env, "", 0, time.Now(), nil, testNewApp)
			defer held.Release()
			if report.Scope != tc.wantScope || report.Reason != tc.wantReason {
				t.Fatalf("scope = %q, reason = %q, want %q, %q", report.Scope, report.Reason, tc.wantScope, tc.wantReason)
			}
			if tc.wantReason == "plaintext_credential_present" && (report.Status != "unavailable" || report.Account != "" || report.dir != "") {
				t.Fatalf("a plaintext fallback must leave the callback unattributed: %+v", report)
			}
		})
	}
}

// kae use claude warns of a plaintext Claude credential before it applies the
// switch, from an lstat alone (docs/CLI.md § kae use): on stderr for a real
// switch, in the dry-run report, and in the JSON warnings; also in the --auto
// hook form, like every switch warning; and it never changes the exit code or names a secret.
func TestSwitchWarnsOfPlaintextClaudeCredential(t *testing.T) {
	const warning = "a plaintext Claude credential is at %s; Claude started without Keychain access runs on it instead of the selected account"
	for _, tc := range []struct {
		name, store string // store: "" is the real home's ~/.claude, else the target account's store
		absent      bool
		opts        commonOpts
		wantErr     bool // the warning rides stderr (a real text switch)
		wantOut     bool // the warning rides stdout (a dry-run report or JSON)
	}{
		{name: "real home file", opts: commonOpts{Format: formatText}, wantErr: true},
		{name: "target account store file", store: "main", opts: commonOpts{Format: formatText}, wantErr: true},
		{name: "another account's store is not the target's", store: "side", opts: commonOpts{Format: formatText}},
		{name: "no file", absent: true, opts: commonOpts{Format: formatText}},
		{name: "dry-run", opts: commonOpts{Format: formatText, DryRun: true}, wantOut: true},
		{name: "json", opts: commonOpts{Format: formatJSON}, wantErr: true, wantOut: true},
		{name: "auto hook", opts: commonOpts{Format: formatText, ResidentHook: true}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sim := &keychainSim{present: true, account: "me", payload: `{"claudeAiOauth":{"accessToken":"` + mainToken + `"}}`}
			runner.With(sim, func() {
				app := testApp(t, map[string]string{"USER": "me"})
				app.Env.GOOS = "darwin"
				ctx := context.Background()
				for _, name := range []string{"main", "side"} {
					if code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, name) }); code != constants.ExitOK {
						t.Fatalf("capture %s: %s", name, out)
					}
				}
				path, want := filepath.Join(app.Env.Home, ".claude", ".credentials.json"), "~/.claude/.credentials.json"
				if tc.store != "" {
					path = filepath.Join(app.Paths.CredStoreDir(constants.ToolClaude, tc.store), ".credentials.json")
					want = app.displayPath(path)
				}
				if !tc.absent {
					writeFile(t, path, plaintextClaudeCredential("alt-uuid", "org-1"))
				}
				code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, tc.opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)
				line := fmt.Sprintf(warning, want)
				if got := strings.Contains(stderr, "kae: warning: claude: "+line); got != tc.wantErr {
					t.Errorf("stderr warning = %v, want %v: %q", got, tc.wantErr, stderr)
				}
				if got := strings.Contains(out, line); got != tc.wantOut {
					t.Errorf("stdout warning = %v, want %v: %q", got, tc.wantOut, out)
				}
				for _, secret := range []string{plaintextAccessCanary, plaintextRefreshCanary, "alt-uuid", "org-1"} {
					if strings.Contains(out+stderr, secret) {
						t.Errorf("output carries %q: %q %q", secret, out, stderr)
					}
				}
			})
		})
	}
}
