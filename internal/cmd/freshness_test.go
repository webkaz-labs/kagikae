package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// seedClaudeOAuth writes a claude credential with an explicit oauth object so
// freshness fields (expiresAt, refreshToken) can be exercised.
func seedClaudeOAuth(t *testing.T, app *App, oauthObject string) {
	t.Helper()
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		`{"claudeAiOauth":`+oauthObject+`}`)
}

func claudeCreds(t *testing.T, app *App) string {
	t.Helper()
	return readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"))
}

// A kae use A -> B -> A round trip re-applies the token that was live when A was
// switched away (recaptured), not the original captured token.
func TestSwitchAwayRecapturesRefreshedToken(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture main: %s", out)
	}
	seedClaude(t, app, sideToken, "side-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") }); code != constants.ExitOK {
		t.Fatalf("capture side: %s", out)
	}

	// Switch to main, then simulate claude rotating its token in-tool.
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("switch to main: %s", out)
	}
	const refreshed = "sk-ant-oat01-WORK-REFRESHED-cccc"
	seedClaude(t, app, refreshed, "main-uuid")

	// Switch away: the recapture must take main's live (refreshed) token first.
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") }); code != constants.ExitOK {
		t.Fatalf("switch to side: %s", out)
	}
	// Switch back: the refreshed token must come back, not the original.
	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("switch back to main: %s", out)
	}
	creds := claudeCreds(t, app)
	if !strings.Contains(creds, refreshed) {
		t.Fatalf("switch-back did not apply the recaptured token: %s", creds)
	}
	if strings.Contains(creds, mainToken) {
		t.Fatalf("stale original token re-applied: %s", creds)
	}
}

// When the live store still matches the snapshot, a switch away leaves the
// snapshot untouched (the token round-trips unchanged through A->B->A).
func TestSwitchAwaySkipsRecaptureWhenMatching(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })

	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	// No in-tool change: live still equals main's snapshot.
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })

	creds := claudeCreds(t, app)
	if !strings.Contains(creds, mainToken) {
		t.Fatalf("matching round-trip corrupted the token: %s", creds)
	}
}

