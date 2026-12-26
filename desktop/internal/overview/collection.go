package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

type Forecast struct {
	ID             string          `json:"id"`
	Minutes        int             `json:"minutes,omitempty"`
	State          string          `json:"state"`
	Basis          string          `json:"basis"`
	SecondsToLimit *int64          `json:"seconds_to_limit,omitempty"`
	ResetsAt       time.Time       `json:"resets_at,omitempty"`
	LatestResetsAt quotaRecordTime `json:"latest_resets_at,omitzero"`
	Trend          forecastTrend   `json:"trend,omitempty"`
	Rough          roughForecast   `json:"rough,omitzero"`
}
type Observation struct {
	Delivery                 string          `json:"delivery"`
	TimeBasis                string          `json:"time_basis"`
	At                       time.Time       `json:"at,omitempty"`
	RecordedAt               quotaRecordTime `json:"recorded_at,omitzero"`
	AppServerReceivedAt      quotaRecordTime `json:"app_server_received_at,omitzero"`
	ClaudeProviderReceivedAt quotaRecordTime `json:"claude_provider_received_at,omitzero"`
}

type quotaRecordTime struct{ time.Time }

// Invalid optional evidence leaves the original quota reading usable.
func (r *quotaRecordTime) UnmarshalJSON(raw []byte) error {
	*r = quotaRecordTime{}
	var value string
	if json.Unmarshal(raw, &value) != nil || len(value) < 20 || len(value) > 30 || !strings.HasSuffix(value, "Z") {
		return nil
	}
	const seconds = "2006-01-02T15:04:05"
	at, err := time.Parse(time.RFC3339Nano, value)
	if err == nil && value[:len(seconds)] == at.Format(seconds) && (len(value) == 20 || value[len(seconds)] == '.') {
		r.Time = at
	}
	return nil
}

type isolatedSelection struct {
	Tool    string `json:"tool"`
	Account string `json:"account"`
	Home    string `json:"home"`
}

func indexIsolatedSelections(rows []isolatedSelection) map[string]string {
	byTool := make(map[string]string, len(rows))
	for _, row := range rows {
		if !tools[row.Tool] || !safeName.MatchString(row.Account) || !absolutePath(row.Home) || byTool[row.Tool] != "" {
			return nil
		}
		byTool[row.Tool] = row.Account
	}
	return byTool
}

// quotaReasonRule is where the strict decoder accepts an unavailable_reason
// (docs/CLI.md § Watch stream) and, for an unavailable row without its own
// display rule: which indicator shows its text. textKey names the i18n key
// and defaults to "quotaReason_<reason>". A nil tools list means any tool.
type quotaReasonRule struct {
	state, icon string
	tools       []string
	textKey     string
}

