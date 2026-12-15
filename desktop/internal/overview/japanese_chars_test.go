package overview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"golang.org/x/text/width"
)

// TestDesktopJapaneseHasNoAmbiguousCharacters enforces docs/L10N-JA.md 使える文字
// over the Desktop source: no East Asian Ambiguous character (the middle dot,
// the ellipsis, arrows, the multiplication sign and the like) in any string or
// rune literal outside an English position. English positions are the first
// argument of a two-argument text or tr call and the first element of a pair in
// the messages catalog; every other literal may reach a Japanese render, so the
// scan is by syntax and does not guess which ones do. The scan does not see
// Japanese text that code builds from non-literal parts.
func TestDesktopJapaneseHasNoAmbiguousCharacters(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	japaneseLiterals := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		english, japanese := map[*ast.BasicLit]bool{}, map[*ast.BasicLit]bool{}
		mark := func(set map[*ast.BasicLit]bool, n ast.Node) {
			ast.Inspect(n, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					set[lit] = true
				}
				return true
			})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if isTextCall(n.Fun) && len(n.Args) == 2 {
					mark(english, n.Args[0])
					mark(japanese, n.Args[1])
				}
			case *ast.ValueSpec:
				if filepath.Base(path) != "i18n.go" || len(n.Names) != 1 || n.Names[0].Name != "messages" || len(n.Values) != 1 {
					return true
				}
				catalog, ok := n.Values[0].(*ast.CompositeLit)
				if !ok {
					t.Fatalf("%s: messages is not a composite literal", fset.Position(n.Pos()))
				}
				for _, entry := range catalog.Elts {
					kv, ok := entry.(*ast.KeyValueExpr)
					if !ok {
						t.Fatalf("%s: a messages entry is not a key and a pair", fset.Position(entry.Pos()))
					}
					pair, ok := kv.Value.(*ast.CompositeLit)
					if !ok || len(pair.Elts) != 2 {
						t.Fatalf("%s: a messages value is not an English and Japanese pair", fset.Position(kv.Pos()))
					}
					mark(english, pair.Elts[0])
					mark(japanese, pair.Elts[1])
				}
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || (lit.Kind != token.STRING && lit.Kind != token.CHAR) || english[lit] {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if japanese[lit] || hasJapanese(value) {
				japaneseLiterals++
			}
			for _, r := range value {
				if width.LookupRune(r).Kind() == width.EastAsianAmbiguous {
					t.Errorf("%s: %s holds the East Asian Ambiguous character %q (docs/L10N-JA.md 使える文字: use the 代替表記)", fset.Position(lit.Pos()), lit.Value, r)
					break
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if japaneseLiterals < len(messages) {
		t.Fatalf("scanned %d Japanese literals for %d catalog entries: the walk or the detection broke", japaneseLiterals, len(messages))
	}
}

// isTextCall reports whether fun names a two-language text function: the
// text methods and the tr closures of the windows.
func isTextCall(fun ast.Expr) bool {
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun.Name == "text" || fun.Name == "tr"
	case *ast.SelectorExpr:
		return fun.Sel.Name == "text"
	}
	return false
}

func isStringLit(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Kind == token.STRING
}

func hasJapanese(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}

func TestJapaneseDurationsAndJoinsFollowTheStyle(t *testing.T) {
	for _, tc := range []struct{ duration, want string }{
		{"2h12m", "2 時間 12 分"}, {"3d4h", "3 日 4 時間"}, {"59m", "59 分"}, {"1h", "1 時間"},
	} {
		if got := japaneseResetDuration(tc.duration); got != tc.want {
			t.Errorf("japaneseResetDuration(%q) = %q, want %q", tc.duration, got, tc.want)
		}
	}
	english := &App{}
	if got := english.joinParts("A.", "B", "C"); got != "A. · B · C" || english.previousValue("52%") != "Prev.52%" ||
		english.rangeSeparator() != " – " || english.missingValue() != "—" || english.listSeparator() != " · " {
		t.Errorf("English marks changed: %q", got)
	}
	japanese := &App{Japanese: true}
	if japanese.rangeSeparator() != " から " || japanese.missingValue() != "-" {
		t.Errorf("Japanese marks changed: range %q, missing %q", japanese.rangeSeparator(), japanese.missingValue())
	}
	// A Japanese sentence that ends with 。 takes no separator after it.
	if got := (&App{Japanese: true}).joinParts("説明です。", "時刻", "出典"); got != "説明です。時刻、出典" {
		t.Errorf("joinParts = %q", got)
	}
}

// testListSeparator joins the nouns of one item in the given language.
func testListSeparator(japanese bool) string {
	if japanese {
		return "・"
	}
	return " · "
}

// testSeparator is the separator between items in the given language, written
// out so that a test does not take its expectation from the implementation.
func testSeparator(japanese bool) string {
	if japanese {
		return "、"
	}
	return " · "
}

func TestPreviousItemsTakeNoSeparatorAfterTheJapaneseSentence(t *testing.T) {
	a := testApp()
	a.Japanese = true
	row := Account{Tool: "claude", Name: "main", Usage: &Reading{Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 40, ResetsAt: testNow.Add(-time.Hour)}}}}
	reset := testNow.Add(-time.Hour).Local()
	want := "記録上のリセット時刻を過ぎました。現在の残量は不明です。詳細で記録の日時とリセット日時を確認できます。5h: 前回の記録 40%、記録上のリセット " +
		reset.Format("2006-01-02 15:04") + " " + string([]rune("日月火水木金土")[reset.Weekday()])
	var sentences []string
	for _, item := range a.previousItems(row, testNow, true) {
		sentences = append(sentences, item.write(exactForm))
	}
	// The hint ends with 。, so the window follows it directly; each item is a sentence.
	if got := a.sentences(sentences...); got != want+"。" {
		t.Errorf("previous items = %q, want %q", got, want+"。")
	}
}

