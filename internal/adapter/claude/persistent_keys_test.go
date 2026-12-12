package claude

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// TestPersistentKeySets pins the keys of the statusline files this package
// writes, like the golden in internal/cmd (docs/DATA-MODEL.md). Rerun with
// KAE_UPDATE_PERSISTENT_KEYS=1 after a reviewed change.
func TestPersistentKeySets(t *testing.T) {
	const golden = "testdata/persistent-keys.golden"
	want := []byte(jsonkeys.Golden([]jsonkeys.File{
		{Name: "statusline sessions", Type: reflect.TypeFor[sessionRecords](), Tag: "json"},
		{Name: "usage-exact.json", Type: reflect.TypeFor[usageExactSnapshot](), Tag: "json"},
	}))
	if os.Getenv("KAE_UPDATE_PERSISTENT_KEYS") == "1" {
		if err := os.WriteFile(golden, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(golden)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the types (rerun with KAE_UPDATE_PERSISTENT_KEYS=1): %v", golden, err)
	}
}
