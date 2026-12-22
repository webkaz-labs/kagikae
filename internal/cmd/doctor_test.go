package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/companion"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
)

// findCheck returns the first check with the given code, or false.
func findCheck(report *doctorReport, code constants.CheckCode) (string, bool) {
	if m, ok := findCheckMessage(report.Checks, code); ok {
		return m.Error(), true
	}
	return "", false
}

// findCheckMessage returns the message of the first check with the given code,
// or false.
func findCheckMessage(checks []adapter.Check, code constants.CheckCode) (l10n.Msg, bool) {
	for _, c := range checks {
		if c.Code == code {
			return c.Message, true
		}
	}
	return l10n.Msg{}, false
}

// An expired snapshot with no refresh token produces a credential_stale
// warn-level check.
func TestDoctorReportsStaleSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "stale") })

	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	msg, ok := findCheck(report, constants.CheckCredentialStale)
	if !ok {
		t.Fatalf("expected a credential_stale check, got %+v", report.Checks)
	}
	// The snapshot is the active account, so the remedy is its re-login.
	if !strings.Contains(msg, "stale") || !strings.Contains(msg, "kae relogin claude") {
		t.Fatalf("stale message should name the account and kae relogin: %q", msg)
	}
	for _, c := range report.Checks {
		if c.Code == constants.CheckCredentialStale && c.Status != constants.StatusWarn {
			t.Fatalf("credential_stale must be warn-level, got %q", c.Status)
		}
	}
}

// The credential Claude Code tombstones after a failed refresh (blank tokens,
// expiresAt 0) reads literally as "no expiry recorded" — kae's most harmless
// state — so it used to be the one snapshot doctor stayed silent about.
func TestDoctorReportsTombstonedSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "dead") })

	msg, ok := findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), constants.CheckCredentialStale)
	if !ok {
		t.Fatal("a tombstoned snapshot must be reported stale")
	}
	if !strings.Contains(msg, "failed token refresh") || !strings.Contains(msg, "kae relogin claude") {
		t.Fatalf("stale message should explain the tombstone and name the login flow: %q", msg)
	}
}

// An expired snapshot that still carries a refresh token is not flagged.
func TestDoctorIgnoresRefreshableSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"r","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "refreshable") })

	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	if _, ok := findCheck(report, constants.CheckCredentialStale); ok {
		t.Fatal("refreshable snapshot must not be flagged stale")
	}
}

