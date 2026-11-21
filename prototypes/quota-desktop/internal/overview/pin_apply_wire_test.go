package overview

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	pinApplyFixtureDigest = "28565095d7f4c1a0bcf13529ab2a2748ccb09f4ac7cbe85665dc15ded6020b28"
	pinApplyFixtureScope  = `"directory":"/fixture/main-app","tool":"claude","account":"side","mode":"isolated",`
	pinAppliedFixture     = `{"schema_version":1,"ok":true,"outcome":"applied",` + pinApplyFixtureScope +
		`"binding":{"profile":"side","mode":"isolated","accounts":{"claude":"side","codex":"main"}}}`
	pinRefusedFixture = `{"schema_version":1,"ok":false,"outcome":"refused",` + pinApplyFixtureScope +
		`"error_code":"unsafe_refused","message":"discarded diagnostic"}`
)

func pinApplyFixtureTarget() pinPreviewTarget {
	return pinPreviewTarget{
		directory: "/fixture/main-app", tool: "claude", account: "side", beforeAccount: "main",
		mode: "isolated", beforeProfile: "main",
	}
}

func TestPinApplyGuardedRequest(t *testing.T) {
	target := pinApplyFixtureTarget()
	accounts := map[string]string{"claude": "main", "codex": "main"}
	preview, err := decodePinPreview([]byte(pinPreviewFixture), target, accounts)
	if err != nil || preview.ReviewDigest != "" {
		t.Fatal("older CLI preview did not stay usable without a digest")
	}
	guardedPreview := strings.Replace(pinPreviewFixture, `"ok":true`,
		`"ok":true,"review_digest":"`+pinApplyFixtureDigest+`"`, 1)
	plan, err := decodePinPreview([]byte(guardedPreview), target, accounts)
	if err != nil || plan.ReviewDigest != pinApplyFixtureDigest {
		t.Fatal("review digest was not retained unchanged")
	}

	calls := 0
	switcher, err := NewSwitcher("/fixture/bin/kae", func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		if _, deadline := ctx.Deadline(); deadline ||
			request.Binary != "/fixture/bin/kae" || request.Dir != "/fixture/main-app" || request.CaptureQuotaHandoff ||
			!slices.Equal(request.Args, []string{"pin", "--json", "--expect-plan", pinApplyFixtureDigest, "claude", "side"}) {
			t.Fatal("unexpected guarded apply invocation")
		}
		return runner.ReadResult{Stdout: []byte(pinAppliedFixture), Warning: true}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		target pinPreviewTarget
		plan   pinPreview
	}{
		{"older CLI preview", target, preview},
		{"malformed digest", target, pinPreview{ReviewDigest: strings.Repeat("A", 64)}},
		{"unclean path", pinPreviewTarget{directory: target.directory + "/.", tool: target.tool, account: target.account, beforeAccount: target.beforeAccount, mode: target.mode}, plan},
		{"injected flag", pinPreviewTarget{directory: target.directory, tool: target.tool, account: "--shared", beforeAccount: target.beforeAccount, mode: target.mode}, plan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := switcher.applyPin(context.Background(), tc.target, tc.plan); got != (pinApplyOutcome{State: pinIndeterminate}) || calls != 0 {
				t.Fatal("ineligible apply request reached the writer")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := switcher.applyPin(ctx, target, plan); got != (pinApplyOutcome{State: pinIndeterminate}) || calls != 0 {
		t.Fatal("cancelled apply request reached the writer")
	}
	if got := switcher.applyPin(context.Background(), target, plan); got != (pinApplyOutcome{State: pinApplied, Warning: true}) || calls != 1 {
		t.Fatal("guarded write or diagnostic presence was lost")
	}
}

func TestPinApplyWireOutcomes(t *testing.T) {
	target := pinApplyFixtureTarget()
	for _, tc := range []struct {
		name, raw, want string
		profile         string
		exit            int
		err             error
	}{
		{name: "applied", raw: pinAppliedFixture, want: pinApplied, profile: "side"},
		{name: "applied ad hoc", raw: strings.Replace(pinAppliedFixture, `"profile":"side"`, `"profile":""`, 1), want: pinApplied},
		{name: "missing ad hoc profile", raw: strings.Replace(pinAppliedFixture, `"profile":"side",`, "", 1)},
		{name: "different profile", raw: pinAppliedFixture, profile: "main"},
		{name: "different sibling", raw: strings.Replace(pinAppliedFixture, `"codex":"main"`, `"codex":"side"`, 1), profile: "side"},
		{name: "missing sibling", raw: strings.Replace(pinAppliedFixture, `,"codex":"main"`, "", 1), profile: "side"},
		{name: "extra sibling", raw: strings.Replace(pinAppliedFixture, `"codex":"main"`, `"codex":"main","cursor":"main"`, 1), profile: "side"},
		{name: "different directory", raw: strings.Replace(pinAppliedFixture, "/main-app", "/side-project", 1), profile: "side"},
		{name: "different tool", raw: strings.Replace(pinAppliedFixture, `"tool":"claude"`, `"tool":"codex"`, 1), profile: "side"},
		{name: "different account", raw: strings.Replace(pinAppliedFixture, `"account":"side"`, `"account":"main"`, 1), profile: "side"},
		{name: "different request mode", raw: strings.Replace(pinAppliedFixture, `"mode":"isolated"`, `"mode":"shared"`, 1), profile: "side"},
		{name: "different binding mode", raw: strings.Replace(pinAppliedFixture, `"profile":"side","mode":"isolated"`, `"profile":"side","mode":"shared"`, 1), profile: "side"},
		{name: "duplicate member", raw: strings.Replace(pinAppliedFixture, `"ok":true`, `"ok":true,"ok":true`, 1), profile: "side"},
		{name: "duplicate binding account", raw: strings.Replace(pinAppliedFixture, `"codex":"main"`, `"codex":"main","codex":"main"`, 1), profile: "side"},
		{name: "unknown schema", raw: strings.Replace(pinAppliedFixture, `"schema_version":1`, `"schema_version":2`, 1), profile: "side"},
		{name: "unknown member", raw: strings.Replace(pinAppliedFixture, `"ok":true`, `"ok":true,"credential":"discarded diagnostic"`, 1), profile: "side"},
		{name: "unknown binding member", raw: strings.Replace(pinAppliedFixture, `"profile":"side"`, `"profile":"side","credential":"discarded diagnostic"`, 1), profile: "side"},
		{name: "applied with error property", raw: strings.Replace(pinAppliedFixture, `"ok":true`, `"ok":true,"error_code":null`, 1), profile: "side"},
		{name: "applied with error exit", raw: pinAppliedFixture, profile: "side", exit: 1},
		{name: "refused", raw: pinRefusedFixture, want: pinRefused, exit: 10},
		{name: "refused before scope established", raw: strings.Replace(pinRefusedFixture, pinApplyFixtureScope, "", 1), want: pinRefused, exit: 10},
		{name: "refused with partial scope", raw: strings.Replace(pinRefusedFixture, `"tool":"claude",`, "", 1), exit: 10},
		{name: "refused with different scope", raw: strings.Replace(pinRefusedFixture, "/main-app", "/side-project", 1), exit: 10},
		{name: "refused with null scope", raw: strings.Replace(pinRefusedFixture, pinApplyFixtureScope, `"tool":null,`, 1), exit: 10},
		{name: "refused with success exit", raw: pinRefusedFixture},
		{name: "refused with binding", raw: strings.Replace(pinRefusedFixture, `"ok":false`, `"ok":false,"binding":null`, 1), exit: 10},
		{name: "refused with unknown error", raw: strings.Replace(pinRefusedFixture, "unsafe_refused", "discarded diagnostic", 1), exit: 10},
		{name: "refused with absent message", raw: strings.Replace(pinRefusedFixture, `,"message":"discarded diagnostic"`, "", 1), exit: 10},
		{name: "indeterminate", raw: strings.Replace(pinRefusedFixture, `"refused"`, `"indeterminate"`, 1), exit: 10},
		{name: "trailing payload", raw: pinAppliedFixture + "{}", profile: "side"},
		{name: "missing"},
		{name: "unreadable", raw: "flag provided but not defined: -expect-plan", exit: 64},
		{name: "oversized", raw: pinAppliedFixture + strings.Repeat(" ", 1<<20), profile: "side"},
		{name: "runner error discards response", raw: pinAppliedFixture, profile: "side", err: runner.ErrSwitch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			switcher, err := NewSwitcher("/fixture/bin/kae", func(_ context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(tc.raw), Warning: true, ExitCode: tc.exit}, tc.err
			})
			if err != nil {
				t.Fatal(err)
			}
			plan := pinPreview{
				ReviewDigest: pinApplyFixtureDigest,
				AfterProfile: tc.profile, AfterAccounts: map[string]string{"claude": "side", "codex": "main"},
			}
			want := tc.want
			if want == "" {
				want = pinIndeterminate
			}
			if got := switcher.applyPin(context.Background(), target, plan); got != (pinApplyOutcome{State: want, Warning: true}) {
				t.Fatalf("apply outcome = %+v, want %s with warning", got, want)
			}
		})
	}
}
