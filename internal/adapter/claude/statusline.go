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

func CaptureStatuslineUsage(input []byte, now time.Time, destination func() StatuslineDestination) (usagelimit.Reading, error) {
	snapshot, windows, ok := usageFromStatusline(input)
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
	retry := time.NewTicker(10 * time.Millisecond)
	defer retry.Stop()
	budget := time.NewTimer(250 * time.Millisecond)
	defer budget.Stop()
	for {
		dir, err := root.Open(".")
		if err != nil {
			return nil, err
		}
		held, err := lock.AcquireFile(dir)
		if !errors.Is(err, lock.ErrBusy) {
			return held, err
		}
		select {
		case <-budget.C:
			return nil, err
		case <-retry.C:
		}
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
	fd, err := unix.Openat(int(dir.Fd()), usageExactFile, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, time.Time{}
	}
	f := os.NewFile(uintptr(fd), usageExactFile)
	defer f.Close()
	var st, latest unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o600 ||
		int(st.Uid) != os.Geteuid() || st.Nlink != 1 || st.Size > usageExactByteLimit {
		return nil, time.Time{}
	}
	body, err := io.ReadAll(io.LimitReader(f, st.Size+1))
	if err != nil || int64(len(body)) != st.Size || unix.Fstatat(int(dir.Fd()), usageExactFile, &latest, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		st.Dev != latest.Dev || st.Ino != latest.Ino || st.Mtim != latest.Mtim || st.Ctim != latest.Ctim {
		return nil, time.Time{}
	}
	return body, time.Unix(st.Mtim.Sec, st.Mtim.Nsec).UTC()
}
