package claudeactivity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func TestProjectRecentBoundsAndEventIDs(t *testing.T) {
	t.Parallel()
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	use := fixtureRecord("assistant", sessionMain, atLaunch,
		`[{"type":"text","text":"SYNTHETIC_PRIVATE_TEXT"},`+
			strings.TrimPrefix(fixtureUse("toolu_main", "Read", `{"file_path":"/fictional/side-project/docs/guide.md"}`), "["))
	result := strings.Replace(fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_main", "")),
		"08:59:00Z", "08:58:00Z", 1)
	// The suffix starts inside the padding first, and on a newline on the
	// next observation. The later append does not renumber either event.
	padding := strings.Repeat("x", MaxBytes) + "\n"
	for _, tail := range []string{
		"", `{"sessionId":"` + sessionSide + `"}`,
		strings.Repeat("y", MaxBytes-len(use)-len(result)-1),
	} {
		input := padding + use + result + tail
		reader := &recentReaderAt{Reader: strings.NewReader(input)}
		batch, err := ProjectRecent(reader, int64(len(input)), sessionMain, cwdMain, observedAt)
		if err != nil || batch.Availability != activity.Partial || len(batch.Events) != 2 {
			t.Fatalf("bound pair = %+v, %v", batch, err)
		}
		if reader.calls != MaxBytes/MaxLineBytes || reader.bytes != MaxBytes || reader.offset != int64(len(input)-MaxBytes) {
			t.Fatalf("suffix read = %d call(s), %d bytes from %d", reader.calls, reader.bytes, reader.offset)
		}
		start, finish := batch.Events[0], batch.Events[1]
		if start.ID != "claude-recent-2097153-1" || finish.ID != fmt.Sprintf("claude-recent-%d-0", len(padding)+len(use)) ||
			finish.ActionID != start.ID || start.Phase != activity.Started || finish.Phase != activity.Finished ||
			start.OccurredAt == nil || start.OccurredAt.Format(time.RFC3339) != "2026-11-18T08:59:00Z" ||
			finish.OccurredAt == nil || finish.OccurredAt.Format(time.RFC3339) != "2026-11-18T08:58:00Z" ||
			!start.ObservedAt.Equal(observedAt) || !finish.ObservedAt.Equal(observedAt) ||
			start.Label != "docs/guide.md" || finish.Result != nil {
			t.Fatalf("event identity, labels or times = %+v", batch.Events)
		}
		projection, err := activity.Project(batch.Session.Ref, batch)
		if err != nil || len(projection.Rows) != 2 ||
			projection.Rows[1].Kind != activity.Gap || projection.Rows[1].Label != "partial_coverage" {
			t.Fatalf("partial coverage = %+v, %v", projection, err)
		}
		if complete, err := ProjectSelected(input, sessionMain, cwdMain, observedAt); err != nil ||
			complete.Availability != activity.Unavailable || len(complete.Events) != 0 {
			t.Fatalf("complete projector changed on oversized input: %+v, %v", complete, err)
		}
	}
}

func TestProjectRecentIndependentEvidence(t *testing.T) {
	t.Parallel()
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	use := fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse("toolu_main", "Read", "{}"))
	result := fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_main", ""))
	wrongCWD := fixtureRecord("user", sessionMain, `,"cwd":"/fictional/main-app"`, fixtureResult("toolu_main", ""))
	missingCWD := fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", ""))
	missingUUID := strings.Replace(result, fmt.Sprintf(`,"sessionId":%q`, sessionMain), "", 1)
	malformedUse := fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse("toolu_main", "Edit", "null"))
	malformedResult := fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_main", `,"name":42,"is_error":true`))
	for _, tc := range []struct {
		name, body string
		events     int
	}{
		{"bound request and response", use + result, 2},
		{"missing launch directory", use + missingCWD, 1},
		{"missing full identity", use + missingUUID, 1},
		{"unbound earlier response", missingCWD + use + result, 1},
		{"unbound later response", use + result + missingCWD, 1},
		{"malformed earlier request with the same ID", malformedUse + use + result, 1},
		{"malformed earlier response with the same ID", malformedResult + use + result, 1},
		{"malformed block with a different ID", strings.Replace(malformedUse, "toolu_main", "toolu_side", 1) + use + result, 2},
		{"wrong launch directory", use + result + wrongCWD, 0},
		{"foreign full identity", use + result + strings.Replace(result, sessionMain, sessionSide, 1), 0},
		{"conflicting identity copy", use + result + strings.Replace(result, atLaunch, atLaunch+fmt.Sprintf(`,"session_id":%q`, sessionSide), 1), 0},
		{"orphan", result, 0},
		{"earlier orphan replayed", result + use + result, 1},
		{"compatible replays inside display", use + use + result + result, 2},
		{"fully valid JSON at unfinished right boundary", use + strings.TrimSuffix(result, "\n"), 1},
		{"malformed complete line", use + result + "{bad}\n", 0},
		{"non-object complete line", use + result + "null\n", 0},
		{"over complete-line budget", wrongCWD + strings.Repeat("{}\n", MaxLines-2) + use + result, 2},
		{"conflict within the retained line budget", strings.Repeat("{}\n", MaxLines-1) + wrongCWD + use + result, 0},
		{"exact complete-line budget", strings.Repeat("{}\n", MaxLines-2) + use + result, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// An unseen conflict outside the byte window has no effect.
			input := wrongCWD + strings.Repeat("x", MaxBytes) + "\n" + tc.body
			batch, err := ProjectRecent(strings.NewReader(input), int64(len(input)), sessionMain, cwdMain, observedAt)
			want := activity.Partial
			if tc.events == 0 {
				want = activity.Unavailable
			}
			if err != nil || len(batch.Events) != tc.events || batch.Availability != want ||
				tc.events == 1 && batch.Events[0].Phase != activity.Started ||
				tc.events == 2 && batch.Events[1].Phase != activity.Finished {
				t.Fatalf("projected %d event(s), availability = %s, error = %v", len(batch.Events), batch.Availability, err)
			}
		})
	}
}

