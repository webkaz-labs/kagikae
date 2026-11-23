package claudeactivity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"io"
	"strconv"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const (
	maxParentProofBytes     = 8 << 20
	maxParentProofLineBytes = 1 << 20
)

func approvedParentProofLimits() proofLimits {
	return proofLimits{bytes: maxParentProofBytes, lines: 8000, ids: 64, window: 2 * time.Second}
}

type proofLimits struct {
	bytes  int64
	lines  int
	ids    int
	window time.Duration
}

type parentProofRequest struct {
	ctx           context.Context
	limits        proofLimits
	publishRecent func(activity.Batch) bool
	sizeLimited   bool
}

// inspectLongParent reuses the existing display suffix and proof checks the
// disjoint prefix and then that buffered suffix against the same stamped size.
func inspectLongParent(parentCtx context.Context, input io.ReaderAt, size int64, selection FileSelection, batch activity.Batch,
	request parentProofRequest,
) (inspectedTranscript, error) {
	prefixBytes := size - MaxBytes
	tail := make([]byte, MaxBytes)
	if err := readTranscriptRange(parentCtx, input, tail, prefixBytes); err != nil {
		return inspectedTranscript{}, err
	}
	display, displayOffset := recentWindow(tail, prefixBytes)
	batch = projectRecentWindow(parentCtx, batch, display, displayOffset, selection.SessionID, selection.LaunchCWD)
	parent := inspectedTranscript{batch: batch}
	if err := parentCtx.Err(); err != nil {
		return inspectedTranscript{}, err
	}
	if len(batch.Events) == 0 {
		return parent, nil
	}
	if request.publishRecent != nil && !request.publishRecent(batch) {
		return parent, errRead
	}

	ctx, cancel := context.WithTimeout(request.ctx, request.limits.window)
	defer cancel()
	prefix := io.NewSectionReader(input, 0, prefixBytes)
	parent.calls = proveLongParent(ctx, prefix, tail, display, prefixBytes, selection, batch.ObservedAt, request.limits)
	return parent, nil
}

func proveLongParent(ctx context.Context, prefix io.Reader, tail, display []byte, prefixBytes int64,
	selection FileSelection, observedAt time.Time, limits proofLimits,
) *callIndex {
	actors := make(map[string]*directChildClaim)
	ids := make(map[string]struct{})
	scan := func(raw []byte, _ int64) bool {
		// Full validation follows candidate discovery.
		record, err := decodeRecord(raw)
		if err != nil || !record.verifies(selection.SessionID, selection.LaunchCWD) || record.Type != "user" {
			return true
		}
		tools, ok := record.toolBlocks()
		if ok && tools.siblingResult == resultDelegationLaunched && len(tools.entries) == 1 {
			actors[tools.delegatedAgent] = new(directChildClaim)
			ids[tools.entries[0].id] = struct{}{}
		}
		return len(actors) <= limits.ids && len(ids) <= limits.ids
	}
	if !walkProofLines(ctx, bytes.NewReader(display), int64(len(display)), MaxLines, scan) || len(actors) == 0 {
		return nil
	}

	sel := transcriptSelection{sessionID: selection.SessionID, cwd: selection.LaunchCWD, requireBinding: true}
	calls := callIndex{
		byID: make(map[string]*toolCall), turns: make(map[turnKey]string), childClaims: actors,
	}
	scan = func(raw []byte, at int64) bool {
		if !bytes.HasPrefix(bytes.TrimLeft(raw, " \t\r\n"), []byte{'{'}) || !jsontext.Value(raw).IsValid() {
			return false
		}
		record, err := decodeRecord(raw)
		if err != nil || record.conflictsWith(selection.SessionID, selection.LaunchCWD) {
			return false
		}
		if !record.isParentMessage() {
			return true
		}
		if record.Message.Content.Kind() != jsontext.KindBeginArray {
			_, actor := envelopeResult(record.ToolUseResult)
			if claim := calls.childClaim(actor); record.Type == "user" && claim != nil {
				claim.add("")
			}
			return true
		}
		tools, ok := record.toolBlocks()
		if !ok {
			return false
		}
		calls.recordChildClaim(tools)
		// The proof only retains observations for IDs from a tail response.
		// Child claims above are accounted for before filtering any blocks.
		tools.delegatedAgent = ""
		tools.entries = filterProofIDs(tools.entries, func(b toolBlock) string { return b.id }, ids)
		tools.shadowIDs = filterProofIDs(tools.shadowIDs, func(id string) string { return id }, ids)
		if len(tools.entries)+len(tools.shadowIDs) > 0 {
			_, bound, _ := sel.classify(record)
			// Pairing proof uses no turn IDs or filesystem target labels.
			record.RequestID, record.Message.ID = "", ""
			for i := range tools.entries {
				tools.entries[i].Input = nil
			}
			calls.consumeTools(record, raw, tools, "", "claude-recent-"+strconv.FormatInt(at, 10), observedAt, bound)
		}
		return true
	}
	full := io.MultiReader(prefix, bytes.NewReader(tail))
	if !walkProofLines(ctx, full, prefixBytes+int64(len(tail)), limits.lines, scan) {
		return nil
	}
	return &calls
}

func filterProofIDs[T any](all []T, id func(T) string, allowed map[string]struct{}) []T {
	kept := all[:0]
	for _, value := range all {
		if _, ok := allowed[id(value)]; ok {
			kept = append(kept, value)
		}
	}
	return kept
}

func walkProofLines(ctx context.Context, input io.Reader, expected int64, maxLines int, visit func([]byte, int64) bool) bool {
	reader := bufio.NewReaderSize(input, MaxLineBytes+1)
	var consumed int64
	var largeLine []byte
	for line := 0; ctx.Err() == nil; line++ {
		raw, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			if largeLine == nil {
				largeLine = make([]byte, 0, maxParentProofLineBytes+1)
			}
			largeLine = append(largeLine[:0], raw...)
			for err == bufio.ErrBufferFull && ctx.Err() == nil {
				raw, err = reader.ReadSlice('\n')
				if len(raw) > cap(largeLine)-len(largeLine) {
					return false
				}
				largeLine = append(largeLine, raw...)
			}
			raw = largeLine
		}
		if ctx.Err() != nil {
			return false
		}
		if err == io.EOF {
			return len(raw) == 0 && consumed == expected
		}
		if err != nil || line >= maxLines || consumed+int64(len(raw)) > expected || !visit(raw, consumed) {
			return false
		}
		consumed += int64(len(raw))
	}
	return false
}
