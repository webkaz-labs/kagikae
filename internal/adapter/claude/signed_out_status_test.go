package claude

import (
	"errors"
	"testing"
)

func TestParseOfficialQuotaLoginTellsASignedOutStatus(t *testing.T) {
	const config = "/data/claude-shared/main/store"
	for _, tc := range []struct {
		name   string
		status string
		want   error
	}{
		{"named directory", `{"loggedIn":false,"configDirectory":"` + config + `"}`, ErrSignedOut},
		{"no directory", `{"loggedIn":false}`, ErrSignedOutUnconfirmed},
		{"another directory", `{"loggedIn":false,"configDirectory":"/elsewhere"}`, ErrSignedOutUnconfirmed},
		{"no loggedIn", `{"configDirectory":"` + config + `"}`, errOfficialQuota},
		{"not JSON", `signed out`, errOfficialQuota},
	} {
		_, err := parseOfficialQuotaLogin([]byte(tc.status), config, true)
		if !errors.Is(err, tc.want) || !errors.Is(err, errOfficialQuota) {
			t.Errorf("%s: %v", tc.name, err)
		}
		signedOut := errors.Is(err, ErrSignedOut) || errors.Is(err, ErrSignedOutUnconfirmed)
		if signedOut != (tc.want != errOfficialQuota) || errors.Is(err, ErrSignedOut) && errors.Is(err, ErrSignedOutUnconfirmed) {
			t.Errorf("%s: signed out %v: %v", tc.name, signedOut, err)
		}
	}
	// Without an expected directory nothing is named.
	if _, err := parseOfficialQuotaLogin([]byte(`{"loggedIn":false,"configDirectory":"`+config+`"}`), "", true); !errors.Is(err, ErrSignedOutUnconfirmed) {
		t.Errorf("no expected directory: %v", err)
	}
}