func TestProjectRecentVerifiedEmptyWindow(t *testing.T) {
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	message := fixtureRecord("user", sessionMain, atLaunch, `[{"type":"text","text":"SYNTHETIC_PRIVATE_TEXT"}]`)
	text := fixtureRecord("user", sessionMain, atLaunch, `"SYNTHETIC_PRIVATE_TEXT"`)
	for _, tc := range []struct {
		name, suffix string
		want         activity.Availability
	}{
		{"matched text-only messages", message + message, activity.Partial},
		{"matched string content", text, activity.Partial},
		{"conflicting scope", message + fixtureRecord("user", sessionSide, atLaunch, `[]`), activity.Unavailable},
		{"unpaired tool result", message + fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_main", "")), activity.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Repeat("x", MaxBytes) + "\n" + tc.suffix
			batch, err := ProjectRecent(strings.NewReader(input), int64(len(input)), sessionMain, cwdMain, observedAt)
			if err != nil || batch.Availability != tc.want || len(batch.Events) != 0 {
				t.Fatalf("unexpected empty coverage: %s, %d events, error %v", batch.Availability, len(batch.Events), err)
			}
		})
	}
}

func TestProjectRecentOversizedRecordBoundary(t *testing.T) {
	t.Parallel()
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	earlierUse := fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse("toolu_left", "Read", "{}"))
	earlierResult := fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_left", `,"is_error":true`))
	laterUse := strings.Replace(fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse("toolu_right", "Read", "{}")),
		"08:59:00Z", "08:57:00Z", 1)
	laterResult := fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_right", ""))
	laterPair := laterUse + laterResult
	unboundUse := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_unbound", "Read", "{}"))
	sidechainUse := fixtureRecord("assistant", sessionMain, atLaunch+`,"isSidechain":true`, fixtureUse("toolu_side", "Read", "{}"))
	overlong := `{"pad":"` + strings.Repeat("x", MaxLineBytes) + `"}` + "\n"
	overlongConflict := fmt.Sprintf(`{"session_id":%q,"pad":"`, sessionSide) + strings.Repeat("x", MaxLineBytes) + `"}` + "\n"
	overlongMalformed := `{"pad":"` + strings.Repeat("x", MaxLineBytes) + "\n"
	invalidPrefix := "null" + strings.Repeat(" ", MaxLineBytes) + "\n"
	exact := "{}" + strings.Repeat(" ", MaxLineBytes-2) + "\n"
	conflict := fixtureRecord("user", sessionSide, atLaunch, fixtureResult("toolu_right", ""))
	prefix := strings.Repeat("x", MaxBytes) + "\n"

	for _, tc := range []struct {
		name, before, after string
		events              int
		fallbackOffsets     []int
	}{
		{name: "oversized before any tool pairs", before: overlong, after: laterPair, events: 2},
		{name: "oversized between two complete pairs", before: earlierUse + earlierResult + overlong, after: laterPair, events: 2},
		{name: "orphan across oversized boundary", before: earlierUse + overlong + earlierResult, after: laterPair, events: 2},
		{name: "recent_only_bound_before_cut", before: earlierUse + earlierResult + overlong, events: 1, fallbackOffsets: []int{0}},
		{name: "use before boundary and orphan result after", before: earlierUse + overlong, after: earlierResult, events: 1, fallbackOffsets: []int{0}},
		{
			name: "requests before repeated oversized records", before: earlierUse + earlierResult + overlong + laterPair + overlong,
			events: 2, fallbackOffsets: []int{0, len(earlierUse) + len(earlierResult) + len(overlong)},
		},
		{name: "unbound and sidechain requests before cut", before: unboundUse + sidechainUse + overlong},
		{name: "malformed short frame rejects fallback", before: earlierUse + overlong, after: "{bad}\n"},
		{name: "conflicting long frame rejects fallback", before: earlierUse + overlongConflict},
		{name: "retain requests after most recent oversized record", before: earlierUse + earlierResult + overlong + laterPair + overlong, after: laterUse, events: 1},
		{name: "no complete boundary", after: strings.TrimSuffix(laterUse, "\n")},
		{name: "invalid prefix", before: "null\n", after: laterPair},
		{name: "invalid prefix cannot establish a cut when overlong", before: invalidPrefix, after: laterPair},
		{name: "oversized conflicting scope still rejects", before: overlongConflict, after: laterPair},
		{name: "oversized malformed object still rejects", before: overlongMalformed, after: laterPair},
		{name: "malformed short frame before cut", before: "{bad}\n" + overlong, after: laterPair},
		{name: "malformed short frame after cut", before: overlong, after: laterPair + "{bad}\n"},
		{name: "conflict before cut", before: conflict + overlong, after: laterPair},
		{name: "conflict after cut", before: overlong, after: laterPair + conflict},
		{name: "oversized frame consumes a line", before: conflict + overlong + strings.Repeat("{}\n", MaxLines-3), after: laterPair, events: 2},
		{name: "conflict in line budget even with oversized cut", before: conflict + overlong + strings.Repeat("{}\n", MaxLines-4), after: laterPair},
		{name: "record exactly at size cap preserves pairing", after: laterUse + exact + laterResult, events: 2},
		{name: "unfinished long tail leaves complete pair", after: laterPair + strings.TrimSuffix(overlong, "\n"), events: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := prefix + tc.before + tc.after
			reader := &recentReaderAt{Reader: strings.NewReader(input)}
			batch, err := ProjectRecent(reader, int64(len(input)), sessionMain, cwdMain, observedAt)
			want := activity.Partial
			if tc.events == 0 {
				want = activity.Unavailable
			}
			if err != nil || batch.Availability != want || len(batch.Events) != tc.events {
				t.Fatalf("events = %d, availability = %s, error = %v; want %d %s", len(batch.Events), batch.Availability, err, tc.events, want)
			}
			if reader.calls != MaxBytes/MaxLineBytes || reader.bytes != MaxBytes || reader.offset != int64(len(input)-MaxBytes) {
				t.Fatalf("suffix read = %d call(s), %d bytes from %d", reader.calls, reader.bytes, reader.offset)
			}
			for i, relativeOffset := range tc.fallbackOffsets {
				event := batch.Events[i]
				wantTime := "2026-11-18T08:59:00Z"
				if relativeOffset > 0 {
					wantTime = "2026-11-18T08:57:00Z"
				}
				if event.ID != fmt.Sprintf("claude-recent-%d-0", len(prefix)+relativeOffset) ||
					event.Kind != activity.Action || event.Phase != activity.Started || event.ActionID != event.ID || event.Result != nil ||
					event.OccurredAt == nil || event.OccurredAt.Format(time.RFC3339) != wantTime || !event.ObservedAt.Equal(observedAt) {
					t.Fatalf("fallback event = %+v, want an original start at byte %d and time %s", event, len(prefix)+relativeOffset, wantTime)
				}
			}
			if tc.events > 0 && len(tc.fallbackOffsets) == 0 {
				start := batch.Events[0]
				startOffset := len(prefix) + len(tc.before)
				if start.ID != fmt.Sprintf("claude-recent-%d-0", startOffset) || start.Phase != activity.Started {
					t.Fatalf("start ID = %s, phase = %s; expected offset %d", start.ID, start.Phase, startOffset)
				}
				if tc.events == 2 {
					finish := batch.Events[1]
					finishOffset := startOffset + strings.Index(tc.after, laterResult)
					if finish.ID != fmt.Sprintf("claude-recent-%d-0", finishOffset) || finish.Phase != activity.Finished || finish.ActionID != start.ID {
						t.Fatalf("finish ID = %s, phase = %s, action ID = %s; expected offset %d", finish.ID, finish.Phase, finish.ActionID, finishOffset)
					}
				}
			}
		})
	}
}

