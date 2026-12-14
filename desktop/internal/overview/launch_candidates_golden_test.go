package overview

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// testdata/launch_candidates_selected_beside_exhausted.json is the CLI's
// launch_candidates for the "eligible account beside an exhausted one" case of
// TestQuotaPickExplainsWindowsAndRecheck, which fails when the producer stops
// matching it. Native must accept it whole and show each account's reason, the
// limiting window and the next check the CLI explains.
func TestLaunchAdviceShowsTheCLIReasonsAndNextChecks(t *testing.T) {
	raw, err := os.ReadFile("testdata/launch_candidates_selected_beside_exhausted.json")
	if err != nil {
		t.Fatal(err)
	}
	var cli struct {
		EvaluatedAt time.Time `json:"evaluated_at"`
		Tools       []struct {
			Tool     string `json:"tool"`
			Accounts []struct {
				Account    string    `json:"account"`
				Generation time.Time `json:"quota_generation"`
				Reason     string    `json:"reason"`
				Limiting   string    `json:"limiting_window"`
				ObservedAt time.Time `json:"observed_at"`
				RecheckAt  time.Time `json:"recheck_at"`
			} `json:"accounts"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &cli); err != nil || len(cli.Tools) != 1 || len(cli.Tools[0].Accounts) != 3 {
		t.Fatalf("fixture: %v %+v", err, cli)
	}
	tool := cli.Tools[0]
	snapshot := quotaSnapshot{Phase: "complete", ObservedAt: cli.EvaluatedAt, LaunchCandidates: raw}
	for _, row := range tool.Accounts {
		snapshot.Accounts = append(snapshot.Accounts, quotaAccount{Tool: tool.Tool, Name: row.Account, QuotaGeneration: quotaRecordTime{row.Generation}})
	}
	advice := snapshot.launchAdvice(cli.EvaluatedAt)
	if len(advice) != len(tool.Accounts) {
		t.Fatalf("native rejected the CLI's report: %d of %d accounts", len(advice), len(tool.Accounts))
	}
	a := testApp()
	for _, row := range tool.Accounts {
		got := Account{QuotaGeneration: quotaRecordTime{row.Generation}, launchAdvice: advice[[2]string{tool.Tool, row.Account}]}.currentLaunchAdvice(cli.EvaluatedAt)
		if got == nil {
			t.Fatalf("%s: advice not current at the evaluation time", row.Account)
		}
		detail := a.launchAdviceDetail(got)
		want := []string{
			a.text("launchReason_"+row.Reason) + " (" + windowName(Window{ID: row.Limiting}) + ")",
			a.text("launchProviderReading") + " " + row.ObservedAt.Local().Format(localDateTimeMinutes),
		}
		if !row.RecheckAt.IsZero() {
			want = append(want, fmt.Sprintf(a.text("launchRecheck"), row.RecheckAt.Local().Format(localDateTimeMinutes)))
		}
		for _, part := range want {
			if !strings.Contains(detail, part) {
				t.Errorf("%s (%s): %q missing from %q", row.Account, row.Reason, part, detail)
			}
		}
	}
}
