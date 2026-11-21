package currentactivity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

type bundledIndex struct {
	home    string
	files   [4]ownedfile.Stamp
	bound   bool
	resolve func() (string, error)
	start   func(context.Context, Config, string, string) (indexProtocol, error)
}

type indexProtocol interface {
	sample() (indexSample, error)
	finish(bool) error
}

type indexAcquisition struct {
	reader indexProtocol
	index  *bundledIndex
	config Config
	helper verifiedIndexHelper
	first  indexSample
}

func newBundledIndex(home string) *bundledIndex {
	return &bundledIndex{home: home, resolve: bundledHelperPath, start: launchIndexHelper}
}

func cleanIndexPath(path string) bool {
	return len(path) <= indexMaxPath && utf8.ValidString(path) && filepath.IsAbs(path) &&
		filepath.Clean(path) == path && strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) < 0
}

func bundledHelperPath() (string, error) {
	executable, err := os.Executable()
	if err != nil || !cleanIndexPath(executable) {
		return "", errors.New("index helper unavailable")
	}
	// The executable can be launched through a system alias such as /tmp.
	// Resolve its bundle directory, then still open the helper without symlinks.
	macOS, err := filepath.EvalSymlinks(filepath.Dir(executable))
	if err != nil || !cleanIndexPath(macOS) {
		return "", errors.New("index helper unavailable")
	}
	contents := filepath.Dir(macOS)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app") {
		return "", errors.New("index helper unavailable")
	}
	return filepath.Join(contents, "Helpers", "codex-index-reader"), nil
}

func (i *bundledIndex) verifyFiles(store string) error {
	db := filepath.Join(store, "state_5.sqlite")
	paths := [4]string{store, db, db + "-wal", db + "-shm"}
	var stamps [4]ownedfile.Stamp
	for n, path := range paths {
		file, stamp, ok := ownedfile.Open(path, n == 0)
		if !ok {
			return errors.New("index file unavailable")
		}
		_ = file.Close()
		if n != 0 && stamp.Size == 0 || i.bound && !i.files[n].SameFile(stamp) {
			return errors.New("index identity changed")
		}
		stamps[n] = stamp
	}
	i.files, i.bound = stamps, true
	return nil
}

func (i *bundledIndex) open(ctx context.Context, config Config) (*indexAcquisition, error) {
	if ctx.Err() != nil || !cleanIndexPath(i.home) || i.home == "/" ||
		!cleanIndexPath(config.Store) || config.Store == "/" {
		return nil, errors.New("index context unavailable")
	}
	home, _, ok := ownedfile.Open(i.home, true)
	if !ok {
		return nil, errors.New("index home unavailable")
	}
	_ = home.Close()
	if err := i.verifyFiles(config.Store); err != nil {
		return nil, err
	}
	path, err := i.resolve()
	if err != nil {
		return nil, err
	}
	helper, err := verifyIndexHelper(ctx, path, bundledIndexHelperSHA256)
	if err != nil {
		return nil, err
	}
	reader, err := i.start(ctx, config, i.home, helper.path)
	if err != nil {
		return nil, err
	}
	return &indexAcquisition{index: i, reader: reader, config: config, helper: helper}, nil
}

func (a *indexAcquisition) verify() error {
	// These are pathname identity checks. SQLite independently opens its files.
	if err := a.index.verifyFiles(a.config.Store); err != nil {
		return err
	}
	return a.helper.verify()
}

func (a *indexAcquisition) sample(ctx context.Context) (indexSample, error) {
	if ctx.Err() != nil {
		return indexSample{}, ctx.Err()
	}
	if err := a.verify(); err != nil {
		return indexSample{}, err
	}
	sample, err := a.reader.sample()
	if err != nil {
		return indexSample{}, err
	}
	if err := a.verify(); err != nil {
		return indexSample{}, err
	}
	return sample, nil
}

func (s *Source) indexReason(ctx context.Context) string {
	if ctx.Err() != nil {
		return "cancelled"
	}
	if s.binding != nil {
		return "source_changed"
	}
	return "source_unavailable"
}

func (s *Source) readIndexed(ctx context.Context, now time.Time) ([]activity.Event, string, string) {
	hadBinding := s.binding != nil
	acquisition, err := s.index.open(ctx, s.config)
	if err != nil {
		if ctx.Err() != nil && !hadBinding {
			s.index.bound = false
		}
		return nil, "", s.indexReason(ctx)
	}
	events, location, reason := s.readRollout(ctx, now, acquisition)
	closeErr := acquisition.reader.finish(reason == "" && ctx.Err() == nil)
	if reason == "" && ctx.Err() == nil {
		if closeErr != nil || acquisition.verify() != nil {
			reason = "source_changed"
		} else {
			reason = s.verifyBinding(ctx)
		}
	}
	if ctx.Err() != nil {
		if !hadBinding {
			if s.file != nil {
				_ = s.file.Close()
				s.file, s.binding = nil, nil
			}
			s.index.bound = false
		}
		return nil, "", "cancelled"
	}
	if reason != "" {
		return nil, "", reason
	}
	return events, location, ""
}

func (s *Source) selectIndexedRollout(ctx context.Context, acquisition *indexAcquisition) string {
	first, err := acquisition.sample(ctx)
	if err != nil {
		return s.indexReason(ctx)
	}
	acquisition.first = first
	if s.binding != nil {
		if s.binding.path != first.path {
			return "source_changed"
		}
		return ""
	}
	return s.bindIndexedRollout(ctx, first.path)
}

func (s *Source) confirmIndexedRollout(ctx context.Context, acquisition *indexAcquisition) string {
	second, err := acquisition.sample(ctx)
	if err != nil {
		return s.indexReason(ctx)
	}
	if second != acquisition.first {
		return "source_changed"
	}
	return ""
}

func (s *Source) bindIndexedRollout(ctx context.Context, path string) string {
	sessions := filepath.Join(s.config.Store, "sessions")
	relative, err := filepath.Rel(sessions, path)
	if err != nil {
		return "unsafe_source"
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != len(dateParts)+1 || !strings.HasPrefix(parts[len(parts)-1], "rollout-") ||
		!strings.HasSuffix(parts[len(parts)-1], ".jsonl") {
		return "unsafe_source"
	}
	dirs := []string{s.config.Store, sessions}
	for n, re := range dateParts {
		if !re.MatchString(parts[n]) {
			return "unsafe_source"
		}
		dirs = append(dirs, filepath.Join(dirs[len(dirs)-1], parts[n]))
	}
	bindings := make([]directoryBinding, 0, len(dirs))
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return "cancelled"
		}
		file, stamp, reason := checkedOpen(dir, true)
		if reason != "" {
			return reason
		}
		_ = file.Close()
		bindings = append(bindings, directoryBinding{path: dir, stamp: stamp})
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	file, stamp, reason := checkedOpen(path, false)
	if reason != "" {
		return reason
	}
	s.file = file
	s.binding = &binding{path: path, file: stamp, directories: bindings, size: stamp.Size}
	return ""
}