// A stored secret item with no snapshot dir is reported as an orphan
// (file backend enumerates).
func TestDoctorReportsSecretOrphan(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()

	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := be.Set(ctx, "claude/ghost/claude_ai_oauth", []byte("orphaned")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(app.Paths.AccountsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := app.Paths.AccountDir("claude", "ghost")
	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	msg, ok := findCheck(report, constants.CheckSecretOrphan)
	if !ok {
		t.Fatalf("expected a secret_orphan check, got %+v", report.Checks)
	}
	if !strings.Contains(msg, "ghost") || !strings.Contains(msg, "kae account rm") {
		t.Fatalf("orphan message should name the account and kae account rm: %q", msg)
	}

	// A store outside the data directory can hold another data directory's account.
	shared := secrettest.NewMem()
	shared.Values["claude/ghost/claude_ai_oauth"] = []byte("orphaned")
	app.backendForTest = listingBackend{MemBackend: shared, dir: t.TempDir()}
	msg, _ = findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), constants.CheckSecretOrphan)
	if !strings.Contains(msg, "claude/ghost") || !strings.Contains(msg, app.displayPath(app.Paths.DataDir)) || strings.Contains(msg, "account rm") {
		t.Fatalf("the finding must name the data directory and no removal: %q", msg)
	}
	app.backendForTest = nil

	// The command it names removes the item, and the finding with it.
	code, out, stderr := captureBoth(t, func() int {
		return cmdAccountRm(ctx, []string{"claude", "ghost"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !strings.Contains(out, "claude/ghost/claude_ai_oauth") || !strings.Contains(out, app.displayPath(dir)) || strings.Contains(out, "orphaned") {
		t.Fatalf("the removal must name the key and the missing directory, not the value: %q", out)
	}
	if msg, ok := findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), constants.CheckSecretOrphan); ok {
		t.Fatalf("the orphan is still reported after its removal: %q", msg)
	}

	// A directory that is there without a record is not a removed account: the finding
	// names it, since kae account rm keeps the items until it is gone.
	if err := be.Set(ctx, "claude/ghost/claude_ai_oauth", []byte("orphaned")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "note"), "x")
	report = buildDoctor(ctx, app, "claude", doctorOptIns{})
	if msg, ok := findCheck(report, constants.CheckSecretOrphan); ok {
		t.Fatalf("a directory without a record must not make an orphan: %q", msg)
	}
	if msg, _ := findCheck(report, constants.CheckAccountUnreadable); !strings.Contains(msg, app.displayPath(dir)) {
		t.Fatalf("the finding must name the directory: %q", msg)
	}

	// A record that cannot be read is to correct, not to remove.
	record := filepath.Join(app.Paths.AccountDir("claude", "ghost"), "account.toml")
	writeFile(t, record, "x\n")
	report = buildDoctor(ctx, app, "claude", doctorOptIns{})
	if msg, ok := findCheck(report, constants.CheckSecretOrphan); ok {
		t.Fatalf("an unreadable record must not make an orphan: %q", msg)
	}
	if msg, _ := findCheck(report, "account_unreadable"); !strings.Contains(msg, app.displayPath(record)) || strings.Contains(msg, "account rm") {
		t.Fatalf("the finding must name the record to correct: %q", msg)
	}
}

// The mirror of the orphan check: a snapshot declaring a payload the backend does
// not have. Applying that account cannot restore the artifact, and nothing
// reported it before — orphanChecks only looks the other way, and on the darwin
// keychain it cannot look at all.
func TestDoctorReportsSecretMissing(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captureClaude(t, app, "main", mainToken)

	acc, found, err := account.Load(app.Paths.AccountDir("claude", "main"))
	if err != nil || !found {
		t.Fatalf("captured snapshot missing: found=%v err=%v", found, err)
	}
	be := testBackend(t, app)
	// Delete the payload behind the snapshot's own ref, leaving the metadata that
	// declares it untouched — the state an interrupted rename or an outside writer
	// leaves behind.
	ref := acc.Artifacts[credentialArtifactName("claude")].SecretRef
	if err := be.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}

	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	msg, ok := findCheck(report, constants.CheckSecretMissing)
	if !ok {
		t.Fatalf("expected a secret_missing check, got %+v", report.Checks)
	}
	if !strings.Contains(msg, "main") || !strings.Contains(msg, "kae add --no-login") {
		t.Fatalf("message should name the snapshot and the re-capture remedy: %q", msg)
	}
}

// The same check must stay silent on a healthy inventory, or every doctor run on
// a working machine reports one finding per captured artifact.
func TestDoctorSilentWhenSnapshotPayloadsPresent(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captureClaude(t, app, "main", mainToken)

	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	if msg, ok := findCheck(report, constants.CheckSecretMissing); ok {
		t.Fatalf("healthy snapshot reported as missing its payload: %q", msg)
	}
}

// Keys of the prefixed namespaces have no snapshot dir by design, so they
// are not orphans. Reading them as <tool>/<account> warned forever on every
// companion binding and env-profile variable, with a remediation
// (`kae account rm companion <profile>`) naming a tool that does not exist.
func TestDoctorIgnoresNonAccountSecretNamespaces(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()

	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		companion.SecretRef("main", "git", "email"),
		envprofile.SecretRef("claude", "main", "API_KEY"),
		backup.SecretRef("20260101T000000Z", "claude", "claude_ai_oauth"),
	}
	for _, key := range keys {
		if err := be.Set(ctx, key, []byte("payload")); err != nil {
			t.Fatal(err)
		}
	}
	report := buildDoctor(ctx, app, "", doctorOptIns{})
	if msg, ok := findCheck(report, constants.CheckSecretOrphan); ok {
		t.Fatalf("no namespace but the account one can be orphaned: %q", msg)
	}
}

