package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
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
		{"managed login", constants.ToolClaude, selected, nil, constants.ReloginWarningStoreManaged},
		{"managed login with another isolated account", constants.ToolClaude, selected, map[string]string{constants.ToolClaude: "side"}, constants.ReloginWarningStoreManaged},
		{"isolated home of the account", constants.ToolClaude, selected, map[string]string{constants.ToolClaude: "main"}, constants.ReloginWarningStoreSaved},
		{"isolated home of another tool", constants.ToolClaude, selected, map[string]string{constants.ToolCodex: "main"}, constants.ReloginWarningStoreManaged},
		{"no managed login", constants.ToolClaude, time.Time{}, nil, constants.ReloginWarningStoreSaved},
		{"other tool", constants.ToolCodex, selected, nil, constants.ReloginWarningStoreSaved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reloginWarningStore(tc.tool, "main", tc.shared, tc.isolated); got != tc.want {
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
		isolated  *[]globalIsolatedStatus
		phase     string
		want      string
	}{
		{"known selection", constants.QuotaSelectionKnown, &[]globalIsolatedStatus{}, constants.QuotaPhaseComplete, constants.ReloginWarningStoreManaged},
		{"isolated selection", constants.QuotaSelectionKnown, &[]globalIsolatedStatus{{Tool: constants.ToolClaude, Account: "main"}}, constants.QuotaPhaseComplete, constants.ReloginWarningStoreSaved},
		{"unknown selection", constants.QuotaSelectionUnknown, nil, constants.QuotaPhaseComplete, ""},
		// The baseline is written before the managed-login lookup.
		{"baseline", constants.QuotaSelectionKnown, &[]globalIsolatedStatus{}, constants.QuotaPhaseBaseline, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{SelectionState: tc.selection, GlobalIsolated: tc.isolated, Phase: tc.phase, Accounts: []quotaAccount{
				{Tool: constants.ToolClaude, Account: "main", SharedConfigLoginAt: selected},
			}}
			report.setAccountDecisions()
			if got := report.Accounts[0].ReloginWarningStore; got != tc.want {
				t.Fatalf("store = %q, want %q", got, tc.want)
			}
		})
	}
}

// Older Native clients decode these rows strictly, so the decisions need their own opt-in.
func TestAccountDecisionsOptIn(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	acc := account.Account{Version: 1, Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now()}
	if err := account.Save(app.Paths.AccountDir(acc.Tool, acc.Name), acc); err != nil {
		t.Fatal(err)
	}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	const field = `"relogin_warning_store": "saved_credential"`
	const selection = `"global_selection": [
    {
      "tool": "claude",
      "mode": "shared",
      "account": "main"
    }
  ]`
	for _, tc := range []struct {
		name string
		env  string
		args []string
		want bool
	}{
		{"account JSON", "1", []string{"ls", "account", "--json"}, true},
		{"cached account JSON", "1", []string{"ls", "account", "--cached-only", "--json"}, true},
		{"without opt-in", "", []string{"ls", "account", "--json"}, false},
		{"other value", "true", []string{"ls", "account", "--json"}, false},
		{"account text", "1", []string{"ls", "account"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(constants.EnvKaeAccountDecisions, tc.env)
			code, out := captureStdout(t, func() int { return Root(tc.args) })
			mustExit(t, constants.ExitOK, code, out)
			for _, want := range []string{field, selection} {
				if strings.Contains(out, want) != tc.want {
					t.Fatalf("%s presence = %t, want %t: %s", want, !tc.want, tc.want, out)
				}
			}
			if !tc.want && (strings.Contains(out, "relogin_warning_store") || strings.Contains(out, "global_selection")) {
				t.Fatalf("decisions without the opt-in: %s", out)
			}
		})
	}

	writeFile(t, app.Paths.StateFile(), "{")
	t.Setenv(constants.EnvKaeAccountDecisions, "1")
	code, out := captureStdout(t, func() int { return Root([]string{"ls", "account", "--json"}) })
	mustExit(t, constants.ExitError, code, out)
	if strings.Contains(out, "relogin_warning_store") || strings.Contains(out, "global_selection") {
		t.Fatalf("an unreadable selection produced a decision: %s", out)
	}
}

func TestQuotaWatchAccountDecisionsOptIn(t *testing.T) {
	selected := &[]globalSelection{{Tool: constants.ToolClaude, Mode: constants.GlobalSelectionUnknown}}
	for _, tc := range []struct {
		name  string
		env   string
		want  string
		local bool
	}{
		{"provider opted in", "1", constants.ReloginWarningStoreSaved, false},
		{"provider without opt-in", "", "", false},
		{"local opted in", "1", constants.ReloginWarningStoreSaved, true},
		{"local without opt-in", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			reset := app.Now().UTC().Add(5 * time.Hour)
			quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == constants.EnvKaeAccountDecisions {
					return tc.env
				}
				return getenv(key)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 30, reset, false)))}, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, out := captureStdout(t, func() int {
				if tc.local {
					return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
				}
				return runQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks)
			})
			var snapshot quotaSnapshot
			if err := json.Unmarshal([]byte(out), &snapshot); code != 0 || err != nil || len(snapshot.Accounts) != 1 {
				t.Fatalf("watch failed: code=%d err=%v out=%s", code, err, out)
			}
			if got := snapshot.Accounts[0].ReloginWarningStore; got != tc.want {
				t.Fatalf("store = %q, want %q: %s", got, tc.want, out)
			}
			var wantSelection *[]globalSelection
			if tc.env == "1" {
				wantSelection = selected
			}
			if (snapshot.GlobalSelection == nil) != (wantSelection == nil) ||
				wantSelection != nil && !slices.Equal(*snapshot.GlobalSelection, *wantSelection) {
				t.Fatalf("selection = %+v, want %+v: %s", snapshot.GlobalSelection, wantSelection, out)
			}
		})
	}
}
