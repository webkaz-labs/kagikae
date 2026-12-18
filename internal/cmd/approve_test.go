package cmd

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// Fictional identifiers: main and alt share an organization, side is in
// another one and beta's saved login names none.
const (
	approveMainUUID = "11111111-1111-4111-8111-111111111111"
	approveAltUUID  = "22222222-2222-4222-8222-222222222222"
	approveSideUUID = "33333333-3333-4333-8333-333333333333"
	approveBetaUUID = "44444444-4444-4444-8444-444444444444"
	approveOrgA     = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	approveOrgB     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

func approveKey(fromUUID, fromOrg, toUUID, toOrg string) string {
	return "login:" + fromUUID + ":" + fromOrg + ">login:" + toUUID + ":" + toOrg
}

// approveApp registers main, alt, side and beta, then leaves the real home's
// .claude.json approving alt -> main only. extra registers more accounts
// after them.
// approveAccount is one Claude account approveApp registers, by its saved login.
type approveAccount struct{ name, uuid, org string }

func approveApp(t *testing.T, extra ...approveAccount) (*App, string) {
	t.Helper()
	app := testApp(t, nil)
	ctx := context.Background()
	config := filepath.Join(app.Env.Home, ".claude.json")
	accounts := append([]approveAccount{
		{"main", approveMainUUID, approveOrgA},
		{"alt", approveAltUUID, approveOrgA},
		{"side", approveSideUUID, approveOrgB},
		{"beta", approveBetaUUID, ""},
	}, extra...)
	names := make([]string, 0, len(accounts))
	for _, acc := range accounts {
		names = append(names, acc.name)
		writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
			`{"claudeAiOauth":{"accessToken":"`+acc.name+`-token","subscriptionType":"max"}}`)
		org := ""
		if acc.org != "" {
			org = `,"organizationUuid":"` + acc.org + `"`
		}
		writeFile(t, config, `{"oauthAccount":{"accountUuid":"`+acc.uuid+`","emailAddress":"you@example.com"`+org+`}}`)
		code, out := captureStdout(t, func() int {
			return runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, acc.name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	seedManagedLoginsOf(t, app, names...)
	writeFile(t, config, `{"approvedAccountMoves":{"`+approveKey(approveAltUUID, approveOrgA, approveMainUUID, approveOrgA)+`":true},"theme":"dark"}`)
	return app, config
}

func pairLabels(pairs []approvePair) string {
	var labels []string
	for _, pair := range pairs {
		labels = append(labels, pair.From+">"+pair.To)
	}
	return strings.Join(labels, ",")
}

func TestApproveClaude(t *testing.T) {
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	altToMain := approveKey(approveAltUUID, approveOrgA, approveMainUUID, approveOrgA)
	mainToSide := approveKey(approveMainUUID, approveOrgA, approveSideUUID, approveOrgB)
	for _, tc := range []struct {
		name              string
		opts              commonOpts
		cross             bool
		exit              int
		pending, crossOut string
		written, absent   []string
	}{
		{
			name: "dry run plans the pairs in one organization and writes nothing",
			opts: commonOpts{Format: formatJSON, DryRun: true}, exit: constants.ExitOK,
			pending: "main>alt", crossOut: "alt>side,main>side,side>alt,side>main",
			written: []string{altToMain}, absent: []string{mainToAlt},
		},
		{
			name: "--yes writes the pairs in one organization",
			opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitOK,
			pending: "main>alt", crossOut: "alt>side,main>side,side>alt,side>main",
			written: []string{altToMain, mainToAlt}, absent: []string{mainToSide},
		},
		{
			name: "--cross-organization adds the pairs across organizations",
			opts: commonOpts{Format: formatJSON, Yes: true}, cross: true, exit: constants.ExitOK,
			pending: "alt>side,main>alt,main>side,side>alt,side>main",
			written: []string{altToMain, mainToAlt, mainToSide},
		},
		{
			name: "without a terminal or --yes nothing is written",
			opts: commonOpts{Format: formatJSON}, exit: constants.ExitUsage,
			written: []string{altToMain}, absent: []string{mainToAlt},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, config := approveApp(t)
			code, out := captureStdout(t, func() int {
				return runApproveClaude(context.Background(), app, tc.opts, tc.cross, approveTarget{})
			})
			mustExit(t, tc.exit, code, out)
			for _, private := range []string{approveMainUUID, approveOrgA, "you@example.com"} {
				if strings.Contains(out, private) {
					t.Errorf("output names %q: %s", private, out)
				}
			}
			if tc.exit == constants.ExitOK {
				report := decodeReport[approveReport](t, out, "approve_report")
				if got := pairLabels(report.Pending); got != tc.pending {
					t.Errorf("pending = %s, want %s", got, tc.pending)
				}
				if got := pairLabels(report.CrossOrganization); got != tc.crossOut {
					t.Errorf("cross_organization = %s, want %s", got, tc.crossOut)
				}
				if got := pairLabels(report.Approved); got != "alt>main" {
					t.Errorf("approved = %s, want alt>main", got)
				}
				if strings.Join(report.WithoutOrganization, ",") != "beta" {
					t.Errorf("without_organization = %v, want beta", report.WithoutOrganization)
				}
				if report.DryRun != tc.opts.DryRun {
					t.Errorf("dry_run = %v", report.DryRun)
				}
			}
			got := readFile(t, config)
			for _, key := range tc.written {
				if !strings.Contains(got, `"`+key+`": true`) && !strings.Contains(got, `"`+key+`":true`) {
					t.Errorf("%s not approved in %s", key, got)
				}
			}
			for _, key := range tc.absent {
				if strings.Contains(got, key) {
					t.Errorf("%s written in %s", key, got)
				}
			}
			if !strings.Contains(got, `"theme":"dark"`) {
				t.Errorf("another member changed: %s", got)
			}
		})
	}
}

// kae approve claude <from> <to> plans and writes the named pair only.
func TestApproveClaudeNamedPair(t *testing.T) {
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	altToMain := approveKey(approveAltUUID, approveOrgA, approveMainUUID, approveOrgA)
	mainToSide := approveKey(approveMainUUID, approveOrgA, approveSideUUID, approveOrgB)
	sideToMain := approveKey(approveSideUUID, approveOrgB, approveMainUUID, approveOrgA)
	altToSide := approveKey(approveAltUUID, approveOrgA, approveSideUUID, approveOrgB)
	for _, tc := range []struct {
		name              string
		from, to          string
		opts              commonOpts
		cross             bool
		exit              int
		pending, approved string
		written, absent   []string
		says              string
		extra             []approveAccount
	}{
		{
			name: "a pair across organizations is written alone, not the pending pair in one organization",
			from: "main", to: "side", opts: commonOpts{Format: formatJSON, Yes: true}, cross: true, exit: constants.ExitOK,
			pending: "main>side", written: []string{altToMain, mainToSide}, absent: []string{mainToAlt, sideToMain, altToSide},
		},
		{
			name: "a pair in one organization needs no flag",
			from: "main", to: "alt", opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitOK,
			pending: "main>alt", written: []string{altToMain, mainToAlt}, absent: []string{mainToSide},
		},
		{
			name: "--dry-run writes nothing",
			from: "main", to: "side", opts: commonOpts{Format: formatJSON, DryRun: true}, cross: true, exit: constants.ExitOK,
			pending: "main>side", written: []string{altToMain}, absent: []string{mainToSide, mainToAlt},
		},
		{
			name: "across organizations without --cross-organization writes nothing",
			from: "main", to: "side", opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitUsage,
			absent: []string{mainToSide, mainToAlt}, says: "add --cross-organization",
		},
		{
			name: "--dry-run refuses the reverse pair across organizations",
			from: "side", to: "main", opts: commonOpts{Format: formatJSON, DryRun: true}, exit: constants.ExitUsage,
			absent: []string{sideToMain}, says: "add --cross-organization",
		},
		{
			name: "an approved pair writes nothing",
			from: "alt", to: "main", opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitOK,
			approved: "alt>main", written: []string{altToMain}, absent: []string{mainToAlt},
		},
		{
			name: "an approved pair says so",
			from: "alt", to: "main", opts: commonOpts{Format: formatText, Yes: true}, exit: constants.ExitOK,
			absent: []string{mainToAlt}, says: "The approval of alt -> main is already written.",
		},
		{
			name: "an unregistered account is not found",
			from: "main", to: "zeta", opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitNotFound,
			absent: []string{mainToAlt}, says: "claude/zeta",
		},
		{
			name: "an account without an organization is refused",
			from: "beta", to: "main", opts: commonOpts{Format: formatJSON, Yes: true}, cross: true, exit: constants.ExitUnsafeRefused,
			absent: []string{approveBetaUUID, mainToAlt}, says: "claude/beta has no organization",
		},
		{
			name: "two names for one Claude login are refused",
			from: "main", to: "dup", opts: commonOpts{Format: formatJSON, Yes: true}, exit: constants.ExitUnsafeRefused,
			extra:  []approveAccount{{"dup", approveMainUUID, approveOrgA}},
			absent: []string{mainToAlt}, says: "the same Claude login",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, config := approveApp(t, tc.extra...)
			code, out := captureStdout(t, func() int {
				return runApproveClaude(context.Background(), app, tc.opts, tc.cross, approveTarget{from: tc.from, to: tc.to})
			})
			mustExit(t, tc.exit, code, out)
			if tc.says != "" && !strings.Contains(out, tc.says) {
				t.Errorf("output lacks %q: %s", tc.says, out)
			}
			if tc.exit == constants.ExitOK && tc.opts.Format == formatJSON {
				report := decodeReport[approveReport](t, out, "approve_report")
				if got := pairLabels(report.Pending); got != tc.pending {
					t.Errorf("pending = %s, want %s", got, tc.pending)
				}
				if got := pairLabels(report.Approved); got != tc.approved {
					t.Errorf("approved = %s, want %s", got, tc.approved)
				}
				if got := pairLabels(report.CrossOrganization); got != "" {
					t.Errorf("cross_organization = %s, want none", got)
				}
				if len(report.WithoutOrganization) != 0 {
					t.Errorf("without_organization = %v, want none", report.WithoutOrganization)
				}
				if report.DryRun != tc.opts.DryRun {
					t.Errorf("dry_run = %v", report.DryRun)
				}
			}
			got := readFile(t, config)
			for _, key := range tc.written {
				if !strings.Contains(got, `"`+key+`": true`) && !strings.Contains(got, `"`+key+`":true`) {
					t.Errorf("%s not approved in %s", key, got)
				}
			}
			for _, key := range tc.absent {
				if strings.Contains(got, key) {
					t.Errorf("%s written in %s", key, got)
				}
			}
		})
	}
}

// The account arguments are none or two different ones.
func TestApproveClaudeAccountArguments(t *testing.T) {
	for _, args := range [][]string{{"claude", "main"}, {"claude", "main", "main"}, {"claude", "main", "alt", "side"}, {"codex", "main", "alt"}} {
		// A refusal comes before any App, which stays a temporary one regardless.
		built := false
		newApp := func(string) *App { built = true; return testApp(t, nil) }
		code, out := captureStderr(t, func() int { return cmdApprove(context.Background(), args, newApp) })
		if code != constants.ExitUsage || built {
			t.Errorf("%v: exit %d, app built %v: %s", args, code, built, out)
		}
	}
}

func TestApproveClaudeAsksOnTheTerminal(t *testing.T) {
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	for _, tc := range []struct {
		answer string
		cross  bool
		exit   int
		write  bool
		shown  string
	}{
		{answer: "y\n", exit: constants.ExitOK, write: true, shown: "Claude account-move approvals written:\n  main -> alt\nWrote 1 account-move approval."},
		{answer: "n\n", exit: constants.ExitUnsafeRefused},
		{answer: "\n", exit: constants.ExitUnsafeRefused},
		{answer: "n\n", cross: true, exit: constants.ExitUnsafeRefused, shown: "  main -> side (different organizations)"},
	} {
		t.Run(strings.TrimSpace(tc.answer)+map[bool]string{true: " cross"}[tc.cross], func(t *testing.T) {
			app, config := approveApp(t)
			term := &bytes.Buffer{}
			term.WriteString(tc.answer)
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
			app.terminalIOForTest = term
			code, out := captureStdout(t, func() int {
				return runApproveClaude(context.Background(), app, commonOpts{Format: formatText}, tc.cross, approveTarget{})
			})
			mustExit(t, tc.exit, code, out)
			if !strings.Contains(out, "Claude account-move approvals to write:\n") || !strings.Contains(out, "  main -> alt\n") || strings.Contains(out, approveMainUUID) {
				t.Errorf("the plan is not shown by label: %s", out)
			}
			if !strings.Contains(out, tc.shown) {
				t.Errorf("output lacks %q: %s", tc.shown, out)
			}
			if got := strings.Contains(readFile(t, config), mainToAlt); got != tc.write {
				t.Errorf("written = %v, want %v", got, tc.write)
			}
		})
	}
}

// A refusal the write would meet is reported by the plan too, so --dry-run
// predicts it.
func TestApproveClaudeDryRunReportsAMissingConfiguration(t *testing.T) {
	app, config := approveApp(t)
	removeIfPresent(t, config)
	for _, opts := range []commonOpts{{Format: formatJSON, DryRun: true}, {Format: formatJSON, Yes: true}} {
		code, out := captureStdout(t, func() int {
			return runApproveClaude(context.Background(), app, opts, false, approveTarget{})
		})
		mustExit(t, constants.ExitUnsafeRefused, code, out)
		if !strings.Contains(out, "start Claude once first") {
			t.Errorf("dry_run=%v: %s", opts.DryRun, out)
		}
	}
}

func TestApproveClaudeRefusesAnUnknownFormat(t *testing.T) {
	app, config := approveApp(t)
	const unknown = `{"approvedAccountMoves":{"something":false}}`
	writeFile(t, config, unknown)
	code, out := captureStdout(t, func() int {
		return runApproveClaude(context.Background(), app, commonOpts{Format: formatJSON, Yes: true}, false, approveTarget{})
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if got := readFile(t, config); got != unknown {
		t.Fatalf("file changed: %s", got)
	}
}

// kae use claude <account> on a terminal offers the approval of the move from
// the live account; any answer switches, and without a terminal it never asks.
func TestUseClaudeOffersTheMoveApproval(t *testing.T) {
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	for _, tc := range []struct {
		name     string
		terminal bool
		answer   string
		write    bool
	}{
		{"yes writes, then switches", true, "y\n", true},
		{"no still switches", true, "n\n", false},
		{"no terminal does not ask", false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, config := approveApp(t)
			// A switch without a terminal asks nothing and makes main the live account.
			code, out := captureStdout(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out)
			if strings.Contains(readFile(t, config), mainToAlt) {
				t.Fatal("a switch without a terminal wrote an approval")
			}
			term := &bytes.Buffer{}
			term.WriteString(tc.answer)
			if tc.terminal {
				app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
				app.terminalIOForTest = term
			}
			code, out = captureStdout(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "alt")
			})
			mustExit(t, constants.ExitOK, code, out)
			got := readFile(t, config)
			if strings.Contains(got, mainToAlt) != tc.write {
				t.Errorf("approval written = %v, want %v: %s", !tc.write, tc.write, got)
			}
			if !strings.Contains(got, approveAltUUID) {
				t.Errorf("the switch to alt did not happen: %s", got)
			}
			if tc.terminal && !strings.Contains(out, "main -> alt") {
				t.Errorf("the pair was not shown: %s", out)
			}
		})
	}
}
