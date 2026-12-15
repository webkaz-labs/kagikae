package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

func TestClaudeProfileDisowns(t *testing.T) {
	owner := claude.OAuthCredentialAttribution{User: "side-uuid", Organization: "org-1"}
	for _, tc := range []struct {
		name    string
		profile claude.OAuthAccountIdentity
		want    bool
	}{
		{name: "another user", profile: claude.OAuthAccountIdentity{User: "stranger-uuid", Organization: "org-1"}, want: true},
		{name: "another organization", profile: claude.OAuthAccountIdentity{User: "side-uuid", Organization: "org-2"}, want: true},
		{name: "profile without organization", profile: claude.OAuthAccountIdentity{User: "side-uuid"}},
		{name: "same account", profile: claude.OAuthAccountIdentity{User: "side-uuid", Organization: "org-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeProfileDisowns(tc.profile, owner); got != tc.want {
				t.Errorf("claudeProfileDisowns = %v, want %v", got, tc.want)
			}
		})
	}
}

// saveClaudeCredentialOf replaces accountName's saved claude credential with one
// naming user in org ("" for no ids).
func saveClaudeCredentialOf(t *testing.T, app *App, accountName, user, org string) {
	t.Helper()
	now := app.Now()
	writeSnapshotPayload(t, app, constants.ToolClaude, accountName,
		attributedClaudeOAuthIn(claudeOutsideToken, user, org, now.Add(8*time.Hour), now.Add(27*24*time.Hour)))
}

// doctorRow is one check as `kae doctor --json` prints it.
type doctorRow struct {
	Tool            string
	Code            constants.CheckCode
	Status, Message string
}

func doctorRowsOf(checks []adapter.Check) []doctorRow {
	rows := make([]doctorRow, 0, len(checks))
	for _, c := range checks {
		rows = append(rows, doctorRow{c.Tool, c.Code, string(c.Status), c.Message.Error()})
	}
	return rows
}

// ownerMismatchRows returns the credential_owner_mismatch rows among rows.
func ownerMismatchRows(rows []doctorRow) []doctorRow {
	var found []doctorRow
	for _, r := range rows {
		if r.Code == constants.CheckCredentialOwnerMismatch {
			found = append(found, r)
		}
	}
	return found
}

