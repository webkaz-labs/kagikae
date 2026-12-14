package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

func TestReloginWarningStore(t *testing.T) {
	selected := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		tool     string
		shared   time.Time
		isolated map[string]string
		want     string
	}{
		{"managed login", constants.ToolClaude, selected, nil, string(constants.ReloginWarningStoreManaged)},
		{"managed login with another isolated account", constants.ToolClaude, selected, map[string]string{constants.ToolClaude: "side"}, string(constants.ReloginWarningStoreManaged)},
		{"isolated home of the account", constants.ToolClaude, selected, map[string]string{constants.ToolClaude: "main"}, string(constants.ReloginWarningStoreSaved)},
		{"isolated home of another tool", constants.ToolClaude, selected, map[string]string{constants.ToolCodex: "main"}, string(constants.ReloginWarningStoreManaged)},
		{"no managed login", constants.ToolClaude, time.Time{}, nil, string(constants.ReloginWarningStoreSaved)},
		{"other tool", constants.ToolCodex, selected, nil, string(constants.ReloginWarningStoreSaved)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reloginWarningStore(tc.tool, "main", tc.shared, tc.isolated); got != constants.ReloginWarningStore(tc.want) {
				t.Fatalf("store = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuotaSnapshotReloginWarningStores(t *testing.T) {
	selected := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		selection string
		isolated  *reportschema.List[globalIsolatedStatus]
		phase     string
		want      string
	}{
		{"known selection", string(constants.QuotaSelectionKnown), &reportschema.List[globalIsolatedStatus]{}, string(constants.QuotaPhaseComplete), string(constants.ReloginWarningStoreManaged)},
		{"isolated selection", string(constants.QuotaSelectionKnown), &reportschema.List[globalIsolatedStatus]{{Tool: constants.ToolClaude, Account: "main"}}, string(constants.QuotaPhaseComplete), string(constants.ReloginWarningStoreSaved)},
		{"unknown selection", string(constants.QuotaSelectionUnknown), nil, string(constants.QuotaPhaseComplete), ""},
		// The baseline is written before the managed-login lookup.
		{"baseline", string(constants.QuotaSelectionKnown), &reportschema.List[globalIsolatedStatus]{}, string(constants.QuotaPhaseBaseline), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{SelectionState: constants.QuotaSelectionState(tc.selection), GlobalIsolated: tc.isolated, Phase: constants.QuotaPhase(tc.phase), Accounts: []quotaAccount{
				{Tool: constants.ToolClaude, Account: "main", SharedConfigLoginAt: selected},
			}}
			report.setAccountDecisions(func() bool { return true })
			if got := report.Accounts[0].ReloginWarningStore; got != constants.ReloginWarningStore(tc.want) {
				t.Fatalf("store = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuotaWatchAccountDecisions(t *testing.T) {
	selected := []globalSelection{{Tool: constants.ToolClaude, Mode: constants.GlobalSelectionUnknown}}
	for _, tc := range []struct {
		name                    string
		localOnly, includeLocal bool
	}{
		{"provider only", false, false},
		{"provider and local", false, true},
		{"local only", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			reset := app.Now().UTC().Add(5 * time.Hour)
			quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 30, reset, false)))}, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, out := captureStdout(t, func() int {
				if tc.localOnly {
					return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
				}
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: tc.includeLocal}, nil)
			})
			mustExit(t, constants.ExitOK, code, out)
			decoder := json.NewDecoder(strings.NewReader(out))
			if tc.includeLocal {
				var baseline quotaSnapshot
				if err := decoder.Decode(&baseline); err != nil || len(baseline.Accounts) != 1 || baseline.Phase != constants.QuotaPhaseBaseline ||
					baseline.GlobalSelection == nil || !slices.Equal(*baseline.GlobalSelection, selected) || baseline.Accounts[0].ReloginWarningStore != "" {
					t.Fatalf("baseline selection or store = %+v: %s", baseline, out)
				}
			}
			var snapshot quotaSnapshot
			if err := decoder.Decode(&snapshot); err != nil || len(snapshot.Accounts) != 1 {
				t.Fatalf("watch failed: err=%v out=%s", err, out)
			}
			if got := snapshot.Accounts[0].ReloginWarningStore; got != constants.ReloginWarningStoreSaved {
				t.Fatalf("store = %q: %s", got, out)
			}
			if snapshot.GlobalSelection == nil || !slices.Equal(*snapshot.GlobalSelection, selected) {
				t.Fatalf("selection = %+v, want %+v: %s", snapshot.GlobalSelection, selected, out)
			}
		})
	}
}
