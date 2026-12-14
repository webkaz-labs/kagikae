package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A response with an unstarted five-hour period (0%, no reset time) supersedes
// the account's older statusline record of an elapsed five-hour period, so the
// refresh projection keeps the row sampled instead of falling back to replay.
func TestRefreshProjectionKeepsSampledBesideElapsedStatusline(t *testing.T) {
	chdirTemp(t)
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "side"
	now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
	app.Now = func() time.Time { return now.Add(-72 * time.Hour) }
	quotaTestCapture(t, app, tool, name, "", credentialArtifactName(tool))
	// The statusline record is from the previous day and its 5h period has ended.
	dir := app.Paths.AccountDir(tool, name)
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	recordAt := now.Add(-11 * time.Hour)
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
	}
	input := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":%d},"seven_day":{"used_percentage":50,"resets_at":%d}}}`, recordAt.Add(2*time.Hour).Unix(), now.Add(24*time.Hour).Unix())
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput([]byte(input)), recordAt, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), recordAt, recordAt); err != nil {
		t.Fatal(err)
	}
	app.Now = func() time.Time { return now }
	weeklyReset := now.Add(24 * time.Hour)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":55,"resets_at":%q}}`, weeklyReset.Format(time.RFC3339))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	collector := newQuotaCollector(app)
	collector.retained = map[toolAccount]quotaSampledRow{}
	var report quotaSnapshot
	for i := 0; i < 3; i++ {
		now = now.Add(usageReadingTTL + time.Second)
		if report, _, err = collector.tick(t.Context()); err != nil || len(report.Accounts) != 1 {
			t.Fatalf("tick %d: %+v %v", i, report, err)
		}
	}
	ticked := report.Accounts[0]
	now = now.Add(time.Second)
	projected, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
	if err != nil || len(projected.Accounts) != 1 {
		t.Fatalf("projection: %+v %v", projected, err)
	}
	row := projected.Accounts[0]
	if ticked.State != constants.QuotaSampled || row.State != constants.QuotaSampled {
		t.Fatalf("states: tick=%s projection=%s", ticked.State, row.State)
	}
	if row.Usage == nil || row.Usage.StatuslineFallback != nil || len(row.Usage.Windows) != 2 ||
		row.Usage.Windows[0].ID != constants.UsageWindowFiveHour || row.Usage.Windows[0].UsedPercent != 0 || !row.Usage.Windows[0].ResetsAt.IsZero() ||
		row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryRemoteResponse {
		t.Fatalf("projection did not keep the provider reading: %+v", row.Usage)
	}
}
