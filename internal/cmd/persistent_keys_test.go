package cmd

import (
	"reflect"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/golden"
	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

const persistentKeysFile = "testdata/persistent-keys.golden"

// TestPersistentKeySets pins every key kae writes to a persistent file this
// package owns, so a renamed, removed or retyped key shows in review as a golden
// change (docs/DATA-MODEL.md). These files have no JSON Schema; reports do.
func TestPersistentKeySets(t *testing.T) {
	golden.Check(t, persistentKeysFile, jsonkeys.UpdateEnv, jsonkeys.Golden([]jsonkeys.File{
		{Name: "state.json", Type: reflect.TypeFor[state.State](), Tag: "json"},
		{Name: "usage-cache.json", Type: reflect.TypeFor[usageCache](), Tag: "json"},
		{Name: "managed-codex-usage.json", Type: reflect.TypeFor[managedCodexUsageFile](), Tag: "json"},
		{Name: "quota history", Type: reflect.TypeFor[quotaHistory](), Tag: "json"},
		{Name: "relogin-watch-retry.json and relogin-watch-browser.json", Type: reflect.TypeFor[codexWatchRetries](), Tag: "json"},
		{Name: "relogin-automatic-claude.json and relogin-automatic-codex.json", Type: reflect.TypeFor[automaticCheckRecord](), Tag: "json"},
		{Name: "claude-keychain-access-<session>.json", Type: reflect.TypeFor[claudeKeychainAccess](), Tag: "json"},
		{Name: "app.json", Type: reflect.TypeFor[codexAppRecord](), Tag: "json"},
		{Name: "unindexed.json", Type: reflect.TypeFor[codexUnindexed](), Tag: "json"},
		{Name: "installation receipt", Type: reflect.TypeFor[installation.Receipt](), Tag: "json"},
		{Name: "backup metadata", Type: reflect.TypeFor[backup.Meta](), Tag: "json"},
		{Name: "preservation record", Type: reflect.TypeFor[preservation.Record](), Tag: "json"},
		{Name: "config.toml", Type: reflect.TypeFor[config.Config](), Tag: "toml"},
		{Name: "account.toml", Type: reflect.TypeFor[account.Account](), Tag: "toml"},
		{Name: "env profile", Type: reflect.TypeFor[envprofile.Profile](), Tag: "toml"},
	}))
}
