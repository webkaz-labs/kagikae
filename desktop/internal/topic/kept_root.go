package topic

import (
	"os"
	"sync"
)

// rootsInUse holds the directories this app process still uses, which a sweep
// must keep however old their modification time is.
var rootsInUse sync.Map

// newRoot creates a trial's private directory in parent after removing this
// user's directories with the same prefix that earlier runs left behind when the
// app quit while their process ran. Release it with removeWhenSettled.
func newRoot(parent, prefix string) (string, error) {
	if parent == "" {
		parent = os.TempDir()
	}
	sweepStaleRoots(parent, prefix)
	root, err := os.MkdirTemp(parent, prefix)
	if err == nil {
		rootsInUse.Store(root, struct{}{})
	}
	return root, err
}

// removeRoot removes a directory made by newRoot and stops protecting it.
func removeRoot(root string) {
	_ = os.RemoveAll(root)
	rootsInUse.Delete(root)
}