// Lead time: a snapshot that still works but whose re-login deadline is inside
// the lead window is reported under its own code, at warn level, naming the
// proactive refresh. credential_stale must stay silent — a consumer filtering on
// that code to find broken accounts must not start matching healthy ones.
func TestDoctorReportsExpiringSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// No refresh token, so the access-token expiry is the login deadline itself
	// (cursor's shape). A refresh-backed one is covered by
	// TestRefreshBackedLoginDeadlineInTheBandWarns.
	seedClaudeOAuth(t, app, endOfLifeClaudeCred(app.Now(), 4*24*time.Hour, "a"))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "soon") })

	report := buildDoctor(ctx, app, "claude", doctorOptIns{})
	msg, ok := findCheck(report, constants.CheckCredentialExpiring)
	if !ok {
		t.Fatalf("expected a credential_expiring check, got %+v", report.Checks)
	}
	if !strings.Contains(msg, "4 day(s)") || !strings.Contains(msg, "kae relogin claude") {
		t.Fatalf("expiring message should name the lead time and the refresh command: %q", msg)
	}
	if _, ok := findCheck(report, constants.CheckCredentialStale); ok {
		t.Fatal("a credential that still works must not also be reported stale")
	}
	for _, c := range report.Checks {
		if c.Code == constants.CheckCredentialExpiring && c.Status != constants.StatusWarn {
			t.Fatalf("credential_expiring must be warn-level, got %q", c.Status)
		}
	}
	// A doctor whose only findings are warnings still exits 0.
	if !report.OK {
		t.Fatal("a warn-level check must not fail the report")
	}
}

// A snapshot with a month left is not the lead window's business.
func TestDoctorIgnoresHealthySnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, refreshBackedClaudeCred(app.Now(), 30*24*time.Hour))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "healthy") })

	if _, ok := findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), constants.CheckCredentialExpiring); ok {
		t.Fatal("a credential with a month left must not be reported as expiring")
	}
}

// Both freshness messages are built from a parsed credential, so both are new
// paths for a token to reach stdout, --json and stderr. AGENTS.md requires a
// redaction test for every new output path; the last one found a real leak.
func TestCredentialFreshnessMessagesNeverCarryTheToken(t *testing.T) {
	const secretToken = "sk-ant-oat01-LEAK-CANARY-ffff"
	const secretRefresh = "refresh-LEAK-CANARY-gggg"
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	for _, tc := range []struct {
		name, oauth string
		wantCode    constants.CheckCode
	}{
		// No refresh token, so the access-token expiry is the deadline and this really
		// does classify as expiring. With a refresh token it would read ok, and this
		// subtest would silently stop covering the path it is named for — which is
		// exactly what happened once, so wantCode below is asserted rather than assumed.
		{
			"expiring", `{"accessToken":"` + secretToken + `","refreshToken":"","expiresAt":%d}`,
			constants.CheckCredentialExpiring,
		},
		{
			"stale", `{"accessToken":"` + secretToken + `","refreshToken":"` + secretRefresh +
				`","expiresAt":1577836800000,"refreshTokenExpiresAt":1577836800000}`,
			constants.CheckCredentialStale,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			payload := tc.oauth
			if strings.Contains(payload, "%d") {
				payload = fmt.Sprintf(payload, app.Now().Add(2*24*time.Hour).UnixMilli())
			}
			seedClaudeOAuth(t, app, payload)
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "canary") })

			// The fixture must actually reach the state this subtest is named for, or
			// the redaction assertions below prove nothing about that path.
			if _, ok := findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), tc.wantCode); !ok {
				t.Fatalf("fixture no longer produces %s; this canary would pass vacuously", tc.wantCode)
			}

			// The human report and the JSON contract, both streams.
			for _, format := range []string{formatText, formatJSON} {
				_, stdout, stderr := captureBoth(t, func() int {
					return runDoctor(ctx, app, commonOpts{Format: format}, "claude")
				})
				for stream, out := range map[string]string{"stdout": stdout, "stderr": stderr} {
					if strings.Contains(out, secretToken) || strings.Contains(out, secretRefresh) {
						t.Fatalf("%s (%s) leaked a credential value: %q", stream, format, out)
					}
				}
			}
			// And the switch-time warning, which is the other consumer.
			seedClaude(t, app, sideToken, "side-uuid")
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
			captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })
			_, stdout, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "canary") })
			if strings.Contains(stdout+stderr, secretToken) || strings.Contains(stdout+stderr, secretRefresh) {
				t.Fatalf("the switch-time warning leaked a credential value: %q / %q", stdout, stderr)
			}
		})
	}
}

