package codex

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The Desktop module cannot import this one, so its copy of the renewal limit
// is read from its source and held to the value the CLI's guard uses.
func TestDesktopRenewalTimesMatchTheCLI(t *testing.T) {
	source := filepath.Join("..", "..", "..", "desktop", "internal", "runner", "stdin_renewal.go")
	file, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var limit time.Duration
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if ok && len(spec.Names) == 1 && spec.Names[0].Name == "renewalLimit" && len(spec.Values) == 1 {
			limit, _ = durationLiteral(spec.Values[0])
		}
		return true
	})
	if limit != codexRenewalLimit {
		t.Fatalf("Desktop stops a process after %v; the CLI guard after %v", limit, codexRenewalLimit)
	}
	if limit < 2*RenewalAnswerTimeout {
		t.Fatalf("the limit %v leaves too little past the provider's %v", limit, RenewalAnswerTimeout)
	}
}

// durationLiteral reads "N * time.Unit".
func durationLiteral(expr ast.Expr) (time.Duration, bool) {
	product, ok := expr.(*ast.BinaryExpr)
	if !ok || product.Op != token.MUL {
		return 0, false
	}
	count, ok := product.X.(*ast.BasicLit)
	unit, isUnit := product.Y.(*ast.SelectorExpr)
	if !ok || !isUnit || count.Kind != token.INT {
		return 0, false
	}
	n, err := strconv.Atoi(count.Value)
	if err != nil {
		return 0, false
	}
	units := map[string]time.Duration{"Second": time.Second, "Minute": time.Minute}
	d, ok := units[unit.Sel.Name]
	return time.Duration(n) * d, ok
}
