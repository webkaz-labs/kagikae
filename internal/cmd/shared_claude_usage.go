package cmd

import (
	"context"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type claudeUsageReader interface {
	adapter.LocalUsage
	UsageRecordPath(string) string
}

type claudeUsageFileID struct{ device, inode uint64 }

func claudeUsageFile(info os.FileInfo) claudeUsageFileID {
	if info != nil && info.Mode().IsRegular() {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			return claudeUsageFileID{uint64(stat.Dev), stat.Ino}
		}
	}
	return claudeUsageFileID{}
}

func projectSeparateClaudeUsage(reader claudeUsageReader, homes []usageHome, display, saved *localUsageProjection) {
	type claim struct {
		account string
		reading usagelimit.Reading
	}
	readings := make([]usagelimit.Reading, len(homes))
	for i, home := range homes {
		if reading, ok := reader.LocalUsage(home.path); ok {
			readings[i] = reading
		}
	}
	claims := make(map[claudeUsageFileID]claim, len(homes))
	merge := func(id claudeUsageFileID, owner string, reading usagelimit.Reading) {
		if id.inode == 0 {
			return
		}
		previous, found := claims[id]
		if found && previous.account != owner {
			owner = ""
		}
		previous.account = owner
		if reading.Path != "" && newerClaudeUsage(reading, previous.reading) {
			previous.reading = reading
		}
		claims[id] = previous
	}
	for i, home := range homes {
		owner := ""
		if home.pathOwned {
			owner = home.account
		}
		reading := readings[i]
		opened := claudeUsageFile(reading.LocalFile)
		current, _ := os.Stat(reader.UsageRecordPath(home.path))
		currentID := claudeUsageFile(current)
		// An atomic statusline write between opens can leave aliases pointing
		// at a new inode. Metadata can veto ownership but cannot supply data.
		merge(currentID, owner, usagelimit.Reading{})
		if opened.inode == 0 || opened != currentID || current.Size() != reading.LocalFile.Size() || !current.ModTime().Equal(reading.ModTime) {
			reading = usagelimit.Reading{}
		}
		merge(opened, owner, reading)
	}
	for _, claim := range claims {
		if claim.reading.Path == "" {
			continue
		}
		if claim.account == "" {
			if !claim.reading.ModTime.After(display.separateSharedClaudeAt) && newerClaudeUsage(claim.reading, display.sharedClaude) {
				display.sharedClaude = claim.reading
			}
			continue
		}
		key := toolAccount{constants.ToolClaude, claim.account}
		if newerClaudeUsage(claim.reading, display.newest[key].Reading) {
			record := localUsageReading{Reading: claim.reading, owned: true}
			display.newest[key] = record
			if saved != nil {
				saved.newest[key] = record
			}
		}
	}
}

func newerClaudeUsage(reading, previous usagelimit.Reading) bool {
	return previous.Path == "" || reading.ModTime.After(previous.ModTime) ||
		reading.ModTime.Equal(previous.ModTime) && reading.Path < previous.Path
}

type humanQuotaOutputKey struct{}

func withHumanQuotaOutput(ctx context.Context, opts commonOpts) context.Context {
	if opts.Format == formatJSON {
		return ctx
	}
	return context.WithValue(ctx, humanQuotaOutputKey{}, true)
}

