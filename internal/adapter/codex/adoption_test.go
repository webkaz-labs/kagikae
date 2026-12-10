package codex

import (
	"fmt"
	"strings"
	"testing"
)

func adoptionCredential(user, workspace string) []byte {
	claims := fmt.Sprintf(`{"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_user_id":%q,"chatgpt_account_id":%q}}`, user, workspace)
	return chatgptLoginJSON("chatgpt", makeJWT(claims), makeJWT(claims), workspace)
}

func adoptionAnswer(user, workspace string) []byte {
	return fmt.Appendf(nil, `{"account":{"type":"chatgpt","email":"you@example.com","planType":"plus"},"userId":%q,"requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":%q,"backendOrigin":"https://chatgpt.com"}}`, user, workspace)
}

func TestLoginDigestIsTheSameFromTheCredentialAndTheDaemon(t *testing.T) {
	ad := Codex{}
	main, ok := ad.CredentialLoginDigest(adoptionCredential("user-main", "ws-main"))
	if !ok || len(main) != 64 {
		t.Fatalf("credential digest %q %v", main, ok)
	}
	for _, tc := range []struct {
		name     string
		answer   []byte
		same     bool
		answered bool
		empty    bool
	}{
		{"same login", adoptionAnswer("user-main", "ws-main"), true, true, false},
		{"another user in the workspace", adoptionAnswer("user-side", "ws-main"), false, true, false},
		{"another workspace for the user", adoptionAnswer("user-main", "ws-side"), false, true, false},
		{"no account", []byte(`{"account":null,"requiresOpenaiAuth":true,"workspaceRouting":null}`), false, true, true},
		{"user unreadable", []byte(`{"account":{"type":"chatgpt"},"requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"ws-main","backendOrigin":"https://chatgpt.com"}}`), false, true, true},
		{"unreadable", []byte(`{"account":{"type":"chatgpt"}}`), false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, answered := ad.DaemonLoginDigest(tc.answer)
			if answered != tc.answered || (got == main) != tc.same || (got == "") != tc.empty {
				t.Fatalf("digest %q answered %v", got, answered)
			}
			for _, clear := range []string{"user-main", "ws-main", "you@example.com"} {
				if strings.Contains(got, clear) {
					t.Fatalf("digest carries %q", clear)
				}
			}
		})
	}
}

func TestCredentialLoginDigestNeedsBothIdentifiers(t *testing.T) {
	ad := Codex{}
	for name, payload := range map[string][]byte{
		"workspace mismatch": chatgptLoginJSON("chatgpt", makeJWT(`{"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}}`), makeJWT(`{"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}}`), "ws-side"),
		"no user":            chatgptLoginJSON("chatgpt", makeJWT(`{"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_account_id":"ws-main"}}`), makeJWT(`{"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_account_id":"ws-main"}}`), "ws-main"),
		"api key":            []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"sk-fixture"}`),
	} {
		if got, ok := ad.CredentialLoginDigest(payload); ok || got != "" {
			t.Errorf("%s: digest %q", name, got)
		}
	}
}
