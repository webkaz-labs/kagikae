package codex

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

func TestManagedBrowserReplacementKeepsOnlyTheExistingOwner(t *testing.T) {
	const user, workspace = "fixture-user", "fixture-workspace"
	now := time.Unix(1_800_000_000, 0)
	credential := func(user, owner, refresh, stamp string, expiry time.Time, refreshed time.Time) []byte {
		idToken := ownerClaims{user: user, workspace: workspace}.jwt()
		bearer := makeJWT(fmt.Sprintf(`{"exp":%d,"jti":%q,"https://api.openai.com/auth":{"chatgpt_user_id":%q,"chatgpt_account_id":%q}}`,
			expiry.Unix(), stamp, user, workspace))
		return fmt.Appendf(nil, `{"auth_mode":"chatgpt","last_refresh":%q,"tokens":{"id_token":%q,"access_token":%q,"refresh_token":%q,"account_id":%q,"login_owner_id":%q,"fixture":true}}`,
			refreshed.Format(time.RFC3339), idToken, bearer, refresh, workspace, owner)
	}
	prior := credential(user, "old-owner", "old-refresh", "old-access", now, now.Add(-time.Hour))
	ad := Codex{}
	expected, ok := ad.CapturedQuotaPrincipal(prior)
	if !ok {
		t.Fatal("fixture cannot identify the original account")
	}
	for _, tc := range []struct {
		name, user, owner, refresh, stamp string
		expiry                            time.Time
		applied                           bool
	}{
		{"new grant", user, "new-owner", "new-refresh", "new-access", now.Add(time.Hour), true},
		{"different user", "other-user", "new-owner", "new-refresh", "new-access", now.Add(time.Hour), false},
		{"same owner", user, "old-owner", "new-refresh", "new-access", now.Add(time.Hour), false},
		{"same refresh token", user, "new-owner", "old-refresh", "new-access", now.Add(time.Hour), false},
		{"expired browser credential", user, "new-owner", "new-refresh", "new-access", now, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staged := credential(tc.user, tc.owner, tc.refresh, tc.stamp, tc.expiry, now)
			got, applied := ad.ManagedBrowserReplacement(prior, staged, expected, now)
			if applied != tc.applied {
				t.Fatalf("replacement accepted = %v, want %v", applied, tc.applied)
			}
			if !applied {
				if got != nil {
					t.Fatal("refusal returned credential bytes")
				}
				return
			}
			owner, found, err := patch.GetPointer(prior, "/tokens/login_owner_id")
			if err != nil || !found {
				t.Fatal("fixture has no original owner")
			}
			want, err := patch.SetPointer(staged, "/tokens/login_owner_id", owner)
			if err != nil || !bytes.Equal(want, got) {
				t.Fatal("replacement changed another field of the staged credential")
			}
		})
	}
}
