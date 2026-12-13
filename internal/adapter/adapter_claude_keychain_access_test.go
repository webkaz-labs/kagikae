// Claude adapter tests: a session without access to the login Keychain.

package adapter_test

import (
	"context"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func claudeDoctorCheck(checks []adapter.Check, code constants.CheckCode) (adapter.Check, bool) {
	for _, check := range checks {
		if check.Code == code {
			return check, true
		}
	}
	return adapter.Check{}, false
}

// Doctor names a refused Keychain read (security exit 36) apart from any other
// failed read, warn-level, and leaves the failed read itself to auth_present.
func TestClaudeDoctorNamesAKeychainWithoutUserInteraction(t *testing.T) {
	for _, tc := range []struct {
		code int
		want bool
	}{{36, true}, {1, false}} {
		env := testEnv(t, "darwin", map[string]string{"USER": "alice"})
		fake := &runnertest.Fake{Stderr: "security: SecKeychainSearchCopyNext: User interaction is not allowed.\n", Code: tc.code}
		var checks []adapter.Check
		runner.With(fake, func() { checks = claudeAdapter.Doctor(context.Background(), env) })
		if fake.Name != "security" || len(fake.Args) == 0 || fake.Args[0] != "find-generic-password" {
			t.Fatalf("exit %d: unexpected command %s %v", tc.code, fake.Name, fake.Args)
		}
		if auth, ok := claudeDoctorCheck(checks, constants.CheckAuthPresent); !ok || auth.Status != constants.StatusError {
			t.Fatalf("exit %d: auth_present should still report the failed read: %+v", tc.code, checks)
		}
		check, found := claudeDoctorCheck(checks, constants.CheckKeychainInteraction)
		if found != tc.want {
			t.Fatalf("exit %d: keychain_interaction found = %v, want %v: %+v", tc.code, found, tc.want, checks)
		}
		if !found {
			continue
		}
		msg := check.Message.Error()
		if check.Status != constants.StatusWarn || !strings.Contains(msg, "exit 36") ||
			!strings.Contains(msg, "~/.claude/.credentials.json") || strings.Contains(msg, env.Home) {
			t.Fatalf("keychain_interaction should be a warning naming exit 36 and the fallback path as ~/...: %+v", check)
		}
	}
}
