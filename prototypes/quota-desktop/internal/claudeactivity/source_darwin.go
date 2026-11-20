package claudeactivity

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

var projectComponent = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// FileSelection binds one transcript to an independently supplied launch directory.
// ConfigRoot is an absolute, clean configuration path with no symlink components.
// ProjectComponent is the exact name below projects/ and SessionID is a lowercase UUID.
type FileSelection struct {
	ConfigRoot       string
	ProjectComponent string
	SessionID        string
	LaunchCWD        string
}

// ReadSelectedFile projects one bounded, complete Darwin transcript from the
// supplied selection. Missing, unsafe or changed files leave history unavailable.
func ReadSelectedFile(selection FileSelection, observedAt time.Time) (activity.Batch, error) {
	return readSelectedFile(selection, observedAt, false)
}

// ReadSelectedFileWithRecent uses a bounded recent projection for an oversized
// transcript. The exact-file selection and stamp validation apply in both modes.
func ReadSelectedFileWithRecent(selection FileSelection, observedAt time.Time) (activity.Batch, error) {
	return readSelectedFile(selection, observedAt, true)
}

func readSelectedFile(selection FileSelection, observedAt time.Time, allowRecent bool) (activity.Batch, error) {
	unavailable, err := ProjectSelected("", selection.SessionID, selection.LaunchCWD, observedAt)
	if err != nil {
		return unavailable, err
	}
	if !filepath.IsAbs(selection.ConfigRoot) || filepath.Clean(selection.ConfigRoot) != selection.ConfigRoot ||
		!projectComponent.MatchString(selection.ProjectComponent) {
		return unavailable, errSelection
	}
	path := filepath.Join(selection.ConfigRoot, "projects", selection.ProjectComponent, selection.SessionID+".jsonl")
	file, before, ok := ownedfile.Open(path, false)
	if !ok {
		return unavailable, nil
	}
	defer file.Close()

	var batch activity.Batch
	if before.Size > MaxBytes {
		if !allowRecent {
			return unavailable, nil
		}
		batch, err = ProjectRecent(file, before.Size, selection.SessionID, selection.LaunchCWD, observedAt)
	} else {
		data, readErr := io.ReadAll(io.LimitReader(file, MaxBytes+1))
		if readErr != nil || int64(len(data)) != before.Size {
			return unavailable, nil
		}
		batch, err = ProjectSelected(string(data), selection.SessionID, selection.LaunchCWD, observedAt)
	}
	if err != nil || !transcriptUnchanged(file, path, before) {
		return unavailable, nil
	}
	return batch, nil
}

func stampTranscript(file *os.File) (ownedfile.Stamp, bool) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ownedfile.Stamp{}, false
	}
	return ownedfile.StampOf(info)
}

func transcriptUnchanged(file *os.File, path string, before ownedfile.Stamp) bool {
	reopened, byPath, ok := ownedfile.Open(path, false)
	if !ok {
		return false
	}
	defer reopened.Close()
	held, ok := stampTranscript(file)
	return ok && byPath == before && held == before
}
