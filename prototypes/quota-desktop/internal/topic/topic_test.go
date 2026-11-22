package topic

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func input() Input {
	return Input{SchemaVersion: 1, Events: []Event{{ID: "e1", Kind: "edit", Label: "入力検証の境界条件"}}}
}

const availableReply = `{"schema_version":1,"availability":"available","reason":"none","topic":"入力検証","evidence_ids":["e1"]}`

func TestEncodeTopicProjection(t *testing.T) {
	data, err := Encode(input())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"events":[{"id":"e1","kind":"edit","label":"入力検証の境界条件"}]}`
	if string(data) != want {
		t.Fatalf("private projection changed: %s", data)
	}
	for _, tc := range []struct {
		name   string
		change func(*Input)
	}{
		{"version", func(i *Input) { i.SchemaVersion = 2 }},
		{"empty", func(i *Input) { i.Events = nil }},
		{"many", func(i *Input) { i.Events = make([]Event, 33) }},
		{"duplicate", func(i *Input) { i.Events = append(i.Events, i.Events[0]) }},
		{"identity", func(i *Input) { i.Events[0].ID = "../side" }},
		{"kind", func(i *Input) { i.Events[0].Kind = "agent_report" }},
		{"long_label", func(i *Input) { i.Events[0].Label = strings.Repeat("あ", 97) }},
		{"control", func(i *Input) { i.Events[0].Label = "bad\ntext" }},
		{"format", func(i *Input) { i.Events[0].Label = "bad\u202etext" }},
		{"blank", func(i *Input) { i.Events[0].Label = " " }},
		{"utf8", func(i *Input) { i.Events[0].Label = string([]byte{0xff}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := input()
			tc.change(&bad)
			if _, err := Encode(bad); err != ErrInvalidInput {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestDecodeStrictFlatReply(t *testing.T) {
	boundary := input()
	boundary.Events[0].Label = strings.Repeat("あ", 96)
	if _, err := Encode(boundary); err != nil {
		t.Fatal("96-rune label rejected")
	}
	exactTopic := strings.Replace(availableReply, `"入力検証"`, `"`+strings.Repeat("あ", 40)+`"`, 1)
	if _, err := Decode([]byte(exactTopic), input()); err != nil {
		t.Fatal("40-rune topic rejected")
	}
	for _, tc := range []struct{ name, data, topic string }{
		{"available", availableReply, "入力検証"},
		{"distinct_subject", strings.Replace(availableReply, `"入力検証"`, `"Transaction-1 review"`, 1), "Transaction-1 review"},
		{"valid_surrogate_pair", `{"schema_version":1,"availability":"available","reason":"none","topic":"\ud83d\ude00","evidence_ids":["e1"]}`, "😀"},
		{"literal_U+FFFD", `{"schema_version":1,"availability":"available","reason":"none","topic":"�","evidence_ids":["e1"]}`, "�"},
		{"escaped_U+FFFD", `{"schema_version":1,"availability":"available","reason":"none","topic":"\ufffd","evidence_ids":["e1"]}`, "�"},
		{"literal_escaped_backslash", `{"schema_version":1,"availability":"available","reason":"none","topic":"\\ud800","evidence_ids":["e1"]}`, `\ud800`},
		{"escaped_slash", `{"schema_version":1,"availability":"available","reason":"none","topic":"\/","evidence_ids":["e1"]}`, "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Decode([]byte(tc.data), input())
			if err != nil || result.Availability != AvailabilityAvailable || result.Topic != tc.topic || len(result.EvidenceIDs) != 1 {
				t.Fatalf("result=%+v error=%v", result, err)
			}
		})
	}
	cases := []struct{ name, data string }{
		{"lone_high_surrogate", `{"schema_version":1,"availability":"available","reason":"none","topic":"\ud800","evidence_ids":["e1"]}`},
		{"lone_low_surrogate", `{"schema_version":1,"availability":"available","reason":"none","topic":"\udc00","evidence_ids":["e1"]}`},
		{"unknown", strings.Replace(availableReply, `"topic":`, `"execution":"done","topic":`, 1)},
		{"duplicate", strings.Replace(availableReply, `"topic":`, `"topic":"other","topic":`, 1)},
		{"escaped_duplicate", strings.Replace(availableReply, `"topic":`, `"t\u006fpic":"other","topic":`, 1)},
		{"trailing", availableReply + `{}`},
		{"missing", `{"schema_version":1,"topic":"","evidence_ids":[]}`},
		{"null_topic", strings.Replace(availableReply, `"入力検証"`, `null`, 1)},
		{"null_ids", strings.Replace(availableReply, `["e1"]`, `null`, 1)},
		{"wrong_type", strings.Replace(availableReply, `["e1"]`, `[1]`, 1)},
		{"bad_enum", strings.Replace(availableReply, `"available"`, `"complete"`, 1)},
		{"reason", strings.Replace(availableReply, `"none"`, `"model_unavailable"`, 1)},
		{"version", strings.Replace(availableReply, `"schema_version":1`, `"schema_version":2`, 1)},
		{"foreign_evidence", strings.Replace(availableReply, `["e1"]`, `["side-event"]`, 1)},
		{"duplicate_ids", strings.Replace(availableReply, `["e1"]`, `["e1","e1"]`, 1)},
		{"empty_ids", strings.Replace(availableReply, `["e1"]`, `[]`, 1)},
		{"empty_topic", strings.Replace(availableReply, `"入力検証"`, `""`, 1)},
		{"ordinal_in_topic", strings.Replace(availableReply, `"入力検証"`, `"action-1_read"`, 1)},
		{"ordinal_in_japanese_topic", strings.Replace(availableReply, `"入力検証"`, `"ACTION-1の確認"`, 1)},
		{"long_topic", strings.Replace(availableReply, `"入力検証"`, `"`+strings.Repeat("あ", 41)+`"`, 1)},
		{"control", strings.Replace(availableReply, `"入力検証"`, `"a\nb"`, 1)},
		{"format", strings.Replace(availableReply, `"入力検証"`, `"a\u202eb"`, 1)},
		{"blank", strings.Replace(availableReply, `"入力検証"`, `" "`, 1)},
		{"utf8", string(append([]byte(availableReply), 0xff))},
		{"oversized", strings.Repeat("x", MaxOutputBytes+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.data), input()); err != ErrInvalidOutput {
				t.Fatal("malformed reply accepted")
			}
		})
	}
}

func TestUnavailableAndErrorAreNotGeneratedState(t *testing.T) {
	for _, tc := range []struct {
		availability Availability
		reason       Reason
	}{
		{AvailabilityUnavailable, ReasonUnsupportedOS},
		{AvailabilityUnavailable, ReasonModelUnavailable},
		{AvailabilityUnavailable, ReasonUnsupportedLocale},
		{AvailabilityError, ReasonInvalidInput},
		{AvailabilityError, ReasonGenerationFailed},
		{AvailabilityError, ReasonInvalidOutput},
	} {
		raw, _ := json.Marshal(struct {
			SchemaVersion int `json:"schema_version"`
			Result
		}{1, failure(tc.availability, tc.reason)})
		result, err := Decode(raw, input())
		if err != nil || result.Availability != tc.availability || result.Reason != tc.reason || result.EvidenceIDs == nil {
			t.Fatalf("semantic availability: %+v %v", result, err)
		}
		unsafe := bytes.Replace(raw, []byte(`"topic":""`), []byte(`"topic":"修正完了"`), 1)
		if _, err := Decode(unsafe, input()); err != ErrInvalidOutput {
			t.Fatal("error envelope retained generated content")
		}
	}
}
