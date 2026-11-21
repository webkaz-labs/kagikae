package codex

import (
	"bytes"
	"encoding/json"
	"strings"
)

// The base report accepts a backward-compatible RPC envelope. The optional
// relationship requires one exact ID and result in that same response.
func exactSessionReadReply(raw []byte, want int) bool {
	fields := sessionIdentityFields(raw, "id", "result", "error")
	var id int
	if json.Unmarshal(fields["id"], &id) != nil || id != want || fields["result"] == nil {
		return false
	}
	err, present := fields["error"]
	return !present || string(err) == "null"
}

// suppliedParentThreadID checks exact relationship keys and rejects ambiguous
// spellings without changing how the base session summary is projected.
func suppliedParentThreadID(raw []byte, want string) (string, bool) {
	top := sessionIdentityFields(raw, "thread")
	fields := sessionIdentityFields(top["thread"], "id", "parentThreadId")
	var child, parent string
	if json.Unmarshal(fields["id"], &child) != nil || child != want {
		return "", false
	}
	if json.Unmarshal(fields["parentThreadId"], &parent) != nil || !safeSessionID(parent) {
		return "", true
	}
	return parent, true
}

func sessionIdentityFields(raw []byte, names ...string) map[string]json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage, len(names))
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil
		}
		key, ok := token.(string)
		if !ok {
			return nil
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil
		}
		for _, name := range names {
			if !strings.EqualFold(key, name) {
				continue
			}
			if _, duplicate := fields[name]; duplicate || key != name {
				fields[name] = nil
			} else {
				fields[name] = value
			}
			break
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil
	}
	return fields
}

func observedParentThreadID(thread string, claims map[string]string) string {
	parent := claims[thread]
	if _, present := claims[parent]; !present {
		return ""
	}
	// A chain that exceeds the number of validated reads repeats a thread.
	for next, hops := parent, 0; next != ""; next, hops = claims[next], hops+1 {
		if hops == len(claims) {
			return ""
		}
	}
	return parent
}
