package claude

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// statuslineInputSchema documents what kae reads of Claude's statusline input.
// It is open, test-only and not embedded in kae.
const statuslineInputSchema = "testdata/statusline-input.schema.json"

var statuslineCompiler = sync.OnceValue(jsonschema.NewCompiler)

// validateStatusline checks value against #/$defs/def.
func validateStatusline(def, value string) error {
	schema, err := statuslineCompiler().Compile(statuslineInputSchema + "#/$defs/" + def)
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(strings.NewReader(value))
	if err != nil {
		return err
	}
	return schema.Validate(instance)
}

func TestStatuslineInputSchemaMatchesDecodeTypes(t *testing.T) {
	jsonkeys.CheckUpstreamTypes(t, statuslineInputSchema, map[string][]jsonkeys.Source{
		"statusline_input": {jsonkeys.Src[statuslineInput]()},
		"rate_limits":      {jsonkeys.Src[statuslineRateLimits]()},
		"rate_window":      {jsonkeys.Src[statuslineWindow]()},
	})
}

// TestStatuslineInputFixturesMatchSchema validates the inputs of the statusline
// contract cases, and their rate_limits and windows against their own entries.
func TestStatuslineInputFixturesMatchSchema(t *testing.T) {
	var inputs, limits, windows []string
	for _, tc := range usageFromStatuslineCases {
		inputs = append(inputs, tc.input)
		var doc struct {
			RateLimits map[string]json.RawMessage `json:"rate_limits"`
		}
		if err := json.Unmarshal([]byte(tc.input), &doc); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(doc.RateLimits)
		limits = append(limits, string(raw))
		for _, window := range doc.RateLimits {
			windows = append(windows, string(window))
		}
	}
	jsonkeys.CheckUpstreamFixtures(t, statuslineInputSchema, []jsonkeys.Fixture{
		{Def: "statusline_input", Values: inputs},
		{Def: "rate_limits", Values: limits},
		{Def: "rate_window", Values: windows},
	}, nil, validateStatusline)
}
