package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func captureClaudeStatusline(input []byte, dir string, now time.Time) (string, error) {
	return formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), now, func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: ""}
	})
}

func TestClaudeStatuslineAccountRouting(t *testing.T) {
	home := t.TempDir()
	p := paths.Resolve(func(string) string { return "" }, home)
	accounts := map[string]string{"main": claudeOAuthAccount("fixture-main", "you@example.com"), "side": claudeOAuthAccount("fixture-side", "you@example.com")}
	for name, identity := range accounts {
		if err := account.Save(p.AccountDir("claude", name), account.Account{Tool: "claude", Name: name, ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(identity))}); err != nil {
			t.Fatal(err)
		}
	}
	pinHome := p.SharedDir("0000000000000000", "claude")
	isolated := p.GlobalIsolatedHomeDir("claude", "side")
	for _, tc := range []struct {
		name, configDir, credDir, runAccount, identity, wantAccount, wantScope, wantReason string
	}{
		{"run -s", "", "", "main", "main", "main", "temporary_shared", "identity_matches"},
		{"run -s inside a pin", pinHome, p.CredStoreDir("claude", "side"), "main", "main", "main", "temporary_shared", "identity_matches"},
		{"pin -s", pinHome, p.CredStoreDir("claude", "side"), "", "side", "side", "account_store", "identity_matches"},
		{"run -i", isolated, p.CredStoreDir("claude", "side"), "", "side", "side", "account_store", "identity_matches"},
		{"pin on the managed login", pinHome, filepath.Join(claudeNativeStoreRoot(p.ClaudeSharedRunDir("side")), managedSourceFirst), "", "side", "side", "managed_login", "identity_matches"},
		{"use -i on the managed login", isolated, filepath.Join(claudeNativeStoreRoot(p.ClaudeSharedRunDir("side")), managedSourceFirst), "", "main", "", "managed_login", "identity_mismatch"},
		{"old pin child after rebind", pinHome, p.CredStoreDir("claude", "side"), "", "main", "", "account_store", "identity_mismatch"},
		{"ordinary shared home without launch ownership", "", "", "", "main", "", "direct_shared", "shared_selection_unavailable"},
		{"unmanaged credential location", isolated, filepath.Join(home, "side"), "", "side", "", "unmanaged_store", "unmanaged_credential_store"},
		{"missing local identity", isolated, p.CredStoreDir("claude", "side"), "", "", "", "account_store", "local_identity_unavailable"},
		{"missing saved identity", isolated, p.CredStoreDir("claude", "beta"), "", "side", "", "account_store", "saved_identity_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identityDir := tc.configDir
			if identityDir == "" {
				identityDir = home
			}
			identity := accounts[tc.identity]
			if identity == "" {
				identity = "null"
			}
			writeFile(t, filepath.Join(identityDir, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, identity))
			values := map[string]string{
				"CLAUDE_CONFIG_DIR": tc.configDir, "CLAUDE_SECURESTORAGE_CONFIG_DIR": tc.credDir,
			}
			env := adapter.Env{Home: home, Getenv: func(key string) string { return values[key] }}
			if tc.runAccount != "" {
				values[constants.EnvKaeClaudeRunAccount] = claudeRunScope(tc.runAccount, env.Getenv)
			}
			var wantDir string
			wantStatus := "unavailable"
			if tc.wantAccount != "" {
				wantDir = p.AccountDir("claude", tc.wantAccount)
				wantStatus = "matched"
			}
			report, held := claudeLaunchAttribution(t.Context(), p, env, "", 0, time.Now(), nil, testNewApp)
			defer held.Release()
			if report.Account != tc.wantAccount || report.Scope != tc.wantScope || report.Reason != tc.wantReason ||
				report.Status != wantStatus || report.dir != wantDir {
				t.Fatalf("account = %q, scope = %q, status = %q, reason = %q, destination = %q", report.Account, report.Scope, report.Status, report.Reason, report.dir)
			}
		})
	}
}