// state.json naming an account that has no snapshot: kae believes it applied
// something that does not exist. Several causes reach it (see activeOrphanChecks);
// this test writes the state directly, standing in for all of them, and matches
// what a writer outside kae leaves behind — a smoke run with an un-isolated
// XDG_STATE_HOME did exactly this on 2026-07-31, while doctor reported no problems
// and `kae status` displayed the phantom account.
func TestDoctorReportsAnActiveAccountWithNoSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })

	// Write the state a foreign writer would leave behind.
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	st.Active[constants.ToolClaude] = "ghost"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}

	report := buildDoctor(ctx, app, "", doctorOptIns{})
	msg, ok := findCheck(report, constants.CheckActiveOrphan)
	if !ok {
		t.Fatalf("a dangling active account must be reported, got %+v", report.Checks)
	}
	for _, want := range []string{"claude/ghost", "kae use claude"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q: %q", want, msg)
		}
	}
	for _, c := range report.Checks {
		if c.Code == constants.CheckActiveOrphan && c.Status != constants.StatusWarn {
			t.Fatalf("active_orphan must be warn-level, got %q", c.Status)
		}
	}
	// A real active account is silent, and so is a tool with none recorded.
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	if _, ok := findCheck(buildDoctor(ctx, app, "", doctorOptIns{}), constants.CheckActiveOrphan); ok {
		t.Fatal("a captured active account must not be reported")
	}
	delete(st.Active, constants.ToolClaude)
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	if _, ok := findCheck(buildDoctor(ctx, app, "", doctorOptIns{}), constants.CheckActiveOrphan); ok {
		t.Fatal("no recorded active account is not a finding")
	}
}

// The check needs no secret backend, and an unavailable one is exactly when a user
// is diagnosing — so it must not be wired in behind the backend gate that skips the
// credential-health checks. It was, in its first draft.
func TestActiveOrphanIsReportedWithNoSecretBackend(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	st.Active[constants.ToolClaude] = "ghost"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}

	// keychain on linux is unavailable, so secretBackend() fails and every
	// backend-dependent check is skipped.
	app.Config.Security.SecretBackend = secret.BackendKeychain
	if _, err := app.secretBackend(); err == nil {
		t.Fatal("this test needs an unavailable backend to be meaningful")
	}

	report := buildDoctor(ctx, app, "", doctorOptIns{})
	if _, ok := findCheck(report, constants.CheckActiveOrphan); !ok {
		t.Fatalf("active_orphan must survive an unavailable secret backend, got %+v", report.Checks)
	}
	// And the backend itself is still reported, so the two findings coexist.
	if _, ok := findCheck(report, constants.CheckSecretBackend); !ok {
		t.Fatal("the backend failure must still be reported")
	}
}

