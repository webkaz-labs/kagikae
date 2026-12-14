package cmd

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// A switch-away recapture files the live login under the active account's name
// and resets captured_at. When the live credential proves the same user,
// organization and scopes, the earlier capture joins quota_lineage so its
// history continues; a changed quota scope starts a new series.
func TestSwitchAwayRecaptureKeepsTheQuotaLineageOfTheSameAccount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		live      func(token string, now time.Time) string
		wantChain bool
	}{
		{"same user, organization and scopes", func(token string, now time.Time) string {
			return liveClaude(token, "main-uuid", now.Add(8*time.Hour), now.Add(27*24*time.Hour))
		}, true},
		{"changed quota scope", func(token string, now time.Time) string {
			return strings.Replace(liveClaude(token, "main-uuid", now.Add(8*time.Hour), now.Add(27*24*time.Hour)),
				`"user:inference","user:profile"`, `"user:inference"`, 1)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				now := app.Now()
				app.Now = func() time.Time { return now }
				for _, acc := range []string{"main", "side"} {
					env.setLive(liveClaude("sk-ant-oat01-"+acc, acc+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc+"-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc) })
					mustExit(t, constants.ExitOK, code, out)
					enrollClaudeManagedLogin(t, app, acc, acc)
				}
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)
				// The global item is live only while the user settings select it.
				pointClaudeSettingsAtTheOrdinaryLogin(t, app)
				before, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
				if err != nil {
					t.Fatal(err)
				}

				now = now.Add(time.Hour)
				env.setLive(tc.live("sk-ant-oat01-main-renewed", now), "main-uuid")
				code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
				mustExit(t, constants.ExitOK, code, out+stderr)
				if !strings.Contains(stderr, "refreshed claude/main snapshot from the live store before switching away") {
					t.Fatalf("the switch did not recapture main: %q", stderr)
				}
				after, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
				if err != nil || !after.CapturedAt.Equal(now) {
					t.Fatalf("recapture did not start a new generation: %+v %v", after, err)
				}
				want := []time.Time(nil)
				if tc.wantChain {
					want = []time.Time{before.CapturedAt}
				}
				if !slices.Equal(after.QuotaLineage, want) {
					t.Fatalf("quota_lineage = %v, want %v", after.QuotaLineage, want)
				}
			})
		})
	}
}

// The switch target's later own login and `kae add` over an existing account
// carry the lineage the same way.
func TestTargetRecaptureAndAddKeepTheQuotaLineageOfTheSameAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		step func(t *testing.T, app *App)
	}{
		{"target recapture", func(t *testing.T, app *App) {
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
		}},
		{"add over an existing account", func(t *testing.T, app *App) {
			code, out := captureStdout(t, func() int {
				return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				now := app.Now()
				app.Now = func() time.Time { return now }
				for _, acc := range []string{"main", "side"} {
					env.setLive(liveClaude("sk-ant-oat01-"+acc, acc+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc+"-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc) })
					mustExit(t, constants.ExitOK, code, out)
					enrollClaudeManagedLogin(t, app, acc, acc)
				}
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
				mustExit(t, constants.ExitOK, code, out)
				pointClaudeSettingsAtTheOrdinaryLogin(t, app)
				before, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
				if err != nil {
					t.Fatal(err)
				}
				now = now.Add(time.Hour)
				env.setLive(liveClaude("sk-ant-oat01-main-later", "main-uuid", now.Add(8*time.Hour), now.Add(27*24*time.Hour)), "main-uuid")
				tc.step(t, app)
				after, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
				if err != nil || !after.CapturedAt.Equal(now) || !slices.Equal(after.QuotaLineage, []time.Time{before.CapturedAt}) {
					t.Fatalf("capture did not continue the quota history: %+v %v", after, err)
				}
			})
		})
	}
}

// The trend projection joins a listed generation's samples within its span to
// the current series. A sample of an unlisted generation, or of a listed one
// that completed after its successor's capture, stays out.
func TestOverviewQuotaHistoryJoinsListedGenerations(t *testing.T) {
	first := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	second := first.Add(20 * time.Minute)
	third := second.Add(20 * time.Minute)
	now := third.Add(time.Hour)
	reset := third.Add(5 * 24 * time.Hour)
	key := toolAccount{constants.ToolClaude, "main"}
	sample := func(generation, at time.Time, used float64) quotaHistorySample {
		return quotaHistorySample{
			Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(generation),
			Sample: usagelimit.Sample{At: at, Window: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: reset}},
		}
	}
	samples := []quotaHistorySample{
		sample(first, first.Add(5*time.Minute), 10),
		sample(second, second.Add(5*time.Minute), 20),
		sample(third, third.Add(5*time.Minute), 30),
		sample(first, second.Add(7*time.Minute), 99),                // completed after its successor's capture
		sample(first.Add(-time.Hour), first.Add(8*time.Minute), 98), // not listed
	}
	current := account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: third, QuotaLineage: []time.Time{first, second}}
	owner := quotaHistoryOwner{key, accountGeneration(third)}
	got := overviewQuotaHistory(samples, now, capturedQuotaGenerations([]account.Account{current}))[owner]
	if len(got) != 1 || len(got[0].Trend) != 3 || got[0].Trend[0].UsedPercent != 10 || got[0].Trend[2].UsedPercent != 30 {
		t.Fatalf("trend did not span the listed generations: %+v", got)
	}
	if alone := overviewQuotaHistory(samples, now, nil)[owner]; len(alone) != 1 || len(alone[0].Trend) != 1 {
		t.Fatalf("without lineage only the current generation belongs to the series: %+v", alone)
	}
}
