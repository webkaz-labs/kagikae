package cmd

import (
	"os"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/adapter"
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
		if newerClaudeUsage(claim.reading, display.newest[key]) {
			display.newest[key] = claim.reading
			if saved != nil {
				saved.newest[key] = claim.reading
			}
		}
	}
}

func newerClaudeUsage(reading, previous usagelimit.Reading) bool {
	return previous.Path == "" || reading.ModTime.After(previous.ModTime) ||
		reading.ModTime.Equal(previous.ModTime) && reading.Path < previous.Path
}
