package claude

import (
	"reflect"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/testutil/golden"
	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// TestPersistentKeySets pins the keys of the statusline files this package
// writes, like the golden in internal/cmd (docs/DATA-MODEL.md). Rerun with
// KAE_UPDATE_PERSISTENT_KEYS=1 (jsonkeys.UpdateEnv) after a reviewed change.
func TestPersistentKeySets(t *testing.T) {
	golden.Check(t, "testdata/persistent-keys.golden", jsonkeys.UpdateEnv, jsonkeys.Golden([]jsonkeys.File{
		{Name: "statusline sessions", Type: reflect.TypeFor[sessionRecords](), Tag: "json"},
		{Name: "usage-exact.json", Type: reflect.TypeFor[usageExactSnapshot](), Tag: "json"},
	}))
}
