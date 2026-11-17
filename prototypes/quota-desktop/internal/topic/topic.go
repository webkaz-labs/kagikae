// Package topic validates the private, topic-only Apple helper protocol.
// Session identity, observed state and UI request lifetime remain with the caller.
package topic

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	SchemaVersion  = 1
	MaxEvents      = 32
	MaxLabelRunes  = 96
	MaxTopicRunes  = 40
	MaxInputBytes  = 32 << 10
	MaxOutputBytes = 8 << 10
)

type (
	Availability string
	Reason       string
)

const (
	AvailabilityAvailable   Availability = "available"
	AvailabilityUnavailable Availability = "unavailable"
	AvailabilityError       Availability = "error"
	ReasonNone              Reason       = "none"
	ReasonUnsupportedOS     Reason       = "unsupported_os"
	ReasonModelUnavailable  Reason       = "model_unavailable"
	ReasonUnsupportedLocale Reason       = "unsupported_locale"
	ReasonInvalidInput      Reason       = "invalid_request"
	ReasonGenerationFailed  Reason       = "generation_failed"
	ReasonInvalidOutput     Reason       = "invalid_output"
	ReasonHelperUnavailable Reason       = "helper_unavailable"
	ReasonHelperFailed      Reason       = "helper_failed"
	ReasonTimeout           Reason       = "timeout"
	ReasonCancelled         Reason       = "cancelled"
)

type Event struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}
type Input struct {
	SchemaVersion int     `json:"schema_version"`
	Events        []Event `json:"events"`
}
type Result struct {
	Availability Availability `json:"availability"`
	Reason       Reason       `json:"reason"`
	Topic        string       `json:"topic"`
	EvidenceIDs  []string     `json:"evidence_ids"`
}

var (
	identifier       = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	ErrInvalidInput  = errors.New("invalid topic input")
	ErrInvalidOutput = errors.New("invalid topic output")
)

func textValid(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

func Encode(input Input) ([]byte, error) {
	if input.SchemaVersion != SchemaVersion || len(input.Events) < 1 || len(input.Events) > MaxEvents {
		return nil, ErrInvalidInput
	}
	seen := make(map[string]bool, len(input.Events))
	for _, event := range input.Events {
		if !identifier.MatchString(event.ID) || seen[event.ID] || !textValid(event.Label, MaxLabelRunes) {
			return nil, ErrInvalidInput
		}
		seen[event.ID] = true
		switch event.Kind {
		case "read", "search", "edit", "command":
		default:
			return nil, ErrInvalidInput
		}
	}
	data, err := json.Marshal(input)
	if err != nil || len(data) > MaxInputBytes {
		return nil, ErrInvalidInput
	}
	return data, nil
}

func failure(availability Availability, reason Reason) Result {
	return Result{Availability: availability, Reason: reason, EvidenceIDs: []string{}}
}

// encoding/json repairs unmatched surrogate escapes to U+FFFD. Check pairing
// before decoding while leaving escaped backslashes and literal U+FFFD intact.
func surrogateEscapesValid(data []byte) bool {
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) {
			return false
		}
		if data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		first, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if !utf16.IsSurrogate(rune(first)) {
			continue
		}
		if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
			return false
		}
		second, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
		if err != nil || utf16.DecodeRune(rune(first), rune(second)) == unicode.ReplacementChar {
			return false
		}
		i += 6
	}
	return true
}

// Decode validates a single flat reply, including duplicate root keys. Shape and
// ID membership constrain scope; they do not prove the topic semantically true.
func Decode(data []byte, input Input) (Result, error) {
	invalid := func() (Result, error) { return Result{}, ErrInvalidOutput }
	if len(data) > MaxOutputBytes || !utf8.Valid(data) || !surrogateEscapesValid(data) {
		return invalid()
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return invalid()
	}
	fields := make(map[string]json.RawMessage, 5)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return invalid()
		}
		name, ok := key.(string)
		if !ok {
			return invalid()
		}
		switch name {
		case "schema_version", "availability", "reason", "topic", "evidence_ids":
		default:
			return invalid()
		}
		if _, duplicate := fields[name]; duplicate {
			return invalid()
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
		fields[name] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 5 {
		return invalid()
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return invalid()
	}
	var version int
	var result Result
	if json.Unmarshal(fields["schema_version"], &version) != nil || version != SchemaVersion ||
		json.Unmarshal(fields["availability"], &result.Availability) != nil || json.Unmarshal(fields["reason"], &result.Reason) != nil ||
		json.Unmarshal(fields["topic"], &result.Topic) != nil || json.Unmarshal(fields["evidence_ids"], &result.EvidenceIDs) != nil || result.EvidenceIDs == nil {
		return invalid()
	}
	switch result.Availability {
	case AvailabilityUnavailable:
		switch result.Reason {
		case ReasonUnsupportedOS, ReasonModelUnavailable, ReasonUnsupportedLocale:
		default:
			return invalid()
		}
	case AvailabilityError:
		switch result.Reason {
		case ReasonInvalidInput, ReasonGenerationFailed, ReasonInvalidOutput:
		default:
			return invalid()
		}
	case AvailabilityAvailable:
		if result.Reason != ReasonNone || !textValid(result.Topic, MaxTopicRunes) || len(result.EvidenceIDs) < 1 || len(result.EvidenceIDs) > 3 {
			return invalid()
		}
		ids := make(map[string]bool, len(input.Events))
		for _, event := range input.Events {
			ids[event.ID] = true
		}
		seen := make(map[string]bool, len(result.EvidenceIDs))
		for _, id := range result.EvidenceIDs {
			if !ids[id] || seen[id] {
				return invalid()
			}
			seen[id] = true
		}
		return result, nil
	default:
		return invalid()
	}
	if result.Topic != "" || len(result.EvidenceIDs) != 0 {
		return invalid()
	}
	return result, nil
}
