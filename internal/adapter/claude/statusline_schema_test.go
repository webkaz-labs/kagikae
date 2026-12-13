package claude

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// statuslineInputSchema documents what kae reads of Claude's statusline input.
// It is open, test-only and not embedded in kae.
const statuslineInputSchema = "testdata/statusline-input.schema.json"

var statuslineSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return jsonschema.NewCompiler().Compile(statuslineInputSchema + "#/$defs/statusline_input")
})

// validateStatuslineInput fails unless a fixture is upstream's statusline
// input as the schema documents it.
func validateStatuslineInput(t *testing.T, input string) {
	t.Helper()
	schema, err := statuslineSchema()
	if err != nil {
		t.Fatal(err)
	}
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(input))
	if err == nil {
		err = schema.Validate(value)
	}
	if err != nil {
		t.Fatalf("fixture is not a statusline input: %v\n%s", err, input)
	}
}

// TestStatuslineInputSchema holds the decode types and the schema to the same
// keys, and the schema open.
func TestStatuslineInputSchema(t *testing.T) {
	document, err := os.ReadFile(statuslineInputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(document, []byte(`"additionalProperties": false`)) {
		t.Error("the schema must stay open: upstream adds keys")
	}
	mismatches, err := jsonkeys.SchemaMismatches(document, "json", map[string][]jsonkeys.Source{
		"statusline_input": {{Type: reflect.TypeFor[statuslineInput]()}},
		"rate_limits":      {{Type: reflect.TypeFor[statuslineRateLimits]()}},
		"rate_window":      {{Type: reflect.TypeFor[statuslineWindow]()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, mismatch := range mismatches {
		t.Error(mismatch)
	}
}
