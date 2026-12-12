package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// doctor's credential_owner_mismatch through `kae doctor claude --json` and its text
// form, under the file driver and macOS's Keychain driver. seedClaudeAttribution
// captures main and side (side-uuid in org-1, active) with ids on both sides; each
// row then rewrites one stored payload of a snapshot.
func TestDoctorReportsAClaudeSnapshotHoldingAnotherAccountsCredential(t *testing.T) {
	const (
		activeRemedy   = "to replace it with a new login of that account, run outside a bound directory: kae relogin claude side --scope global"
		inactiveRemedy = "to replace it with a new login of that account, run outside a bound directory: kae use claude main, then kae relogin claude main --scope global"
	)
	credential := func(user, org string) func(time.Time) string {
		return func(now time.Time) string {
			return attributedClaudeOAuthIn(claudeOutsideToken, user, org, now.Add(8*time.Hour), now.Add(27*24*time.Hour))
		}
	}
	for _, tc := range []struct {
		name    string
		account string
		// credential replaces the snapshot's saved credential; identity, when set,
		// replaces its recorded identity payload ("-" deletes it).
		credential func(time.Time) string
		identity   string
		remedy     string // "" when no finding is expected
	}{
		{name: "another user", account: "side", credential: credential("stranger-uuid", "org-1"), remedy: activeRemedy},
		{name: "another organization", account: "side", credential: credential("side-uuid", "org-2"), remedy: activeRemedy},
		{name: "inactive snapshot", account: "main", credential: credential("stranger-uuid", "org-1"), remedy: inactiveRemedy},
		{name: "matching ids", account: "side", credential: credential("side-uuid", "org-1")},
		{name: "credential without ids", account: "side", credential: credential("", "")},
		{name: "identity record absent", account: "side", credential: credential("stranger-uuid", "org-1"), identity: "-"},
		{name: "identity record unreadable", account: "side", credential: credential("stranger-uuid", "org-1"), identity: "not json"},
		{name: "identity record not an account record", account: "side", credential: credential("stranger-uuid", "org-1"), identity: "null"},
		// The stored record no longer matches the digest the capture recorded, so it
		// is not the snapshot's verified record and cannot disown the credential.
		{
			name: "identity record not the captured one", account: "side", credential: credential("side-uuid", "org-1"),
			identity: claudeOAuthAccount("stranger-uuid", "stranger-uuid@example.com"),
		},
	} {
		for _, keychain := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/file", true: "/keychain"}[keychain], func(t *testing.T) {
				withTargetRecaptureEnv(t, keychain, func(env targetRecaptureEnv) {
					app, ctx := env.app, context.Background()
					seedClaudeAttribution(t, env)
					writeSnapshotPayload(t, app, constants.ToolClaude, tc.account, tc.credential(app.Now()))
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
					var report struct {
						Checks []struct{ Tool, Code, Status, Message string } `json:"checks"`
					}
					if err := json.Unmarshal([]byte(stdout), &report); err != nil {
						t.Fatalf("doctor --json: %v\n%s", err, stdout)
					}
					var rows []string
					for _, c := range report.Checks {
						if c.Code != constants.CheckCredentialOwnerMismatch {
							continue
						}
						if c.Tool != constants.ToolClaude || c.Status != constants.StatusWarn {
							t.Errorf("finding must be a claude warn: %+v", c)
						}
						rows = append(rows, c.Message)
					}
					if tc.remedy == "" {
						if len(rows) != 0 {
							t.Errorf("no finding expected: %q", rows)
						}
						return
					}
					want := "snapshot \"" + tc.account + "\" holds a saved credential of another account than the one it records, " +
						"so kae declines that account's own later logins; " + tc.remedy
					if len(rows) != 1 || rows[0] != want {
						t.Errorf("want one finding %q, got %q", want, rows)
					}
					if !strings.Contains(text, want) {
						t.Errorf("the text report must carry the finding: %q", text)
					}
				})
			})
		}
	}
}

// Naming another tool leaves the claude snapshots unread by this check.
func TestDoctorOwnerMismatchHonorsTheToolFilter(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		app := env.app
		seedClaudeAttribution(t, env)
		now := app.Now()
		writeSnapshotPayload(t, app, constants.ToolClaude, "side",
			attributedClaudeOAuthIn(claudeOutsideToken, "stranger-uuid", "org-1", now.Add(8*time.Hour), now.Add(27*24*time.Hour)))
		report := buildDoctor(context.Background(), app, constants.ToolCodex, doctorOptIns{})
		for _, c := range report.Checks {
			if c.Code == constants.CheckCredentialOwnerMismatch {
				t.Errorf("a codex-filtered report must not carry the claude finding: %+v", c)
			}
		}
		report = buildDoctor(context.Background(), app, "", doctorOptIns{})
		found := 0
		for _, c := range report.Checks {
			if c.Code == constants.CheckCredentialOwnerMismatch {
				found++
			}
		}
		if found != 1 {
			t.Errorf("an unfiltered report must carry the finding once, got %d", found)
		}
	})
}
