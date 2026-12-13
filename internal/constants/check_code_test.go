package constants

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestCheckCodesListsEveryCheckConstant reads this package's source: every
// Check-named or CheckCode-typed constant must appear in checkCodes, the list
// CheckCode.Tokens and so the schema's check_code enum come from. The type
// alone cannot hold that, since a new constant compiles whether or not the
// list names it.
func TestCheckCodesListsEveryCheckConstant(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checkName := regexp.MustCompile(`^Check[A-Z]`)
	var declared, listed []string
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range value.Names {
					var initial ast.Expr
					if i < len(value.Values) {
						initial = value.Values[i]
					}
					switch {
					case gen.Tok == token.CONST && (checkName.MatchString(ident.Name) || isCheckCodeType(value.Type, initial)):
						declared = append(declared, ident.Name)
					case gen.Tok == token.VAR && ident.Name == "checkCodes" && i < len(value.Values):
						list, ok := value.Values[i].(*ast.CompositeLit)
						if !ok {
							t.Fatal("checkCodes is not a composite literal")
						}
						for _, element := range list.Elts {
							if id, ok := element.(*ast.Ident); ok {
								listed = append(listed, id.Name)
							}
						}
					}
				}
			}
		}
	}
	if len(declared) == 0 || len(listed) == 0 {
		t.Fatalf("found %d check-code constants and %d listed codes", len(declared), len(listed))
	}
	for _, name := range declared {
		if !slices.Contains(listed, name) {
			t.Errorf("%s is not in checkCodes", name)
		}
	}
	if len(listed) != len(declared) {
		t.Errorf("checkCodes lists %d names for %d check-code constants", len(listed), len(declared))
	}
}

// isCheckCodeType reports whether a constant is typed CheckCode: declared with
// the type CheckCode, parenthesized or not, or valued CheckCode(...).
func isCheckCodeType(declared, initial ast.Expr) bool {
	isCheckCode := func(e ast.Expr) bool {
		for {
			paren, ok := e.(*ast.ParenExpr)
			if !ok {
				break
			}
			e = paren.X
		}
		ident, ok := e.(*ast.Ident)
		return ok && ident.Name == "CheckCode"
	}
	if declared != nil && isCheckCode(declared) {
		return true
	}
	call, ok := initial.(*ast.CallExpr)
	return ok && isCheckCode(call.Fun)
}
