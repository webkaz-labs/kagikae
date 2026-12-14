package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fictional identifiers: main and main2 share an organization, side does not.
const (
	acctMain       = "11111111-1111-4111-8111-111111111111"
	acctMain2      = "22222222-2222-4222-8222-222222222222"
	acctSide       = "33333333-3333-4333-8333-333333333333"
	orgShared      = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	orgOther       = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	keyMainToSide  = "login:" + acctMain + ":" + orgShared + ">login:" + acctSide + ":" + orgOther
	keyMainToMain2 = "login:" + acctMain + ":" + orgShared + ">login:" + acctMain2 + ":" + orgShared
)

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// unreadablePaths are a symlink to a valid file, a directory and a missing
// path, none of which a reader may take content from.
func unreadablePaths(t *testing.T, validContent string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte(validContent), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"symlink": link, "directory": dir}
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
		got := ReadAccountMoveApprovals(writeTempFile(t, ".claude.json", doc))
		if !got.Known || len(got.Moves()) != 2 {
			t.Fatalf("got %+v, want two known moves", got)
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
			"no key":  writeTempFile(t, ".claude.json", `{"projects":{}}`),
			"no file": filepath.Join(t.TempDir(), "absent.json"),
			"empty":   writeTempFile(t, ".claude.json", `{"approvedAccountMoves":{}}`),
		} {
			got := ReadAccountMoveApprovals(path)
			if !got.Known || len(got.Moves()) != 0 || got.Approved(AccountMove{main, side}) {
				t.Errorf("%s: got %+v, want a known empty set", name, got)
			}
		}
	})

	upper := strings.ToUpper(keyMainToSide)
	upper = strings.Replace(upper, "LOGIN:", "login:", 2)
	for name, doc := range map[string]string{
		"value false":             `{"approvedAccountMoves":{"` + keyMainToSide + `":false}}`,
		"value string true":       `{"approvedAccountMoves":{"` + keyMainToSide + `":"true"}}`,
		"value object":            `{"approvedAccountMoves":{"` + keyMainToSide + `":{}}}`,
		"value null":              `{"approvedAccountMoves":{"` + keyMainToSide + `":null}}`,
		"key without the arrow":   `{"approvedAccountMoves":{"login:` + acctMain + ":" + orgShared + `":true}}`,
		"key with a non-uuid":     `{"approvedAccountMoves":{"login:main:` + orgShared + ">login:" + acctSide + ":" + orgOther + `":true}}`,
		"key with upper-case hex": `{"approvedAccountMoves":{"` + upper + `":true}}`,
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
			got := ReadAccountMoveApprovals(writeTempFile(t, ".claude.json", doc))
			if got.Known || got.Approved(AccountMove{main, side}) || len(got.Moves()) != 0 {
				t.Fatalf("got %+v, want unknown", got)
			}
		})
	}

	t.Run("unknown: a symlink, a directory and an oversize file", func(t *testing.T) {
		paths := unreadablePaths(t, `{"approvedAccountMoves":{}}`)
		paths["oversize"] = writeTempFile(t, "big.json", `{"pad":"`+strings.Repeat("x", accountMovesFileLimit)+`"}`)
		for name, path := range paths {
			if got := ReadAccountMoveApprovals(path); got.Known {
				t.Errorf("%s read as known: %+v", name, got)
			}
		}
	})
}

func TestAccountPartyAndKey(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	main2 := partyOf(t, acctMain2, orgShared)
	side := partyOf(t, acctSide, orgOther)

	identity := func(doc string) (AccountParty, bool) {
		return AccountPartyFromIdentity(ParseOAuthAccountIdentity([]byte(doc)))
	}
	for name, tc := range map[string]struct {
		doc  string
		want bool
	}{
		"snapshot identity":       {`{"accountUuid":"` + acctMain + `","emailAddress":"you@example.com","organizationUuid":"` + orgShared + `"}`, true},
		"no organization":         {`{"accountUuid":"` + acctMain + `","emailAddress":"you@example.com"}`, false},
		"account not a uuid":      {`{"accountUuid":"main","emailAddress":"you@example.com","organizationUuid":"` + orgShared + `"}`, false},
		"upper-case organization": {`{"accountUuid":"` + acctMain + `","emailAddress":"you@example.com","organizationUuid":"` + strings.ToUpper(orgShared) + `"}`, false},
	} {
		got, ok := identity(tc.doc)
		if ok != tc.want || (ok && got != main) {
			t.Errorf("%s: got %+v, %v; want ok=%v", name, got, ok, tc.want)
		}
	}

	for name, tc := range map[string]struct {
		move    AccountMove
		wantKey string
		sameOrg bool
	}{
		"across organizations": {AccountMove{main, side}, keyMainToSide, false},
		"within one":           {AccountMove{main, main2}, keyMainToMain2, true},
		"no organization":      {AccountMove{main, AccountParty{Account: acctSide}}, "", false},
	} {
		key, _ := tc.move.Key()
		if key != tc.wantKey || tc.move.SameOrganization() != tc.sameOrg {
			t.Errorf("%s: Key = %q, SameOrganization = %v; want %q, %v", name, key, tc.move.SameOrganization(), tc.wantKey, tc.sameOrg)
		}
	}
}