// testItemSlash is the mark between items that English joins with a slash.
func testItemSlash(japanese bool) string {
	if japanese {
		return "、"
	}
	return " / "
}

func TestJapaneseSentencesAreFollowedWithoutASeparator(t *testing.T) {
	a := testApp()
	a.live, a.Japanese = true, true
	// A stale saved login with a shared login whose deadline is unverified for a
	// reason: the reason is a sentence, and the checked time follows it directly.
	row := Account{
		Tool: "claude", Name: "main", Credential: "stale", ReloginWarningStore: reloginWarningSavedCredential,
		SharedConfigLoginAt: testNow.Add(-time.Hour), SavedAuthObservedAt: testNow.Add(-time.Minute),
		SharedLoginObservation: &claudeLoginObservation{State: "unverified", Reason: claudeLoginClockReversed},
	}
	_, description, _ := a.quotaAuthText(row, exactForm)
	want := "古い保存認証、保存済み認証の期限目安なし、共有実行用認証の更新日時、" + testNow.Add(-time.Hour).Local().Format("2006-01-02 15:04") +
		"、共有実行用認証の期限は未確認、確認中にシステムの時刻が戻りました。保存済み認証の確認時刻: " +
		testNow.Add(-time.Minute).Local().Format("2006-01-02 15:04:05") + "、実行中のセッションの認証状態は不明"
	if description != want {
		t.Errorf("quotaAuthText = %q, want %q", description, want)
	}

	// A switch that stopped for a reason: the reason ends with 。, so the scope
	// follows it directly, and the scope joins its words with ・.
	target := switchTarget{Tool: "codex", Account: "side", Mode: switchShared, Restart: true}
	a.switchResult = &switchOutcome{Target: target, ErrorCode: "codex_turn_wait_timeout"}
	view := ui.NewTester(a.View, 360, 500)
	const summary = "前回の切替、codex / side、切り替えを中止しました。Codex のターンが完了したら、もう一度お試しください。グローバル・共有モード"
	if _, ok := view.AccessByRole(ui.RoleStatus, summary); !ok {
		t.Errorf("the switch summary %q is missing", summary)
	}
}