// Switching to an account whose snapshot is expired with no refresh token
// warns and names kae add, but still proceeds.
func TestSwitchToExpiredSnapshotWarns(t *testing.T) {
	// The switch makes the target active, so its remedy is the active re-login; a
	// dry-run makes nothing active, so it names the inactive account's login —
	// unless the target already is the active account.
	for _, tc := range []struct {
		dryRun, alreadyActive bool
		want, avoid           string
	}{
		{false, false, "kae relogin claude", "--restore"},
		{true, false, "kae add --restore claude stale", "kae relogin"},
		{true, true, "kae relogin claude", "--restore"},
	} {
		t.Run(fmt.Sprintf("dry-run=%v/already-active=%v", tc.dryRun, tc.alreadyActive), func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatText}

			// expiresAt 2020-01-01 (past app.Now of 2026), no refresh token.
			seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"","expiresAt":1577836800000}`)
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "stale") })
			// A fresh current account so the switch actually moves away from it.
			seedClaude(t, app, sideToken, "side-uuid")
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
			captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })
			if tc.alreadyActive {
				captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "stale") })
			}

			opts.DryRun = tc.dryRun
			report, err := buildSwitch(ctx, app, opts, "claude", "stale")
			if err != nil {
				t.Fatalf("switch to stale must proceed, got error: %v", err)
			}
			warnings := strings.Join(l10ntest.English(report.Results[0].Warnings), " | ")
			if !strings.Contains(warnings, "expired") || !strings.Contains(warnings, tc.want) || strings.Contains(warnings, tc.avoid) {
				t.Fatalf("expected a stale warning naming %q, got: %q", tc.want, warnings)
			}
		})
	}
}

// The predicate the switch-time stale warning and doctor's credential_stale
// share. The load-bearing rows are the last two: a refresh
// token that has itself expired, and a credential the tool tombstoned, both used
// to silence the warning completely.
func TestNeedsRelogin(t *testing.T) {
	now := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	cases := []struct {
		name string
		info freshness.Info
		want bool
	}{
		{"not datable", freshness.Info{}, false},
		{"still valid", freshness.Info{Known: true, ExpiresAt: future}, false},
		{"undated", freshness.Info{Known: true}, false},
		{"expired, refresh with no published expiry", freshness.Info{Known: true, ExpiresAt: past, HasRefresh: true}, false},
		{"expired, refresh still valid", freshness.Info{Known: true, ExpiresAt: past, HasRefresh: true, RefreshExpiresAt: future}, false},
		{"expired, no refresh", freshness.Info{Known: true, ExpiresAt: past}, true},
		{"expired, refresh expired too", freshness.Info{Known: true, ExpiresAt: past, HasRefresh: true, RefreshExpiresAt: past}, true},
		{"tombstoned by the tool", freshness.Info{Known: true, Revoked: true}, true},
		// Both sides of the decision must treat "exactly now" the same way, or a
		// credential expiring on the tick reads as usable while its refresh token
		// reads as dead.
		{"access expires exactly now, no refresh", freshness.Info{Known: true, ExpiresAt: now}, true},
		{"refresh expires exactly now", freshness.Info{Known: true, ExpiresAt: past, HasRefresh: true, RefreshExpiresAt: now}, true},
		// No refresh token, but a refresh expiry left behind in the payload. claude
		// reads HasRefresh from `refreshToken` and RefreshExpiresAt from
		// `refreshTokenExpiresAt` independently, so a blanked token can sit next to a
		// stale future number — and letting that number extend the deadline made a
		// dead credential with no recovery path read as good for another month.
		{"no refresh token, future refresh expiry left over", freshness.Info{
			Known: true, ExpiresAt: past, RefreshExpiresAt: future,
		}, true},
		// The mirror image: no access-token expiry recorded means "no expiry", and a
		// past refresh expiry must not conjure a deadline the access token never had.
		{"no access expiry, past refresh expiry left over", freshness.Info{
			Known: true, RefreshExpiresAt: past,
		}, false},
	}
	for _, c := range cases {
		if got := needsRelogin(c.info, now); got != c.want {
			t.Errorf("%s: needsRelogin = %v, want %v", c.name, got, c.want)
		}
	}
}

// An expired refresh token no longer counts as a recovery path, and the
// warning must name the tool's own login flow — re-capturing a dead credential
// only writes it back into the snapshot.
func TestSwitchToExpiredRefreshTokenWarns(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// access expired 2020, refresh token expired 2021 (app.Now is 2026).
	seedClaudeOAuth(t, app,
		`{"accessToken":"old","refreshToken":"r","expiresAt":1577836800000,"refreshTokenExpiresAt":1609459200000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "stale") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	report, err := buildSwitch(ctx, app, opts, "claude", "stale")
	if err != nil {
		t.Fatalf("switch to stale must proceed, got error: %v", err)
	}
	warnings := strings.Join(l10ntest.English(report.Results[0].Warnings), " | ")
	for _, want := range []string{"refresh token expired", "confirm account stale", "kae relogin claude"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("stale warning should contain %q, got: %q", want, warnings)
		}
	}
}

// A credential the tool itself emptied (the tombstone a failed refresh
// leaves) reads as "no expiry recorded", so it used to be the one state kae never
// warned about.
func TestSwitchToTombstonedSnapshotWarns(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "dead") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	report, err := buildSwitch(ctx, app, opts, "claude", "dead")
	if err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(l10ntest.English(report.Results[0].Warnings), " | ")
	if !strings.Contains(warnings, "failed token refresh") || !strings.Contains(warnings, "kae relogin claude") {
		t.Fatalf("expected a tombstone warning naming the login flow, got: %q", warnings)
	}
	if strings.Contains(warnings, "0001-01-01") {
		t.Fatalf("a tombstone has no meaningful expiry to print: %q", warnings)
	}
}