// doctor's credential_owner_mismatch through `kae doctor claude --json` and its text
// form. seedClaudeAttribution captures main and side (side-uuid in org-1, active)
// with ids on both sides; each row then rewrites stored payloads of one snapshot.
// The ids compared are TestClaudeProfileDisowns'; the Keychain driver runs one
// finding and one silence, whose reads differ from the file driver's only in the
// backend.
func TestDoctorReportsAClaudeSnapshotHoldingAnotherAccountsCredential(t *testing.T) {
	const (
		activeRemedy   = "to replace it with a new login of that account, run outside a bound directory: kae relogin claude side --scope global"
		inactiveRemedy = "to replace it with a new login of that account, run outside a bound directory: kae use claude main, then kae relogin claude main --scope global"
	)
	for _, tc := range []struct {
		name      string
		keychain  bool
		account   string
		user, org string // the saved credential's ids
		// identity, when set, replaces the recorded identity payload ("-" deletes it).
		identity string
		noDigest bool   // clear the digest the capture recorded
		remedy   string // "" when no finding is expected
	}{
		{name: "another user", account: "side", user: "stranger-uuid", org: "org-1", remedy: activeRemedy},
		{name: "another user under the Keychain driver", keychain: true, account: "side", user: "stranger-uuid", org: "org-1", remedy: activeRemedy},
		{name: "inactive snapshot", account: "main", user: "stranger-uuid", org: "org-1", remedy: inactiveRemedy},
		{name: "matching ids", account: "side", user: "side-uuid", org: "org-1"},
		{name: "credential without ids", account: "side"},
		{name: "identity record absent", account: "side", user: "stranger-uuid", org: "org-1", identity: "-"},
		{name: "identity record unreadable", account: "side", user: "stranger-uuid", org: "org-1", identity: "not json"},
		// The stored record no longer matches the digest the capture recorded, so it
		// is not the snapshot's verified record and cannot disown the credential.
		{
			name: "identity record not the captured one", keychain: true, account: "side", user: "side-uuid", org: "org-1",
			identity: claudeOAuthAccount("stranger-uuid", "stranger-uuid@example.com"),
		},
		// Without a recorded digest the named relogin cannot verify the record, so
		// the repair would refuse and a finding would never clear.
		{name: "no digest recorded", account: "side", user: "stranger-uuid", org: "org-1", noDigest: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, tc.keychain, func(env targetRecaptureEnv) {
				app, ctx := env.app, context.Background()
				seedClaudeAttribution(t, env)
				pointClaudeSettingsAtTheOrdinaryLogin(t, app) // the switch left a reference, under which the finding names no remedy
				saveClaudeCredentialOf(t, app, tc.account, tc.user, tc.org)
				if tc.identity != "" {
					be, ref := testBackend(t, app), account.SecretRef(constants.ToolClaude, tc.account, claude.OAuthIdentityArtifact)
					var err error
					if tc.identity == "-" {
						err = be.Delete(ctx, ref)
					} else {
						err = be.Set(ctx, ref, []byte(tc.identity))
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if tc.noDigest {
					dir := app.Paths.AccountDir(constants.ToolClaude, tc.account)
					acc, _, err := account.Load(dir)
					if err != nil {
						t.Fatal(err)
					}
					acc.ClaudeIdentityDigest = ""
					if err := account.Save(dir, acc); err != nil {
						t.Fatal(err)
					}
				}

				_, stdout, stderr := captureBoth(t, func() int {
					return runDoctor(ctx, app, commonOpts{Format: formatJSON}, constants.ToolClaude)
				})
				_, text, textErr := captureBoth(t, func() int {
					return runDoctor(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude)
				})
				for _, pii := range []string{"stranger-uuid", "side-uuid", "main-uuid", "org-1", "org-2", "@example.com", claudeOutsideToken} {
					if out := stdout + stderr + text + textErr; strings.Contains(out, pii) {
						t.Errorf("identity/credential value %q must not reach the output: %q", pii, out)
					}
				}
				var checks []doctorRow
				for _, check := range decodeReport[doctorReportWire](t, stdout, "doctor_report").Checks {
					checks = append(checks, doctorRow(check))
				}
				rows := ownerMismatchRows(checks)
				if tc.remedy == "" {
					if len(rows) != 0 {
						t.Errorf("no finding expected: %+v", rows)
					}
					return
				}
				want := doctorRow{
					Tool: constants.ToolClaude, Code: constants.CheckCredentialOwnerMismatch, Status: constants.StatusWarn,
					Message: "snapshot \"" + tc.account + "\" holds a saved credential of another account than the one it records, " +
						"so kae declines that account's own later logins; " + tc.remedy,
				}
				if len(rows) != 1 || rows[0] != want {
					t.Errorf("want one finding %+v, got %+v", want, rows)
				}
				if !strings.Contains(text, want.Message) {
					t.Errorf("the text report must carry the finding: %q", text)
				}
			})
		})
	}
}

// Naming another tool leaves the claude snapshots unread by this check.
func TestDoctorOwnerMismatchHonorsTheToolFilter(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		app := env.app
		seedClaudeAttribution(t, env)
		pointClaudeSettingsAtTheOrdinaryLogin(t, app) // the switch left a reference, under which the finding names no remedy
		saveClaudeCredentialOf(t, app, "side", "stranger-uuid", "org-1")
		if rows := ownerMismatchRows(doctorRowsOf(buildDoctor(context.Background(), app, constants.ToolCodex, doctorOptIns{}).Checks)); len(rows) != 0 {
			t.Errorf("a codex-filtered report must not carry the claude finding: %+v", rows)
		}
		if rows := ownerMismatchRows(doctorRowsOf(buildDoctor(context.Background(), app, "", doctorOptIns{}).Checks)); len(rows) != 1 {
			t.Errorf("an unfiltered report must carry the finding once, got %+v", rows)
		}
	})
}

