package claudeactivity

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"io"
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
// A matching tool ID elsewhere in the inspected suffix blocks the completion.
// Event IDs use the absolute record offset and the original content-block index.
func ProjectRecent(input io.ReaderAt, size int64, sessionID, launchCWD string, observedAt time.Time) (activity.Batch, error) {
	batch, err := ProjectSelected("", sessionID, launchCWD, observedAt)
	if err != nil || size <= MaxBytes {
		return batch, err
	}
	if input == nil {
		return activity.Batch{}, errSelection
	}
	offset := size - MaxBytes
	raw := make([]byte, MaxBytes)
	if n, err := input.ReadAt(raw, offset); n != len(raw) || err != nil && err != io.EOF {
		return activity.Batch{}, errRead
	}

	// The byte before a candidate record must be in the read budget.
	start := bytes.IndexByte(raw, '\n') + 1
	end := bytes.LastIndexByte(raw, '\n') + 1
	if start == 0 || start == end {
		return batch, nil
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

	var records []recentRecord
	for len(raw) > 0 {
		end := bytes.IndexByte(raw, '\n') + 1
		line := raw[:end]
		if len(line)-1 > MaxLineBytes || !bytes.HasPrefix(bytes.TrimSpace(line), []byte{'{'}) {
			return batch, nil
		}
		record, err := decodeRecord(line)
		if err != nil || record.conflictsWith(sessionID, launchCWD) {
			return batch, nil
		}
		if record.isParentMessage() && record.Message.Content.Kind() == jsontext.KindBeginArray {
			tools, ok := record.toolBlocks()
			if ok && len(tools.entries)+len(tools.shadowIDs) > 0 {
				records = append(records, recentRecord{offset, line, record, tools, record.verifies(sessionID, launchCWD)})
			}
		}
		raw = raw[end:]
		offset += int64(end)
	}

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
		if candidate.bound {
			calls.consumeTools(candidate.record, candidate.raw, candidate.tools, launchCWD,
				fmt.Sprintf("claude-recent-%d", candidate.offset), batch.ObservedAt, true)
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
	if events := calls.events(); len(events) > 0 {
		batch.Availability, batch.Events = activity.Partial, events
	}
	return batch, nil
}

func (c *callIndex) blockCompletion(id string) {
	if call := c.byID[id]; call != nil && call.response != nil {
		call.response.conflict = true
	}
}
