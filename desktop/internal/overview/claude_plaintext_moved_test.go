package overview

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A watch snapshot's moved entries raise one notice that names each path with
// its restore command and stays until dismissed; anything else in the field is
// dropped without failing the snapshot (desktop/DESIGN.md).
func TestClaudePlaintextMovedNotice(t *testing.T) {
	const path, other = "/fixture-home/.claude/.credentials.json", "/fixture-home/side/.credentials.json"
	const id, otherID = "0c876c55deb23caf7e19c2d1fc886a1c", "1d987d66efc34dbf8f2ad3e2ad997b2d"
	moved := func(p, record string) string {
		return `{"path":"` + p + `","outcome":"moved","preservation_id":"` + record + `"}`
	}
	for _, test := range []struct {
		name, field string
		want        []string // the record IDs the notice names
	}{
		{"absent from an older CLI", "", nil},
		{"moved", "[" + moved(path, id) + "]", []string{id}},
		{"other outcomes", `[{"path":"` + path + `","outcome":"changed","preservation_id":"` + id + `"},{"path":"` + path + `","outcome":"kept_newer","accounts":["main"]}]`, nil},
		{"another file name dropped", "[" + moved("/fixture-home/.claude/.credentials.json.kae-"+id, id) + "]", nil},
		{"a relative path dropped", "[" + moved(".claude/.credentials.json", id) + "," + moved(other, otherID) + "]", []string{otherID}},
		{"a malformed record ID dropped", "[" + moved(path, "../"+id) + "]", nil},
		{"a repeated path dropped", "[" + moved(path, id) + "," + moved(path, otherID) + "]", []string{id}},
		{"not a list", `"moved"`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := testApp()
			field := ""
			if test.field != "" {
				field = `,"claude_plaintext_moves":` + test.field
			}
			apply := func() {
				t.Helper()
				snapshot, err := decodeQuota(cliJSON(t, []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[]`+field+"}")))
				if err != nil {
					t.Fatalf("the snapshot was rejected: %v", err)
				}
				a.applyQuota(snapshot)
			}
			apply()
			apply() // a repeated report adds nothing
			label := a.text("claudePlaintextMoved")
			view := ui.NewTester(a.View, 450, 620)
			info, shown := view.AccessByRole(ui.RoleStatus, label)
			if shown != (len(test.want) != 0) || len(a.claudePlaintextMovedFiles) != len(test.want) {
				t.Fatalf("notice shown=%t for %+v", shown, a.claudePlaintextMovedFiles)
			}
			if !shown {
				return
			}
			for _, record := range test.want {
				if !strings.Contains(info.Description, "kae preservation restore "+record) {
					t.Errorf("the notice does not name %s: %q", record, info.Description)
				}
			}
			if err := view.Click(a.text("claudePlaintextMovedDismiss")); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if _, still := view.AccessByRole(ui.RoleStatus, label); still || a.claudePlaintextMovedFiles != nil {
				t.Fatal("Dismiss kept the notice")
			}
		})
	}
}
