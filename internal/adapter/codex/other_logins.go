package codex

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
)

// HoldsOtherLogins reports whether payload carries a second saved login under
// other_sessions (codex's chatgpt_account_switching feature). Codex reads the
// exact serde name, so no other spelling counts; an empty value is none, and a
// payload that is not JSON holds none.
func (Codex) HoldsOtherLogins(payload []byte) bool {
	var document struct {
		OtherSessions jsontext.Value `json:"other_sessions"`
	}
	return json.Unmarshal(payload, &document) == nil &&
		!emptyJSONMember(document.OtherSessions)
}
