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
	"unicode"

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
				if len(n.Names) != 1 || n.Names[0].Name != "messages" || len(n.Values) != 1 {
					return true
				}
				for _, entry := range n.Values[0].(*ast.CompositeLit).Elts {
					if pair, ok := entry.(*ast.KeyValueExpr).Value.(*ast.CompositeLit); ok && len(pair.Elts) == 2 {
						mark(english, pair.Elts[0])
						mark(japanese, pair.Elts[1])
					}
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
	// A Japanese sentence that ends with 。 takes no separator after it.
	if got := (&App{Japanese: true}).joinParts("説明です。", "時刻", "出典"); got != "説明です。時刻、出典" {
		t.Errorf("joinParts = %q", got)
	}
}

// testSeparator is the separator between items in the given language, written
// out so that a test does not take its expectation from the implementation.
func testSeparator(japanese bool) string {
	if japanese {
		return "、"
	}
	return " · "
}