func TestClaudeLaunchDiagnosticThroughRoot(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	t.Setenv("KAE_LANG", "en")
	const tool = constants.ToolClaude
	dir := app.Paths.AccountDir(tool, "main")
	identity := claudeOAuthAccount("IDENTITY-CANARY", "you@example.com")
	digest := claudeadapter.OAuthIdentityDigest([]byte(identity))
	if err := account.Save(dir, account.Account{Tool: tool, Name: "main", ClaudeIdentityDigest: digest}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, identity))
	t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", app.Paths.CredStoreDir(tool, "main"))
	t.Setenv(constants.EnvKaeClaudeRunAccount, "")
	t.Setenv(claudeadapter.EnvCustomOAuthURL, "")
	for _, name := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"ANTHROPIC_UNIX_SOCKET", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "CLAUDE_CODE_HOST_CREDS_FILE", "CLAUDE_CODE_HOST_AUTH_ENV_VAR",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	} {
		t.Setenv(name, "")
	}
	stdin := os.Stdin
	os.Stdin = nil
	t.Cleanup(func() { os.Stdin = stdin })
	for _, tc := range []struct {
		name, envKey, envValue, status, scope, reason, account string
	}{
		{"matched", "", "", "matched", "account_store", "identity_matches", "main"},
		{"authentication override", "ANTHROPIC_API_KEY", "CREDENTIAL-CANARY", "unavailable", "unknown", "authentication_override", ""},
		{"custom OAuth namespace", claudeadapter.EnvCustomOAuthURL, "https://example.invalid", "unavailable", "unknown", "authentication_override", ""},
		{"collapsed credential namespace", claudeadapter.EnvSecureStorageDir, "", "unavailable", "unknown", "authentication_override", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envKey != "" {
				t.Setenv(tc.envKey, tc.envValue)
			}
			if tc.envKey == claudeadapter.EnvSecureStorageDir {
				t.Setenv(constants.EnvKaeClaudeRunAccount, claudeRunScope("main", os.Getenv))
			}
			code, stdout := captureStdout(t, func() int {
				return root([]string{"statusline", tool, "--diagnose", "--json"}, testNewApp)
			})
			report := decodeReport[claudeLaunchReport](t, stdout, "statusline_diagnose_report")
			if code != 0 ||
				report.Account != tc.account || report.Status != tc.status || report.Scope != tc.scope || report.Reason != tc.reason {
				t.Fatalf("diagnostic = %q, exit = %d", stdout, code)
			}
			for _, canary := range []string{"IDENTITY-CANARY", "CREDENTIAL-CANARY", "you@example.com", "https://example.invalid", digest, app.Env.Home} {
				if strings.Contains(stdout, canary) {
					t.Fatalf("diagnostic leaked %q", canary)
				}
			}
			if tc.account == "" && strings.Contains(stdout, `"account"`) {
				t.Fatal("diagnostic named an account without a match")
			}
		})
	}
	_, stdout := captureStdout(t, func() int {
		return root([]string{"statusline", tool, "--diagnose"}, testNewApp)
	})
	if !strings.Contains(stdout, "main matches the local login record") {
		t.Fatalf("human diagnostic = %q", stdout)
	}
	for _, path := range []string{app.Paths.StateFile(), app.Paths.LocksDir(), filepath.Join(dir, "usage-exact.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("diagnostic created %q or could not check it: %v", path, err)
		}
	}
	if !slices.Contains(flagCompletions("statusline"), "--diagnose") {
		t.Fatal("statusline completion omits --diagnose")
	}
}

