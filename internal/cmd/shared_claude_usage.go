package cmd

import (
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func projectSeparateClaudeUsage(reader adapter.LocalUsage, homes []usageHome, display, saved *localUsageProjection) {
	type fileID struct{ device, inode uint64 }
	type claim struct {
		account string
		reading usagelimit.Reading
	}
	claims := make(map[fileID]claim, len(homes))
	for _, home := range homes {
		reading, ok := reader.LocalUsage(home.path)
		if !ok || reading.LocalFile == nil {
			continue
		}
		stat, ok := reading.LocalFile.Sys().(*syscall.Stat_t)
		if !ok || stat.Ino == 0 {
			continue
		}
		id := fileID{uint64(stat.Dev), stat.Ino}
		previous, found := claims[id]
		if !found && home.pathOwned {
			previous.account = home.account
		}
		if !home.pathOwned || previous.account != home.account {
			previous.account = ""
		}
		if newerClaudeUsage(reading, previous.reading) {
			previous.reading = reading
		}
		claims[id] = previous
	}
	for _, claim := range claims {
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
