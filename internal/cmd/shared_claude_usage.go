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

func (app *App) addClaudeStatuslineUsage(ctx context.Context, views map[toolAccount]usageView, accounts []account.Account, now time.Time, cache *usageCache, mode claudeUsageMode) {
	if mode == claudeUsageExcluded {
		return
	}
	reader := claudeadapter.Claude{}
	keepPast := mode == claudeUsageSeparate && os.Getenv(constants.QuotaPastWindowsEnv) == "1"
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		key := toolAccount{acc.Tool, acc.Name}
		previous := views[key]
		if previous.Delivery == constants.UsageDeliveryRemoteResponse {
			continue
		}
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
			if !info.ModTime().After(providerAt) || info.ModTime().Before(acc.CapturedAt) {
				continue
			}
		}
		digest := app.claudeSnapshotIdentityDigest(ctx, acc)
		if digest == "" {
			continue
		}
		reading, ok := reader.LocalStatuslineUsage(dir, digest)
		if !ok || !os.SameFile(info, reading.LocalFile) || reading.ModTime.After(now) {
			continue
		}
		if previous.Source == constants.UsageSourceLocal && !reading.ModTime.After(previous.ObservedAt) {
			continue
		}
		fresh := usagelimit.Fresh(reading.Windows, now)
		if len(fresh) == 0 && (!keepPast || !previous.empty()) {
			continue
		}
		if !providerAt.IsZero() {
			if !reading.ModTime.After(providerAt) || reading.ModTime.Before(acc.CapturedAt) || !slices.ContainsFunc(fresh, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowFiveHour
			}) {
				continue
			}
		}
		view := usageView{
			Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
			ObservedAt: reading.ModTime.UTC(), Windows: fresh, statusline: true,
		}
		if keepPast {
			view.displayWindows = reading.Windows
		}
		views[key] = view
	}
}