// The two ways kae can fail to *read* what it needs, both of which returned
// silently in the first draft — an unreadable state file with no other check
// covering it, and an active account whose own metadata will not parse.
func TestActiveOrphanReportsUnreadableStateAndSnapshot(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	t.Run("unreadable state file", func(t *testing.T) {
		app := testApp(t, nil)
		// Invalid JSON: state.Load surfaces a parse error, which nothing else in
		// doctor looks at (config_valid reflects config.toml only).
		writeFile(t, app.Paths.StateFile(), "{not json")
		msg, ok := findCheck(buildDoctor(ctx, app, "", doctorOptIns{}), constants.CheckActiveOrphan)
		if !ok {
			t.Fatal("an unreadable state.json must be reported by something")
		}
		if !strings.Contains(msg, "could not read") {
			t.Fatalf("message should say what failed: %q", msg)
		}
	})

	t.Run("unreadable active snapshot", func(t *testing.T) {
		app := testApp(t, nil)
		seedClaude(t, app, mainToken, "main-uuid")
		captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
		// The snapshot dir exists and is named by state, but its metadata is corrupt:
		// "found" is false and the error is real, which must not read as "fine".
		writeFile(t, filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml"),
			"this is not toml = = =")
		msg, ok := findCheck(buildDoctor(ctx, app, "", doctorOptIns{}), constants.CheckActiveOrphan)
		if !ok {
			t.Fatal("an unreadable active snapshot must be reported, not skipped")
		}
		if !strings.Contains(msg, "claude/main") || !strings.Contains(msg, "could not be read") {
			t.Fatalf("message should name the account and the failure: %q", msg)
		}
	})
}

// On a platform where the managed relogin cannot run (the fixture is Linux),
// a Claude snapshot's remedy is the global login chosen by active-ness, not
// the named relogin, which would exit 5 there (docs/CLI.md § Recovery
// guidance). Where it runs, the remedy is the named relogin for every account
// (TestClaudeReloginGuidanceNamesTheOneCommand).
func TestDoctorRecoveryGuidanceDelivery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		expiring  bool
		active    bool
		want, not string
	}{
		{"stale active", false, true, "kae relogin claude (captures", "kae relogin claude main"},
		{"expiring active", true, true, "kae relogin claude (captures", "kae relogin claude main"},
		{"stale inactive", false, false, "kae add --restore claude main", "kae relogin claude main"},
		{"expiring inactive", true, false, "kae add --restore claude main", "kae relogin claude main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			lifetime := -time.Hour
			if tc.expiring {
				lifetime = 24 * time.Hour
			}
			seedClaudeOAuth(t, app, endOfLifeClaudeCred(app.Now(), lifetime, mainToken))
			code, out := captureStdout(t, func() int {
				return runCapture(context.Background(), app, commonOpts{Format: formatJSON}, "claude", "main")
			})
			mustExit(t, constants.ExitOK, code, out)
			if !tc.active {
				// Capturing another account makes it the active one.
				seedClaude(t, app, sideToken, "side-uuid")
				code, out := captureStdout(t, func() int {
					return runCapture(context.Background(), app, commonOpts{Format: formatJSON}, "claude", "side")
				})
				mustExit(t, constants.ExitOK, code, out)
			}
			for _, format := range []string{formatText, formatJSON} {
				_, out, diagnostic := captureBoth(t, func() int { return runDoctor(context.Background(), app, commonOpts{Format: format}, "claude") })
				for _, want := range []string{tc.want} {
					if !strings.Contains(out, want) {
						t.Fatalf("missing %q in %s", want, out)
					}
				}
				if strings.Contains(out, tc.not) {
					t.Fatalf("names %q for this account: %s", tc.not, out)
				}
				if strings.Contains(out+diagnostic, mainToken) || strings.Contains(out+diagnostic, sideToken) {
					t.Fatal("credential leaked")
				}
			}
		})
	}
}
