package claude

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// The writer of Claude Code's account-move approvals. It only ever adds
// members with the value true to /approvedAccountMoves: it never removes a
// member, never changes one, and writes nothing when the reading is unknown
// (docs/SECURITY.md § Claude conversation owner and account-move approvals).
// The caller holds the claude tool lock; the file is read again here, so a
// plan made before the lock is never what is written.

var (
	// ErrAccountMovesUnknown: the file or /approvedAccountMoves is not in the
	// observed shape, so nothing was written.
	ErrAccountMovesUnknown = l10n.Errorf("account-move approvals are not in a known format")
	// ErrAccountMovesUnreadable: the path is a symlink, not a regular file,
	// unreadable or over the size bound, so nothing was read or written.
	ErrAccountMovesUnreadable = l10n.Errorf("the Claude configuration is not a readable regular file")
	// ErrAccountMovesNoConfig: there is no .claude.json to add to.
	ErrAccountMovesNoConfig = l10n.Errorf("no Claude configuration to record account-move approvals in")
	// ErrAccountMovesChanged: the file changed while kae was preparing the
	// write, so nothing was written.
	ErrAccountMovesChanged = l10n.Errorf("the Claude configuration changed while approvals were being written")
	// ErrAccountMovesNotRecorded: the written file did not read back with the
	// added approvals and every other value unchanged.
	ErrAccountMovesNotRecorded = l10n.Errorf("the written account-move approvals did not read back")
)

// AddAccountMoveApprovals adds an approval for every move of moves that the
// .claude.json at path does not already approve, and returns the moves it
// added, in a fixed order. Moves already approved are left as they are. An
// empty result writes nothing.
//
// It refuses (writing nothing) a missing file (ErrAccountMovesNoConfig), a
// symlink or other unreadable path (ErrAccountMovesUnreadable), and
// (ErrAccountMovesUnknown) a document that is not an object, an
// /approvedAccountMoves in an unknown shape (any member that is not a well-formed key with the value true,
// so an existing false is never turned true) and a move that is not well
// formed. Outside /approvedAccountMoves the decoded document must be equal
// before and after, and the written file must read back with every added key
// true.
func AddAccountMoveApprovals(path string, moves []AccountMove) ([]AccountMove, error) {
	data, current, err := readWritableAccountMoves(path)
	if err != nil {
		return nil, err
	}
	wanted := map[string]AccountMove{}
	for _, move := range moves {
		key, ok := move.Key()
		if !ok {
			return nil, ErrAccountMovesUnknown
		}
		if !current.Approved(move) {
			wanted[key] = move
		}
	}
	added := AccountMoveApprovals{Known: true, moves: wanted}.Moves()
	if len(added) == 0 {
		return nil, nil
	}
	updated, err := withAccountMoveApprovals(data, added)
	if err != nil {
		return nil, err
	}
	// Claude Code writes this file without kae's lock: refuse rather than
	// replace a version kae has not read.
	if accountMovesBeforeReplaceForTest != nil {
		accountMovesBeforeReplaceForTest()
	}
	if latest, _, state := readBoundedFile(path, accountMovesFileLimit); state != fileRead || !bytes.Equal(latest, data) {
		return nil, ErrAccountMovesChanged
	}
	if err := patch.WriteFileAtomic(path, updated, patch.CredentialFileMode); err != nil {
		return nil, err
	}
	readBack := ReadAccountMoveApprovals(path)
	if !readBack.Known {
		return nil, ErrAccountMovesNotRecorded
	}
	for _, move := range added {
		if !readBack.Approved(move) {
			return nil, ErrAccountMovesNotRecorded
		}
	}
	return added, nil
}

// accountMovesBeforeReplaceForTest lets a test change the file between the
// read and the check before the replace; nil in production.
var accountMovesBeforeReplaceForTest func()

// CheckAccountMoveApprovals is the reading a writer would start from: the
// approvals of the .claude.json at path, or why AddAccountMoveApprovals would
// refuse it (ErrAccountMovesNoConfig, ErrAccountMovesUnreadable,
// ErrAccountMovesUnknown), so a plan reports the refusal the write would meet.
func CheckAccountMoveApprovals(path string) (AccountMoveApprovals, error) {
	_, approvals, err := readWritableAccountMoves(path)
	return approvals, err
}

func readWritableAccountMoves(path string) ([]byte, AccountMoveApprovals, error) {
	data, _, state := readBoundedFile(path, accountMovesFileLimit)
	switch state {
	case fileAbsent:
		return nil, AccountMoveApprovals{}, ErrAccountMovesNoConfig
	case fileUnreadable:
		return nil, AccountMoveApprovals{}, ErrAccountMovesUnreadable
	}
	approvals := ParseAccountMoveApprovals(data)
	if !approvals.Known {
		return nil, AccountMoveApprovals{}, ErrAccountMovesUnknown
	}
	return data, approvals, nil
}

// withAccountMoveApprovals returns data with a true member for each move under
// /approvedAccountMoves, every other byte kept, after checking that nothing
// outside that member changed value and that every earlier approval remains.
func withAccountMoveApprovals(data []byte, moves []AccountMove) ([]byte, error) {
	doc, err := patch.ParseJSONPointerDocument(data)
	if err != nil {
		return nil, ErrAccountMovesUnknown
	}
	if _, found, err := doc.Get(accountMovesPointer); err != nil {
		return nil, ErrAccountMovesUnknown
	} else if !found {
		if err := doc.Edit(accountMovesPointer, json.RawMessage("{}")); err != nil {
			return nil, ErrAccountMovesUnknown
		}
	}
	for _, move := range moves {
		key, _ := move.Key()
		if err := doc.Edit(accountMovesPointer+"/"+key, json.RawMessage("true")); err != nil {
			return nil, ErrAccountMovesUnknown
		}
	}
	updated, err := doc.Bytes()
	if err != nil {
		return nil, ErrAccountMovesUnknown
	}
	before, beforeOK := decodeWithoutAccountMoves(data)
	after, afterOK := decodeWithoutAccountMoves(updated)
	if !beforeOK || !afterOK || !reflect.DeepEqual(before, after) {
		return nil, ErrAccountMovesNotRecorded
	}
	previous, next := ParseAccountMoveApprovals(data), ParseAccountMoveApprovals(updated)
	if !next.Known {
		return nil, ErrAccountMovesNotRecorded
	}
	for _, move := range append(previous.Moves(), moves...) {
		if !next.Approved(move) {
			return nil, ErrAccountMovesNotRecorded
		}
	}
	return updated, nil
}

// decodeWithoutAccountMoves decodes a document with /approvedAccountMoves
// removed, numbers kept as written, for comparing everything else.
func decodeWithoutAccountMoves(data []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc map[string]any
	if dec.Decode(&doc) != nil || doc == nil {
		return nil, false
	}
	delete(doc, accountMovesPointer[1:])
	return doc, true
}