func (app *App) addClaudeStatuslineUsage(ctx context.Context, views map[toolAccount]usageView, accounts []account.Account, now time.Time, cache, beforeLocal *usageCache, mode claudeUsageMode) {
	if mode == claudeUsageExcluded {
		return
	}
	reader := claudeadapter.Claude{}
	keepPast := mode == claudeUsageSeparate && os.Getenv(constants.QuotaPastWindowsEnv) == "1"
	showLineage := ctx.Value(humanQuotaOutputKey{}) == true || os.Getenv(constants.ClaudeStatuslineLineageEnv) == "1"
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		key := toolAccount{acc.Tool, acc.Name}
		previous := views[key]
		dir := app.Paths.AccountDir(acc.Tool, acc.Name)
		info, err := os.Lstat(reader.UsageRecordPath(dir))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Nlink != 1 || int(stat.Uid) != os.Geteuid() {
			continue
		}
		var providerAt time.Time
		cached, _ := cache.byAccount(key.tool, key.account)
		if previous.Source != constants.UsageSourceLocal && quotaRemoteCacheCurrent(cached, now) {
			providerAt = cached.ObservedAt
			if cached.ResponseAt.After(providerAt) && !cached.ResponseAt.After(now) {
				providerAt = cached.ResponseAt
			}
		}
		digest := app.claudeSnapshotIdentityDigest(ctx, acc)
		if digest == "" {
			continue
		}
		reading, ok := reader.LocalStatuslineUsage(dir, digest, acc.CapturedAt, now)
		if !ok || !os.SameFile(info, reading.LocalFile) || reading.ModTime.After(now) {
			continue
		}
		var omitted *statuslineFallback
		if showLineage && reading.Omitted != nil {
			provider, _ := beforeLocal.byAccount(key.tool, key.account)
			providerCoversWindow := provider.CapturedAt.Equal(acc.CapturedAt) && quotaRemoteCacheCurrent(provider, now) &&
				slices.ContainsFunc(provider.Windows, func(w usagelimit.Window) bool { return w.ID == reading.Omitted.ID })
			if !providerCoversWindow {
				omitted = &statuslineFallback{Window: reading.Omitted.Window, ObservedAt: reading.Omitted.RecordedAt, PriorCallback: true}
				if previous.Source != "" {
					previous = previous.withStatusline(usageView{Conflicts: previous.Conflicts, statuslineOmitted: omitted})
					views[key] = previous
				}
			}
		}
		conflicted := len(reading.Conflicts) != 0
		if previous.Delivery == constants.UsageDeliveryRemoteResponse && !conflicted {
			continue
		}
		localAt := reading.ModTime.UTC()
		if !reading.RecordedAt.IsZero() && reading.RecordedAt.Before(localAt) {
			localAt = reading.RecordedAt
		}
		if !conflicted && previous.Source == constants.UsageSourceLocal && !localAt.After(previous.ObservedAt) {
			continue
		}
		fresh := usagelimit.Fresh(reading.Windows, now)
		if !conflicted && len(fresh) == 0 && (!previous.empty() || !keepPast && omitted == nil) {
			continue
		}
		laterReset := false
		if !conflicted && !providerAt.IsZero() {
			if len(cached.Windows) == 1 && cached.CapturedAt.Equal(acc.CapturedAt) {
				providerWindow := cached.Windows[0]
				laterReset = slices.ContainsFunc(fresh, func(w usagelimit.Window) bool {
					at := reading.WindowRecordedAt[w.ID]
					return w.ID == providerWindow.ID && w.ResetsAt.After(providerWindow.ResetsAt) &&
						at.After(providerAt) && !at.After(reading.ModTime) && !at.Before(acc.CapturedAt)
				})
			}
			if !laterReset && (!localAt.After(providerAt) || localAt.Before(acc.CapturedAt) || !slices.ContainsFunc(fresh, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowFiveHour
			})) {
				if previous.Source == "" && omitted != nil {
					views[key] = cachedUsageView(cached, cached.Windows, now).withStatusline(usageView{statuslineOmitted: omitted})
				}
				continue
			}
		}
		if len(fresh) == 0 && omitted != nil && (!keepPast || len(reading.Windows) == 0) {
			localAt = omitted.ObservedAt
		}
		view := usageView{
			Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
			ObservedAt: localAt, Windows: fresh, statusline: true, Conflicts: reading.Conflicts, statuslineFileAt: reading.ModTime,
			statuslineLaterReset: laterReset, statuslineFallback: omitted, statuslineOmitted: omitted, statuslineWindowAt: reading.WindowRecordedAt,
		}
		if keepPast {
			view.displayWindows = reading.Windows
		}
		if previous.Delivery == constants.UsageDeliveryRemoteResponse {
			view = previous.withStatusline(view)
		}
		views[key] = view
	}
}

// The owned local window carries its own record time for display only.
type statuslineFallback struct {
	usagelimit.Window `json:"window"`
	ObservedAt        time.Time `json:"observed_at"`
	PriorCallback     bool      `json:"prior_callback,omitempty"`
}

func (u *usageJSON) withCurrentStatuslineFallback(now time.Time) *usageJSON {
	if u == nil || u.StatuslineFallback == nil || !u.StatuslineFallback.PriorCallback ||
		u.StatuslineFallback.ResetsAt.After(now) && !u.StatuslineFallback.ObservedAt.After(now) {
		return u
	}
	if len(u.Windows) == 0 && !slices.ContainsFunc(u.Conflicts, func(c usagelimit.WindowConflict) bool {
		return c.ResetsAt.After(now)
	}) {
		return nil
	}
	result := *u
	result.StatuslineFallback = nil
	return &result
}

func (provider usageView) withStatusline(local usageView) usageView {
	provider.Conflicts = local.Conflicts
	provider.statuslineFallback = local.fallbackFor(provider.Windows)
	provider.statuslineOmitted = local.statuslineOmitted
	return provider
}