func TestClaudeDirectStatuslineChecksLastSwitchAndProcessStart(t *testing.T) {
	app := testApp(t, nil)
	const tool = constants.ToolClaude
	held, err := lock.Acquire(app.Paths.LocksDir(), tool)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.saveActive(map[string]string{tool: "side"}, ""); err != nil {
		held.Release()
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		held.Release()
		t.Fatal(err)
	}
	at := st.ClaudeSharedSelection.At
	now := app.Now().Add(time.Second)
	lookup := func(start time.Time, env adapter.Env) string {
		name, reader, _ := claudeDirectStatuslineAccount(t.Context(), app.Paths, env, 42, now, func(_ context.Context, pid int) claudeLaunchTime {
			if pid != 42 {
				t.Fatalf("lookup parent = %d", pid)
			}
			return claudeLaunchTime{earliest: start}
		}, nil)
		defer reader.Release()
		return name
	}
	if got := lookup(at.Add(time.Nanosecond), app.Env); got != "" {
		t.Fatalf("callback during a temporary switch was assigned to %q", got)
	}
	held.Release()
	for _, tc := range []struct {
		test   string
		start  time.Time
		env    adapter.Env
		result string
	}{
		{"before switch", at.Add(-time.Second), app.Env, ""},
		{"new Claude", at.Add(time.Nanosecond), app.Env, "side"},
		{"unrecognised launcher", time.Time{}, app.Env, ""},
		{"different config scope", at.Add(time.Nanosecond), adapter.Env{Getenv: func(string) string { return "/different" }}, ""},
	} {
		t.Run(tc.test, func(t *testing.T) {
			if got := lookup(tc.start, tc.env); got != tc.result {
				t.Fatalf("account = %q, want %q", got, tc.result)
			}
		})
	}
	temporaryStart := at.Add(2 * time.Nanosecond)
	if _, err := app.mutateState(func(st *state.State) {
		st.ClaudeSharedSelection.Temporary = []state.ClaudeTemporaryRun{
			{From: temporaryStart, To: temporaryStart.Add(time.Nanosecond)},
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got := lookup(temporaryStart, app.Env); got != "" {
		t.Fatalf("Claude started during a temporary run was assigned to %q", got)
	}
	// Claude adopts a stored login while it runs (docs/CLI.md § Session
	// adoption after a switch), so a process alive during the temporary run can
	// still answer with that run's login after the store is restored.
	if got := lookup(at.Add(time.Nanosecond), app.Env); got != "" {
		t.Fatalf("Claude running across a temporary run was assigned to %q", got)
	}
	if got := lookup(temporaryStart.Add(2*time.Nanosecond), app.Env); got != "side" {
		t.Fatalf("Claude started after the temporary run ended stopped matching: %q", got)
	}
	if got := lookup(temporaryStart.Add(time.Nanosecond), app.Env); got != "" {
		t.Fatalf("Claude started as the temporary run ended was assigned to %q", got)
	}
}

func TestCaptureClaudeStatuslineWritesNormalizedRecordPrivately(t *testing.T) {
	configDir := t.TempDir()
	input := []byte(`{"session_id":"SESSION-CANARY","transcript_path":"PATH-CANARY","rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}},"model":{"id":"MODEL-CANARY"}}`)
	summary, err := captureClaudeStatusline(input, configDir, time.Unix(1799990000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if summary != "5h 27% (2h46m)" {
		t.Fatalf("summary = %q", summary)
	}
	path := filepath.Join(configDir, "usage-exact.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}` {
		t.Fatalf("record = %s", data)
	}
	for _, canary := range []string{"SESSION-CANARY", "PATH-CANARY", "MODEL-CANARY"} {
		if strings.Contains(string(data), canary) {
			t.Fatalf("record contains %s: %s", canary, data)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestCaptureClaudeStatuslineDoesNotEraseGoodRecord(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "usage-exact.json")
	previous := []byte(`{"schemaVersion":2,"fiveHour":{"usedPercent":17,"resetsAt":1800000000}}`)
	if err := os.WriteFile(path, previous, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{`, `{}`, `{"rate_limits":null}`,
		`{"rate_limits":{"five_hour":{"used_percentage":101,"resets_at":1800000000}}}`,
	} {
		if _, err := captureClaudeStatusline([]byte(input), configDir, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(previous) {
			t.Fatalf("input %s changed record to %s (err %v)", input, got, err)
		}
	}
}

func TestClaudeStatuslineReplacesPriorRecordOutsideDedupeScope(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}`
	cases := []struct {
		name   string
		create func(path, other string) error
	}{
		{"symlink", func(path, other string) error { return os.Symlink(other, path) }},
		{"fifo", func(path, _ string) error { return unix.Mkfifo(path, 0o600) }},
		{"hardlink", func(path, other string) error { return os.Link(other, path) }},
		{"loose mode", func(path, _ string) error {
			if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
				return err
			}
			return os.Chmod(path, 0o644)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "usage-exact.json")
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			otherTime := time.Unix(1600000000, 0)
			if err := os.Chtimes(other, otherTime, otherTime); err != nil {
				t.Fatal(err)
			}
			if err := tc.create(path, other); err != nil {
				t.Fatal(err)
			}
			prior, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := captureClaudeStatusline([]byte(input), dir, time.Now()); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || os.SameFile(prior, info) {
				t.Fatalf("prior record was not replaced by a new private file: %v", info)
			}
			got, err := os.ReadFile(other)
			if err != nil || string(got) != record {
				t.Fatalf("outside file changed: %q, %v", got, err)
			}
			outside, err := os.Stat(other)
			if err != nil || !outside.ModTime().Equal(otherTime) {
				t.Fatalf("outside file mtime changed: %v", err)
			}
		})
	}
}

func TestClaudeStatuslineChecksTheWriteDestination(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":0}}`
	t.Run("normalize parent before checking", func(t *testing.T) {
		base := t.TempDir()
		dest := filepath.Join(base, "target")
		other := t.TempDir()
		for _, dir := range []string{dest, filepath.Join(other, "nested"), filepath.Join(other, "target")} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join(other, "nested"), filepath.Join(base, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "target", "usage-exact.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), base+"/link/../target", time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "usage-exact.json"))
		if err != nil || string(got) != record {
			t.Fatalf("wrong destination: %q, %v", got, err)
		}
	})
	t.Run("final symlink with trailing slash", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "usage-exact.json")
		if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		prior, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), alias+"/", time.Now()); err != nil {
			t.Fatal(err)
		}
		current, err := os.Stat(path)
		if err != nil || os.SameFile(prior, current) {
			t.Fatalf("statusline record was not replaced through the existing writer: %v", err)
		}
	})
}

// TestClaudeStatuslineRefusesWindowsThatContradictTheProvider uses the
// 2026-12-11 observation: a main callback (5h 1% to 06:30:00Z, 7d 0% to
// 2026-12-18T02:00:00Z) reached side's account store while side's verified
// provider response still had its windows open to other resets.
func TestClaudeStatuslineRefusesWindowsThatContradictTheProvider(t *testing.T) {
	home := t.TempDir()
	p := paths.Resolve(func(string) string { return "" }, home)
	generation := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	identities := map[string]string{"main": claudeOAuthAccount("fixture-main", "you@example.com"), "side": claudeOAuthAccount("fixture-side", "you@example.com")}
	for name, identity := range identities {
		if err := account.Save(p.AccountDir("claude", name), account.Account{
			Tool: "claude", Name: name, CapturedAt: generation,
			ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(identity)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	receipt := func(name, responseAt string, windows ...usagelimit.Window) usageEntry {
		response := at(responseAt)
		return usageEntry{
			Tool: "claude", Account: name, Origin: constants.UsageOriginRemote, CapturedAt: generation,
			ObservedAt: response, ResponseAt: response, SnapshotAt: response, ClaudeCaptureVerified: true, Windows: windows,
		}
	}
	fiveHour := func(used float64, reset string) usagelimit.Window {
		return usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: used, ResetsAt: at(reset)}
	}
	sevenDay := func(used float64, reset string) usagelimit.Window {
		return usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: at(reset)}
	}
	sideReceipt := receipt("side", "2026-12-11T04:22:28Z", fiveHour(0, "2026-12-11T06:19:59Z"), sevenDay(33, "2026-12-14T12:59:59Z"))
	mainReceipt := receipt("main", "2026-12-11T04:22:24Z", fiveHour(75, "2026-12-11T06:29:59Z"), sevenDay(13, "2026-12-18T01:59:59Z"))
	unverifiedSide := sideReceipt
	unverifiedSide.ClaudeCaptureVerified = false
	callback := func(windows ...string) []byte {
		return fmt.Appendf(nil, `{"session_id":"7d3c9a52-0b7e-4c41-9a51-2f1d0e6c8b11","rate_limits":{%s}}`, strings.Join(windows, ","))
	}
	window := func(name string, used float64, reset string) string {
		return fmt.Sprintf(`"%s":{"used_percentage":%g,"resets_at":%d}`, name, used, at(reset).Unix())
	}
	mainCallback := callback(window("five_hour", 1, "2026-12-11T06:30:00Z"), window("seven_day", 0, "2026-12-18T02:00:00Z"))
	now := at("2026-12-11T04:22:30Z")
	// The 2026-12-16 observation: main's verified response put its resets
	// 1.0026 s after the whole-second resets of main's own callback.
	jitteredMain := receipt("main", "2026-12-16T05:05:22Z", fiveHour(54, "2026-12-16T06:00:01.002645Z"), sevenDay(92, "2026-12-18T02:00:01.002663Z"))
	earlierMain := receipt("main", "2026-12-16T05:05:22Z", fiveHour(54, "2026-12-16T05:59:58.8Z"))
	for _, tc := range []struct {
		name, account string
		side          usageEntry
		main          *usageEntry // mainReceipt when nil
		input         []byte
		now           time.Time
		recorded      bool
	}{
		{"main callback on side", "side", sideReceipt, nil, mainCallback, now, false},
		{"main weekly window alone on side", "side", sideReceipt, nil, callback(window("seven_day", 0, "2026-12-18T02:00:00Z")), now, false},
		{"main callback on main", "main", sideReceipt, nil, mainCallback, now, true},
		{"side callback on side", "side", sideReceipt, nil, callback(window("five_hour", 0, "2026-12-11T06:20:00Z"), window("seven_day", 33, "2026-12-14T13:00:00Z")), now, true},
		{"side callback after its five-hour reset", "side", sideReceipt, nil, callback(window("five_hour", 2, "2026-12-11T11:20:00Z")), at("2026-12-11T06:20:30Z"), true},
		{"main callback on side with an unverified provider entry", "side", unverifiedSide, nil, mainCallback, now, true},
		{"callback without reset times on side", "side", sideReceipt, nil, callback(`"five_hour":{"used_percentage":1}`, `"seven_day":{"used_percentage":0}`), now, true},
		{
			"main callback within the provider's 1.0026 s reset offset", "main", sideReceipt, &jitteredMain,
			callback(window("five_hour", 4, "2026-12-16T06:00:00Z"), window("seven_day", 77, "2026-12-18T02:00:00Z")), at("2026-12-16T05:10:00Z"), true,
		},
		{
			"main callback 1.2 s after the provider's reset", "main", sideReceipt, &earlierMain,
			callback(window("five_hour", 4, "2026-12-16T06:00:00Z")), at("2026-12-16T05:10:00Z"), true,
		},
		{
			"main callback two seconds before the provider's reset", "main", sideReceipt, &jitteredMain,
			callback(window("five_hour", 4, "2026-12-16T05:59:59Z")), at("2026-12-16T05:10:00Z"), false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			main := mainReceipt
			if tc.main != nil {
				main = *tc.main
			}
			saveUsageCache(p.UsageCacheFile(), usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{tc.side, main}})
			isolated := p.GlobalIsolatedHomeDir("claude", tc.account)
			writeFile(t, filepath.Join(isolated, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, identities[tc.account]))
			values := map[string]string{"CLAUDE_CONFIG_DIR": isolated, "CLAUDE_SECURESTORAGE_CONFIG_DIR": p.CredStoreDir("claude", tc.account)}
			env := adapter.Env{Home: home, Getenv: func(key string) string { return values[key] }}
			record := filepath.Join(p.AccountDir("claude", tc.account), "usage-exact.json")
			if err := os.Remove(record); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			summary, scope, err := claudeStatuslineSummary(t.Context(), p, env, claudeadapter.ParseStatuslineInput(tc.input), tc.now, testNewApp)
			if err != nil || summary == "" || scope != constants.ClaudeLaunchScopeAccountStore {
				t.Fatalf("summary = %q, scope = %q, err = %v", summary, scope, err)
			}
			_, err = os.Stat(record)
			if recorded := err == nil; recorded != tc.recorded {
				t.Fatalf("recorded = %v, want %v (stat error %v)", recorded, tc.recorded, err)
			}
		})
	}
}

// --warning-only records exactly as the plain callback does and prints the
// warning alone; --diagnose, --json and --config do not combine with it.
func TestClaudeStatuslineWarningOnlyThroughRoot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the production environment selects the Keychain driver on macOS only")
	}
	const warning = "no Keychain access in this session; run kae doctor"
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	t.Setenv(constants.EnvKaeClaudeDriver, "")
	const tool = constants.ToolClaude
	dir := app.Paths.AccountDir(tool, "main")
	identity := claudeOAuthAccount("IDENTITY-CANARY", "you@example.com")
	digest := claudeadapter.OAuthIdentityDigest([]byte(identity))
	if err := account.Save(dir, account.Account{Tool: tool, Name: "main", ClaudeIdentityDigest: digest}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, identity))
	t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", app.Paths.CredStoreDir(tool, "main"))
	stubLoginKeychain(t, app, keychainRefused)
	input := filepath.Join(t.TempDir(), "input.json")
	writeFile(t, input, `{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1893456000}}}`)
	receivedAt := regexp.MustCompile(`"receivedAt":"[^"]*"`) // the callback's own time
	run := func(args ...string) (int, string, string) {
		f, err := os.Open(input)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		stdin := os.Stdin
		os.Stdin = f
		defer func() { os.Stdin = stdin }()
		code, stdout := captureStdout(t, func() int { return root(append([]string{"statusline", tool}, args...), sameProc(app)) })
		return code, stdout, receivedAt.ReplaceAllString(readFile(t, filepath.Join(dir, "usage-exact.json")), "")
	}
	plainCode, plain, plainRecord := run()
	if !strings.HasSuffix(plain, warning+"\n") {
		t.Fatalf("plain callback printed %q, want it to end with the warning", plain)
	}
	if err := os.Remove(filepath.Join(dir, "usage-exact.json")); err != nil {
		t.Fatal(err)
	}
	code, stdout, record := run("--warning-only")
	if code != plainCode || stdout != warning+"\n" || record != plainRecord {
		t.Fatalf("exit %d stdout %q record %q, want exit %d stdout %q record %q", code, stdout, record, plainCode, warning+"\n", plainRecord)
	}
	for _, args := range [][]string{{"--warning-only", "--diagnose"}, {"--warning-only", "--json"}, {"--warning-only", "--config", filepath.Join(t.TempDir(), "config.toml")}} {
		if code, stdout := captureStdout(t, func() int { return root(append([]string{"statusline", tool}, args...), sameProc(app)) }); code != constants.ExitUsage || stdout != "" {
			t.Fatalf("%v: exit %d stdout %q, want usage error", args, code, stdout)
		}
	}
	if !slices.Contains(flagCompletions("statusline"), "--warning-only") {
		t.Fatal("statusline completion omits --warning-only")
	}
}
