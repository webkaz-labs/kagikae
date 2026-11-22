package codex

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestProbeUsageWithLiveCredentialRejectsAmbiguousJSON(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	const user = "user-main"
	const workspace = "ws-main"
	const auth = `"https://api.openai.com/auth"`
	const pair = `{"chatgpt_user_id":"` + user + `","chatgpt_account_id":"` + workspace + `"}`
	identity := makeJWT(`{` + auth + ":" + pair + "}")
	access := func(exp int64, fields string) string {
		return makeJWT(fmt.Sprintf(`{"exp":%d,%s}`, exp, fields))
	}
	const claims = auth + ":" + pair
	login := func(exp int64) []byte {
		return chatgptLoginJSON("chatgpt", identity, access(exp, claims), workspace)
	}
	changeAccess := func(exp int64, fields string) []byte {
		return chatgptLoginJSON("chatgpt", identity, access(exp, fields), workspace)
	}
	withMember := func(body []byte, member string) []byte {
		return []byte(strings.TrimSuffix(string(body), "}") + "," + member + "}")
	}
	withTokenMember := func(body []byte, member string) []byte {
		return []byte(strings.TrimSuffix(string(body), "}}") + "," + member + "}}")
	}
	captured, current := now.Unix()-1, now.Unix()+1
	saved, live := login(captured), login(current)
	for _, tc := range []struct {
		name string
		edit func(int64) []byte
	}{
		{"duplicate mode", func(exp int64) []byte { return withMember(login(exp), `"auth_mode":"chatgpt"`) }},
		{"alternate-case mode", func(exp int64) []byte { return withMember(login(exp), `"AUTH_MODE":"chatgpt"`) }},
		{"explicit null mode", func(exp int64) []byte {
			return []byte(strings.Replace(string(login(exp)), `"auth_mode":"chatgpt"`, `"auth_mode":null`, 1))
		}},
		{"duplicate tokens object", func(exp int64) []byte { return withMember(login(exp), `"tokens":{}`) }},
		{"alternate-case tokens object", func(exp int64) []byte { return withMember(login(exp), `"Tokens":{}`) }},
		{"escaped duplicate workspace header", func(exp int64) []byte {
			return withTokenMember(login(exp), `"account\u005fid":"ws-main"`)
		}},
		{"alternate-case workspace header", func(exp int64) []byte {
			return withTokenMember(login(exp), `"Account_ID":"ws-main"`)
		}},
		{"duplicate access token", func(exp int64) []byte {
			return withTokenMember(login(exp), fmt.Sprintf(`"access_token":%q`, access(exp, claims)))
		}},
		{"alternate-case ID token", func(exp int64) []byte {
			return withTokenMember(login(exp), fmt.Sprintf(`"ID_TOKEN":%q`, identity))
		}},
		{"duplicate auth objects merge a complete identity", func(exp int64) []byte {
			return changeAccess(exp, auth+`:{"chatgpt_user_id":"user-main"},`+
				auth+`:{"chatgpt_account_id":"ws-main"}`)
		}},
		{"alternate-case auth objects merge a complete identity", func(exp int64) []byte {
			return changeAccess(exp, auth+`:{"chatgpt_user_id":"user-main"},"HTTPS://API.OPENAI.COM/AUTH":{"chatgpt_account_id":"ws-main"}`)
		}},
		{"duplicate user claim", func(exp int64) []byte {
			return changeAccess(exp, auth+`:{"chatgpt_user_id":"user-side","chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}`)
		}},
		{"alternate-case workspace claim", func(exp int64) []byte {
			return changeAccess(exp, auth+`:{"ChatGPT_Account_ID":"ws-side","chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}`)
		}},
		{"alternate-case user claim with no canonical member", func(exp int64) []byte {
			return changeAccess(exp, auth+`:{"CHATGPT_USER_ID":"user-main","chatgpt_account_id":"ws-main"}`)
		}},
		{"duplicate member in unknown JWT metadata", func(exp int64) []byte {
			return changeAccess(exp, claims+`,"metadata":{"nested":true,"nested":false}`)
		}},
		{"duplicate expiry", func(exp int64) []byte {
			return changeAccess(exp, fmt.Sprintf(`"exp":%d,%s`, exp, claims))
		}},
		{"alternate-case expiry", func(exp int64) []byte {
			return changeAccess(exp, fmt.Sprintf(`"EXP":%d,%s`, exp, claims))
		}},
		{"duplicate user claim in ID token", func(exp int64) []byte {
			id := makeJWT(`{` + auth + `:{"chatgpt_user_id":"user-side","chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}}`)
			return chatgptLoginJSON("chatgpt", id, access(exp, claims), workspace)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			req, check := (Codex{}).ProbeUsageWithLiveCredential(tc.edit(captured), func() time.Time { return now }, func() ([]byte, bool) {
				reads++
				return live, true
			})
			if req != nil || check != nil || reads != 0 {
				t.Errorf("ambiguous capture yielded request=%t accepted=%t live reads=%d", req != nil, check != nil, reads)
			}
			reads = 0
			req, check = (Codex{}).ProbeUsageWithLiveCredential(saved, func() time.Time { return now }, func() ([]byte, bool) {
				reads++
				return tc.edit(current), true
			})
			if req != nil || check != nil || reads != 1 {
				t.Errorf("ambiguous live candidate yielded request=%t accepted=%t live reads=%d", req != nil, check != nil, reads)
			}
		})
	}

	t.Run("unrelated producer metadata is accepted", func(t *testing.T) {
		payload := withMember(changeAccess(current, claims+`,"iss":"https://example.com","extra":{"nested":true}`), `"last_refresh":"2026-11-22T01:02:03Z"`)
		req, check := (Codex{}).ProbeUsageWithLiveCredential(saved, func() time.Time { return now }, func() ([]byte, bool) { return payload, true })
		if check == nil || req == nil || req.Header.Get("ChatGPT-Account-Id") != workspace {
			t.Fatal("expected a request with the exact workspace and unrelated metadata ignored")
		}
	})
}
