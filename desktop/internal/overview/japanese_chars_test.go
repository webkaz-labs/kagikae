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
// the ellipsis, arrows, the multiplication sign and the like) in a Japanese
// string. The scan is by syntax, so it sees what a.text(en, ja) writes directly
// and what the messages catalog holds. A literal counts as Japanese when it is
// the second argument of a two-argument text call, the second element of a
// catalog pair, or holds kana or CJK ideographs. A bare middle-dot literal
// outside an English position is a code-built separator that a Japanese render
// would reuse, so it fails too: build it with a.separator() instead.
func TestDesktopJapaneseHasNoAmbiguousCharacters(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	checked := 0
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
			case *ast.CompositeLit:
				if len(n.Elts) == 2 && isStringLit(n.Elts[0]) && isStringLit(n.Elts[1]) && filepath.Base(path) == "i18n.go" {
					mark(english, n.Elts[0])
					mark(japanese, n.Elts[1])
				}
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if english[lit] {
				return true
			}
			if japanese[lit] || hasJapanese(value) {
				checked++
			}
			for _, r := range value {
				if width.LookupRune(r).Kind() == width.EastAsianAmbiguous {
					t.Errorf("%s: %q holds the East Asian Ambiguous character %q (docs/L10N-JA.md 使える文字: use the 代替表記)", fset.Position(lit.Pos()), value, r)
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
	if checked < 500 {
		t.Fatalf("scanned only %d Japanese strings: the walk or the detection broke", checked)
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

func TestJapaneseJoinsAndDurationsFollowTheStyle(t *testing.T) {
	for _, tc := range []struct{ duration, want string }{
		{"2h12m", "2 時間 12 分"}, {"3d4h", "3 日 4 時間"}, {"59m", "59 分"}, {"1h", "1 時間"},
	} {
		if got := japaneseResetDuration(tc.duration); got != tc.want {
			t.Errorf("japaneseResetDuration(%q) = %q, want %q", tc.duration, got, tc.want)
		}
	}
	for _, tc := range []struct {
		japanese                                     bool
		separator, rangeSeparator, missing, previous string
	}{
		{false, " · ", " – ", "—", "Prev.52%"},
		{true, "、", " から ", "-", "前回 52%"},
	} {
		a := &App{Japanese: tc.japanese}
		if a.separator() != tc.separator || a.text("rangeSeparator") != tc.rangeSeparator ||
			a.text("missingValue") != tc.missing || a.previousValue("52%") != tc.previous {
			t.Errorf("japanese=%v: separator %q, range %q, missing %q, previous %q", tc.japanese,
				a.separator(), a.text("rangeSeparator"), a.text("missingValue"), a.previousValue("52%"))
		}
	}
}
