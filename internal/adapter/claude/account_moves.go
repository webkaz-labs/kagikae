package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

// Claude Code 2.1.346 and later binds a conversation to the account and
// organization it started as. A conversation that would move to another pair
// stops at a choice before it sends, unless the person approved that directed
// move for good. Upstream records the owner as session-owner lines in the
// conversation transcript and the approvals as /approvedAccountMoves in
// .claude.json. Both shapes are undocumented: docs/ADAPTERS.md § Verified
// Upstream Versions records what was observed and docs/SECURITY.md § Claude
// conversation owner and account-move approvals owns the read limits.
//
// Nothing here writes. A shape that differs from the observed one reads as
// unknown, never as "no approvals", so a caller cannot treat a changed upstream
// format as permission to continue or to refuse.

const (
	// AccountMovesPointer is the /approvedAccountMoves parent of the records.
	AccountMovesPointer = "/approvedAccountMoves"

	accountMovesFileLimit = 8 << 20
	// sessionOwnerWindow is how much of each end of a transcript is read.
	sessionOwnerWindow = 1 << 20
)

const uuidPattern = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"

var (
	uuidForm        = regexp.MustCompile("^" + uuidPattern + "$")
	moveKeyForm     = regexp.MustCompile("^login:(" + uuidPattern + "):(" + uuidPattern + ")>login:(" + uuidPattern + "):(" + uuidPattern + ")$")
	sessionOwnerVia = regexp.MustCompile("^[a-z0-9_-]{1,32}$")
)

// AccountParty is the pair upstream compares: the provider account and the
// organization it is signed in to. Both are lower-case UUIDs.
type AccountParty struct {
	Account, Organization string
}

// AccountMove is a directed move of a conversation from the party it started
// as to the login it would continue under.
type AccountMove struct {
	From, To AccountParty
}

// SameOrganization reports whether the move stays inside one organization,
// the only kind a persistent approval was observed to be offered for.
func (m AccountMove) SameOrganization() bool {
	return m.From.Organization == m.To.Organization
}

// NewAccountParty normalizes a pair of identifiers; false unless both are UUIDs.
func NewAccountParty(account, organization string) (AccountParty, bool) {
	if !uuidForm.MatchString(account) || !uuidForm.MatchString(organization) {
		return AccountParty{}, false
	}
	return AccountParty{Account: strings.ToLower(account), Organization: strings.ToLower(organization)}, true
}

// AccountPartyFromIdentity builds the party from a snapshot's identity record
// (ParseOAuthAccountIdentity); false when it lacks an organization or either
// identifier is not a UUID.
func AccountPartyFromIdentity(identity OAuthAccountIdentity) (AccountParty, bool) {
	return NewAccountParty(identity.User, identity.Organization)
}

// Key is upstream's approvedAccountMoves key for the move; false when either
// party is not a normalized pair.
func (m AccountMove) Key() (string, bool) {
	from, okFrom := NewAccountParty(m.From.Account, m.From.Organization)
	to, okTo := NewAccountParty(m.To.Account, m.To.Organization)
	if !okFrom || !okTo {
		return "", false
	}
	return partyKey(from) + ">" + partyKey(to), true
}

func partyKey(p AccountParty) string { return "login:" + p.Account + ":" + p.Organization }

// AccountMoveApprovals is one reading of /approvedAccountMoves. When Known is
// false the shape was not the observed one (or the file was unreadable) and
// nothing else is meaningful.
type AccountMoveApprovals struct {
	Known bool
	moves map[string]AccountMove
}

// Approved reports whether the directed move has a persistent approval. It is
// false for a move that is not well formed and whenever the reading is unknown;
// check Known first.
func (a AccountMoveApprovals) Approved(m AccountMove) bool {
	key, ok := m.Key()
	if !ok || !a.Known {
		return false
	}
	_, found := a.moves[key]
	return found
}

// Moves lists the approved moves in a fixed order.
func (a AccountMoveApprovals) Moves() []AccountMove {
	keys := make([]string, 0, len(a.moves))
	for key := range a.moves {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	moves := make([]AccountMove, 0, len(keys))
	for _, key := range keys {
		moves = append(moves, a.moves[key])
	}
	return moves
}

// ReadAccountMoveApprovals reads /approvedAccountMoves of the .claude.json at
// path. A missing file or key is a known empty set. Anything else that is not
// an object of well-formed keys with the value true (an unreadable or oversize
// file, a symlink, a document that does not parse) is unknown. The reading
// carries no key, identifier or file content, and so does nothing it returns.
func ReadAccountMoveApprovals(path string) AccountMoveApprovals {
	data, state := readRegularFileLimited(path, accountMovesFileLimit)
	switch state {
	case fileAbsent:
		return AccountMoveApprovals{Known: true}
	case fileUnreadable:
		return AccountMoveApprovals{}
	}
	defer clear(data)
	// A document that is not an object is a changed shape, not an empty one.
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' {
		return AccountMoveApprovals{}
	}
	raw, found, err := patch.GetPointer(data, AccountMovesPointer)
	if err != nil {
		return AccountMoveApprovals{}
	}
	if !found {
		return AccountMoveApprovals{Known: true}
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return AccountMoveApprovals{}
	}
	moves := make(map[string]AccountMove, len(entries))
	for key, value := range entries {
		match := moveKeyForm.FindStringSubmatch(key)
		if match == nil || string(bytes.TrimSpace(value)) != "true" {
			return AccountMoveApprovals{}
		}
		from, _ := NewAccountParty(match[1], match[2])
		to, _ := NewAccountParty(match[3], match[4])
		move := AccountMove{From: from, To: to}
		normalized, _ := move.Key()
		moves[normalized] = move
	}
	return AccountMoveApprovals{Known: true, moves: moves}
}

