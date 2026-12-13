package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type StatuslineDestination struct {
	Dir, Owner string
	Generation time.Time
	Current    func() bool
}

// Only the most recent two distinct callback values for each reset are retained.
type statuslinePeriod struct {
	Reset           int64     `json:"reset"`
	Last            *float64  `json:"last"`
	Previous        *float64  `json:"previous,omitempty"`
	ReceivedAt      time.Time `json:"receivedAt"`
	Conflict        bool      `json:"conflict,omitempty"`
	DisputedThrough int64     `json:"disputedThrough,omitempty"`
}

func (p *statuslinePeriod) update(next *usageExactWindow, now time.Time) *statuslinePeriod {
	if p != nil && p.Conflict && p.Reset > now.Unix() && (next == nil || int64(next.ResetsAt) <= p.Reset) {
		return p
	}
	if next == nil {
		if p != nil && p.Conflict {
			return nil
		}
		return p
	}
	if next.ResetsAt == 0 {
		return nil
	}
	reset := int64(next.ResetsAt)
	// A callback for an earlier reset that is still open cannot restore that
	// period once the record has moved past it (PRODUCT.md § Early provider
	// resets); a difference within the one-second reset tolerance can.
	if p.rewindsOpenReset(reset, now.Unix()) {
		p.Conflict = true
		return p
	}
	if p == nil || p.Reset != reset {
		last := next.UsedPercent
		period := &statuslinePeriod{Reset: reset, Last: &last, ReceivedAt: now.UTC()}
		if p != nil {
			period.DisputedThrough = p.DisputedThrough
			if p.Conflict && reset > p.Reset {
				period.DisputedThrough = max(period.DisputedThrough, p.Reset)
			}
		}
		return period
	}
	if p.Conflict || p.Last != nil && *p.Last == next.UsedPercent {
		return p
	}
	if p.Last != nil && p.Previous != nil && *p.Previous == next.UsedPercent {
		p.Conflict = true
		return p
	}
	last := next.UsedPercent
	p.Previous, p.Last, p.ReceivedAt = p.Last, &last, now.UTC()
	return p
}

// rewindsOpenReset reports whether reset is a still-open reset more than the
// one-second tolerance before the period's own.
func (p *statuslinePeriod) rewindsOpenReset(reset, now int64) bool {
	return p != nil && reset > now && reset < p.Reset-1
}

func (p *statuslinePeriod) observe(next *usageExactWindow, now time.Time, published usagelimit.Window) (*statuslinePeriod, *usageExactWindow) {
	if next != nil {
		reset, current := int64(next.ResetsAt), now.Unix()
		if reset > 0 && reset <= current {
			if published.ResetsAt.After(now) {
				storedReset := published.ResetsAt.Unix()
				if published.ResetsAt.Nanosecond() != 0 {
					storedReset = published.ResetsAt.UnixMilli()
				}
				return p, &usageExactWindow{UsedPercent: published.UsedPercent, ResetsAt: float64(storedReset)}
			}
			if p != nil && p.Reset > current {
				return p, nil
			}
		}
		// A rewind to an earlier, still-open reset is a conflict even within
		// a disputed span (PRODUCT.md § Early provider resets).
		if p.rewindsOpenReset(reset, current) {
			return p.update(next, now), next
		}
		if p != nil && p.DisputedThrough != 0 && reset <= p.DisputedThrough {
			if p.Last == nil {
				return p, nil
			}
			return p, &usageExactWindow{UsedPercent: *p.Last, ResetsAt: float64(p.Reset)}
		}
	}
	return p.update(next, now), next
}

type statuslineLineage struct {
	Generation time.Time         `json:"generation,omitzero"`
	FiveHour   *statuslinePeriod `json:"fiveHour,omitempty"`
	SevenDay   *statuslinePeriod `json:"sevenDay,omitempty"`
}

// StatuslineInput is one statusline callback's input, parsed once for the
// usage reading and the session record.
type StatuslineInput struct {
	snapshot usageExactSnapshot
	windows  []usagelimit.Window
	usage    bool
	// SessionID is the input's session_id when it is a valid one, else "".
	SessionID string
	// Session is the reset times of the input's valid rate windows.
	Session SessionValue
}

// Windows is the input's valid rate windows.
func (in StatuslineInput) Windows() []usagelimit.Window { return slices.Clone(in.windows) }

