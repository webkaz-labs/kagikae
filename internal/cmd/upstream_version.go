package cmd

import (
	"context"
	"regexp"
	"strconv"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// versionTripleRe matches the first <major>.<minor>.<patch> triple of a
// `--version` output. Every upstream CLI kae drives prints one, none of them in
// the same place: "2.1.220 (Claude Code)", "codex-cli 0.145.0", bare "1.17.4",
// "GitHub Copilot CLI 1.0.79." (trailing period, and copilot prints a second line
// with it), and cursor-agent's date version "2026.06.16-20-30-07-<sha>". Taking the
// **leftmost** triple reads all of them, the multi-line one included: a triple in a
// line *after* the version can never win. The ceiling is the other direction — a
// banner or advisory printed *before* the version line, carrying a triple of its
// own, would be read as the tool's version. Nothing measured prints one, which is
// why that direction is a stated limit and not a test.
// TestParseUpstreamVersion pins the real outputs and the direction that holds.
var versionTripleRe = regexp.MustCompile(`([0-9]+)\.([0-9]+)\.([0-9]+)`)

// upstreamVersion is a parsed major.minor.patch triple.
type upstreamVersion struct{ major, minor, patch int }

// parseUpstreamVersion extracts the first version triple from s. raw is the
// matched text, kept for display so a zero-padded field (cursor's "06") is shown
// as printed. ok=false when s carries no triple.
func parseUpstreamVersion(s string) (raw string, v upstreamVersion, ok bool) {
	m := versionTripleRe.FindStringSubmatch(s)
	if m == nil {
		return "", upstreamVersion{}, false
	}
	for i, field := range []*int{&v.major, &v.minor, &v.patch} {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return "", upstreamVersion{}, false // digit run too long for an int
		}
		*field = n
	}
	return m[0], v, true
}

// newer reports whether v is a later release than other, patch included.
func (v upstreamVersion) newer(other upstreamVersion) bool {
	if v.major != other.major {
		return v.major > other.major
	}
	if v.minor != other.minor {
		return v.minor > other.minor
	}
	return v.patch > other.patch
}

// movedPast reports whether v is a newer major or minor than verified. A
// patch-only bump is deliberately silent: claude ships patches weekly, so
// warning on each would be noise long before it was ever signal. An older
// installed version is fine too — the assumptions were verified above it.
func (v upstreamVersion) movedPast(verified upstreamVersion) bool {
	if v.major != verified.major {
		return v.major > verified.major
	}
	return v.minor > verified.minor
}

// upstreamVersionProbes plans one `--version` probe per tool in tools for
// doctorProbeRound; a nil entry spawns nothing. Each probe warns when the
// installed tool is a newer major/minor than the version its adapter's
// behaviour assumptions were verified against (adapter.VerifiedVersion). It is
// the companion to identityDriftChecks: that one catches an assumption already
// broken, this one flags the release where one *could* have broken, before a
// silent switch failure.
//
// `<binary> --version` through the runner seam, one process per installed tool,
// run concurrently by the round: serially they dominated doctor's runtime (2.9s
// vs 1.3s for the whole command, six tools installed, against a doctor that
// launched no upstream CLI at all before this check existed).
//
// A tool refused as a whole (adapter.WholeToolRefuser), one that is not installed,
// one that declares no verified version, or one that prints nothing
// parseable is skipped — a false warning here would train the user to ignore a
// real one.
func (app *App) upstreamVersionProbes(tools []string) []roundProbe {
	probes := make([]roundProbe, len(tools))
	for i, tool := range tools {
		ad, err := adapter.ForTool(tool)
		if err != nil {
			continue
		}
		if app.refusedTool(tool) != nil {
			continue // its one unsupported check says all there is to say
		}
		verified := ad.VerifiedVersion()
		if verified == "" {
			continue // declares no usable signal (cursor): don't even spawn the probe
		}
		if _, err := app.Env.LookPath(ad.Binary()); err != nil {
			continue // binary_present already reports a missing CLI
		}
		probes[i] = func(ctx context.Context) (adapter.Check, bool) {
			stdout, _, code := runner.Run(ctx, runner.Command(callerDir(), ad.Binary(), "--version"))
			if code != 0 {
				return adapter.Check{}, false
			}
			if check, ok := upstreamVersionCheck(tool, stdout, verified); ok || tool != constants.ToolClaude {
				return check, ok
			}
			return claudeTrialReleaseCheck(stdout, claude.TrialRelease())
		}
	}
	return probes
}

