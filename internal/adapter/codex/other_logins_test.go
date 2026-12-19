package codex

import "testing"

func TestHoldsOtherLogins(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		want          bool
	}{
		{"one login", `{"tokens":{}}`, false},
		{"a second login", `{"other_sessions":[{"id":"x"}]}`, true},
		{"an empty list", `{"other_sessions":[]}`, false},
		{"an empty object", `{"other_sessions":{}}`, false},
		{"null", `{"other_sessions":null}`, false},
		{"an empty string", `{"other_sessions":""}`, false},
		{"another spelling, which codex does not read", `{"otherSessions":[{"id":"x"}]}`, false},
		{"not JSON", "[", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Codex{}).HoldsOtherLogins([]byte(tc.payload)); got != tc.want {
				t.Errorf("HoldsOtherLogins(%s) = %t", tc.payload, got)
			}
		})
	}
}