var (
	quotaReasonToolsClaude = []string{"claude"}
	quotaReasonToolsSaved  = []string{"claude", "codex"}
	quotaReasons           = map[string]quotaReasonRule{
		quotaSavedAccessExpired:            {"unavailable", "info", quotaReasonToolsSaved, "quotaSavedAccessExpired"},
		quotaSavedCredentialUnreadable:     {"unavailable", "info", quotaReasonToolsSaved, "quotaSavedCredentialUnreadable"},
		"saved_credential_missing":         {"unavailable", "info", quotaReasonToolsSaved, ""},
		"saved_credential_unusable":        {"unavailable", "info", quotaReasonToolsSaved, ""},
		"capture_unverified":               {"unavailable", "info", nil, ""},
		"usage_cache_unreadable":           {"unavailable", "info", nil, ""},
		"quota_source_unsupported":         {"unavailable", "info", nil, ""},
		"no_quota_windows":                 {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_disabled":            {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_login_unavailable":   {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_read_busy":           {"unavailable", "refresh", quotaReasonToolsClaude, ""},
		"claude_store_login_busy":          {"unavailable", "refresh", quotaReasonToolsClaude, ""},
		"claude_store_owner_mismatch":      {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_keychain_unverified": {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_client_unavailable":  {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_client_timeout":      {"unavailable", "info", quotaReasonToolsClaude, ""},
		"claude_store_deferred":            {"unavailable", "refresh", quotaReasonToolsClaude, ""},
		"claude_store_not_started":         {"unavailable", "info", quotaReasonToolsClaude, ""},
		quotaClaudeCredentialFallback:      {"request_failed", "warning", quotaReasonToolsClaude, "quotaClaudeCredentialFallback"},
		quotaClaudeRevisionChanged:         {"request_failed", "info", quotaReasonToolsClaude, "quotaClaudeRevisionChanged"},
		quotaClaudeWorkerWaitEnded:         {"request_failed", "refresh", quotaReasonToolsClaude, "quotaClaudeWorkerWaitEnded"},
	}
)

const (
	quotaRequestAuthRejected       = "rejected"
	quotaSavedAccessExpired        = "saved_access_token_expired"
	quotaSavedCredentialUnreadable = "saved_credential_unreadable"
	quotaClaudeCredentialFallback  = "claude_store_credential_fallback"
	quotaClaudeRevisionChanged     = "claude_store_revision_changed"
	quotaClaudeWorkerWaitEnded     = "claude_store_worker_wait_ended"
	codexLoginSignedIn             = "signed_in"
	codexLoginRequired             = "login_required"
	quotaLiveFileNotSelected       = "outside_isolated_selection"
	quotaLiveFileUnverified        = "file_login_unverified"
	quotaLiveFileSampled           = "file_login_sampled"
)

type quotaAccount struct {
	Tool                   string                  `json:"tool"`
	Name                   string                  `json:"account"`
	Active                 *bool                   `json:"active,omitempty"`
	Credential             string                  `json:"credential,omitempty"`
	ReloginBy              time.Time               `json:"relogin_by,omitzero"`
	SharedLoginObservation *claudeLoginObservation `json:"shared_config_login_observation,omitempty"`
	SharedConfigLoginAt    time.Time               `json:"shared_config_login_at,omitzero"`
	ReloginWarningStore    string                  `json:"relogin_warning_store,omitempty"`
	ReloginCommand         []string                `json:"relogin_command,omitempty"`
	UserSettingsReference  bool                    `json:"user_settings_reference,omitempty"`
	State                  string                  `json:"state"`
	UnavailableReason      string                  `json:"unavailable_reason,omitempty"`
	SampledSnapshotAt      time.Time               `json:"sampled_snapshot_at,omitzero"`
	RequestAuthentication  string                  `json:"request_authentication,omitempty"`
	ManagedLogin           string                  `json:"managed_login,omitempty"`
	LiveFileStatus         string                  `json:"live_file_status,omitempty"`
	Usage                  *Reading                `json:"usage,omitempty"`
	Forecasts              []Forecast              `json:"forecasts"`

	QuotaHistory         quotaOverviewHistory `json:"quota_history,omitempty"`
	QuotaPreviousPeriods quotaPreviousPeriods `json:"quota_previous_periods,omitzero"`
	QuotaGeneration      quotaRecordTime      `json:"quota_generation,omitzero"`
}
type quotaSnapshot struct {
	LaunchCandidates  json.RawMessage      `json:"launch_candidates,omitempty"`
	Phase             string               `json:"phase,omitempty"`
	RefreshProjection bool                 `json:"refresh_projection,omitempty"`
	Schema            int                  `json:"schema_version"`
	Event             string               `json:"event"`
	ObservedAt        time.Time            `json:"observed_at"`
	Accounts          []quotaAccount       `json:"accounts"`
	SharedClaudeUsage *Reading             `json:"shared_claude_usage,omitempty"`
	SelectionState    string               `json:"selection_state"`
	Isolated          *[]isolatedSelection `json:"global_isolated,omitempty"`
	Selection         *[]globalSelection   `json:"global_selection,omitempty"`
	ClaudePlaintext   *[]string            `json:"claude_plaintext_fallback,omitempty"`
	// ClaudePlaintextMoves is read by claudePlaintextMoved, which drops an
	// invalid list without failing the snapshot.
	ClaudePlaintextMoves json.RawMessage `json:"claude_plaintext_moves,omitempty"`
}

func (v quotaSnapshot) selections() (map[string]cliSelection, bool) {
	if v.Selection == nil {
		return nil, true
	}
	return indexGlobalSelections(*v.Selection, accountKeys(v.Accounts, func(a quotaAccount) [2]string { return [2]string{a.Tool, a.Name} }))
}

type quotaPercentages struct {
	Windows []struct {
		Used *float64 `json:"used_percent"`
	} `json:"windows"`
}

func validSharedClaudeQuota(u *Reading, fields *quotaPercentages) bool {
	if u == nil || fields == nil || u.Source != "local" || u.PreviousVerified || !u.hasLocalQuotaProvenance() ||
		u.ObservedAt.IsZero() || u.StatuslineFallback != nil || len(u.WindowConflicts) != 0 ||
		!u.recordedAt().IsZero() || !u.Observation.ClaudeProviderReceivedAt.IsZero() || len(u.Windows) == 0 || len(u.Windows) > 2 ||
		len(fields.Windows) != len(u.Windows) {
		return false
	}
	seen := map[string]bool{}
	for i, w := range u.Windows {
		if fields.Windows[i].Used == nil || !validQuotaWindow(w) || seen[w.ID] ||
			!(w.ID == "five_hour" && w.Minutes == 300 || w.ID == "seven_day" && w.Minutes == 10080) {
			return false
		}
		seen[w.ID] = true
	}
	return true
}

func strictJSON(raw []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func decodeQuota(raw []byte) (quotaSnapshot, error) {
	var v quotaSnapshot
	if len(raw) > runner.WatchLineLimit || !strictJSON(raw, &v) || v.Schema != 1 || v.Event != "snapshot" || v.ObservedAt.IsZero() || v.Accounts == nil || !slices.Contains([]string{"", "baseline", "complete"}, v.Phase) {
		return quotaSnapshot{}, errRead
	}

	// Distinguish omitted authentication from null/zero fields, and require each
	// usage percentage rather than decoding a missing value as zero.

	var required struct {
		SharedClaudeUsage *quotaPercentages `json:"shared_claude_usage"`
		RefreshProjection json.RawMessage   `json:"refresh_projection"`
		Accounts          []struct {
			Credential            json.RawMessage   `json:"credential"`
			ReloginBy             json.RawMessage   `json:"relogin_by"`
			SampledSnapshotAt     json.RawMessage   `json:"sampled_snapshot_at"`
			RequestAuthentication json.RawMessage   `json:"request_authentication"`
			UnavailableReason     json.RawMessage   `json:"unavailable_reason"`
			ManagedLogin          json.RawMessage   `json:"managed_login"`
			LiveFileStatus        json.RawMessage   `json:"live_file_status"`
			Usage                 *quotaPercentages `json:"usage"`
		} `json:"accounts"`
	}
	if json.Unmarshal(raw, &required) != nil || (len(required.RefreshProjection) > 0 && (string(required.RefreshProjection) != "true" || v.Phase != "complete")) {
		return quotaSnapshot{}, errRead
	}
	if u := v.SharedClaudeUsage; u != nil {
		if v.Phase == "" || !validSharedClaudeQuota(u, required.SharedClaudeUsage) {
			return quotaSnapshot{}, errRead
		}
		// The watch can finish after a backward wall-clock adjustment.
		if u.ObservedAt.After(v.ObservedAt) {
			v.SharedClaudeUsage = nil
		}
	}
	for i, account := range required.Accounts {
		decoded := v.Accounts[i]
		if len(account.Credential) > 0 && !slices.Contains([]string{"ok", "expiring", "stale"}, decoded.Credential) || len(account.ReloginBy) > 0 && (decoded.ReloginBy.IsZero() || decoded.Credential == "") {
			return quotaSnapshot{}, errRead
		}
		if len(account.RequestAuthentication) > 0 && decoded.RequestAuthentication != quotaRequestAuthRejected {
			return quotaSnapshot{}, errRead
		}
		if len(account.UnavailableReason) > 0 {
			rule, known := quotaReasons[decoded.UnavailableReason]
			validState := known && decoded.State == rule.state && (rule.tools == nil || slices.Contains(rule.tools, decoded.Tool))
			if rule.state == "request_failed" {
				validState = validState && v.Phase == "complete" && !v.RefreshProjection
			}
			if !validState || v.Phase == "baseline" ||
				decoded.RequestAuthentication != "" ||
				decoded.Usage != nil && decoded.Usage.Observation != nil && decoded.Usage.Observation.Delivery == "remote_response" {
				return quotaSnapshot{}, errRead
			}
			if decoded.UnavailableReason == quotaSavedCredentialUnreadable &&
				(v.RefreshProjection && len(account.SampledSnapshotAt) == 0 || decoded.QuotaGeneration.IsZero() || decoded.QuotaGeneration.After(v.ObservedAt)) {
				return quotaSnapshot{}, errRead
			}
		}
		if len(account.ManagedLogin) > 0 && (decoded.Tool != "codex" || v.Phase != "complete" || v.RefreshProjection ||
			(decoded.ManagedLogin != codexLoginSignedIn && decoded.ManagedLogin != codexLoginRequired)) {
			return quotaSnapshot{}, errRead
		}
		if len(account.LiveFileStatus) > 0 && !decoded.validLiveFileStatus(v.Phase, v.ObservedAt, len(account.SampledSnapshotAt) > 0) {
			return quotaSnapshot{}, errRead
		}
		if len(account.SampledSnapshotAt) > 0 && !decoded.validRetainedSample(v.Phase, v.ObservedAt, v.RefreshProjection) {
			return quotaSnapshot{}, errRead
		}
		if account.Usage != nil {
			for _, window := range account.Usage.Windows {
				if window.Used == nil {
					return quotaSnapshot{}, errRead
				}
			}
		}
	}
	if v.SelectionState != "known" && v.SelectionState != "unknown" || (v.SelectionState == "known") != (v.Isolated != nil) {
		return quotaSnapshot{}, errRead
	}
	if v.Isolated != nil {
		if indexIsolatedSelections(*v.Isolated) == nil {
			return quotaSnapshot{}, errRead
		}
	}
	if _, ok := v.selections(); !ok || v.Selection != nil && v.SelectionState != "known" {
		return quotaSnapshot{}, errRead
	}
	seen := map[string]bool{}
	receivedAt := time.Now()
	recordTimeLimit := receivedAt
	if v.ObservedAt.Before(recordTimeLimit) {
		recordTimeLimit = v.ObservedAt
	}
	for i := range v.Accounts {
		a := &v.Accounts[i]
		a.QuotaHistory = a.QuotaHistory.through(recordTimeLimit)
		if a.QuotaGeneration.After(recordTimeLimit) {
			a.QuotaGeneration = quotaRecordTime{}
			if a.UnavailableReason == quotaSavedCredentialUnreadable {
				a.UnavailableReason = ""
			}
		}
		if !validReloginWarningStore(a.Tool, a.ReloginWarningStore) || v.Phase == "baseline" && a.ReloginWarningStore != "" {
			return quotaSnapshot{}, errRead
		}
		if a.Tool != "claude" || a.SharedConfigLoginAt.After(recordTimeLimit) {
			a.ReloginWarningStore = storeWithoutDiscardedLogin(a.ReloginWarningStore, a.SharedConfigLoginAt)
			a.SharedConfigLoginAt = time.Time{}
		}
		if a.ReloginWarningStore == reloginWarningManagedLogin && a.SharedConfigLoginAt.IsZero() {
			a.ReloginWarningStore = ""
		}
		if a.SharedLoginObservation != nil {
			if a.Tool != "claude" || v.Phase != "complete" || v.RefreshProjection {
				return quotaSnapshot{}, errRead
			}
			a.SharedLoginObservation = a.SharedLoginObservation.checked(a.Tool, a.SharedConfigLoginAt, receivedAt)
		}
		key := a.Tool + "/" + a.Name
		if !tools[a.Tool] || !safeName.MatchString(a.Name) || seen[key] || a.Forecasts == nil || !slices.Contains([]string{"sampled", "cooldown", "cache_replay", "unavailable", "request_failed", "credential_changed", "clock_reversed", "pending"}, a.State) || (a.Active != nil) != (v.SelectionState == "known") {
			return quotaSnapshot{}, errRead
		}
		if a.State == "pending" && v.Phase != "baseline" ||
			v.Phase == "baseline" && (len(a.Forecasts) != 0 || a.State == "sampled" || a.State == "credential_changed") {
			return quotaSnapshot{}, errRead
		}
		seen[key] = true
		windows := map[string]bool{}
		if a.Usage != nil {
			u := a.Usage
			if u.Windows == nil || !u.validStatuslineEvidence(a.Tool, recordTimeLimit) {
				return quotaSnapshot{}, errRead
			}
			if u.Source == "app_server" {
				// Its forecasts pass the same window checks as other sources below.
				if a.Tool != "codex" || a.State != "sampled" || v.Phase != "complete" ||
					len(u.Windows) == 0 || !u.Observation.hasResponseBy(recordTimeLimit) {
					return quotaSnapshot{}, errRead
				}
			} else if u.Source != "cache" && u.Source != "local" {
				return quotaSnapshot{}, errRead
			}
			for _, w := range u.Windows {
				k := windowKey(w.ID, w.Minutes)
				if !validQuotaWindow(w) || windows[k] {
					return quotaSnapshot{}, errRead
				}
				windows[k] = true
			}
			if o := u.Observation; o != nil {
				if !slices.Contains([]string{"remote_response", "cache_replay", "local_file"}, o.Delivery) || !slices.Contains([]string{"client_response", "unknown"}, o.TimeBasis) {
					return quotaSnapshot{}, errRead
				}
			}
			u.validateRecordTime(a.Tool, recordTimeLimit)
		}
		a.QuotaPreviousPeriods = a.QuotaPreviousPeriods.checked(a.Tool, a.QuotaGeneration.Time, a.Usage, recordTimeLimit)
		forecastSeen := map[string]bool{}
		for _, f := range a.Forecasts {
			key := windowKey(f.ID, f.Minutes)
			if !windows[key] || forecastSeen[key] || !slices.Contains([]string{"numeric", "reached", "insufficient_history", "flat", "stale", "missing_reset", "reset_continuity_unknown", "reset_first", "unstable", "clock_reversed"}, f.State) || !slices.Contains([]string{"client_response", "unknown"}, f.Basis) {
				return quotaSnapshot{}, errRead
			}
			forecastSeen[key] = true
			if f.State == "numeric" {
				if f.SecondsToLimit == nil || *f.SecondsToLimit <= 0 || *f.SecondsToLimit > int64((1<<63-1)/time.Second) || f.Basis != "client_response" || f.ResetsAt.IsZero() {
					return quotaSnapshot{}, errRead
				}
			} else if f.SecondsToLimit != nil {
				return quotaSnapshot{}, errRead
			}
		}
	}
	return v, nil
}

func (a quotaAccount) validLiveFileStatus(phase string, observedAt time.Time, retained bool) bool {
	if a.Tool != "codex" || phase == "baseline" || a.RequestAuthentication != "" {
		return false
	}
	switch a.LiveFileStatus {
	case quotaLiveFileNotSelected, quotaLiveFileUnverified:
		return a.State == "unavailable"
	case quotaLiveFileSampled:
		if retained || (a.State != "sampled" && a.State != "credential_changed") ||
			a.Usage == nil || a.Usage.Source != "cache" || len(a.Usage.Windows) == 0 {
			return false
		}
		return a.Usage.Observation.hasResponseBy(observedAt)
	default:
		return false
	}
}

func (a quotaAccount) validRetainedSample(phase string, observedAt time.Time, refreshProjection bool) bool {
	at := a.SampledSnapshotAt
	if at.IsZero() || at.After(observedAt) || phase != "complete" || a.RequestAuthentication != "" {
		return false
	}
	// A refresh projection carries the scheduled row's acquisition diagnosis
	// with that snapshot's time (docs/CLI.md § kae quota Semantics); a
	// scheduled snapshot reads it itself.
	if refreshProjection && a.State == "unavailable" && (a.UnavailableReason == quotaSavedCredentialUnreadable || a.LiveFileStatus == quotaLiveFileUnverified) {
		return true
	}
	if a.State != "sampled" || a.Usage == nil || a.Usage.Source != "cache" {
		return false
	}
	return a.Usage.Observation.hasResponseBy(at)
}

func (o *Observation) hasResponseBy(at time.Time) bool {
	return o != nil && o.Delivery == "remote_response" && o.TimeBasis == "client_response" &&
		!o.At.IsZero() && !o.At.After(at)
}

func (o *Observation) claudeProviderAt() time.Time {
	if o != nil {
		return o.ClaudeProviderReceivedAt.Time
	}
	return time.Time{}
}

func validQuotaWindow(w Window) bool {
	if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 100 || w.Minutes < 0 {
		return false
	}
	switch w.ID {
	case "five_hour":
		return w.Minutes == 0 || w.Minutes == 300
	case "seven_day":
		return w.Minutes == 0 || w.Minutes == 10080
	default:
		return w.Minutes > 0 && w.Minutes <= int((1<<63-1)/time.Minute) && w.ID == "window_"+strconv.Itoa(w.Minutes)
	}
}

func windowKey(id string, minutes int) string {
	if minutes == 0 {
		if id == "five_hour" {
			minutes = 300
		}
		if id == "seven_day" {
			minutes = 10080
		}
	}
	return id + ":" + strconv.Itoa(minutes)
}

// Collector serializes starts, exit confirmation and clearing. Its callbacks
// contain validated projections only; no raw stream or diagnostics escape it.
type Collector struct {
	binary          string
	start           runner.WatchStart
	read            runner.ReadRun
	localOnly       bool
	operation       sync.Mutex
	mu              sync.Mutex
	process         runner.WatchProcess
	generation      uint64
	enabled, closed bool

	startCodexLiveFile   runner.WatchStart
	startCodexSharedFile func(binary, account string) (runner.WatchProcess, error)
	codexLiveFile        bool
	codexSharedFile      string
}
type CollectionEvent struct {
	Generation           uint64
	Snapshot             *quotaSnapshot
	Unavailable, Warning bool
	// Stop says why an Unavailable watch ended.
	Stop watchStopReason
}

func NewCollector(binary string, start runner.WatchStart, read runner.ReadRun) (*Collector, error) {
	if !absolutePath(binary) || start == nil || read == nil {
		return nil, errRead
	}
	return &Collector{binary: binary, start: start, read: read}, nil
}

func NewLocalCollector(binary string, start runner.WatchStart, read runner.ReadRun) (*Collector, error) {
	c, err := NewCollector(binary, start, read)
	if err != nil {
		return nil, err
	}
	c.localOnly = true
	return c, nil
}

func NewConnectedCollector(binary string, handoff *runner.QuotaHandoff, read runner.ReadRun, codexLiveFile bool) (*Collector, error) {
	c, err := NewCollector(binary, handoff.StartOverviewWatch, read)
	if err != nil {
		return nil, err
	}
	c.startCodexLiveFile = handoff.StartCodexLiveFileOverviewWatch
	c.startCodexSharedFile = handoff.StartCodexSharedFileOverviewWatch
	c.codexLiveFile = codexLiveFile
	return c, nil
}

func (c *Collector) codexLiveFileChoice() (supported, selected bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startCodexLiveFile != nil, c.codexLiveFile
}

func (c *Collector) selectCodexLiveFile(selected bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.startCodexLiveFile != nil && !c.enabled && !c.closed {
		c.codexLiveFile = selected
		if selected {
			c.codexSharedFile = ""
		}
	}
}

func (c *Collector) codexSharedFileChoice() (supported bool, selected string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startCodexSharedFile != nil, c.codexSharedFile
}

func (c *Collector) selectCodexSharedFile(account string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.startCodexSharedFile != nil && !c.enabled && !c.closed && (account == "" || pinAccountName(account)) {
		c.codexSharedFile = account
		if account != "" {
			c.codexLiveFile = false
		}
	}
}

func (s quotaSnapshot) validLocalOnly() bool {
	if s.Phase != "complete" {
		return false
	}
	for _, row := range s.Accounts {
		if len(row.Forecasts) > 0 || !row.SampledSnapshotAt.IsZero() || row.Credential != "" || !row.ReloginBy.IsZero() ||
			row.RequestAuthentication != "" || row.UnavailableReason != "" || row.ManagedLogin != "" ||
			row.SharedLoginObservation != nil || row.LiveFileStatus != "" {
			return false
		}
		if row.Usage == nil {
			if row.State != "unavailable" {
				return false
			}
			continue
		}
		if !row.Usage.hasLocalQuotaProvenance() {
			return false
		}
		state := "cache_replay"
		if row.Usage.Source == "local" {
			state = "unavailable"
		}
		if row.State != state {
			return false
		}
	}
	return true
}

func (r *Reading) hasLocalQuotaProvenance() bool {
	if r == nil || r.Observation == nil || r.Observation.TimeBasis != "unknown" || !r.Observation.At.IsZero() {
		return false
	}
	return r.Source == "local" && r.Observation.Delivery == "local_file" ||
		r.Source == "cache" && r.Observation.Delivery == "cache_replay"
}

func (c *Collector) SetEnabled(enabled bool) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.enabled = enabled
	if !enabled && c.process != nil {
		c.process.RequestStop()
	}
	return c.generation
}

func (c *Collector) refreshWatch(generation uint64) runner.RefreshableWatch {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.enabled || generation != c.generation {
		return nil
	}
	p, _ := c.process.(runner.RefreshableWatch)
	return p
}

func (c *Collector) requestRefresh(generation uint64) bool {
	p := c.refreshWatch(generation)
	return p != nil && p.RequestRefresh()
}

func (c *Collector) Start(generation uint64, emit func(CollectionEvent)) {
	c.operation.Lock()
	defer c.operation.Unlock()
	c.mu.Lock()
	if c.closed || !c.enabled || generation != c.generation {
		c.mu.Unlock()
		return
	}
	old := c.process
	if old != nil {
		old.RequestStop()
		c.mu.Unlock()
		old.Wait()
		c.mu.Lock()
	}
	if c.closed || !c.enabled || generation != c.generation {
		c.mu.Unlock()
		return
	}
	start := c.start
	if c.codexLiveFile {
		start = c.startCodexLiveFile
	}
	if account := c.codexSharedFile; account != "" {
		start = func(binary string) (runner.WatchProcess, error) {
			return c.startCodexSharedFile(binary, account)
		}
	}
	p, err := start(c.binary)
	if err != nil {
		c.mu.Unlock()
		go emit(CollectionEvent{Generation: generation, Unavailable: true, Stop: watchStopStart})
		return
	}
	c.process = p
	c.mu.Unlock()
	go c.consume(generation, p, emit)
}

// consume ends with one Unavailable event when the owned watch exits. The App
// decides whether to start another (collection_restart.go).
func (c *Collector) consume(generation uint64, p runner.WatchProcess, emit func(CollectionEvent)) {
	invalid, errorCode := false, ""
	for raw := range p.Lines() {
		snapshot, err := decodeQuota(raw)
		if err != nil || c.localOnly && !snapshot.validLocalOnly() {
			invalid, errorCode = true, watchErrorCode(raw)
			p.RequestStop()
			break
		}
		emit(CollectionEvent{Generation: generation, Snapshot: &snapshot})
	}
	result := p.Wait()
	emit(CollectionEvent{
		Generation: generation, Unavailable: true, Warning: result.Warning || invalid,
		Stop: classifyWatchStop(errorCode, result.ExitCode, invalid),
	})
}

func (c *Collector) WaitStopped() {
	c.operation.Lock()
	defer c.operation.Unlock()
	c.mu.Lock()
	p := c.process
	c.mu.Unlock()
	if p != nil {
		p.RequestStop()
		p.Wait()
	}
}

func (c *Collector) Close() {
	c.mu.Lock()
	c.closed = true
	c.enabled = false
	c.generation++
	if c.process != nil {
		c.process.RequestStop()
	}
	c.mu.Unlock()
	c.WaitStopped()
}

func (c *Collector) Clear(ctx context.Context) error {
	if c.localOnly {
		return errRead
	}
	c.operation.Lock()
	defer c.operation.Unlock()
	c.mu.Lock()
	p := c.process
	disabled := !c.enabled
	c.mu.Unlock()
	if !disabled {
		return errRead
	}
	if p != nil {
		p.RequestStop()
		p.Wait()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := c.read(ctx, runner.ReadRequest{Binary: c.binary, Args: []string{"quota", "clear", "--yes", "--json"}})
	var report struct {
		Schema int  `json:"schema_version"`
		OK     bool `json:"ok"`
	}
	if ctx.Err() != nil || err != nil || result.ExitCode != 0 || result.Warning || len(result.Stdout) > runner.WatchLineLimit || !strictJSON(result.Stdout, &report) || report.Schema != 1 || !report.OK {
		return errRead
	}
	return nil
}