// ParseStatuslineInput reads the rate windows and the session_id of Claude's
// statusline input; everything else in it is ignored.
func ParseStatuslineInput(data []byte) StatuslineInput {
	var doc statuslineInput
	var in StatuslineInput
	// encoding/json matches these top-level names case-insensitively; the
	// rate_limits members match exactly (decodeRateLimitsMember).
	if json.Unmarshal(data, &doc) != nil {
		return in
	}
	in.snapshot, in.windows, in.usage = usageFromRateLimits(doc.RateLimits)
	var id string
	if json.Unmarshal(doc.SessionID, &id) == nil && statuslineSessionID.MatchString(id) {
		in.SessionID = id
	}
	if w := in.snapshot.FiveHour; w != nil {
		in.Session.FiveHourResetsAt = int64(w.ResetsAt)
	}
	if w := in.snapshot.SevenDay; w != nil {
		in.Session.SevenDayResetsAt = int64(w.ResetsAt)
	}
	return in
}

// CaptureUsage records the input's rate windows for the destination and
// returns the reading the statusline shows.
func (in StatuslineInput) CaptureUsage(now time.Time, destination func() StatuslineDestination) (usagelimit.Reading, error) {
	snapshot, windows, ok := in.snapshot, in.windows, in.usage
	result := usagelimit.Reading{Windows: windows}
	if !ok {
		return result, nil
	}
	dest := destination()
	if dest.Dir == "" {
		return result, nil
	}
	dir := filepath.Clean(dest.Dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return usagelimit.Reading{}, err
	}
	defer root.Close()
	// Lock the directory inode. Replacing the record leaves this lock in place.
	held, err := lockStatuslineDirectory(root)
	if err != nil {
		return usagelimit.Reading{}, err
	}
	defer held.Release()
	directory := held.GuardFile()
	info, err := directory.Stat()
	if err != nil {
		return usagelimit.Reading{}, err
	}
	listed, err := os.Lstat(dir)
	privateDir := err == nil && os.SameFile(info, listed) && info.Mode().Perm()&0o022 == 0
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		privateDir = false
	}
	if dest.Owner != "" && !privateDir {
		return usagelimit.Reading{}, os.ErrPermission
	}
	var previous []byte
	var previousAt time.Time
	if privateDir {
		previous, previousAt = privateStatuslineBytes(directory)
	}
	snapshot.Owner = dest.Owner
	if dest.Owner != "" {
		result.Conflicts, err = snapshot.mergeStatuslinePeriods(previous, previousAt, now, dest.Generation)
		if err != nil {
			return usagelimit.Reading{}, err
		}
	}

	if dest.Owner != "" {
		current, err := os.Lstat(dir)
		if err != nil || !os.SameFile(current, info) || dest.Current != nil && !dest.Current() {
			return usagelimit.Reading{}, os.ErrPermission
		}
	}
	record, err := json.Marshal(snapshot)
	if err == nil && dest.Owner != "" {
		result.Windows, _, _ = parseUsageExact(record, dest.Owner)
	}
	if err == nil && !bytes.Equal(previous, record) {
		err = patch.WriteFileAtomicRoot(root, usageExactFile, record, patch.CredentialFileMode)
	}
	return result, err
}

func lockStatuslineDirectory(root *os.Root) (*lock.Lock, error) {
	return acquireWithin(250*time.Millisecond, func() (*lock.Lock, error) {
		dir, err := root.Open(".")
		if err != nil {
			return nil, err
		}
		return lock.AcquireFile(dir)
	})
}

