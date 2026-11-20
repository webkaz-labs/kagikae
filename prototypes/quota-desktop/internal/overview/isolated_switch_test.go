package overview

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const isolatedSwitchReportJSON = `{"schema_version":1,"ok":true,"dry_run":true,"fragment":"/fixture/mise/conf.d/kagikae.toml","results":[{"tool":"codex","account":"side","home":"/fixture/isolation/global/codex/side"}]}`

func TestIsolatedSwitchFixedContract(t *testing.T) {
	for _, test := range []struct {
		name, tool string
		preview    bool
		args       []string
	}{
		{name: "Codex preview", tool: "codex", preview: true, args: []string{"use", "-i", "--json", "--dry-run", "--no-restart", "codex", "side"}},
		{name: "Claude apply", tool: "claude", args: []string{"use", "-i", "--json", "--no-restart", "claude", "side"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			target := switchTarget{Tool: test.tool, Account: "side", Mode: switchIsolated}
			raw := isolatedSwitchReportJSON
			if !test.preview {
				raw = strings.ReplaceAll(strings.Replace(raw, `"dry_run":true`, `"dry_run":false`, 1), "codex", test.tool)
			}
			dir := t.TempDir()
			binary := filepath.Join(dir, "kae")
			switcher, err := NewSwitcher(binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if req.Binary != binary || req.Dir != dir || !slices.Equal(req.Args, test.args) {
					t.Fatalf("unexpected request %+v", req)
				}
				return runner.ReadResult{Stdout: []byte(raw), Warning: true}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			got := switcher.executeIsolated(t.Context(), target, test.preview)
			if got.Target != target || got.Preview != test.preview || !got.Confirmed || got.Applied == test.preview || !got.Warning || got.ErrorCode != "" || got.Actions != nil || got.Residents != nil || got.Fragment != "/fixture/mise/conf.d/kagikae.toml" || got.Home != "/fixture/isolation/global/"+test.tool+"/side" {
				t.Fatalf("unexpected result %+v", got)
			}
		})
	}
}

func TestIsolatedSwitchRejectsInvalidReports(t *testing.T) {
	for _, test := range []struct {
		name, raw, errorCode string
		code                 int
		runErr               error
	}{
		{name: "schema drift", raw: strings.Replace(isolatedSwitchReportJSON, `"schema_version":1`, `"schema_version":2`, 1)},
		{name: "missing ok", raw: strings.Replace(isolatedSwitchReportJSON, `"ok":true,`, ``, 1)},
		{name: "missing phase", raw: strings.Replace(isolatedSwitchReportJSON, `"dry_run":true,`, ``, 1)},
		{name: "wrong phase", raw: strings.Replace(isolatedSwitchReportJSON, `"dry_run":true`, `"dry_run":false`, 1)},
		{name: "shared report", raw: switchReportJSON},
		{name: "shared profile field", raw: strings.Replace(isolatedSwitchReportJSON, `"fragment":`, `"profile":null,"fragment":`, 1)},
		{name: "shared applied field", raw: strings.Replace(isolatedSwitchReportJSON, `"home":`, `"applied":false,"home":`, 1)},
		{name: "wrong tool", raw: strings.Replace(isolatedSwitchReportJSON, `"tool":"codex"`, `"tool":"claude"`, 1)},
		{name: "wrong account", raw: strings.Replace(isolatedSwitchReportJSON, `"account":"side"`, `"account":"main"`, 1)},
		{name: "extra result", raw: strings.Replace(isolatedSwitchReportJSON, `}]`, `},{}]`, 1)},
		{name: "relative home", raw: strings.Replace(isolatedSwitchReportJSON, `"/fixture/isolation`, `"fixture/isolation`, 1)},
		{name: "unclean fragment", raw: strings.Replace(isolatedSwitchReportJSON, `/fixture/mise/`, `/fixture/../fixture/mise/`, 1)},
		{name: "control in home", raw: strings.Replace(isolatedSwitchReportJSON, `/codex/side`, `/codex/side\u001b`, 1)},
		{name: "nonzero success", raw: isolatedSwitchReportJSON, code: 10},
		{name: "known CLI error", raw: `{"schema_version":1,"ok":false,"error_code":"lock_busy","message":"CANARY/private/credential"}`, code: 4, errorCode: "lock_busy"},
		{name: "unrecognized CLI error", raw: `{"schema_version":1,"ok":false,"error_code":"CANARY/private/credential"}`, code: 1},
		{name: "transport error", raw: isolatedSwitchReportJSON, runErr: errors.New("CANARY/private/credential")},
		{name: "oversize", raw: strings.Repeat("x", 1<<20+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(test.raw), ExitCode: test.code}, test.runErr
			})
			got := a.Switcher.executeIsolated(t.Context(), switchTarget{Tool: "codex", Account: "side", Mode: switchIsolated}, true)
			if got.Confirmed || got.Applied || got.Fragment != "" || got.Home != "" || got.Actions != nil || got.Residents != nil || got.ErrorCode != test.errorCode {
				t.Fatalf("unexpected result %+v", got)
			}
		})
	}
}

func TestIsolatedSwitchRejectsIneligibleTargets(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("ineligible target reached the runner")
		return runner.ReadResult{}, nil
	})
	for _, target := range []switchTarget{
		{Tool: "codex", Account: "side"},
		{Tool: "cursor", Account: "side", Mode: switchIsolated},
		{Tool: "codex", Account: "--yes", Mode: switchIsolated},
		{Tool: "codex", Account: ".", Mode: switchIsolated},
		{Tool: "codex", Account: "..", Mode: switchIsolated},
		{Tool: "codex", Account: "../side", Mode: switchIsolated},
		{Tool: "codex", Account: "side", Mode: switchIsolated, Restart: true},
	} {
		result := a.Switcher.executeIsolated(t.Context(), target, false)
		if result.Confirmed || result.Applied {
			t.Fatalf("ineligible target accepted %+v", target)
		}
	}
}
