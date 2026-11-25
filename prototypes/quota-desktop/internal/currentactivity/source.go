// Package currentactivity reads one explicitly selected Codex saved session.
package currentactivity

import (
	"context"
	"os"
	"regexp"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

const (
	maxEntries     = 20000
	maxDirectories = 2000
	maxHeader      = 1 << 20
	maxTail        = 2 << 20
	maxRecord      = 64 << 10
)

// The bundle build may set this to the final signed helper SHA-256.
var bundledIndexHelperSHA256 string

var safeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

type (
	Config struct{ SessionID, Store string }
	Result struct {
		Batch            activity.Batch
		Reason           string
		WorkingDirectory string            `json:"-"`
		TopicInput       topic.Input       `json:"-"`
		LunaOperations   []topic.Operation `json:"-"`
	}
)

type sourceFile interface {
	ReadAt([]byte, int64) (int, error)
	Stat() (os.FileInfo, error)
	Close() error
}

// Source has one serial owner. The owner drains Read before calling Close.
// Bounds limit work and bytes, but cannot bound a blocked local filesystem call.
type Source struct {
	config            Config
	index             *bundledIndex
	file              sourceFile
	binding           *binding
	stopped           string
	topicEnabled      bool
	lunaEnabled       bool
	topicProject      string
	closed            bool
	retryInitialIndex bool
}

func New(config Config) *Source { return &Source{config: config} }

// EnableTopicProjection is used only by explicitly opened current-caller views.
func (s *Source) EnableTopicProjection(projectRoot string) {
	s.topicEnabled, s.topicProject = true, projectRoot
}

func (s *Source) EnableLunaProjection() { s.lunaEnabled = true }

// BundledIndexEnabled reports whether the bundle build selected the index.
// Invalid nonempty digests select the mode but cannot authorize a helper.
func BundledIndexEnabled() bool { return bundledIndexHelperSHA256 != "" }

// NewBundledIndex selects the bundled metadata index as the only rollout
// selector. The caller supplies its home for the helper's read restrictions.
func NewBundledIndex(config Config, home string) *Source {
	return &Source{config: config, index: newBundledIndex(home)}
}

func (s *Source) Read(ctx context.Context) Result {
	now := time.Now()
	id := s.config.SessionID
	if !safeID.MatchString(id) {
		id = "unavailable"
	}
	batch := activity.Batch{Session: activity.Session{Ref: activity.SessionRef{Source: "codex_saved", Kind: "thread_id", ID: id}, Tool: "codex", Name: "current session"}, Availability: activity.Unavailable, ObservedAt: now, Events: []activity.Event{}}
	if s.closed {
		return Result{Batch: batch, Reason: "closed"}
	}
	if s.stopped != "" {
		return Result{Batch: batch, Reason: s.stopped}
	}
	if !safeID.MatchString(s.config.SessionID) || s.config.Store == "" {
		return Result{Batch: batch, Reason: "context_unavailable"}
	}
	if ctx == nil {
		return Result{Batch: batch, Reason: "context_unavailable"}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var descriptors *topicRecords
	if s.topicEnabled || s.lunaEnabled {
		descriptors = &topicRecords{skipLocal: !s.topicEnabled, lunaEnabled: s.lunaEnabled}
	}
	events, workingDirectory, reason := s.read(ctx, now, descriptors)
	if reason != "" {
		if reason != "cancelled" {
			s.stop(reason)
		}
		return Result{Batch: batch, Reason: reason}
	}
	batch.Availability, batch.Events = activity.Partial, events
	return Result{
		Batch: batch, Reason: "incomplete_coverage", WorkingDirectory: workingDirectory,
		TopicInput: descriptors.input(), LunaOperations: descriptors.lunaOperations(),
	}
}

func (s *Source) stop(reason string) {
	s.stopped = reason
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	s.binding = nil
	s.index = nil
}

func (s *Source) Close() {
	s.stop("closed")
	s.config = Config{}
	s.topicEnabled, s.topicProject = false, ""
	s.lunaEnabled = false
	s.closed = true
}