// ownerLine is a session-owner row in the form Claude Code 2.1.346 writes.
func ownerLine(account, org string) string {
	line, _ := json.Marshal(map[string]string{
		"type": "session-owner", "accountUuid": account, "organizationUuid": org, "sessionId": "44444444-4444-4444-8444-444444444444", "via": "login",
	})
	return string(line)
}

func TestReadSessionOwner(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	side := partyOf(t, acctSide, orgOther)
	const name = "44444444-4444-4444-8444-444444444444.jsonl"
	filler := strings.Repeat(`{"type":"assistant","message":"`+strings.Repeat("x", 1000)+`"}`+"\n", 3000) // about 3 MiB
	user := `{"type":"user"}` + "\n"

	// The only owner line sits past both windows, in the middle.
	var middle strings.Builder
	placed := false
	for middle.Len() < 3<<20 {
		middle.WriteString(`{"type":"user","message":"` + strings.Repeat("y", 100) + `"}` + "\n")
		if !placed && middle.Len() > 1<<20+500 {
			middle.WriteString(ownerLine(acctMain, orgShared) + "\n")
			placed = true
		}
	}

	for name_, tc := range map[string]struct {
		transcript string
		want       AccountParty
		wantOK     bool
	}{
		"the last owner line wins":                {ownerLine(acctMain, orgShared) + "\n" + user + ownerLine(acctSide, orgOther) + "\n" + user, side, true},
		"a line only in the head of a long one":   {ownerLine(acctMain, orgShared) + "\n" + filler, main, true},
		"the tail of a long transcript":           {ownerLine(acctMain, orgShared) + "\n" + filler + ownerLine(acctSide, orgOther) + "\n", side, true},
		"a line outside both windows is not read": {middle.String(), AccountParty{}, false},
		"a marker inside another line":            {ownerLine(acctMain, orgShared) + "\n" + `{"type":"user","tag":"session-owner","accountUuid":"` + acctSide + `"}` + "\n", main, true},
		"a line that is not an object":            {ownerLine(acctMain, orgShared) + "\n" + `["session-owner"]` + "\n", main, true},
		"no owner line":                           {user, AccountParty{}, false},
		// An earlier valid line must not stand in for an invalid latest one.
		"account not a uuid":   {ownerLine(acctMain, orgShared) + "\n" + `{"type":"session-owner","accountUuid":"main","organizationUuid":"` + orgShared + `","via":"login"}` + "\n", AccountParty{}, false},
		"no organization":      {ownerLine(acctMain, orgShared) + "\n" + `{"type":"session-owner","accountUuid":"` + acctMain + `","via":"login"}` + "\n", AccountParty{}, false},
		"no via":               {ownerLine(acctMain, orgShared) + "\n" + `{"type":"session-owner","accountUuid":"` + acctMain + `","organizationUuid":"` + orgShared + `"}` + "\n", AccountParty{}, false},
		"via not a token":      {ownerLine(acctMain, orgShared) + "\n" + `{"type":"session-owner","accountUuid":"` + acctMain + `","organizationUuid":"` + orgShared + `","via":"Log In"}` + "\n", AccountParty{}, false},
		"account not a string": {ownerLine(acctMain, orgShared) + "\n" + `{"type":"session-owner","accountUuid":7,"organizationUuid":"` + orgShared + `","via":"login"}` + "\n", AccountParty{}, false},
	} {
		t.Run(name_, func(t *testing.T) {
			got, ok := ReadSessionOwner(writeTempFile(t, name, tc.transcript))
			if ok != tc.wantOK || (ok && (got.Party != tc.want || got.Via != "login")) {
				t.Fatalf("got %+v, %v; want %+v ok=%v", got, ok, tc.want, tc.wantOK)
			}
		})
	}

	t.Run("a symlink, a directory and a missing file have no owner", func(t *testing.T) {
		paths := unreadablePaths(t, ownerLine(acctMain, orgShared)+"\n")
		paths["missing"] = filepath.Join(t.TempDir(), "absent.jsonl")
		for name, path := range paths {
			if got, ok := ReadSessionOwner(path); ok {
				t.Errorf("%s read an owner: %+v", name, got)
			}
		}
	})
}
