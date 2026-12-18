package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// Adoption states the CLI reports per conversation after a shared switch
// (docs/CLI.md § Session adoption after a switch). Native displays them and
// attributes nothing itself.
const (
	adoptionUnverified = "unverified" // switch report only: nothing observes open sessions
	adoptionPending    = "pending"
	adoptionAdopted    = "adopted"
	adoptionNotAdopted = "not_adopted"
	adoptionUnknown    = "unknown"
)

// adoptionRow is the optional per-row object of a session observation.
type adoptionRow struct {
	State      string     `json:"state"`
	Reason     string     `json:"reason,omitempty"`
	EvidenceAt *time.Time `json:"evidence_at,omitempty"`
}

// adoptionSummary is the report-level object. Account names the switch the rows
// answer; the other fields the CLI sends are not used here.
type adoptionSummary struct {
	Account string `json:"account"`
}

// The session decoders reject unknown fields. These objects still accept added
// ones, so a newer CLI cannot make a whole observation unreadable.
func (r *adoptionRow) UnmarshalJSON(raw []byte) error {
	type plain adoptionRow
	var wire plain
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	*r = adoptionRow(wire)
	return nil
}

func (s *adoptionSummary) UnmarshalJSON(raw []byte) error {
	type plain adoptionSummary
	var wire plain
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	*s = adoptionSummary(wire)
	return nil
}

// normalized maps any value this version does not know to unknown, so an
// unfamiliar state is shown as not verified and never as a success.
func (r adoptionRow) normalized() adoptionRow {
	if !slices.Contains([]string{adoptionPending, adoptionAdopted, adoptionNotAdopted, adoptionUnknown}, r.State) {
		r.State = adoptionUnknown
	}
	switch {
	case r.State == adoptionUnknown && slices.Contains(adoptionReasons, r.Reason):
	case r.State == adoptionPending && r.Reason == adoptionReasonAccountChoice:
	default:
		r.Reason = ""
	}
	if r.State != adoptionAdopted || r.EvidenceAt != nil && r.EvidenceAt.IsZero() {
		r.EvidenceAt = nil
	}
	return r
}

var adoptionReasons = []string{"indistinguishable", "no_window", "server_replaced", "login_moved", "probe_failed"}

// adoptionReasonAccountChoice accompanies a Claude pending row whose
// conversation may be stopped at Claude's account choice.
const adoptionReasonAccountChoice = "account_choice"

// adoptionConversation is one displayable row: a conversation ID and its state.
type adoptionConversation struct {
	ID string
	adoptionRow
}

// claudeSessionsReport is the projection of `kae sessions claude --json` the
// switch detail and the Claude session list consume. Rows the switch receipt
// does not cover carry no adoption and are not in Rows. Running holds the
// sessions the registry lists as running; RegistryState is "" for a CLI that
// reports no registry.
type claudeSessionsReport struct {
	State             string
	ObservedAt        time.Time
	Adoption          *adoptionSummary
	Rows              []adoptionConversation
	RegistryState     string
	RegistryTruncated bool
	Running           []claudeRunningSession
}

// claudeRunningSession is one session the registry lists as running.
type claudeRunningSession struct {
	ID, Status, CWD string
}

// claudeSessionsReading is one in-memory read of the offline
// `kae sessions claude --json`: the switch detail's or the Claude tab's.
type claudeSessionsReading struct {
	report     *claudeSessionsReport
	failed     bool
	generation uint64
	cancel     context.CancelFunc
}

// reset drops the reading and cancels a read in flight. A callback of the
// cancelled read is then rejected by its generation.
func (r *claudeSessionsReading) reset() {
	if r.cancel != nil {
		r.cancel()
	}
	*r = claudeSessionsReading{generation: r.generation + 1}
}

