package claude

import (
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// The owner comparison decides only on ids both credentials carry; a payload the
// attribution parser does not accept is no evidence either way.
func TestCompareOwner(t *testing.T) {
	cred := func(user, org string) string {
		ids := ""
		if user != "" || org != "" {
			ids = `,"accountUuid":"` + user + `","organizationUuid":"` + org + `"`
		}
		return `{"accessToken":"at","refreshToken":"rt","scopes":["user:inference"]` + ids + `}`
	}
	wrapped := func(payload string) string { return `{"claudeAiOauth":` + payload + `}` }
	for _, tc := range []struct {
		name           string
		recorded, live string
		want           adapter.OwnerVerdict
	}{
		{name: "same ids", recorded: cred("main-uuid", "org-1"), live: cred("main-uuid", "org-1"), want: adapter.OwnerSame},
		{name: "same ids, bare against wrapped", recorded: cred("main-uuid", "org-1"), live: wrapped(cred("main-uuid", "org-1")), want: adapter.OwnerSame},
		{name: "user differs", recorded: cred("main-uuid", "org-1"), live: cred("side-uuid", "org-1"), want: adapter.OwnerDifferent},
		{name: "organization differs", recorded: cred("main-uuid", "org-1"), live: cred("main-uuid", "org-2"), want: adapter.OwnerDifferent},
		{name: "live without ids", recorded: cred("main-uuid", "org-1"), live: cred("", ""), want: adapter.OwnerUnknown},
		{name: "recorded without ids", recorded: cred("", ""), live: cred("side-uuid", "org-1"), want: adapter.OwnerUnknown},
		{
			name: "live without the inference scope", recorded: cred("main-uuid", "org-1"),
			live: `{"accessToken":"at","scopes":["user:profile"],"accountUuid":"side-uuid","organizationUuid":"org-1"}`, want: adapter.OwnerUnknown,
		},
		{name: "recorded unreadable", recorded: "x", live: cred("side-uuid", "org-1"), want: adapter.OwnerUnknown},
		{name: "live unreadable", recorded: cred("main-uuid", "org-1"), live: "", want: adapter.OwnerUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Claude{}).CompareOwner([]byte(tc.recorded), []byte(tc.live)); got != tc.want {
				t.Fatalf("CompareOwner = %v, want %v", got, tc.want)
			}
		})
	}
}