func TestProjectRecentWholeRecordsAndReplayAcrossDisplayCut(t *testing.T) {
	t.Parallel()
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	use := fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse("toolu_main", "Read", "{}"))
	result := fixtureRecord("user", sessionMain, atLaunch, fixtureResult("toolu_main", ""))
	var filler strings.Builder
	for i := range activity.MaxEvents - 3 {
		filler.WriteString(fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse(fmt.Sprintf("toolu_fill_%d", i), "Read", "{}")))
	}
	twoUses := "[" + strings.Trim(fixtureUse("toolu_left_one", "Read", "{}"), "[]") + "," +
		strings.Trim(fixtureUse("toolu_left_two", "Read", "{}"), "[]") + "]"
	whole := fixtureRecord("assistant", sessionMain, atLaunch, twoUses)
	overlong := `{"pad":"` + strings.Repeat("x", MaxLineBytes) + `"}` + "\n"
	for _, tc := range []struct {
		name         string
		early        string
		suffix       string
		events       int
		completion   bool
		earliestKept bool
	}{
		{"whole pair fits", "", result, activity.MaxEvents - 1, true, true},
		{"earlier response would be orphaned", result, result, activity.MaxEvents - 2, false, true},
		{"earlier request could belong to a different action", strings.Replace(use, "Read", "Edit", 1), result, activity.MaxEvents - 2, false, true},
		{"old conflicting selection outside display still refuses", strings.Replace(use, sessionMain, sessionSide, 1), result, 0, false, false},
		{"uncut multi-block request", whole, "", activity.MaxEvents - 2, false, true},
		{"fallback keeps whole records within display cap", whole, result + overlong, activity.MaxEvents - 2, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := strings.Repeat("x", MaxBytes) + "\n" + tc.early + filler.String()
			input := prefix + use + tc.suffix
			batch, err := ProjectRecent(strings.NewReader(input), int64(len(input)), sessionMain, cwdMain, observedAt)
			if err != nil || len(batch.Events) != tc.events {
				t.Fatalf("display cap = %d events, %v", len(batch.Events), err)
			}
			if tc.earliestKept {
				if want := fmt.Sprintf("claude-recent-%d-0", MaxBytes+1+len(tc.early)); batch.Events[0].ID != want {
					t.Fatalf("display cut retained the wrong record: %s, want %s", batch.Events[0].ID, want)
				}
				last := batch.Events[len(batch.Events)-1]
				if (last.Phase == activity.Finished) != tc.completion {
					t.Fatalf("completion = %+v, want %t", last, tc.completion)
				}
			}
		})
	}
}

