package overview

import (
	"testing"
	"time"
)

func setFixtureSwitchSelection(rows []Account, tool, account string, mode switchMode) {
	decision := &cliSelection{}
	if account != "" {
		decision.target = switchTarget{Tool: tool, Account: account, Mode: mode}
		decision.known = true
	}
	for i := range rows {
		if rows[i].Tool == tool {
			rows[i].cliSelection = decision
		}
	}
}

func TestRecordedSwitchSelectionFollowsCLI(t *testing.T) {
	shared := &cliSelection{switchTarget{Tool: "claude", Account: "main"}, true}
	isolated := &cliSelection{switchTarget{Tool: "claude", Account: "side", Mode: switchIsolated}, true}
	unknown := &cliSelection{}
	for _, tc := range []struct {
		name       string
		main, side *cliSelection
		want       switchTarget
		known      bool
	}{
		{"CLI shared", shared, shared, shared.target, true},
		{"CLI isolated", isolated, isolated, isolated.target, true},
		{"CLI unknown", unknown, unknown, switchTarget{}, false},
		{"rows from different reports", shared, isolated, switchTarget{}, false},
		{"missing decision", nil, nil, switchTarget{}, false},
		{"decision missing from one row", isolated, nil, switchTarget{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The recorded fields alone select the shared main account.
			rows := []Account{
				{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", cliSelection: tc.main},
				{Tool: "claude", Name: "side", GlobalMode: "shared", cliSelection: tc.side},
			}
			if got, known := recordedSwitchSelection(rows, "claude"); got != tc.want || known != tc.known {
				t.Fatalf("selection = %+v %t, want %+v %t", got, known, tc.want, tc.known)
			}
		})
	}
}

func TestGlobalSelectionDecoding(t *testing.T) {
	const accounts = `[{"tool":"claude","account":"main","active":true,"credential":"ok"},{"tool":"claude","account":"side","active":false,"credential":"ok"}]`
	for _, tc := range []struct {
		name, selection string
		want            switchTarget
		known, valid    bool
	}{
		{"shared", `[{"tool":"claude","mode":"shared","account":"main"}]`, switchTarget{Tool: "claude", Account: "main"}, true, true},
		{"isolated", `[{"tool":"claude","mode":"isolated","account":"side"}]`, switchTarget{Tool: "claude", Account: "side", Mode: switchIsolated}, true, true},
		// The recorded fields would select main; the CLI could not decide.
		{"unknown", `[{"tool":"claude","mode":"unknown"}]`, switchTarget{}, false, true},
		{"unknown with an account", `[{"tool":"claude","mode":"unknown","account":"main"}]`, switchTarget{}, false, false},
		{"unlisted account", `[{"tool":"claude","mode":"shared","account":"alt"}]`, switchTarget{}, false, false},
		{"unlisted tool", `[{"tool":"claude","mode":"shared","account":"main"},{"tool":"codex","mode":"unknown"}]`, switchTarget{}, false, false},
		{"missing tool", `[]`, switchTarget{}, false, true},
		{"omitted decisions", "", switchTarget{}, false, true},
		{"duplicate tool", `[{"tool":"claude","mode":"unknown"},{"tool":"claude","mode":"unknown"}]`, switchTarget{}, false, false},
		{"unknown mode", `[{"tool":"claude","mode":"bound","account":"main"}]`, switchTarget{}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection := ""
			if tc.selection != "" {
				selection = `,"global_selection":` + tc.selection
			}
			listing := `{"schema_version":1,"global_isolated":[],"accounts":` + accounts + selection + `}`
			result, err := decodeAccountInventory([]byte(listing))
			if (err == nil) != tc.valid {
				t.Fatalf("listing error = %v, want valid=%t", err, tc.valid)
			}
			if tc.valid {
				if got, known := recordedSwitchSelection(result.accounts, "claude"); got != tc.want || known != tc.known {
					t.Fatalf("listing selection = %+v %t, want %+v %t", got, known, tc.want, tc.known)
				}
			}
			for _, phase := range []string{"baseline", "complete"} {
				state := `"pending"`
				if phase == "complete" {
					state = `"sampled"`
				}
				rows := `[{"tool":"claude","account":"main","active":true,"state":` + state + `,"forecasts":[]},{"tool":"claude","account":"side","active":false,"state":` + state + `,"forecasts":[]}]`
				frame := `{"schema_version":1,"event":"snapshot","phase":"` + phase + `","observed_at":"2026-11-17T00:00:00Z","selection_state":"known","global_isolated":[],"accounts":` + rows + selection + `}`
				snapshot, err := decodeQuota([]byte(frame))
				if (err == nil) != tc.valid {
					t.Fatalf("%s error = %v, want valid=%t", phase, err, tc.valid)
				}
				if tc.valid {
					index, _ := snapshot.selections()
					if got := index["claude"]; got.target != tc.want || got.known != tc.known {
						t.Fatalf("%s selection = %+v, want %+v known=%t", phase, got, tc.want, tc.known)
					}
				}
			}
		})
	}
	// A watch that cannot read the recorded selection has none to report.
	frame := `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"sampled","forecasts":[]}],"global_selection":[{"tool":"claude","mode":"unknown"}]}`
	if _, err := decodeQuota([]byte(frame)); err == nil {
		t.Fatal("a selection beside an unknown selection state was accepted")
	}
}

// A watch report the CLI could not decide must not confirm a switch the UI
// already knows, although its rows still carry the old active account.
func TestUndecidedWatchSelectionIsNotKnown(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	registration := quotaRecordTime{testNow.Add(-48 * time.Hour)}
	before := []Account{{
		Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", QuotaGeneration: registration,
		cliSelection: &cliSelection{switchTarget{Tool: "claude", Account: "main"}, true},
	}}
	a.Accounts = before
	a.applyQuota(quotaSnapshot{
		Phase: "complete", ObservedAt: testNow, SelectionState: "known", Isolated: &[]isolatedSelection{},
		Selection: &[]globalSelection{{Tool: "claude", Mode: "unknown"}},
		Accounts:  []quotaAccount{{Tool: "claude", Name: "main", Active: new(true), State: "sampled", Forecasts: []Forecast{}, QuotaGeneration: registration}},
	})
	if _, known := recordedSwitchSelection(a.Accounts, "claude"); known {
		t.Fatalf("undecided report became a known selection: %+v", a.Accounts)
	}
	if matchingRecordedSelections(before, a.Accounts)["claude"] {
		t.Fatal("undecided report matched the earlier selection")
	}
}

func TestAuthoritativeSelectionDifferenceRevalidatesWatchInventory(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	known := &cliSelection{switchTarget{Tool: "claude", Account: "main"}, true}
	past := Account{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", cliSelection: known}
	isolated := map[string]string{}
	unchanged := *known
	for _, tc := range []struct {
		name string
		next *cliSelection
		want bool
	}{
		{"same decision", &unchanged, false},
		{"missing decision", nil, false},
		{"explicitly unknown", &cliSelection{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			watch := past
			watch.cliSelection = tc.next
			if got := a.watchInventoryDiffers([]Account{past}, isolated, []Account{watch}, isolated, ""); got != tc.want {
				t.Fatalf("watch inventory difference = %t, want %t", got, tc.want)
			}
		})
	}
}
