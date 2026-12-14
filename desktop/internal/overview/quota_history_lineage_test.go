package overview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The CLI joins the earlier generations of one verified registration into the
// current trend, so the readings it reports can predate quota_generation. The
// detail shows every one of them rather than only those after the capture.
func TestQuotaDetailShowsTrendPointsThatPredateTheRegistrationGeneration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	stamp := func(at time.Time) string { return at.Format(time.RFC3339Nano) }
	generation := now.Add(-time.Hour)
	reset := now.Add(3 * time.Hour)
	var points []string
	for i, minutes := range []int{-5 * 24 * 60, -3 * 24 * 60, -90, -80, -70} {
		points = append(points, fmt.Sprintf(`{"observed_at":%q,"used_percent":%d}`, stamp(now.Add(time.Duration(minutes)*time.Minute)), 10+10*i))
	}
	raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","quota_generation":%q,"quota_history":[
		{"id":"seven_day","minutes":10080,"state":"insufficient_history","basis":"client_response","resets_at":%q,"latest_resets_at":%q,"trend":[%s]}]}]}`,
		stamp(generation), stamp(reset), stamp(reset), strings.Join(points, ","))
	inventory, err := decodeAccountInventory([]byte(raw))
	if err != nil || len(inventory.accounts) != 1 || len(inventory.accounts[0].QuotaHistory) != 1 ||
		len(inventory.accounts[0].QuotaHistory[0].Trend) != 5 {
		t.Fatalf("earlier readings of the same registration were dropped at account load: %+v %v", inventory, err)
	}
	a := testApp()
	a.live, a.Japanese = true, true
	row := inventory.accounts[0]
	view := ui.NewTesterWith(func(c *ui.Context) { a.quotaDetail(c, row, now, true) }, 320, 220,
		ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	item, ok := view.Access("7d · 50% 使用")
	if !ok {
		t.Fatalf("detail lost the saved trend: %v", view.Texts())
	}
	// The description spans the first reading, five days old and before the generation.
	if !strings.Contains(item.Description, "4d22h") || !strings.Contains(item.Description, "10% → 50%") {
		t.Fatalf("detail did not span every reading of the registration: %+v", item)
	}
}