// An expired snapshot that still carries a refresh token proceeds with no
// warning — the tool self-refreshes.
func TestSwitchToExpiredWithRefreshNoWarning(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"r","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "refreshable") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	report, err := buildSwitch(ctx, app, opts, "claude", "refreshable")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range report.Results[0].Warnings {
		if strings.Contains(w.Error(), "expired") {
			t.Fatalf("refreshable account must not warn, got: %q", w)
		}
	}
}

// captureBoth runs fn with both streams captured, so a switch's stdout report and
// its stderr warnings can be asserted separately.
func captureBoth(t *testing.T, run func() int) (code int, stdout, stderr string) {
	t.Helper()
	_, stderr = captureStderr(t, func() int {
		code, stdout = captureStdout(t, run)
		return code
	})
	return code, stdout, stderr
}

// `claude /login` outside kae rewrites accountUuid/emailAddress
// unconditionally, so afterwards the live identity names the *new* account while
// kae's active account is still the old one. Recapturing there would file the new
// credential under the old account's name and identity — and nothing offline can
// find that afterwards, because the access token is opaque.
func TestSwitchAwaySkipsRecaptureAfterOutsideLogin(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaude(t, app, mainToken, "main-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })

	// Someone ran the tool's own login flow and landed on the other account.
	const outside = "sk-ant-oat01-OUTSIDE-LOGIN-dddd"
	seedClaude(t, app, outside, "side-uuid")

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(stderr, "outside kae") {
		t.Errorf("expected a warning that the live login is not kae's: %q", stderr)
	}
	for _, pii := range []string{"side-uuid", "main-uuid", "@example.com", outside} {
		if strings.Contains(stderr, pii) {
			t.Errorf("identity/credential value %q must not reach stderr: %q", pii, stderr)
		}
	}

	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	creds := claudeCreds(t, app)
	if !strings.Contains(creds, mainToken) || strings.Contains(creds, outside) {
		t.Fatalf("an outside login was filed under the previously active account: %s", creds)
	}
}

// A live credential can *exist* and still be unusable — claude writes a
// blanked payload over it when a refresh fails — so the logged-out guard passes
// and recapture would overwrite a snapshot that was still good, irrecoverably
// (the switch's backup reads the same dead live store).
func TestSwitchAwaySkipsRecaptureWhenLiveCredentialIsDead(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// expiresAt 2027-01-15, well after app.Now (2026-06-11).
	seedClaudeOAuth(t, app, `{"accessToken":"main-live","refreshToken":"r","expiresAt":1800000000000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	seedClaudeOAuth(t, app, `{"accessToken":"side-live","refreshToken":"r","expiresAt":1800000000000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })

	// A refresh failed: claude tombstoned the live credential in place.
	seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(stderr, "needs a re-login") {
		t.Errorf("expected a warning that the live credential is dead: %q", stderr)
	}

	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })
	creds := claudeCreds(t, app)
	if !strings.Contains(creds, "main-live") {
		t.Fatalf("a dead live credential overwrote a usable snapshot: %s", creds)
	}
}

// Delivery: the warning has to arrive on stderr and before the apply. On
// stdout after the fact it vanished through a pipe and, under bare
// `kae use --quiet`, was never printed at all.
func TestStaleWarningGoesToStderrNotStdout(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "stale") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	code, stdout, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "stale") })
	mustExit(t, constants.ExitOK, code, stdout)
	if !strings.Contains(stderr, "kae: warning: claude: snapshot credential is stale") {
		t.Errorf("stale warning missing from stderr: %q", stderr)
	}
	if strings.Contains(stdout, "warning") {
		t.Errorf("the warning must not also ride the stdout report: %q", stdout)
	}
	if !strings.Contains(stdout, "Switched claude -> stale") {
		t.Errorf("success report lost: %q", stdout)
	}
}

