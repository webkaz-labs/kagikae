//go:build darwin

package currentactivity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

// O_NOFOLLOW_ANY is defined by the macOS SDK's sys/fcntl.h. Unlike
// O_NOFOLLOW it rejects symlinks in every path component; no fallback is used.
const nofollowAny = 0x20000000

type stamp struct {
	dev               int32
	ino               uint64
	size              int64
	modified, changed syscall.Timespec
}
type directoryBinding struct {
	path  string
	stamp stamp
}
type binding struct {
	path        string
	file        stamp
	directories []directoryBinding
	header      [32]byte
	headerEnd   int64
	size        int64
}

func fileStamp(info os.FileInfo) (stamp, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return stamp{}, false
	}
	return stamp{stat.Dev, stat.Ino, stat.Size, stat.Mtimespec, stat.Ctimespec}, true
}

// Same-inode growth can happen while the bounded observation is collected.
// It does not prove that the bytes preceding the append were immutable.
func compatibleSample(before, after stamp) bool {
	return before.dev == after.dev && before.ino == after.ino &&
		(after.size > before.size || after == before)
}

func checkedOpen(path string, directory bool) (*os.File, stamp, string) {
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_CLOEXEC | nofollowAny
	if directory {
		flags |= syscall.O_DIRECTORY
	}
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return nil, stamp{}, "unsafe_source"
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, stamp{}, "unsafe_source"
	}
	st, valid := fileStamp(info)
	if !valid || directory && !info.IsDir() || !directory && !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, stamp{}, "unsafe_source"
	}
	return file, st, ""
}

var dateParts = []*regexp.Regexp{regexp.MustCompile(`^[0-9]{4}$`), regexp.MustCompile(`^(0[1-9]|1[0-2])$`), regexp.MustCompile(`^(0[1-9]|[12][0-9]|3[01])$`)}

func (s *Source) selectSource(ctx context.Context) string {
	if !filepath.IsAbs(s.config.Store) {
		return "context_unavailable"
	}
	// Canonicalize only the explicitly declared root. No alternate root exists.
	root, err := filepath.EvalSymlinks(s.config.Store)
	if err != nil {
		return "unsafe_source"
	}
	store, storeStamp, reason := checkedOpen(root, true)
	if reason != "" {
		return reason
	}
	_ = store.Close()
	entries, directories := 0, 0
	var matches []string
	bindings := []directoryBinding{{root, storeStamp}}
	var visit func(string, int) string
	visit = func(path string, depth int) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		directories++
		if directories > maxDirectories {
			return "metadata_limit"
		}
		dir, before, reason := checkedOpen(path, true)
		if reason != "" {
			return reason
		}
		defer dir.Close()
		for {
			if ctx.Err() != nil {
				return "cancelled"
			}
			remaining := maxEntries - entries
			if remaining <= 0 {
				return "metadata_limit"
			}
			items, err := dir.ReadDir(min(128, remaining))
			if err != nil && err != io.EOF {
				return "unsafe_source"
			}
			for _, item := range items {
				if ctx.Err() != nil {
					return "cancelled"
				}
				entries++
				info, err := item.Info()
				if err != nil {
					return "source_changed"
				}
				if info.Mode()&os.ModeSymlink != 0 {
					return "unsafe_source"
				}
				child := filepath.Join(path, item.Name())
				if info.IsDir() {
					if depth >= len(dateParts) || !dateParts[depth].MatchString(item.Name()) {
						return "unsupported_store_layout"
					}
					if reason := visit(child, depth+1); reason != "" {
						return reason
					}
				} else if strings.HasPrefix(item.Name(), "rollout-") && strings.HasSuffix(item.Name(), "-"+s.config.SessionID+".jsonl") {
					if depth != 3 || !info.Mode().IsRegular() {
						return "unsafe_source"
					}
					if _, valid := fileStamp(info); !valid {
						return "unsafe_source"
					}
					matches = append(matches, child)
					if len(matches) > 1 {
						return "ambiguous_session"
					}
				}
			}
			if err == io.EOF {
				break
			}
		}
		info, err := dir.Stat()
		if err != nil {
			return "source_changed"
		}
		after, ok := fileStamp(info)
		if !ok || before != after {
			return "source_changed"
		}
		bindings = append(bindings, directoryBinding{path, before})
		return ""
	}
	if reason := visit(filepath.Join(root, "sessions"), 0); reason != "" {
		return reason
	}
	if len(matches) != 1 {
		return "session_not_found"
	}
	file, st, reason := checkedOpen(matches[0], false)
	if reason != "" {
		return reason
	}
	// Validate the entire initial lookup before discarding historical directories.
	// Refresh retains only the declared store and selected file's ancestors.
	ancestors := map[string]bool{}
	for path := filepath.Dir(matches[0]); ; path = filepath.Dir(path) {
		ancestors[path] = true
		if path == root {
			break
		}
		if path == filepath.Dir(path) {
			_ = file.Close()
			return "source_changed"
		}
	}
	var selectedBindings []directoryBinding
	for _, dir := range bindings {
		if ctx.Err() != nil {
			_ = file.Close()
			return "cancelled"
		}
		check, current, reason := checkedOpen(dir.path, true)
		if reason != "" {
			_ = file.Close()
			return reason
		}
		_ = check.Close()
		if current != dir.stamp {
			_ = file.Close()
			return "source_changed"
		}
		if ancestors[dir.path] {
			selectedBindings = append(selectedBindings, dir)
		}
	}
	s.file = file
	s.binding = &binding{path: matches[0], file: st, directories: selectedBindings, size: st.size}
	return ""
}

