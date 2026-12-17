package cmd

import (
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// sharedSource is the state of the real-home source of one shared-config item.
type sharedSource int

const (
	sharedSourceAvailable sharedSource = iota
	sharedSourceMissing
	// sharedSourcePrivate resolves to a file that must stay private to an
	// account (privateClaudeSharedTarget), so it is never linked.
	sharedSourcePrivate
)

// sharedDest is the state of the item's entry in an account's shared-config home.
type sharedDest int

const (
	sharedDestMissing sharedDest = iota
	sharedDestLink
	// sharedDestLocal is a regular entry: a local override of the shared item.
	sharedDestLocal
	// sharedDestPlaceholder is a directory that kae made and nothing uses yet. It
	// decides nothing, so the item counts as missing.
	sharedDestPlaceholder
)

// sharedTarget is what the tool reads for the item once the launch has
// prepared the account's shared-config home.
type sharedTarget int

const (
	// sharedTargetShared: the launch keeps or creates the link to the source.
	sharedTargetShared sharedTarget = iota
	// sharedTargetAccount: the account's local copy stays in place.
	sharedTargetAccount
	// sharedTargetNone: no copy and no link remain, as the launch removes a
	// link to a denied or unavailable source. For the history item a missing
	// source is created empty before the launch links it, so the preview reads
	// None there as an empty history.
	sharedTargetNone
)

// sharedItemReadTarget is the shared-config launch's rule for one item
// (docs/SECURITY.md § Resume record lookup states it for the history): a local
// copy always stays; otherwise a denied item or an unavailable source leaves
// nothing, and an available source is linked. The Claude launch and the resume
// preview decide by it in full; the Codex launch decides the local-copy and
// denied cases by it before it checks the source.
func sharedItemReadTarget(denied bool, source sharedSource, dest sharedDest) sharedTarget {
	switch {
	case dest == sharedDestLocal:
		return sharedTargetAccount
	case denied || source != sharedSourceAvailable:
		return sharedTargetNone
	default:
		return sharedTargetShared
	}
}

// claudeSharedSourceState resolves a Claude shared item's source. A missing
// source is not an error; a source that resolves into an account's private
// files is private.
func claudeSharedSourceState(source, dataRoot string) (sharedSource, error) {
	resolved, err := filepath.EvalSymlinks(source)
	if os.IsNotExist(err) {
		return sharedSourceMissing, nil
	}
	if err != nil {
		return sharedSourceAvailable, err
	}
	if privateClaudeSharedTarget(resolved, dataRoot) {
		return sharedSourcePrivate, nil
	}
	return sharedSourceAvailable, nil
}

// sharedDestState classifies the Lstat result of an entry of a shared-config
// home. A missing entry is not an error.
func sharedDestState(info os.FileInfo, err error) (sharedDest, error) {
	switch {
	case adapter.MissingPath(err):
		return sharedDestMissing, nil
	case err != nil:
		return sharedDestMissing, err
	case info.Mode()&os.ModeSymlink != 0:
		return sharedDestLink, nil
	default:
		return sharedDestLocal, nil
	}
}
