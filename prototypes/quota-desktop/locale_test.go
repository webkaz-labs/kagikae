package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func TestRenderedAccountSearchClearLanguage(t *testing.T) {
	for _, tc := range []struct {
		language, clear string
	}{
		{"en", "Clear"}, {"ja", "消去"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			a := overview.New(tc.language == "ja")
			tt := renderTester(a.View, 360, 500, false, tc.language)
			tt.Key(ui.Cmd, ui.KeyF)
			tt.Type("main")
			if _, ok := tt.AccessByRole(ui.RoleButton, tc.clear); !ok {
				t.Fatalf("missing %q clear action", tc.clear)
			}
			if err := tt.Click(tc.clear); err != nil {
				t.Fatal(err)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, tc.clear); ok {
				t.Fatal("clear action remains after clearing the search")
			}
		})
	}
}
