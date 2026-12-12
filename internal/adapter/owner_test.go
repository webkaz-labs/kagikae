package adapter_test

import (
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Only claude and codex compare owners: their credentials name the account they
// belong to. A tool that implemented the comparison by accident would have its
// recaptures declined on its answer.
func TestOnlyCredentialNamingToolsAreOwnerComparers(t *testing.T) {
	for _, tool := range constants.Tools {
		a, err := adapter.ForTool(tool)
		if err != nil {
			t.Fatal(err)
		}
		_, compares := a.(adapter.OwnerComparer)
		if want := tool == constants.ToolClaude || tool == constants.ToolCodex; compares != want {
			t.Errorf("%s implements OwnerComparer = %v, want %v", tool, compares, want)
		}
	}
}
