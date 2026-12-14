package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The writer's contract: it only adds true members to /approvedAccountMoves,
// keeps every other byte, and writes nothing when the reading is unknown.
func TestAddAccountMoveApprovals(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	main2 := partyOf(t, acctMain2, orgShared)
	side := partyOf(t, acctSide, orgOther)
	toMain2 := AccountMove{From: main, To: main2}
	back := AccountMove{From: main2, To: main}
	toSide := AccountMove{From: main, To: side}

	cases := []struct {
		name    string
		content string
		moves   []AccountMove
		added   []AccountMove
		want    string // the whole file after the call
	}{
		{
			name:    "creates the member and keeps the rest byte for byte",
			content: "{\n  \"theme\": \"dark\",\n  \"numStartups\": 12345678901234567890\n}\n",
			moves:   []AccountMove{toMain2, back},
			added:   []AccountMove{toMain2, back},
		},
		{
			name:    "adds beside an existing approval",
			content: "{\"approvedAccountMoves\":{\"" + keyMainToSide + "\":true},\"theme\":\"dark\"}",
			moves:   []AccountMove{toSide, toMain2},
			added:   []AccountMove{toMain2},
		},
		{
			name:    "an approved move writes nothing",
			content: "{\"approvedAccountMoves\":{\"" + keyMainToMain2 + "\":true}}",
			moves:   []AccountMove{toMain2},
			want:    "{\"approvedAccountMoves\":{\"" + keyMainToMain2 + "\":true}}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempFile(t, ".claude.json", tc.content)
			added, err := AddAccountMoveApprovals(path, tc.moves)
			if err != nil {
				t.Fatalf("AddAccountMoveApprovals: %v", err)
			}
			if len(added) != len(tc.added) {
				t.Fatalf("added = %v, want %v", added, tc.added)
			}
			got, _ := os.ReadFile(path)
			if tc.want != "" && string(got) != tc.want {
				t.Fatalf("file = %s, want %s", got, tc.want)
			}
			approvals := ReadAccountMoveApprovals(path)
			if !approvals.Known {
				t.Fatalf("reading after the write is unknown: %s", got)
			}
			for _, move := range tc.moves {
				if !approvals.Approved(move) {
					t.Errorf("move %v not approved after the write", move)
				}
			}
			if before, after := decodeOrFail(t, []byte(tc.content)), decodeOrFail(t, got); !equalJSON(before, after) {
				t.Errorf("other members changed: before %v after %v", before, after)
			}
			if strings.Contains(tc.content, "12345678901234567890") && !bytes.Contains(got, []byte("\"numStartups\": 12345678901234567890")) {
				t.Errorf("bytes outside the member changed: %s", got)
			}
		})
	}
}

func decodeOrFail(t *testing.T, data []byte) map[string]any {
	t.Helper()
	doc, ok := decodeWithoutAccountMoves(data)
	if !ok {
		t.Fatalf("cannot decode %s", data)
	}
	return doc
}

func equalJSON(a, b map[string]any) bool {
	return len(a) == len(b) && func() bool {
		for k, v := range a {
			if w, ok := b[k]; !ok || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	}()
}

func jsonEqual(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return bytes.Equal(ab, bb)
}

func TestAddAccountMoveApprovalsRefusesUnknownShapes(t *testing.T) {
	toMain2 := AccountMove{From: partyOf(t, acctMain, orgShared), To: partyOf(t, acctMain2, orgShared)}
	for name, content := range map[string]string{
		"a false approval":      "{\"approvedAccountMoves\":{\"" + keyMainToSide + "\":false}}",
		"a malformed key":       "{\"approvedAccountMoves\":{\"login:x>login:y\":true}}",
		"not an object":         "{\"approvedAccountMoves\":[]}",
		"a document not object": "[]",
		"not JSON":              "{",
		"an empty file":         "",
		"duplicate members":     "{\"theme\":1,\"theme\":2}",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeTempFile(t, ".claude.json", content)
			if _, err := AddAccountMoveApprovals(path, []AccountMove{toMain2}); !errors.Is(err, ErrAccountMovesUnknown) {
				t.Fatalf("err = %v, want ErrAccountMovesUnknown", err)
			}
			if got, _ := os.ReadFile(path); string(got) != content {
				t.Fatalf("file changed to %s", got)
			}
		})
	}
	for name, path := range unreadablePaths(t, "{}") {
		t.Run(name, func(t *testing.T) {
			if _, err := AddAccountMoveApprovals(path, []AccountMove{toMain2}); !errors.Is(err, ErrAccountMovesUnknown) {
				t.Fatalf("err = %v, want ErrAccountMovesUnknown", err)
			}
		})
	}
	t.Run("a symlink is left a symlink", func(t *testing.T) {
		paths := unreadablePaths(t, "{}")
		if info, err := os.Lstat(paths["symlink"]); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink replaced: %v", err)
		}
	})
	t.Run("a missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ".claude.json")
		if _, err := AddAccountMoveApprovals(path, []AccountMove{toMain2}); !errors.Is(err, ErrAccountMovesNoConfig) {
			t.Fatalf("err = %v, want ErrAccountMovesNoConfig", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("a file was created: %v", err)
		}
	})
	t.Run("a malformed move", func(t *testing.T) {
		path := writeTempFile(t, ".claude.json", "{}")
		bad := AccountMove{From: AccountParty{Account: "x", Organization: orgShared}, To: toMain2.To}
		if _, err := AddAccountMoveApprovals(path, []AccountMove{bad}); !errors.Is(err, ErrAccountMovesUnknown) {
			t.Fatalf("err = %v, want ErrAccountMovesUnknown", err)
		}
		if got, _ := os.ReadFile(path); string(got) != "{}" {
			t.Fatalf("file changed to %s", got)
		}
	})
}

// A plan made before the lock is not what is written: the file is read again,
// so an approval and a member another writer added since are kept.
func TestAddAccountMoveApprovalsReadsAgain(t *testing.T) {
	main := partyOf(t, acctMain, orgShared)
	main2 := partyOf(t, acctMain2, orgShared)
	side := partyOf(t, acctSide, orgOther)
	path := writeTempFile(t, ".claude.json", "{}")
	if plan := ReadAccountMoveApprovals(path); !plan.Known || len(plan.Moves()) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	later := "{\"approvedAccountMoves\":{\"" + keyMainToSide + "\":true},\"tipsHistory\":{\"a\":1}}"
	if err := os.WriteFile(path, []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	added, err := AddAccountMoveApprovals(path, []AccountMove{{From: main, To: side}, {From: main, To: main2}})
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 1 || added[0].To != main2 {
		t.Fatalf("added = %v, want only main -> main2", added)
	}
	got, _ := os.ReadFile(path)
	approvals := ReadAccountMoveApprovals(path)
	if !approvals.Approved(AccountMove{From: main, To: side}) || !bytes.Contains(got, []byte("tipsHistory")) {
		t.Fatalf("the other writer's content was lost: %s", got)
	}
}