func TestProjectRecentRejectsFailedReadsAndInvalidSelection(t *testing.T) {
	t.Parallel()
	reader := &recentReaderAt{Reader: strings.NewReader("x")}
	if batch, err := ProjectRecent(reader, MaxBytes+1, "job-side", cwdMain, observedAt); err != errSelection ||
		len(batch.Events) != 0 || reader.calls != 0 {
		t.Fatalf("invalid selection read input or projected evidence: %+v, %v", batch, err)
	}
	if batch, err := ProjectRecent(reader, MaxBytes+1, sessionMain, cwdMain, observedAt); err != errRead || len(batch.Events) != 0 {
		t.Fatalf("short read = %+v, %v", batch, err)
	}
	if batch, err := ProjectRecent(recentBrokenReaderAt{}, MaxBytes+1, sessionMain, cwdMain, observedAt); err != errRead || len(batch.Events) != 0 {
		t.Fatalf("read failure should return a fixed error: %+v, %v", batch, err)
	}
}

func TestProjectRecentStopsAfterAnInFlightReadFinishes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := strings.Repeat("x", MaxBytes) + "\n" +
		fixtureRecord("assistant", sessionMain, fmt.Sprintf(`,"cwd":%q`, cwdMain), fixtureUse("toolu_read", "Read", "{}"))
	reader := &recentReaderAt{Reader: strings.NewReader(input), afterRead: cancel}
	batch, err := projectRecent(ctx, reader, int64(len(input)), sessionMain, cwdMain, observedAt)
	if !errors.Is(err, context.Canceled) || len(batch.Events) != 0 || reader.calls != 1 || reader.bytes != MaxLineBytes {
		t.Fatalf("cancelled suffix read issued %d reads (%d bytes) or projected records: %+v, %v", reader.calls, reader.bytes, batch, err)
	}
}

type recentReaderAt struct {
	*strings.Reader
	calls, bytes int
	offset       int64
	afterRead    func()
}

func (r *recentReaderAt) ReadAt(out []byte, offset int64) (int, error) {
	if r.calls == 0 {
		r.offset = offset
	}
	r.calls++
	r.bytes += len(out)
	n, err := r.Reader.ReadAt(out, offset)
	if r.afterRead != nil {
		r.afterRead()
	}
	return n, err
}

type recentBrokenReaderAt struct{}

func (recentBrokenReaderAt) ReadAt(out []byte, _ int64) (int, error) {
	return len(out), errors.New(marker)
}