// readClaudeSessions starts one read into r and keeps r's report until the
// answer. current rejects an answer that no longer applies; usable decides
// whether a report replaces the kept one or marks the read failed.
func (a *App) readClaudeSessions(r *claudeSessionsReading, current func() bool, usable func(claudeSessionsReport) bool) {
	previous := r.report
	r.reset()
	r.report = previous
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	generation, reader, publish := r.generation, a.Reader, a.Publish
	go func() {
		report, err := reader.claudeSessions(ctx)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != r.generation || !current() {
				return
			}
			cancel()
			r.cancel = nil
			if r.failed = err != nil || !usable(report); !r.failed {
				r.report = &report
			}
		})
	}()
}

func (r *Reader) claudeSessions(ctx context.Context) (claudeSessionsReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := r.read(ctx, r.dir, "sessions", "claude", "--json")
	if err != nil || !utf8.Valid(raw.Stdout) {
		return claudeSessionsReport{}, errRead
	}
	var wire struct {
		Schema     int       `json:"schema_version"`
		Tool       string    `json:"tool"`
		Source     string    `json:"source"`
		Scope      string    `json:"scope"`
		State      string    `json:"state"`
		ObservedAt time.Time `json:"observed_at"`
		ActualAuth string    `json:"actual_auth"`
		Truncated  *bool     `json:"truncated"`
		Registry   *struct {
			State     string `json:"state"`
			Truncated *bool  `json:"truncated"`
		} `json:"registry"`
		Sessions []struct {
			SessionID string     `json:"session_id"`
			SeenAt    *time.Time `json:"seen_at"`
			Registry  *struct {
				Status    string    `json:"status"`
				StartedAt time.Time `json:"started_at"`
				CWD       string    `json:"cwd"`
			} `json:"registry"`
			Adoption *adoptionRow `json:"adoption"`
		} `json:"sessions"`
		Adoption *adoptionSummary `json:"adoption"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw.Stdout))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&wire) != nil || decoder.Decode(new(any)) != io.EOF || wire.Schema != 1 || wire.Tool != "claude" ||
		wire.Source != "statusline" || wire.Scope != "real_home_shared" || wire.ActualAuth != "unknown" || wire.Truncated == nil ||
		wire.ObservedAt.IsZero() || wire.Sessions == nil ||
		!slices.Contains([]string{"available", "unavailable"}, wire.State) ||
		wire.Registry != nil && (wire.Registry.Truncated == nil || !slices.Contains([]string{"available", "unavailable", "unsupported"}, wire.Registry.State)) ||
		len(wire.Sessions) > 2*sessionRowLimit {
		return claudeSessionsReport{}, errRead
	}
	report := claudeSessionsReport{State: wire.State, ObservedAt: wire.ObservedAt, Adoption: wire.Adoption}
	if wire.Registry != nil {
		report.RegistryState, report.RegistryTruncated = wire.Registry.State, *wire.Registry.Truncated
	}
	seen := map[string]bool{}
	for _, row := range wire.Sessions {
		// A row comes from a statusline record (seen_at), a running registry
		// session, or both.
		recorded := row.SeenAt != nil && !row.SeenAt.IsZero()
		if !safeName.MatchString(row.SessionID) || seen[row.SessionID] || row.SeenAt != nil && !recorded ||
			!recorded && row.Registry == nil || row.Registry != nil && (report.RegistryState != "available" || row.Registry.StartedAt.IsZero() ||
			row.Registry.CWD != "" && !absolutePath(row.Registry.CWD)) {
			return claudeSessionsReport{}, errRead
		}
		seen[row.SessionID] = true
		if row.Adoption != nil {
			report.Rows = append(report.Rows, adoptionConversation{row.SessionID, row.Adoption.normalized()})
		}
		if r := row.Registry; r != nil {
			status := r.Status
			if status != "busy" && status != "idle" {
				status = ""
			}
			report.Running = append(report.Running, claudeRunningSession{ID: row.SessionID, Status: status, CWD: r.CWD})
		}
	}
	return report, nil
}

func (a *App) canReadAdoption() bool {
	result := a.switchResult
	return !a.closed && !a.mutationRunning() && a.Reader != nil && a.Publish != nil && result != nil && result.Confirmed &&
		result.Applied && result.Target.Mode == switchShared && result.Target.Tool == "claude" && result.SessionAdoption != ""
}

// readClaudeAdoption reads the offline statusline records. It runs when the
// operation detail opens, when a result is published into an open detail, when
// the management panel opens, and on the detail's manual refresh; never on a
// tick or at startup.
func (a *App) readClaudeAdoption() {
	if !a.canReadAdoption() || a.adoption.cancel != nil {
		return
	}
	a.adoption.reset()
	result := a.switchResult
	a.readClaudeSessions(&a.adoption, func() bool { return a.switchResult == result },
		func(report claudeSessionsReport) bool { return report.State == "available" })
}

// adoptionConversations returns the rows to show for the switch result and the
// time they were observed. A reading of another switch (its account) or one
// observed before this switch finished is never shown. Rows arrive normalized
// from their decoders.
func (a *App) adoptionConversations(result *switchOutcome) (rows []adoptionConversation, observedAt time.Time, stale bool) {
	var summary *adoptionSummary
	switch result.Target.Tool {
	case "claude":
		if report := a.adoption.report; report != nil {
			summary, observedAt, rows = report.Adoption, report.ObservedAt, report.Rows
		}
	case "codex":
		if report := a.sessions; report != nil {
			summary, observedAt, stale = report.Adoption, report.ObservedAt, a.sessionStale
			for _, row := range report.Sessions {
				if row.Adoption != nil {
					rows = append(rows, adoptionConversation{row.ThreadID, *row.Adoption})
				}
			}
		}
	}
	if summary == nil || summary.Account != result.Target.Account || observedAt.Before(a.switchResultAt) {
		return nil, time.Time{}, false
	}
	return rows, observedAt, stale
}

// switchAdoptionView lists each observed conversation under the adoption line.
func (a *App) switchAdoptionView(c *ui.Context, result *switchOutcome) {
	t := c.Theme()
	rows, observedAt, stale := a.adoptionConversations(result)
	claude := result.Target.Tool == "claude"
	if claude {
		managementIconAction(c.Key("switch-adoption-refresh"), "refresh", a.text("adoptionRefresh")).
			Disabled(!a.canReadAdoption() || a.adoption.cancel != nil).OnClick(a.readClaudeAdoption)
	}
	muted := func(text string) {
		ui.Text(c, text).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	mutedTime := func(build func(form timeForm) string) {
		timedTextBy(c, build).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	switch {
	case a.adoption.cancel != nil:
		muted(a.text("adoptionReading"))
	case claude && a.adoption.failed:
		muted(a.text("adoptionFailed"))
	case !claude && observedAt.IsZero():
		muted(a.text("adoptionCodexHint"))
	}
	if observedAt.IsZero() {
		return
	}
	if len(rows) == 0 {
		muted(a.text("adoptionEmpty"))
	}
	for _, row := range rows {
		ui.Column(c.Key("adoption:" + row.ID)).FillWidth().Children(func() {
			ui.Row(c).FillWidth().Gap(t.Space(1)).Children(func() {
				ui.Text(c, sessionIDSuffix(row.ID)).Shrink(0).MaxWidthPercent(sessionIDMaxWidthPercent).SingleLine().
					FontSize(t.Rem(.75)).TextColor(t.TextMuted).Tooltip(row.ID)
				ui.Text(c, a.text("adoptionRow:"+row.State)).Grow(1).MinWidth(0).FontSize(t.Rem(.85))
			})
			switch row.State {
			case adoptionAdopted:
				if row.EvidenceAt != nil {
					mutedTime(func(form timeForm) string { return minuteTime(*row.EvidenceAt, form) })
				}
			case adoptionNotAdopted:
				muted(a.text("adoptionAction:" + result.Target.Tool))
			case adoptionUnknown, adoptionPending:
				if row.Reason != "" {
					muted(a.text("adoptionReason:" + row.Reason))
				}
			}
		})
	}
	mutedTime(func(form timeForm) string { return a.text("observed") + " " + minuteTime(observedAt, form) })
	if stale {
		ui.Text(c, a.text("sessionsStale")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.Warning)
	}
}
