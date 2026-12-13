package claude

import (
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
// contract cases.
func TestStatuslineInputFixturesMatchSchema(t *testing.T) {
	var inputs []string
	for _, tc := range usageFromStatuslineCases {
		inputs = append(inputs, tc.input)
	}
	jsonkeys.CheckUpstreamFixtures(t, []jsonkeys.Fixtures{{Def: "statusline_input", Values: inputs}}, validateStatusline)
}