// assumptionMaxAge is how long a tool's behaviour assumptions may go unchecked
// before doctor says so. Six months, not one or three: the `--version` probe
// already covers the case where the tool actually moved, so this one exists for
// the case where nothing did — and a reminder that fires while the answer is
// still right is the kind users learn to scroll past, which would cost the real
// warnings their credibility too.
const assumptionMaxAge = 180 * 24 * time.Hour

// assumptionAgeChecks reports tools whose behaviour assumptions have gone
// unchecked for assumptionMaxAge. It is the half the `--version` probe cannot
// cover: that one only fires when the installed tool moves past the verified
// release, so **a user who never upgrades gets no signal at all** — and cursor,
// whose date versions make the comparison useless, would get none ever.
//
// Offline and instant: it reads a date the adapter declares, spawns nothing, and
// does not care whether the tool is installed. It reuses the upstream_version
// check code rather than adding one, because the finding and the remedy are the
// same — re-verify the rows and re-record.
func (app *App) assumptionAgeChecks(toolFilter string) []adapter.Check {
	checks := []adapter.Check{}
	for _, tool := range app.enabledTools() {
		if toolFilter != "" && tool != toolFilter {
			continue
		}
		ad, err := adapter.ForTool(tool)
		if err != nil || app.refusedTool(tool) != nil {
			continue // a refused tool reports its one unsupported check only
		}
		verifiedOn, err := time.Parse(time.DateOnly, ad.VerifiedOn())
		if err != nil {
			// A value the age check cannot read must say so rather than skip in
			// silence: a typo here would otherwise read as "nothing to report",
			// which is the failure mode the upstream_version parser already has.
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckUpstreamVersion, Status: constants.StatusWarn,
				Message: msgf(
					"kae cannot read when %s's behaviour assumptions were last verified (%q is not YYYY-MM-DD), so their age is unknown",
					tool, ad.VerifiedOn(),
				),
			})
			continue
		}
		age := app.Now().UTC().Sub(verifiedOn)
		if age < assumptionMaxAge {
			continue
		}
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckUpstreamVersion, Status: constants.StatusWarn,
			Message: msgf(
				"kae's %s behaviour assumptions were last verified on %s (%d days ago) and nothing has re-checked them since; the version signal only fires when %s is upgraded, so re-verify the rows in docs/VALIDATION.md \"Upstream Behaviour Assumptions\"",
				tool, ad.VerifiedOn(), int(age.Hours()/24), tool,
			),
		})
	}
	return checks
}

// upstreamVersionCheck compares one tool's `--version` output against the
// version its behaviour assumptions were verified on. ok=false means no finding:
// the installed version is not past the verified one, or one of the two is
// unparseable (no evidence either way).
func upstreamVersionCheck(tool, output, verified string) (adapter.Check, bool) {
	rawLive, live, okLive := parseUpstreamVersion(output)
	_, want, okWant := parseUpstreamVersion(verified)
	if !okLive || !okWant || !live.movedPast(want) {
		return adapter.Check{}, false
	}
	return adapter.Check{
		Tool: tool, Code: constants.CheckUpstreamVersion, Status: constants.StatusWarn,
		Message: msgf(
			"installed %s %s is past %s, the version kae's behaviour assumptions were last verified against; the layout guards still pass when only the behaviour changed (a field the tool stops maintaining, a cache it stops refreshing), so re-verify the assumptions in docs/VALIDATION.md \"Upstream Behaviour Assumptions\"",
			tool, rawLive, verified,
		),
	}, true
}

// claudeTrialReleaseCheck warns when the installed Claude Code is newer than
// trial, the release its managed renewal, browser login and managed-store
// quota paths were trialed on. Claude Code advances by patch, which
// upstreamVersionCheck leaves silent. kae still accepts the release, so this
// is a warning only.
func claudeTrialReleaseCheck(output, trial string) (adapter.Check, bool) {
	rawLive, live, okLive := parseUpstreamVersion(output)
	_, want, okWant := parseUpstreamVersion(trial)
	if !okLive || !okWant || !live.newer(want) {
		return adapter.Check{}, false
	}
	return adapter.Check{
		Tool: constants.ToolClaude, Code: constants.CheckUpstreamVersion, Status: constants.StatusWarn,
		Message: msgf(
			"installed claude %s is newer than %s, the release kae's managed renewal, browser login and managed-store quota were last trialed on; kae still uses it, but its behaviour is unverified until those trials are repeated (docs/ADAPTERS.md \"Verified Upstream Versions\")",
			rawLive, trial,
		),
	}, true
}
