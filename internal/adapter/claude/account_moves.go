package claude

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

// Readers of Claude Code's account-move approvals (/approvedAccountMoves of
// .claude.json) and of a conversation's owner (session-owner lines of its
// transcript). Their shapes are upstream's and undocumented: docs/ADAPTERS.md
// § Verified Upstream Versions owns them and docs/SECURITY.md § Claude
// conversation owner and account-move approvals owns the read limits.
//
// A shape other than the observed one reads as unknown, never as "no
// approvals" or "no owner", so a changed upstream format is neither permission
// to continue nor a reason to refuse.

const (
	accountMovesPointer   = "/approvedAccountMoves"
	accountMovesFileLimit = 8 << 20
	// sessionOwnerWindow is how much of each end of a transcript is read.
	sessionOwnerWindow = 1 << 20
)

const uuidPattern = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

var (
	uuidForm        = regexp.MustCompile("^" + uuidPattern + "$")
	moveKeyForm     = regexp.MustCompile("^login:(" + uuidPattern + "):(" + uuidPattern + ")>login:(" + uuidPattern + "):(" + uuidPattern + ")$")
	sessionOwnerVia = regexp.MustCompile("^[a-z0-9_-]{1,32}$")
)

// AccountParty is the pair upstream compares: the provider account and the
// organization it is signed in to, as lower-case UUIDs.
type AccountParty struct {
	Account, Organization string
}

// AccountMove is a directed move of a conversation from the party it started
// as to the login it would continue under.
type AccountMove struct {
	From, To AccountParty
}

// SameOrganization reports whether the move stays inside one organization.
func (m AccountMove) SameOrganization() bool {
	return m.From.Organization == m.To.Organization
}

// NewAccountParty is false unless both identifiers are lower-case UUIDs.
func NewAccountParty(account, organization string) (AccountParty, bool) {
	if !uuidForm.MatchString(account) || !uuidForm.MatchString(organization) {
		return AccountParty{}, false
	}
	return AccountParty{Account: account, Organization: organization}, true
}

// AccountPartyFromIdentity builds the party from a snapshot's identity record
// (ParseOAuthAccountIdentity); false when it lacks an organization or either
// identifier is not a lower-case UUID.
func AccountPartyFromIdentity(identity OAuthAccountIdentity) (AccountParty, bool) {
	return NewAccountParty(identity.User, identity.Organization)
}

// Key is upstream's approvedAccountMoves key for the move; false when either
// party is not well formed.
func (m AccountMove) Key() (string, bool) {
	if _, ok := NewAccountParty(m.From.Account, m.From.Organization); !ok {
		return "", false
	}
	if _, ok := NewAccountParty(m.To.Account, m.To.Organization); !ok {
		return "", false
	}
	return "login:" + m.From.Account + ":" + m.From.Organization +
		">login:" + m.To.Account + ":" + m.To.Organization, true
}

// AccountMoveApprovals is one reading of /approvedAccountMoves. When Known is
// false the shape was not the observed one, or the file was unreadable, and
// nothing else is meaningful.
type AccountMoveApprovals struct {
	Known bool
	moves map[string]AccountMove
}

// Approved reports whether the directed move has a persistent approval. It is
// false for a move that is not well formed and whenever the reading is
// unknown; check Known first.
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
// file, a symlink, a document that is not an object) is unknown.
func ReadAccountMoveApprovals(path string) AccountMoveApprovals {
	data, _, state := readBoundedFile(path, accountMovesFileLimit)
	switch state {
	case fileAbsent:
		return AccountMoveApprovals{Known: true}
	case fileUnreadable:
		return AccountMoveApprovals{}
	}
	return ParseAccountMoveApprovals(data)
}

// ParseAccountMoveApprovals is ReadAccountMoveApprovals for the bytes of a
// .claude.json that exists.
func ParseAccountMoveApprovals(data []byte) AccountMoveApprovals {
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' {
		return AccountMoveApprovals{}
	}
	raw, found, err := patch.GetPointer(data, accountMovesPointer)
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
		moves[key] = AccountMove{
			From: AccountParty{Account: match[1], Organization: match[2]},
			To:   AccountParty{Account: match[3], Organization: match[4]},
		}
	}
	return AccountMoveApprovals{Known: true, moves: moves}
}