func (s *Source) verifyBinding(ctx context.Context) string {
	for _, dir := range s.binding.directories {
		if ctx.Err() != nil {
			return "cancelled"
		}
		file, st, reason := checkedOpen(dir.path, true)
		if reason != "" {
			return reason
		}
		_ = file.Close()
		if st.dev != dir.stamp.dev || st.ino != dir.stamp.ino {
			return "source_changed"
		}
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	file, st, reason := checkedOpen(s.binding.path, false)
	if reason != "" {
		return reason
	}
	_ = file.Close()
	if !compatibleSample(s.binding.file, st) || st.size < s.binding.size {
		return "source_changed"
	}
	info, err := s.file.Stat()
	if err != nil {
		return "source_changed"
	}
	held, ok := fileStamp(info)
	if !ok || !compatibleSample(st, held) {
		return "source_changed"
	}
	return ""
}

func (s *Source) readHeader(ctx context.Context) ([32]byte, int64, string, string) {
	if ctx.Err() != nil {
		return [32]byte{}, 0, "", "cancelled"
	}
	data := make([]byte, 4<<10)
	n, err := s.file.ReadAt(data, 0)
	if err != nil && err != io.EOF {
		return [32]byte{}, 0, "", "source_unavailable"
	}
	end := bytes.IndexByte(data[:n], '\n')
	if end < 0 && n == len(data) && err == nil {
		if ctx.Err() != nil {
			return [32]byte{}, 0, "", "cancelled"
		}
		// Reread the full bounded header rather than joining separate samples.
		data = make([]byte, maxHeader+1)
		n, err = s.file.ReadAt(data, 0)
		if err != nil && err != io.EOF {
			return [32]byte{}, 0, "", "source_unavailable"
		}
		end = bytes.IndexByte(data[:n], '\n')
	}
	if end < 0 || end > maxHeader {
		return [32]byte{}, 0, "", "metadata_header_incomplete"
	}
	if ctx.Err() != nil {
		return [32]byte{}, 0, "", "cancelled"
	}
	meta, err := strictObject(data[:end])
	if err != nil || meta["type"] != "session_meta" {
		return [32]byte{}, 0, "", "metadata_header_invalid"
	}
	payload, ok := meta["payload"].(map[string]any)
	if !ok || payload["id"] != s.config.SessionID {
		return [32]byte{}, 0, "", "session_identity_mismatch"
	}
	workingDirectory, _ := payload["cwd"].(string)
	if len(workingDirectory) > 4096 || !utf8.ValidString(workingDirectory) || !filepath.IsAbs(workingDirectory) || filepath.Clean(workingDirectory) != workingDirectory || strings.IndexFunc(workingDirectory, unicode.IsControl) >= 0 {
		workingDirectory = ""
	}
	return sha256.Sum256(data[:end+1]), int64(end + 1), workingDirectory, ""
}

func (s *Source) read(ctx context.Context, now time.Time) ([]activity.Event, string, string) {
	if s.binding == nil {
		if reason := s.selectSource(ctx); reason != "" {
			return nil, "", reason
		}
	}
	if reason := s.verifyBinding(ctx); reason != "" {
		return nil, "", reason
	}
	info, err := s.file.Stat()
	if err != nil {
		return nil, "", "source_changed"
	}
	before, ok := fileStamp(info)
	if !ok {
		return nil, "", "unsafe_source"
	}
	header, headerEnd, workingDirectory, reason := s.readHeader(ctx)
	if reason != "" {
		return nil, "", reason
	}
	if s.binding.headerEnd != 0 && (header != s.binding.header || headerEnd != s.binding.headerEnd) {
		return nil, "", "source_changed"
	}
	start := headerEnd
	if before.size-maxTail > start {
		start = before.size - maxTail
	}
	length := before.size - start
	if length < 0 || length > maxTail {
		return nil, "", "source_changed"
	}
	if ctx.Err() != nil {
		return nil, "", "cancelled"
	}
	data := make([]byte, int(length))
	n, err := s.file.ReadAt(data, start)
	if err != nil && err != io.EOF || n != len(data) {
		return nil, "", "source_changed"
	}
	if start > headerEnd {
		previous := []byte{0}
		if n, err := s.file.ReadAt(previous, start-1); err != nil || n != 1 {
			return nil, "", "source_changed"
		}
		if previous[0] != '\n' {
			boundary := bytes.IndexByte(data, '\n')
			if boundary < 0 {
				start += int64(len(data))
				data = nil
			} else {
				start += int64(boundary + 1)
				data = data[boundary+1:]
			}
		}
	}
	events, reason := projectRecords(ctx, data, start, now)
	if reason != "" {
		return nil, "", reason
	}
	checkHeader, checkEnd, _, reason := s.readHeader(ctx)
	if reason != "" {
		return nil, "", reason
	}
	if checkHeader != header || checkEnd != headerEnd {
		return nil, "", "source_changed"
	}
	info, err = s.file.Stat()
	if err != nil {
		return nil, "", "source_changed"
	}
	after, ok := fileStamp(info)
	if !ok || !compatibleSample(before, after) {
		return nil, "", "source_changed"
	}
	if reason := s.verifyBinding(ctx); reason != "" {
		return nil, "", reason
	}
	info, err = s.file.Stat()
	if err != nil {
		return nil, "", "source_changed"
	}
	final, ok := fileStamp(info)
	if !ok || !compatibleSample(after, final) {
		return nil, "", "source_changed"
	}
	s.binding.header, s.binding.headerEnd, s.binding.size = header, headerEnd, final.size
	s.binding.file = final
	return events, workingDirectory, ""
}
