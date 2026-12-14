package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fictional identifiers: the same-organization pair is main and main2, the
// other organization's account is side.
const (
	acctMain       = "11111111-1111-4111-8111-111111111111"
	acctMain2      = "22222222-2222-4222-8222-222222222222"
	acctSide       = "33333333-3333-4333-8333-333333333333"
	orgShared      = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	orgOther       = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	keyMainToSide  = "login:" + acctMain + ":" + orgShared + ">login:" + acctSide + ":" + orgOther
	keyMainToMain2 = "login:" + acctMain + ":" + orgShared + ">login:" + acctMain2 + ":" + orgShared
)

func writeClaudeJSON(t *testing.T, doc string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func partyOf(t *testing.T, account, org string) AccountParty {
	t.Helper()
	party, ok := NewAccountParty(account, org)
	if !ok {
		t.Fatalf("NewAccountParty(%q, %q) = false", account, org)
	}
	return party
}

func TestReadAccountMoveApprovals(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	main2 := partyOf(t, acctMain2, orgShared)
	side := partyOf(t, acctSide, orgOther)

	t.Run("reads the keys Claude Code wrote and ignores every other key", func(t *testing.T) {
		doc := `{"numStartups":3,"oauthAccount":{"accountUuid":"` + acctMain + `"},
"knownAccounts":{"` + acctSide + `":{"emailAddress":"you@example.com"}},
"projects":{"/code/main-app":{"approvedAccountMoves":{"` + keyMainToSide + `":true}}},
"approvedAccountMovesX":{"` + keyMainToSide + `":true},
"approvedAccountMoves":{"` + keyMainToMain2 + `":true,"` + keyMainToSide + `":true}}`
		got := ReadAccountMoveApprovals(writeClaudeJSON(t, doc))
		if !got.Known {
			t.Fatal("a file in the observed form read as unknown")
		}
		if len(got.Moves()) != 2 {
			t.Fatalf("moves = %v, want two", got.Moves())
		}
		for _, move := range []AccountMove{{main, main2}, {main, side}} {
			if !got.Approved(move) {
				t.Errorf("%v is approved in the file but reads as not approved", move)
			}
		}
		// A key is directed: the reverse of an approved move is another key.
		for _, move := range []AccountMove{{main2, main}, {side, main}, {main2, side}, {main, main}} {
			if got.Approved(move) {
				t.Errorf("%v has no key but reads as approved", move)
			}
		}
	})

	t.Run("an absent key or file is a known empty set", func(t *testing.T) {
		for name, path := range map[string]string{
			"no key":  writeClaudeJSON(t, `{"projects":{}}`),
			"no file": filepath.Join(t.TempDir(), "absent.json"),
			"empty":   writeClaudeJSON(t, `{"approvedAccountMoves":{}}`),
		} {
			got := ReadAccountMoveApprovals(path)
			if !got.Known || len(got.Moves()) != 0 || got.Approved(AccountMove{main, side}) {
				t.Errorf("%s: got %+v, want a known empty set", name, got)
			}
		}
	})

	t.Run("normalizes upper-case identifiers", func(t *testing.T) {
		upper := "login:" + strings.ToUpper(acctMain) + ":" + strings.ToUpper(orgShared) +
			">login:" + strings.ToUpper(acctSide) + ":" + strings.ToUpper(orgOther)
		got := ReadAccountMoveApprovals(writeClaudeJSON(t, `{"approvedAccountMoves":{"`+upper+`":true}}`))
		if !got.Known || !got.Approved(AccountMove{main, side}) {
			t.Fatalf("got %+v, want main to side approved", got)
		}
	})

	for name, doc := range map[string]string{
		"value false":             `{"approvedAccountMoves":{"` + keyMainToSide + `":false}}`,
		"value string true":       `{"approvedAccountMoves":{"` + keyMainToSide + `":"true"}}`,
		"value object":            `{"approvedAccountMoves":{"` + keyMainToSide + `":{}}}`,
		"value null":              `{"approvedAccountMoves":{"` + keyMainToSide + `":null}}`,
		"key without the arrow":   `{"approvedAccountMoves":{"login:` + acctMain + ":" + orgShared + `":true}}`,
		"key with a non-uuid":     `{"approvedAccountMoves":{"login:main:` + orgShared + ">login:" + acctSide + ":" + orgOther + `":true}}`,
		"key with a prefix":       `{"approvedAccountMoves":{"x` + keyMainToSide + `":true}}`,
		"key with a suffix":       `{"approvedAccountMoves":{"` + keyMainToSide + `:extra":true}}`,
		"key with three parties":  `{"approvedAccountMoves":{"` + keyMainToSide + ">login:" + acctMain2 + ":" + orgShared + `":true}}`,
		"key with another scheme": `{"approvedAccountMoves":{"` + strings.ReplaceAll(keyMainToSide, "login:", "apikey:") + `":true}}`,
		"one bad key among good":  `{"approvedAccountMoves":{"` + keyMainToMain2 + `":true,"junk":true}}`,
		"array parent":            `{"approvedAccountMoves":[]}`,
		"null parent":             `{"approvedAccountMoves":null}`,
		"string parent":           `{"approvedAccountMoves":"yes"}`,
		"document is an array":    `[]`,
		"not json":                `{"approvedAccountMoves":`,
		"empty file":              ``,
	} {
		t.Run("unknown: "+name, func(t *testing.T) {
			got := ReadAccountMoveApprovals(writeClaudeJSON(t, doc))
			if got.Known || got.Approved(AccountMove{main, side}) || len(got.Moves()) != 0 {
				t.Fatalf("got %+v, want unknown", got)
			}
		})
	}

	t.Run("unknown: a symlink, a directory and an oversize file", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.json")
		if err := os.WriteFile(target, []byte(`{"approvedAccountMoves":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.json")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		big := filepath.Join(dir, "big.json")
		if err := os.WriteFile(big, []byte(`{"pad":"`+strings.Repeat("x", accountMovesFileLimit)+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{"symlink": link, "directory": dir, "oversize": big} {
			if got := ReadAccountMoveApprovals(path); got.Known {
				t.Errorf("%s read as known: %+v", name, got)
			}
		}
	})
}

func TestAccountMoveKey(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	side := partyOf(t, acctSide, orgOther)
	main2 := partyOf(t, acctMain2, orgShared)

	identity := ParseOAuthAccountIdentity([]byte(`{"accountUuid":"` + acctMain + `","emailAddress":"you@example.com","organizationUuid":"` + orgShared + `"}`))
	fromSnapshot, ok := AccountPartyFromIdentity(identity)
	if !ok || fromSnapshot != main {
		t.Fatalf("AccountPartyFromIdentity = %+v, %v; want %+v", fromSnapshot, ok, main)
	}
	if _, ok := AccountPartyFromIdentity(ParseOAuthAccountIdentity([]byte(`{"accountUuid":"` + acctMain + `","emailAddress":"you@example.com"}`))); ok {
		t.Error("an identity without an organization produced a party")
	}
	if _, ok := AccountPartyFromIdentity(OAuthAccountIdentity{User: "main", Organization: orgShared}); ok {
		t.Error("a non-UUID account produced a party")
	}

	key, ok := AccountMove{From: main, To: side}.Key()
	if !ok || key != keyMainToSide {
		t.Errorf("Key = %q, %v; want %q", key, ok, keyMainToSide)
	}
	if _, ok := (AccountMove{From: main, To: AccountParty{Account: acctSide}}).Key(); ok {
		t.Error("a move to a party without an organization produced a key")
	}
	if !(AccountMove{From: main, To: main2}).SameOrganization() || (AccountMove{From: main, To: side}).SameOrganization() {
		t.Error("SameOrganization does not follow the organization")
	}
}

// ownerLine is a session-owner row in the form Claude Code 2.1.346 writes.
func ownerLine(account, org string) string {
	line, _ := json.Marshal(map[string]string{
		"type": "session-owner", "accountUuid": account, "organizationUuid": org, "sessionId": "44444444-4444-4444-8444-444444444444", "via": "login",
	})
	return string(line)
}

func writeTranscript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "44444444-4444-4444-8444-444444444444.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadSessionOwner(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	side := partyOf(t, acctSide, orgOther)
	filler := strings.Repeat(`{"type":"assistant","message":"`+strings.Repeat("x", 1000)+`"}`+"\n", 3000) // about 3 MiB

	t.Run("takes the last owner line", func(t *testing.T) {
		path := writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+`{"type":"user"}`+"\n"+ownerLine(acctSide, orgOther)+"\n"+`{"type":"user"}`+"\n")
		got, ok := ReadSessionOwner(path)
		if !ok || got.Party != side || got.Via != "login" {
			t.Fatalf("got %+v, %v; want side via login", got, ok)
		}
	})
	t.Run("finds a line only in the head of a long transcript", func(t *testing.T) {
		got, ok := ReadSessionOwner(writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+filler))
		if !ok || got.Party != main {
			t.Fatalf("got %+v, %v; want main", got, ok)
		}
	})
	t.Run("prefers the tail of a long transcript", func(t *testing.T) {
		got, ok := ReadSessionOwner(writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+filler+ownerLine(acctSide, orgOther)+"\n"))
		if !ok || got.Party != side {
			t.Fatalf("got %+v, %v; want side", got, ok)
		}
	})
	t.Run("never decodes a line cut by a window edge", func(t *testing.T) {
		// The only owner line sits past both windows, in the middle.
		pad := strings.Repeat("y", 100)
		var b strings.Builder
		placed := false
		for b.Len() < 3<<20 {
			b.WriteString(`{"type":"user","message":"` + pad + `"}` + "\n")
			if !placed && b.Len() > 1<<20+500 {
				b.WriteString(ownerLine(acctMain, orgShared) + "\n")
				placed = true
			}
		}
		if got, ok := ReadSessionOwner(writeTranscript(t, b.String())); ok {
			t.Fatalf("an owner line outside both windows was read: %+v", got)
		}
	})
	t.Run("an owner marker inside another line is not an owner", func(t *testing.T) {
		quoted := `{"type":"user","message":"\"session-owner\" accountUuid ` + acctSide + `"}`
		got, ok := ReadSessionOwner(writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+quoted+"\n"))
		if !ok || got.Party != main {
			t.Fatalf("got %+v, %v; want main", got, ok)
		}
	})
	t.Run("a line that is not an object is not an owner line", func(t *testing.T) {
		got, ok := ReadSessionOwner(writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+`["session-owner"]`+"\n"))
		if !ok || got.Party != main {
			t.Fatalf("got %+v, %v; want main", got, ok)
		}
	})
	t.Run("a transcript without an owner has none", func(t *testing.T) {
		if got, ok := ReadSessionOwner(writeTranscript(t, `{"type":"user"}`+"\n")); ok {
			t.Fatalf("got %+v", got)
		}
	})
	for name, line := range map[string]string{
		"account not a uuid": `{"type":"session-owner","accountUuid":"main","organizationUuid":"` + orgShared + `","via":"login"}`,
		"no organization":    `{"type":"session-owner","accountUuid":"` + acctMain + `","via":"login"}`,
		"no via":             `{"type":"session-owner","accountUuid":"` + acctMain + `","organizationUuid":"` + orgShared + `"}`,
		"via not a token":    `{"type":"session-owner","accountUuid":"` + acctMain + `","organizationUuid":"` + orgShared + `","via":"Log In"}`,
		"account not string": `{"type":"session-owner","accountUuid":7,"organizationUuid":"` + orgShared + `","via":"login"}`,
	} {
		t.Run("unknown: "+name, func(t *testing.T) {
			// An earlier valid line must not stand in for an invalid latest one.
			path := writeTranscript(t, ownerLine(acctMain, orgShared)+"\n"+line+"\n")
			if got, ok := ReadSessionOwner(path); ok {
				t.Fatalf("got %+v, want unknown", got)
			}
		})
	}
	t.Run("unknown: a symlink, a directory and a missing file", func(t *testing.T) {
		dir := t.TempDir()
		target := writeTranscript(t, ownerLine(acctMain, orgShared)+"\n")
		link := filepath.Join(dir, "link.jsonl")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{"symlink": link, "directory": dir, "missing": filepath.Join(dir, "absent.jsonl")} {
			if got, ok := ReadSessionOwner(path); ok {
				t.Errorf("%s read an owner: %+v", name, got)
			}
		}
	})
}