func historicalClaudeReceipt(entry usageEntry, now time.Time) bool {
	return entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginRemote &&
		!entry.CapturedAt.IsZero() && !entry.ObservedAt.Before(entry.CapturedAt) && !entry.ResponseAt.Before(entry.ObservedAt) &&
		!entry.SnapshotAt.Before(entry.ResponseAt) && !entry.SnapshotAt.After(now) && usageOld(entry.ResponseAt, now)
}

func historicalClaudeView(entry usageEntry, windows []usagelimit.Window, local usageView, now time.Time) usageView {
	entry.ObservedAt = entry.ResponseAt
	view := cachedUsageView(entry, windows, now).withStatusline(local)
	view.previousVerified = true
	return view
}

func previousClaudeConflictReading(entry usageEntry, local usageView, now time.Time) (usageView, bool) {
	if !local.statusline || !local.empty() || len(local.Conflicts) == 0 || !historicalClaudeReceipt(entry, now) {
		return usageView{}, false
	}
	windows := slices.DeleteFunc(usagelimit.Fresh(entry.Windows, now), func(window usagelimit.Window) bool {
		return !window.ResetsAt.After(now) || !slices.ContainsFunc(local.Conflicts, func(conflict usagelimit.WindowConflict) bool {
			return window.ID == conflict.ID && conflict.ResetsAt.After(now) && window.ResetsAt.Sub(conflict.ResetsAt).Abs() <= time.Second
		})
	})
	if len(windows) == 0 {
		return usageView{}, false
	}
	view := historicalClaudeView(entry, windows, local, now)
	if view.statuslineFallback == nil && len(windows) == 1 && len(local.displayWindows) == 1 {
		past := local.displayWindows[0]
		at := local.statuslineWindowAt[past.ID]
		if past.ID != windows[0].ID && !past.ResetsAt.After(now) && !at.IsZero() && len(local.Conflicts) == 1 {
			view.statuslineFallback = &statuslineFallback{Window: past, ObservedAt: at}
		}
	}
	return view, true
}

func newerCachedClaudeReading(entry usageEntry, local usageView, now time.Time) (usageView, bool) {
	if !local.statusline || local.empty() || !historicalClaudeReceipt(entry, now) {
		return usageView{}, false
	}
	windows := slices.DeleteFunc(usagelimit.Fresh(entry.Windows, now), func(provider usagelimit.Window) bool {
		at := local.statuslineWindowAt[provider.ID]
		return at.IsZero() || !entry.ResponseAt.After(at) || !provider.ResetsAt.After(now) ||
			!slices.ContainsFunc(local.Windows, func(w usagelimit.Window) bool {
				return w.ID == provider.ID && w.Minutes == provider.Minutes && w.ResetsAt.After(now) &&
					w.ResetsAt.Sub(provider.ResetsAt).Abs() <= time.Second
			})
	})
	if len(windows) == 0 {
		return usageView{}, false
	}
	view := historicalClaudeView(entry, windows, local, now)
	localWindows := local.Windows
	if len(local.displayWindows) != 0 {
		localWindows = local.displayWindows
	}
	for _, sibling := range localWindows {
		if slices.ContainsFunc(windows, func(w usagelimit.Window) bool { return w.ID == sibling.ID }) {
			continue
		}
		at := local.statuslineWindowAt[sibling.ID]
		if at.IsZero() {
			return usageView{}, false
		}
		view.statuslineFallback = &statuslineFallback{Window: sibling, ObservedAt: at}
	}
	return view, true
}

func (local usageView) fallbackFor(provided []usagelimit.Window) *statuslineFallback {
	if local.statusline && len(local.Windows) == 1 && len(local.Conflicts) == 1 &&
		len(provided) == 1 && provided[0].ID == local.Conflicts[0].ID {
		return &statuslineFallback{Window: local.Windows[0], ObservedAt: local.ObservedAt}
	}
	fallback := local.statuslineOmitted
	if fallback == nil {
		fallback = local.statuslineFallback
	}
	if fallback == nil || slices.ContainsFunc(provided, func(w usagelimit.Window) bool { return w.ID == fallback.ID }) ||
		slices.ContainsFunc(local.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == fallback.ID }) {
		return nil
	}
	return fallback
}

func unresolvedStatuslineConflicts(conflicts []usagelimit.WindowConflict, provided []usagelimit.Window) []usagelimit.WindowConflict {
	return slices.DeleteFunc(slices.Clone(conflicts), func(conflict usagelimit.WindowConflict) bool {
		return slices.ContainsFunc(provided, func(w usagelimit.Window) bool { return w.ID == conflict.ID })
	})
}