// IsAccountMoveKey reports whether key is a member name of the observed
// approvedAccountMoves form.
func IsAccountMoveKey(key string) bool {
	return moveKeyForm.MatchString(key)
}

// SessionOwner is the login a conversation started as.
type SessionOwner struct {
	Party AccountParty
	// Via is how that login was made; upstream writes "login" for an
	// account sign-in.
	Via string
}

// ReadSessionOwner returns the owner a conversation transcript
// (projects/<project>/<sessionId>.jsonl) records, from the last session-owner
// line of its last 1 MiB, else of its first 1 MiB. False when the file is
// unreadable, has no such line, or that line is not in the observed form.
func ReadSessionOwner(path string) (SessionOwner, bool) {
	windows, ok := readTranscriptWindows(path, sessionOwnerWindow)
	if !ok {
		return SessionOwner{}, false
	}
	for _, window := range windows {
		if owner, found, valid := lastSessionOwner(window); found {
			return owner, valid
		}
	}
	return SessionOwner{}, false
}

// ReadSessionCreator uses the first recorded owner for history grants. A later
// login may affect Claude's account choice but cannot grant access to the history.
func ReadSessionCreator(path, id string) (AccountParty, bool) {
	windows, ok := readTranscriptWindows(path, sessionOwnerWindow)
	if !ok {
		return AccountParty{}, false
	}
	for line := range bytes.SplitSeq(windows[len(windows)-1], []byte{'\n'}) {
		if !bytes.Contains(line, sessionOwnerMarker) {
			continue
		}
		var marker struct {
			Type string `json:"type"`
			ID   string `json:"sessionId"`
		}
		if json.Unmarshal(line, &marker) != nil {
			return AccountParty{}, false
		}
		if marker.Type != "session-owner" {
			continue
		}
		owner, _, valid := lastSessionOwner(line)
		return owner.Party, valid && owner.Via == "login" && marker.ID == id && id != ""
	}
	return AccountParty{}, false
}

var sessionOwnerMarker = []byte(`"session-owner"`)

// lastSessionOwner decodes the last session-owner line of window. found is
// whether there is one; valid whether it is in the observed form.
func lastSessionOwner(window []byte) (owner SessionOwner, found, valid bool) {
	for rest := window; len(rest) > 0; {
		end := bytes.LastIndexByte(rest, '\n')
		line := rest[end+1:]
		rest = rest[:max(end, 0)]
		if !bytes.Contains(line, sessionOwnerMarker) {
			continue
		}
		var fields struct {
			Type         string `json:"type"`
			Account      any    `json:"accountUuid"`
			Organization any    `json:"organizationUuid"`
			Via          any    `json:"via"`
		}
		if json.Unmarshal(line, &fields) != nil || fields.Type != "session-owner" {
			continue
		}
		account, _ := fields.Account.(string)
		organization, _ := fields.Organization.(string)
		via, _ := fields.Via.(string)
		party, ok := NewAccountParty(account, organization)
		if !ok || !sessionOwnerVia.MatchString(via) {
			return SessionOwner{}, true, false
		}
		return SessionOwner{Party: party, Via: via}, true, true
	}
	return SessionOwner{}, false, false
}

// readTranscriptWindows returns the file itself when it fits in two windows;
// otherwise its last and then its first window, each without the partial line
// at its cut. They come in the order to scan: the last owner line wins.
func readTranscriptWindows(path string, window int64) ([][]byte, bool) {
	f, info, state := openRegularFile(path)
	if state != fileRead {
		return nil, false
	}
	defer f.Close()
	size := info.Size()
	read := func(offset, length int64) []byte {
		buf := make([]byte, length)
		n, _ := f.ReadAt(buf, offset)
		return buf[:n]
	}
	if size <= 2*window {
		return [][]byte{read(0, size)}, true
	}
	head := read(0, window)
	head = head[:max(bytes.LastIndexByte(head, '\n'), 0)]
	tail := read(size-window, window)
	if cut := bytes.IndexByte(tail, '\n'); cut >= 0 {
		tail = tail[cut+1:]
	} else {
		tail = nil
	}
	return [][]byte{tail, head}, true
}
