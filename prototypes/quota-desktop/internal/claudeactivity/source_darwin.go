package claudeactivity

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

var projectComponent = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// FileSelection binds one transcript to an independently supplied launch directory.
// ConfigRoot is an absolute, clean configuration path with no symlink components.
// ProjectComponent is the exact name below projects/ and SessionID is a lowercase UUID.
type FileSelection struct {
	ConfigRoot       string `json:"config_root"`
	ProjectComponent string `json:"project_component"`
	SessionID        string `json:"session_id"`
	LaunchCWD        string `json:"launch_cwd"`
}

// Valid checks lexical scope before any file is opened.
func (s FileSelection) Valid() bool {
	return s.ValidLaunch() && validTranscriptDirectory(s.ConfigRoot) &&
		len(s.ProjectComponent) <= 255 && projectComponent.MatchString(s.ProjectComponent)
}

// ValidLaunch checks the identity and directory required for a status-only row.
func (s FileSelection) ValidLaunch() bool {
	return IsSessionUUID(s.SessionID) && strings.ToLower(s.SessionID) == s.SessionID &&
		validTranscriptDirectory(s.LaunchCWD)
}

func (s FileSelection) TranscriptPath() string {
	return filepath.Join(s.ConfigRoot, "projects", s.ProjectComponent, s.SessionID+".jsonl")
}

// ReadSelectedFile projects one bounded, complete Darwin transcript from the
// supplied selection. Missing, unsafe or changed files leave history unavailable.
func ReadSelectedFile(selection FileSelection, observedAt time.Time) (activity.Batch, error) {
	return readSelectedFile(context.Background(), selection, observedAt, false, nil, nil)
}

// ReadSelectedFileWithRecent uses a bounded recent projection for an oversized
// transcript. The exact-file selection and stamp validation apply in both modes.
func ReadSelectedFileWithRecent(ctx context.Context, selection FileSelection, observedAt time.Time) (activity.Batch, error) {
	return readSelectedFile(ctx, selection, observedAt, true, nil, nil)
}

func readSelectedFile(ctx context.Context, selection FileSelection, observedAt time.Time, allowRecent bool,
	children **DirectChildSelection, proof *parentProofRequest,
) (activity.Batch, error) {
	unavailable, err := ProjectSelected("", selection.SessionID, selection.LaunchCWD, observedAt)
	if err != nil {
		return unavailable, err
	}
	if !selection.Valid() {
		return unavailable, errSelection
	}
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	path := selection.TranscriptPath()
	file, before, ok := ownedfile.Open(path, false)
	if !ok {
		return unavailable, nil
	}
	defer file.Close()

	var batch activity.Batch
	var inspected inspectedTranscript
	proofSizeExceeded := proof != nil && before.Size > proof.limits.bytes
	if before.Size > MaxBytes {
		if !allowRecent {
			return unavailable, nil
		}
		if proof != nil && children != nil && !proofSizeExceeded {
			request := *proof
			if publish := request.publishRecent; publish != nil {
				request.publishRecent = func(recent activity.Batch) bool {
					if ctx.Err() != nil ||
						checkTranscriptStamp(file, path, before, ownedfile.Open) != transcriptMatch || ctx.Err() != nil {
						return false
					}
					return publish(recent)
				}
			}
			inspected, err = inspectLongParent(ctx, file, before.Size, selection, unavailable, request)
			batch = inspected.batch
		} else {
			batch, err = projectRecent(ctx, file, before.Size, selection.SessionID, selection.LaunchCWD, observedAt)
		}
	} else {
		data := make([]byte, before.Size)
		readErr := readTranscriptRange(ctx, file, data, 0)
		if err := ctx.Err(); err != nil {
			return unavailable, err
		}
		if readErr != nil {
			return unavailable, nil
		}
		inspected, err = projectSelected(ctx, string(data), transcriptSelection{
			sessionID: selection.SessionID, cwd: selection.LaunchCWD, collectChildClaims: children != nil,
		}, observedAt)
		batch = inspected.batch
	}
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	if err != nil {
		return unavailable, nil
	}
	stamp := checkTranscriptStamp(file, path, before, ownedfile.Open)
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	if stamp != transcriptMatch {
		return unavailable, nil
	}
	if children != nil && (proof == nil || proof.ctx.Err() == nil) {
		if proofSizeExceeded {
			proof.sizeLimited = len(batch.Events) > 0
		} else {
			*children = directChildren(selection, path, before, inspected)
		}
	}
	if err := ctx.Err(); err != nil {
		if children != nil {
			*children = nil
		}
		return unavailable, err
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

type transcriptStampState uint8

type transcriptOpener func(string, bool) (*os.File, ownedfile.Stamp, bool)

const (
	transcriptUnverified transcriptStampState = iota
	transcriptMatch
	transcriptChanged
)

func checkTranscriptStamp(file *os.File, path string, before ownedfile.Stamp, open transcriptOpener) transcriptStampState {
	reopened, byPath, ok := open(path, false)
	if !ok {
		return transcriptUnverified
	}
	defer reopened.Close()
	held, ok := stampTranscript(file)
	if !ok {
		return transcriptUnverified
	}
	if byPath != before || held != before {
		return transcriptChanged
	}
	return transcriptMatch
}
