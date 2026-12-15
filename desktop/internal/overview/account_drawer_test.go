package overview

import (
	"fmt"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 記録のない行の詳細カードは内容の高さで止まり、枠は下の端から 30% を超えない。
func TestAccountDrawerFitsItsContentWithoutAReading(t *testing.T) {
	for _, view := range testScreens {
		a := connectedApp(true)
		a.openDetail("cursor/main")
		tt := ui.NewTesterWith(a.View, view.width, testViewHeight, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
		writeTestPNG(t, os.Getenv("KAE_ACCOUNT_DRAWER_RENDER_DIR"), fmt.Sprintf("drawer-%d-%v", view.width, view.scale), tt.Image())
		note, ok := tt.Find("記録なし")
		heading, hasHeading := tt.Find("いまの利用枠")
		if !ok || !hasHeading || note.Y < testViewHeight*.7 || heading.Y < testViewHeight*.7 {
			t.Fatalf("%+v: the card should sit as low as its content allows: %v", view, tt.Texts())
		}
	}
}