// Delivery: --quiet suppresses the success report, never a warning — and this
// is the form `kae mise init --auto` puts in the enter hook, so it was the case
// where the warning was completely invisible. The exit code stays 0.
func TestQuietBareUseStillWarns(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	app.Config.Profiles = map[string]config.Profile{
		"stale":   {Accounts: map[string]string{constants.ToolClaude: "stale"}},
		"current": {Accounts: map[string]string{constants.ToolClaude: "current"}},
	}

	seedClaudeOAuth(t, app, `{"accessToken":"old","refreshToken":"","expiresAt":1577836800000}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "stale") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	code, stdout, stderr := captureBoth(t, func() int {
		return runUseBare(ctx, app, opts, false, "stale", true)
	})
	mustExit(t, constants.ExitOK, code, stdout)
	if stdout != "" {
		t.Errorf("--quiet must stay silent on stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "snapshot credential is stale") {
		t.Errorf("--quiet dropped the warning: %q", stderr)
	}
}

// Delivery: a profile switch fans out over several tools, so the per-tool
// lines close with one roll-up naming them.
func TestWarnBeforeApplyRollsUpMultipleTools(t *testing.T) {
	results := []switchResult{
		{Tool: "claude", Warnings: []l10n.Msg{msgf("snapshot credential is stale: reason")}},
		{Tool: "codex", Warnings: []l10n.Msg{msgf("snapshot credential is stale: reason")}},
	}
	_, stderr := captureStderr(t, func() int {
		warnBeforeApply(results, []string{"claude", "codex"})
		return 0
	})
	for _, want := range []string{
		"kae: warning: claude: snapshot credential is stale",
		"kae: warning: codex: snapshot credential is stale",
		"2 tools need a re-login before use: claude, codex",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("missing %q in:\n%s", want, stderr)
		}
	}

	// One stale tool already said it once; no roll-up.
	_, single := captureStderr(t, func() int {
		warnBeforeApply(results[:1], []string{"claude"})
		return 0
	})
	if strings.Contains(single, "need a re-login before use") {
		t.Errorf("single-tool switch must not repeat itself: %q", single)
	}
}

// The lead-time band, on the one classifier that owns it. The load-bearing rows
// are the "unknown" ones — a refresh token whose expiry the payload does not
// publish (codex, opencode), and a not-datable payload — where a zero
// RefreshExpiresAt read as "never expires" would put every such account
// permanently in the band or permanently out of it by accident. An unknown
// deadline must produce no state at all, never "ok": that would claim knowledge
// kae does not have.
func TestCredentialStateAtBands(t *testing.T) {
	now := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	in := now.Add(5 * 24 * time.Hour)   // inside the band
	out := now.Add(30 * 24 * time.Hour) // beyond it
	edge := now.Add(reloginLeadTime)    // exactly on the boundary
	cases := []struct {
		name string
		info freshness.Info
		want string
	}{
		{"not datable", freshness.Info{}, ""},
		{"no expiry recorded", freshness.Info{Known: true}, ""},
		{"no refresh, expiring inside the band", freshness.Info{Known: true, ExpiresAt: in}, string(constants.CredentialExpiring)},
		{"no refresh, expiring beyond the band", freshness.Info{Known: true, ExpiresAt: out}, string(constants.CredentialOK)},
		{"no refresh, exactly on the boundary", freshness.Info{Known: true, ExpiresAt: edge}, string(constants.CredentialExpiring)},
		{"already past the deadline", freshness.Info{Known: true, ExpiresAt: now.Add(-time.Hour)}, string(constants.CredentialStale)},
		{"deadline exactly now", freshness.Info{Known: true, ExpiresAt: now}, string(constants.CredentialStale)},
		{"tombstoned", freshness.Info{Known: true, Revoked: true}, string(constants.CredentialStale)},
		// The deadline is the refresh token's, not the access token's: an access token
		// expiring in an hour is the normal state of a healthy credential.
		{"access expires soon, refresh far away", freshness.Info{
			Known: true, ExpiresAt: now.Add(time.Hour), HasRefresh: true, RefreshExpiresAt: out,
		}, string(constants.CredentialOK)},
		// The refresh expiry is the *login's* absolute deadline, not a rolling window,
		// so a credential whose refresh token dies inside the band is genuinely about
		// to need a login and is reported. An expired access token alongside it is
		// normal — that one rolls forward on every refresh.
		{"access expired, refresh inside the band", freshness.Info{
			Known: true, ExpiresAt: now.Add(-time.Hour), HasRefresh: true, RefreshExpiresAt: in,
		}, string(constants.CredentialExpiring)},
		{"refresh-backed, deadline hours away", freshness.Info{
			Known: true, ExpiresAt: now.Add(-time.Hour), HasRefresh: true, RefreshExpiresAt: now.Add(6 * time.Hour),
		}, string(constants.CredentialExpiring)},
		// The refresh token's own deadline already past — the login is over. Covered
		// here rather than by a second capture-and-doctor cycle in the integration
		// test below, which is what it used to cost.
		{"refresh-backed, deadline already passed", freshness.Info{
			Known: true, ExpiresAt: now.Add(-time.Hour), HasRefresh: true, RefreshExpiresAt: now.Add(-time.Hour),
		}, string(constants.CredentialStale)},
		// A refresh token with no published expiry: unknowable, so no state. Reading
		// the zero as "far future" or as "expired" would both be inventions.
		{"refresh with no published expiry, access soon", freshness.Info{
			Known: true, ExpiresAt: in, HasRefresh: true,
		}, ""},
		{"refresh with no published expiry, access past", freshness.Info{
			Known: true, ExpiresAt: now.Add(-time.Hour), HasRefresh: true,
		}, ""},
		// A refresh expiry with no refresh token behind it must not move the deadline
		// out of the band (silencing a credential that is already dead) nor into it
		// when the access token records no expiry at all.
		{"no refresh token, future refresh expiry left over", freshness.Info{
			Known: true, ExpiresAt: now.Add(-time.Hour), RefreshExpiresAt: in,
		}, string(constants.CredentialStale)},
		{"no access expiry, refresh expiry left over", freshness.Info{
			Known: true, RefreshExpiresAt: in,
		}, ""},
	}
	for _, c := range cases {
		got := credentialStateAt(c.info, now)
		if got.State != constants.CredentialState(c.want) {
			t.Errorf("%s: state = %q, want %q", c.name, got.State, c.want)
		}
		// A judged state must carry the deadline it was judged against — except the
		// tombstone, which is past every deadline with none to name.
		wantStamp := c.want != "" && !c.info.Revoked
		if hasStamp := !got.ReloginBy.IsZero(); hasStamp != wantStamp {
			t.Errorf("%s: ReloginBy set = %v, want %v", c.name, hasStamp, wantStamp)
		}
		// The states must stay consistent with the boundary they claim.
		switch got.State {
		case constants.CredentialStale:
			if !c.info.Revoked && got.ReloginBy.After(now) {
				t.Errorf("%s: stale but the deadline is in the future", c.name)
			}
		case constants.CredentialExpiring, constants.CredentialOK:
			if !got.ReloginBy.After(now) {
				t.Errorf("%s: %s but the deadline has passed", c.name, got.State)
			}
		}
	}
	// needsRelogin is the other predicate on the same deadline; the two must never
	// call the same credential both stale and still-usable.
	for _, c := range cases {
		stale := credentialStateAt(c.info, now).State == constants.CredentialStale
		if stale != needsRelogin(c.info, now) {
			t.Errorf("%s: credentialStateAt and needsRelogin disagree", c.name)
		}
	}
}

// Lead time: switching to an account whose deadline is a real end of life and
// days away must say so, name `kae add --restore` (the one command that refreshes it
// without disturbing the login that is live now), and — unlike the stale warning —
// must not be counted among the tools that "need a re-login before use", because
// this switch works today.
//
// The credential carries **no refresh token**, which is what makes its access-token
// expiry the whole deadline (cursor's shape). A refresh-backed one is judged the same
// way, on its login deadline (`refreshTokenExpiresAt`) rather than this access-token
// expiry; TestRefreshBackedLoginDeadlineInTheBandWarns covers that side.
func TestSwitchToExpiringSnapshotWarnsWithLeadTime(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, endOfLifeClaudeCred(app.Now(), 3*24*time.Hour, "a"))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "soon") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	code, stdout, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "soon") })
	mustExit(t, constants.ExitOK, code, stdout)
	if !strings.Contains(stderr, "needs an interactive re-login in 3 day(s)") {
		t.Errorf("lead-time notice missing or not counting days: %q", stderr)
	}
	if !strings.Contains(stderr, "kae relogin claude") || strings.Contains(stderr, "--restore") {
		t.Errorf("lead-time notice must name the proactive refresh command: %q", stderr)
	}
	if strings.Contains(stderr, "is stale") {
		t.Errorf("a credential that still works must not be called stale: %q", stderr)
	}
	if strings.Contains(stderr, "need a re-login before use") {
		t.Errorf("an expiring account must stay out of the stale roll-up: %q", stderr)
	}
}

// The regression guard for a mistake made in both directions. v0.15.0 warned on this
// and I removed it in v0.15.1, reading `refreshTokenExpiresAt` as a rolling shelf life
// after misreading `relogin_by − captured_at` (the time *left* at capture) as the
// window's full length. It is the login's absolute expiry: upstream itself warns
// "Your login expires in N days · run /login to renew" shortly ahead of it, and
// that warning appears only near the end, not constantly. So a refresh-backed
// credential with hours left is exactly what this notice is for.
func TestRefreshBackedLoginDeadlineInTheBandWarns(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// Access token long expired (normal — it rolls forward), login deadline in 9h.
	seedClaudeOAuth(t, app, refreshBackedClaudeCred(app.Now(), 9*time.Hour))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "closing") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	_, _, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "closing") })
	if !strings.Contains(stderr, "needs an interactive re-login in 9 hour(s)") {
		t.Errorf("a login deadline hours away must be reported: %q", stderr)
	}
	if _, ok := findCheck(buildDoctor(ctx, app, "claude", doctorOptIns{}), constants.CheckCredentialExpiring); !ok {
		t.Error("doctor must report a login deadline inside the band")
	}
	_, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	var report lsReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid ls JSON: %v: %s", err, out)
	}
	for _, a := range report.Accounts {
		if a.Account == "closing" && a.Credential != constants.CredentialExpiring {
			t.Errorf("the inventory must agree with doctor, got %q", a.Credential)
		}
	}
}

// The band has an outer edge: a credential with a month left must stay silent, or
// the notice is on for most of every credential's life and stops being read.
func TestSwitchToHealthySnapshotHasNoLeadTimeNotice(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedClaudeOAuth(t, app, refreshBackedClaudeCred(app.Now(), 30*24*time.Hour))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "healthy") })
	seedClaude(t, app, sideToken, "side-uuid")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "current") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "current") })

	_, _, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "healthy") })
	if strings.Contains(stderr, "re-login") {
		t.Errorf("a credential with a month left must be silent: %q", stderr)
	}
}

// The decodability gate decides the **wording, not the decision**. Getting that
// backwards shipped a logout, and these three rows are the measurement that says so:
// the shape kae itself produces (both sides the recorded non-record, byte for byte)
// must recapture, because refusing there throws away the only refreshable copy — and on
// `run -s` nothing else holds it. What earns the weaker wording is a *difference* kae
// cannot read, which is real and ordinary (claude clears its cache).
//
// The proceed row is the positive control, and it is the one a regression breaks first:
// without it every "the snapshot was not overwritten" assertion below also passes for a
// recapture that never runs at all.
func TestSwitchAwayIdentityRecordsThatCannotBeCompared(t *testing.T) {
	const original = "sk-ant-oat01-MAIN-ORIGINAL-eeee"
	const rotated = "sk-ant-oat01-MAIN-ROTATED-ffff"
	const recorded = `{"oauthAccount":null,"projects":{"/repo":{}}}`

	cases := []struct {
		name                   string
		recorded, liveIdentity string
		wantRefusal            bool
	}{
		// applySnapshot wrote the recorded non-record into the live cache, so the two
		// agree byte for byte. No login can produce this — `/login` rewrites
		// accountUuid/emailAddress unconditionally — so it is evidence that nothing
		// happened, and the refresh must be kept.
		{"identical, so nothing happened: recapture", recorded, recorded, false},
		// Two payloads kae cannot read that are not the same payload. Something rewrote
		// the cache; it names nobody, so the refusal may not claim a foreign login.
		{"different non-records: refused, weakly", recorded, `{"oauthAccount":123}`, true},
		// The ordinary one, and the row that pins the gate *above* identityDiffers rather
		// than after it: kae recorded a real account record and claude has since cleared
		// its cache. With the order swapped the message claims a foreign login, which kae
		// has not observed — only that one side names nobody.
		{
			"a record against null: refused, weakly",
			`{"oauthAccount":` + claudeOAuthAccount("main", "main@example.com") + `}`,
			`{"oauthAccount":null}`, true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatText}
			now := app.Now()

			// Captured by hand: seedClaude would write a well-formed identity, and what
			// this test needs recorded is one that is not an account record.
			writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
				claudeOAuthPayload(original, now.Add(time.Hour)))
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), tc.recorded)
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
			captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
			captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })

			// This proves nothing unless the snapshot really recorded the non-record —
			// otherwise the outcome below would be the "no identity recorded" path.
			acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
			if err != nil || !found || !acc.Artifacts["oauth_account"].Present {
				t.Fatalf("this test needs a recorded non-record identity: found=%v err=%v art=%+v",
					found, err, acc.Artifacts["oauth_account"])
			}

			// An in-tool refresh, so there is genuinely something to recapture: the guard
			// runs before the divergence check, so a no-op switch would decide without
			// proving anything about a write.
			writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
				claudeOAuthPayload(rotated, now.Add(8*time.Hour)))
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), tc.liveIdentity)

			code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
			mustExit(t, constants.ExitOK, code, out)
			be := testBackend(t, app)
			got := snapshotPayload(t, app, be, "claude", "main")

			if !tc.wantRefusal {
				for _, unwanted := range []string{"cannot read", "outside kae"} {
					if strings.Contains(stderr, unwanted) {
						t.Errorf("kae's own applied payload is not evidence of anything, so no refusal is due; got %q: %q",
							unwanted, stderr)
					}
				}
				if !strings.Contains(got, rotated) {
					t.Fatalf("the only refreshable copy was thrown away: %s", got)
				}
				return
			}
			// Naming the account is part of the assertion: this path recaptures the
			// account being switched *away from*, so a refusal that named the switch
			// target instead would point the user at the wrong snapshot.
			if !strings.Contains(stderr, "cannot read the claude identity records it would compare for claude/main") {
				t.Errorf("expected a refusal naming claude/main and saying kae cannot tell whose login is live: %q", stderr)
			}
			// Weak evidence takes a weak consequence: kae has not observed a *different*
			// account, so it must not say one was logged in outside kae.
			if strings.Contains(stderr, "outside kae") {
				t.Errorf("kae observed only that it cannot compare; it must not claim a foreign login: %q", stderr)
			}
			// A refusal is only non-destructive because something else holds the copy.
			if !strings.Contains(stderr, "preserved only in backup ") {
				t.Errorf("a refusal must name where the declined copy survives: %q", stderr)
			}
			if !strings.Contains(got, original) {
				t.Fatalf("refused, so the snapshot must be untouched: %s", got)
			}
		})
	}
}

// The switch-away recapture owes the same treatment as `run -s` when it cannot *order*
// the two copies: a claim it can support, and a named place the declined copy survives.
// Its backup already holds it (createBackup runs before the recapture), so the fix here
// is the wording plus naming that backup — but both halves need pinning, or the path that
// gets its safety for free is the one nobody checks.
func TestSwitchAwayNamesABackupForACopyItCannotOrder(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	const dated = `{"accessToken":"MAIN-T0","refreshToken":"r0","expiresAt":1800000000000}`

	seedClaudeOAuth(t, app, dated)
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
		`{"oauthAccount":`+claudeOAuthAccount("main", "main@example.com")+`}`)
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "main") })

	// An in-tool refresh whose expiresAt changed type: Known, not a tombstone, undated.
	seedClaudeOAuth(t, app, `{"accessToken":"MAIN-T1","refreshToken":"r1","expiresAt":"1814400000000"}`)

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(stderr, "cannot order the live claude credential") {
		t.Errorf("expected the unorderable refusal: %q", stderr)
	}
	if strings.Contains(stderr, "can no longer refresh") {
		t.Errorf("kae cannot order them, so it must not say the live copy is finished: %q", stderr)
	}
	if !strings.Contains(stderr, "preserved only in backup ") {
		t.Errorf("the refusal must name where the declined copy survives: %q", stderr)
	}
	if id := backupIDFromWarning(t, stderr); !strings.Contains(stderr, "preserved only in backup "+id+
		" (restoring it reverts this whole switch) — to keep it as its own account, run: kae rollback --to "+
		id+", then kae add --no-login claude <account>\n") {
		t.Errorf("on this path the backup covers every switched tool and must say so, in full: %q", stderr)
	}
	be := testBackend(t, app)
	if got := snapshotPayload(t, app, be, "claude", "main"); !strings.Contains(got, "MAIN-T0") {
		t.Errorf("the snapshot's dated copy must survive: %s", got)
	}
}

func TestMissingSnapshotRecoveryVerifiesBeforeCapture(t *testing.T) {
	app := testApp(t, nil)
	seedClaude(t, app, sideToken, "side-uuid")
	before := claudeCreds(t, app)
	for _, format := range []string{formatText, formatJSON} {
		code, out, diagnostic := captureBoth(t, func() int {
			return runSwitch(context.Background(), app, commonOpts{Format: format}, "claude", "main")
		})
		mustExit(t, constants.ExitNotFound, code, out+diagnostic)
		for _, want := range []string{"verify the live claude login belongs to account main", "only then, to re-capture, run: kae add --no-login claude main", "if logged out or uncertain"} {
			if !strings.Contains(out+diagnostic, want) {
				t.Fatalf("missing %q: %s %s", want, out, diagnostic)
			}
		}
		if strings.Contains(out+diagnostic, sideToken) || claudeCreds(t, app) != before {
			t.Fatal("refusal leaked or changed live credential")
		}
	}
}

// The lead time words are a constant format per unit; English is the text the
// report carried before, and the Japanese cell is the same count in the catalog's
// wording.
func TestLeadTimeWords(t *testing.T) {
	cases := []struct {
		d            time.Duration
		msg, left    string
		leftJapanese string
	}{
		{49*time.Hour + 30*time.Minute, "2 day(s)", "2 day(s) left", "残り 2 日"},
		{23*time.Hour + 59*time.Minute, "23 hour(s)", "23 hour(s) left", "残り 23 時間"},
		{time.Hour, "1 hour(s)", "1 hour(s) left", "残り 1 時間"},
		{59 * time.Minute, "under an hour", "under an hour left", "残り 1 時間未満"},
		{-time.Minute, "under an hour", "under an hour left", "残り 1 時間未満"},
	}
	for _, tc := range cases {
		if got := leadTimeMessage(tc.d).Error(); got != tc.msg {
			t.Errorf("leadTimeMessage(%v) = %q, want %q", tc.d, got, tc.msg)
		}
		if got := leadTimeLeft(tc.d); got != tc.left {
			t.Errorf("leadTimeLeft(%v) = %q, want %q", tc.d, got, tc.left)
		}
	}
	l10ntest.UseJapanese(t)
	for _, tc := range cases {
		if got := leadTimeLeft(tc.d); got != tc.leftJapanese {
			t.Errorf("japanese leadTimeLeft(%v) = %q, want %q", tc.d, got, tc.leftJapanese)
		}
	}
}
