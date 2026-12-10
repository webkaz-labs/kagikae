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
	// link to a denied or unavailable source.
	sharedTargetNone
)

// sharedItemReadTarget is the shared-config launch's rule for one item
// (docs/ADAPTERS.md): a local copy always stays; otherwise a denied item or an
// unavailable source leaves nothing, and an available source is linked. The
// Claude and Codex launches and the resume preview all decide by it.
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

// sharedDestState classifies an existing entry info; exists is false when the
// entry is missing.
func sharedDestState(info os.FileInfo, exists bool) sharedDest {
	switch {
	case !exists:
		return sharedDestMissing
	case info.Mode()&os.ModeSymlink != 0:
		return sharedDestLink
	default:
		return sharedDestLocal
	}
}

// lstatSharedDest reads the state of path, an entry of a shared-config home.
func lstatSharedDest(path string) (sharedDest, error) {
	info, err := os.Lstat(path)
	if adapter.MissingPath(err) {
		return sharedDestMissing, nil
	}
	if err != nil {
		return sharedDestMissing, err
	}
	return sharedDestState(info, true), nil
}
