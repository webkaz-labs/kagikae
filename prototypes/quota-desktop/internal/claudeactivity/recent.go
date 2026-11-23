package claudeactivity

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

type recentRecord struct {
	offset int64
	raw    []byte
	record savedRecord
	tools  toolBlocks
	bound  bool
}

// ProjectRecent projects partial activity from a supplied oversized transcript.
// The caller supplies a checked file size and an independent selection. Both
// sides of a pair must verify the selection and fall within the display window.
// An oversized record with a valid, nonconflicting scope cuts the pairing
// window at its closing newline. If that window yields no events, the
// projection can retain verified requests from before the cut.
// A matching tool ID elsewhere in that window blocks the completion.
// Event IDs use the absolute record offset and the original content-block index.
func ProjectRecent(input io.ReaderAt, size int64, sessionID, launchCWD string, observedAt time.Time) (activity.Batch, error) {
	return projectRecent(context.Background(), input, size, sessionID, launchCWD, observedAt)
}

func projectRecent(ctx context.Context, input io.ReaderAt, size int64, sessionID, launchCWD string, observedAt time.Time) (activity.Batch, error) {
	batch, err := ProjectSelected("", sessionID, launchCWD, observedAt)
	if err != nil || size <= MaxBytes {
		return batch, err
	}
	if input == nil {
		return activity.Batch{}, errSelection
	}
	offset := size - MaxBytes
	raw := make([]byte, MaxBytes)
	if err := readTranscriptRange(ctx, input, raw, offset); err != nil {
		return activity.Batch{}, err
	}

	raw, offset = recentWindow(raw, offset)
	projected := projectRecentWindow(ctx, batch, raw, offset, sessionID, launchCWD)
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	return projected, nil
}

// readTranscriptRange checks cancellation between bounded reads. A read already
// in the kernel may finish before cancellation can be observed.
func readTranscriptRange(ctx context.Context, input io.ReaderAt, raw []byte, offset int64) error {
	for len(raw) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := raw[:min(len(raw), MaxLineBytes)]
		n, readErr := input.ReadAt(part, offset)
		if err := ctx.Err(); err != nil {
			return err
		}
		if n != len(part) || readErr != nil && readErr != io.EOF {
			return errRead
		}
		raw = raw[len(part):]
		offset += int64(len(part))
	}
	return ctx.Err()
}

func recentWindow(raw []byte, offset int64) ([]byte, int64) {
	// The byte before a candidate record must be in the read budget.
	start := bytes.IndexByte(raw, '\n') + 1
	end := bytes.LastIndexByte(raw, '\n') + 1
	if start == 0 || start == end {
		return nil, offset
	}
	raw = raw[start:end]
	offset += int64(start)
	// Keep the newest complete lines within the parse budget. Prefix lines
	// outside this window are outside the partial observation.
	for dropped := bytes.Count(raw, []byte{'\n'}) - MaxLines; dropped > 0; dropped-- {
		next := bytes.IndexByte(raw, '\n') + 1
		raw = raw[next:]
		offset += int64(next)
	}

	return raw, offset
}

func projectRecentWindow(ctx context.Context, batch activity.Batch, raw []byte, offset int64, sessionID, launchCWD string) activity.Batch {
	var records []recentRecord
	pairStart := 0
	verifiedMessage, skippedContent := false, false
	for len(raw) > 0 {
		if ctx.Err() != nil {
			return batch
		}
		end := bytes.IndexByte(raw, '\n') + 1
		line, recordOffset := raw[:end], offset
		raw = raw[end:]
		offset += int64(end)
		if !bytes.HasPrefix(bytes.TrimLeft(line, " \t\r\n"), []byte{'{'}) {
			return batch
		}
		if len(line)-1 > MaxLineBytes {
			var scope savedScope
			if json.Unmarshal(line, &scope) != nil || scope.conflictsWith(sessionID, launchCWD) {
				return batch
			}
			pairStart = len(records)
			skippedContent = true
			continue
		}
		record, err := decodeRecord(line)
		if err != nil || record.conflictsWith(sessionID, launchCWD) {
			return batch
		}
		bound := record.verifies(sessionID, launchCWD)
		verifiedMessage = verifiedMessage || bound
		if record.isParentMessage() && record.Message.Content.Kind() == jsontext.KindBeginArray {
			tools, ok := record.toolBlocks()
			if !ok {
				skippedContent = true
				continue
			}
			if len(tools.entries)+len(tools.shadowIDs) > 0 {
				records = append(records, recentRecord{recordOffset, line, record, tools, bound})
			}
		}
	}

	events := recentEvents(ctx, records[pairStart:], launchCWD, batch.ObservedAt)
	if len(events) == 0 && pairStart > 0 {
		// Assistant tool blocks supply requests. Keep responses outside this
		// fallback even when a request and response precede the same cut.
		requests := slices.DeleteFunc(records[:pairStart], func(candidate recentRecord) bool {
			return !candidate.bound || candidate.record.Type != "assistant"
		})
		events = recentEvents(ctx, requests, launchCWD, batch.ObservedAt)
	}
	// A clean, independently matched display window can be empty. Omitted
	// tool records or skipped content are insufficient to establish that.
	if len(events) > 0 || verifiedMessage && len(records) == 0 && !skippedContent {
		batch.Availability, batch.Events = activity.Partial, events
	}
	return batch
}

func recentEvents(ctx context.Context, records []recentRecord, launchCWD string, observedAt time.Time) []activity.Event {
	// Budget whole records before pairing. Unbound records can shadow an ID
	// but cannot contribute events or consume the display budget.
	first, remaining := len(records), activity.MaxEvents-1
	for first > 0 {
		candidate := records[first-1]
		if candidate.bound {
			if len(candidate.tools.entries) > remaining {
				break
			}
			remaining -= len(candidate.tools.entries)
		}
		first--
	}
	calls := callIndex{byID: make(map[string]*toolCall), turns: make(map[turnKey]string)}
	for _, candidate := range records[first:] {
		if ctx.Err() != nil {
			return nil
		}
		if candidate.bound {
			calls.consumeTools(candidate.record, candidate.raw, candidate.tools, launchCWD,
				fmt.Sprintf("claude-recent-%d", candidate.offset), observedAt, true)
		}
	}
	for i, candidate := range records {
		for _, id := range candidate.tools.shadowIDs {
			calls.blockCompletion(id)
		}
		if i >= first && candidate.bound {
			continue
		}
		for _, block := range candidate.tools.entries {
			calls.blockCompletion(block.id)
		}
	}
	return calls.events()
}

func (c *callIndex) blockCompletion(id string) {
	if call := c.byID[id]; call != nil && call.response != nil {
		call.response.conflict = true
	}
}