// acquireWithin retries acquire every 10 ms while the lock is busy, until
// budget has passed.
func acquireWithin(budget time.Duration, acquire func() (*lock.Lock, error)) (*lock.Lock, error) {
	deadline := time.Now().Add(budget)
	for {
		held, err := acquire()
		if !errors.Is(err, lock.ErrBusy) || !time.Now().Before(deadline) {
			return held, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (snapshot *usageExactSnapshot) mergeStatuslinePeriods(previous []byte, previousAt, now, generation time.Time) ([]usagelimit.WindowConflict, error) {
	var lineage statuslineLineage
	oldWindows, prior, valid := parseUsageExact(previous, snapshot.Owner)
	switch {
	case valid && prior != nil && prior.Generation.Equal(generation):
		lineage = *prior
	case valid && prior == nil && !previousAt.Before(generation):
		original, err := json.Marshal(snapshot)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(previous, original) {
			return nil, nil
		}
		for _, w := range oldWindows {
			if w.ResetsAt.IsZero() {
				continue
			}
			period := &statuslinePeriod{Reset: w.ResetsAt.Unix(), Last: &w.UsedPercent, ReceivedAt: previousAt.UTC()}
			if w.ID == constants.UsageWindowFiveHour {
				lineage.FiveHour = period
			} else {
				lineage.SevenDay = period
			}
		}
	default:
		oldWindows = nil
	}
	lineage.Generation = generation
	var fiveHourPublished, sevenDayPublished usagelimit.Window
	for _, w := range oldWindows {
		if w.ID == constants.UsageWindowFiveHour {
			fiveHourPublished = w
		} else {
			sevenDayPublished = w
		}
	}
	lineage.FiveHour, snapshot.FiveHour = lineage.FiveHour.observe(snapshot.FiveHour, now, fiveHourPublished)
	lineage.SevenDay, snapshot.SevenDay = lineage.SevenDay.observe(snapshot.SevenDay, now, sevenDayPublished)
	snapshot.Lineage = &lineage
	conflicts := lineage.conflicts(now)
	for _, conflict := range conflicts {
		if conflict.ID == constants.UsageWindowFiveHour {
			snapshot.FiveHour = nil
		} else {
			snapshot.SevenDay = nil
		}
	}
	return conflicts, nil
}

func (s *statuslineLineage) conflicts(now time.Time) []usagelimit.WindowConflict {
	if s == nil {
		return nil
	}
	var conflicts []usagelimit.WindowConflict
	for _, item := range []struct {
		id     string
		period *statuslinePeriod
	}{
		{constants.UsageWindowFiveHour, s.FiveHour}, {constants.UsageWindowSevenDay, s.SevenDay},
	} {
		if p := item.period; p != nil && p.Conflict && p.Reset > now.Unix() {
			conflicts = append(conflicts, usagelimit.WindowConflict{ID: item.id, Reason: constants.QuotaStatuslineConflict, ResetsAt: time.Unix(p.Reset, 0).UTC()})
		}
	}
	return conflicts
}

func (s *statuslineLineage) recordedConflicts(generation, modTime, now time.Time) []usagelimit.WindowConflict {
	conflicts := s.conflicts(now)
	if generation.IsZero() {
		return conflicts
	}
	for i := range conflicts {
		conflict := &conflicts[i]
		p := s.FiveHour
		if conflict.ID == constants.UsageWindowSevenDay {
			p = s.SevenDay
		}
		if p.Reset <= p.DisputedThrough || p.Last == nil || !usagelimit.ValidPercent(*p.Last) ||
			p.ReceivedAt.Before(generation) || p.ReceivedAt.After(modTime) ||
			p.ReceivedAt.After(now) || !p.ReceivedAt.Before(conflict.ResetsAt) {
			continue
		}
		conflict.LastCallback = &usagelimit.CallbackReading{UsedPercent: *p.Last, ObservedAt: p.ReceivedAt.UTC()}
	}
	return conflicts
}

func removeConflictedWindows(windows []usagelimit.Window, conflicts []usagelimit.WindowConflict) []usagelimit.Window {
	return slices.DeleteFunc(windows, func(w usagelimit.Window) bool {
		return slices.ContainsFunc(conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == w.ID })
	})
}

func privateStatuslineBytes(dir *os.File) ([]byte, time.Time) {
	body, modTime, status := readPrivateFile(dir, usageExactFile, usageExactByteLimit)
	if status != privateFileValid {
		return nil, time.Time{}
	}
	return body, modTime
}

type privateFileStatus int

const (
	privateFileAbsent privateFileStatus = iota
	privateFileValid
	// privateFileMalformed is a private file over its size limit, changed
	// while read, or unreadable: its content cannot be used, and the next
	// write under its lock replaces it.
	privateFileMalformed
	// privateFileRefused is a path that is not a private regular file owned by
	// the current user: neither read nor replaced.
	privateFileRefused
)

// readPrivateFile reads name under dir, without following a symlink, when it
// is a regular file of mode patch.CredentialFileMode that the current user
// owns with a single link, at most limit bytes, and unchanged while read, and
// returns its modification time.
func readPrivateFile(dir *os.File, name string, limit int64) ([]byte, time.Time, privateFileStatus) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, time.Time{}, privateFileAbsent
	}
	if err != nil {
		return nil, time.Time{}, privateFileRefused
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st, latest unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint32(st.Mode)&(unix.S_IFMT|0o7777) != unix.S_IFREG|uint32(patch.CredentialFileMode.Perm()) ||
		int(st.Uid) != os.Geteuid() || st.Nlink != 1 {
		return nil, time.Time{}, privateFileRefused
	}
	if st.Size > limit {
		return nil, time.Time{}, privateFileMalformed
	}
	body, err := io.ReadAll(io.LimitReader(f, st.Size+1))
	if err != nil || int64(len(body)) != st.Size || unix.Fstatat(int(dir.Fd()), name, &latest, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		st.Dev != latest.Dev || st.Ino != latest.Ino || st.Mtim != latest.Mtim || st.Ctim != latest.Ctim {
		return nil, time.Time{}, privateFileMalformed
	}
	return body, time.Unix(st.Mtim.Sec, st.Mtim.Nsec).UTC(), privateFileValid
}