// While the user settings name a managed login, the finding stays, because kae use -i,
// kae run -i and bound directories build the account's store from the saved
// credential. Its text says who is and is not affected and names no repair: the global
// relogin exits 10 under a reference and kae add declines the login. Without the
// reference it is the global relogin again.
func TestDoctorOwnerMismatchUnderAManagedLoginReferenceNamesNoRepair(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		app := env.app
		seedClaudeAttribution(t, env)
		saveClaudeCredentialOf(t, app, "side", "stranger-uuid", "org-1")
		if !app.ordinaryClaudeReadsManagedLogin() {
			t.Fatal("the switch by reference should leave the settings naming a managed login")
		}
		finding := func() adapter.Check {
			checks := buildDoctor(context.Background(), app, constants.ToolClaude, doctorOptIns{}).Checks
			for _, c := range checks {
				if c.Code == constants.CheckCredentialOwnerMismatch {
					return c
				}
			}
			t.Fatalf("no credential_owner_mismatch finding: %+v", checks)
			return adapter.Check{}
		}
		c := finding()
		for _, want := range []string{"ordinary terminals, kae use and kae run -s use the managed login and are not affected", "kae use -i, kae run -i and directories bound to this account's own store (not its managed login)", "may run as that other account"} {
			if !strings.Contains(c.Message.Error(), want) {
				t.Errorf("referenced text lacks %q: %s", want, c.Message.Error())
			}
		}
		for _, banned := range []string{"kae relogin", "kae pin", "kae add", "kae use claude"} {
			if strings.Contains(c.Message.Error(), banned) {
				t.Errorf("referenced text names %q, which is no repair under a reference: %s", banned, c.Message.Error())
			}
		}
		l10ntest.UseJapanese(t)
		if got := l10n.Render(c.Message); !strings.Contains(got, "通常の端末、kae use、kae run -s は管理ログインを使うため影響しません") || strings.Contains(got, "再ログイン") {
			t.Errorf("Japanese referenced text: %s", got)
		}
		l10n.Set(l10n.English)
		pointClaudeSettingsAtTheOrdinaryLogin(t, app)
		if got := finding().Message.Error(); !strings.Contains(got, "kae relogin claude side --scope global") {
			t.Errorf("without the reference the global relogin is named: %s", got)
		}
	})
}

// One `kae doctor claude` reads each claude snapshot payload from the backend once:
// the snapshot checks, identity_record_invalid and identity_drift share one read
// cache. On darwin each read is a `security` process.
func TestDoctorReadsEachClaudeSnapshotPayloadOnce(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		app := env.app
		seedClaudeAttribution(t, env)
		pointClaudeSettingsAtTheOrdinaryLogin(t, app) // the switch left a reference, under which the finding names no remedy
		saveClaudeCredentialOf(t, app, "side", "stranger-uuid", "org-1")
		counter := &countingBackend{Backend: testBackend(t, app), gets: map[string]int{}}
		app.backendForTest = counter

		if rows := ownerMismatchRows(doctorRowsOf(buildDoctor(context.Background(), app, constants.ToolClaude, doctorOptIns{}).Checks)); len(rows) != 1 {
			t.Fatalf("want the snapshot finding, got %+v", rows)
		}
		for _, name := range []string{"main", "side"} {
			for _, artifactName := range []string{credentialArtifactName(constants.ToolClaude), claude.OAuthIdentityArtifact} {
				ref := account.SecretRef(constants.ToolClaude, name, artifactName)
				if got := counter.gets[ref]; got != 1 {
					t.Errorf("%s read %d times, want 1 (gets: %v)", ref, got, counter.gets)
				}
			}
		}
	})
}