// SessionOwner is the login a conversation started as.
type SessionOwner struct {
	Party AccountParty
	// Via is how that login was made; upstream writes "login" for an
	// account sign-in.
	Via string
}

// ReadSessionOwner returns the owner a conversation transcript
// (projects/<project>/<sessionId>.jsonl) records. It reads at most the last and
// the first 1 MiB, takes the last session-owner line of the tail, else of the
// head, and decodes only its type, accountUuid, organizationUuid and via. False
// when the file is unreadable, has no such line, or the winning line is not in
// the observed form.
func ReadSessionOwner(path string) (SessionOwner, bool) {
	head, tail, whole, ok := readTranscriptWindows(path, sessionOwnerWindow)
	if !ok {
		return SessionOwner{}, false
	}
	defer clear(head)
	defer clear(tail)
	defer clear(whole)
	for _, window := range [][]byte{whole, tail, head} {
		if line := lastOwnerLine(window); line != nil {
			return decodeOwnerLine(line)
		}
	}
	return SessionOwner{}, false
}

var sessionOwnerMarker = []byte(`"session-owner"`)

func lastOwnerLine(window []byte) []byte {
	for rest := window; len(rest) > 0; {
		end := bytes.LastIndexByte(rest, '\n')
		line := rest[end+1:]
		if end < 0 {
			rest = nil
		} else {
			rest = rest[:end]
		}
		if bytes.Contains(line, sessionOwnerMarker) && ownerLineType(line) {
			return line
		}
	}
	return nil
}

func ownerLineType(line []byte) bool {
	var probe struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(line, &probe) == nil && probe.Type == "session-owner"
}

func decodeOwnerLine(line []byte) (SessionOwner, bool) {
	var fields struct {
		Account      string `json:"accountUuid"`
		Organization string `json:"organizationUuid"`
		Via          string `json:"via"`
	}
	if json.Unmarshal(line, &fields) != nil || !sessionOwnerVia.MatchString(fields.Via) {
		return SessionOwner{}, false
	}
	party, ok := NewAccountParty(fields.Account, fields.Organization)
	if !ok {
		return SessionOwner{}, false
	}
	return SessionOwner{Party: party, Via: fields.Via}, true
}

type fileState int

const (
	fileRead fileState = iota
	fileAbsent
	fileUnreadable
)

// openRegularFile opens path without following a final symlink and requires a
// regular file.
func openRegularFile(path string) (*os.File, os.FileInfo, fileState) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil, fileAbsent
		}
		return nil, nil, fileUnreadable
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fileUnreadable
	}
	return f, info, fileRead
}

func readRegularFileLimited(path string, limit int64) ([]byte, fileState) {
	f, info, state := openRegularFile(path)
	if state != fileRead {
		return nil, state
	}
	defer f.Close()
	if info.Size() > limit {
		return nil, fileUnreadable
	}
	data := make([]byte, info.Size()+1)
	n, err := f.ReadAt(data, 0)
	if (err != nil && n == 0 && info.Size() > 0) || int64(n) > limit {
		clear(data)
		return nil, fileUnreadable
	}
	return data[:n], fileRead
}

// readTranscriptWindows reads a whole file of at most two windows, else its
// first and last window with the partial line at each cut dropped.
func readTranscriptWindows(path string, window int64) (head, tail, whole []byte, ok bool) {
	f, info, state := openRegularFile(path)
	if state != fileRead {
		return nil, nil, nil, false
	}
	defer f.Close()
	size := info.Size()
	read := func(offset, length int64) []byte {
		buf := make([]byte, length)
		n, _ := f.ReadAt(buf, offset)
		return buf[:n]
	}
	if size <= 2*window {
		return nil, nil, read(0, size), true
	}
	head = read(0, window)
	if cut := bytes.LastIndexByte(head, '\n'); cut >= 0 {
		head = head[:cut]
	} else {
		head = nil
	}
	tail = read(size-window, window)
	if cut := bytes.IndexByte(tail, '\n'); cut >= 0 {
		tail = tail[cut+1:]
	} else {
		tail = nil
	}
	return head, tail, nil, true
}
