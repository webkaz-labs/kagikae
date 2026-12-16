package runner

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// dirArgument is the position of the working directory among the arguments of
// each runner entry point that takes one apart from a Request.
var dirArgument = map[string]int{
	"Command":                    0,
	"ProcCommand":                0,
	"QueryBounded":               1,
	"RunDetachedLeasedTask":      1,
	"RunOwnedStdio":              2,
	"RunOwnedStdioGroup":         2,
	"RunOwnedProtocolPipeGroup":  2,
	"RunLeasedStdio":             2,
	"RunLeasedStdioToCompletion": 2,
	"RunLeasedStdioRenewal":      2,
}

const runnerImport = "github.com/webkaz-labs/kagikae/internal/runner"

// requestSiteFindings reports every runner call in file that does not name its
// working directory: a Request literal without a Dir or an Env, or whose Dir is
// a literal, and a dir argument of an entry point above that is a literal. A
// literal is refused, not only "": QueryBounded's dir and program are both
// strings, so a call written before it took a dir reads its program as the dir.
// inRunner says file is package runner itself, whose names are unqualified.
func requestSiteFindings(fset *token.FileSet, file *ast.File, inRunner bool) (sites int, findings []string) {
	qualifier := ""
	if !inRunner {
		for _, spec := range file.Imports {
			if path, _ := strconv.Unquote(spec.Path.Value); path == runnerImport {
				qualifier = "runner"
				if spec.Name != nil {
					qualifier = spec.Name.Name
				}
			}
		}
		if qualifier == "" {
			return 0, nil
		}
	}
	named := func(expr ast.Expr) (string, bool) {
		switch e := expr.(type) {
		case *ast.Ident:
			return e.Name, inRunner
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok && !inRunner && x.Name == qualifier {
				return e.Sel.Name, true
			}
		}
		return "", false
	}
	report := func(node ast.Node, format string, args ...any) {
		findings = append(findings, fset.Position(node.Pos()).String()+": "+fmt.Sprintf(format, args...))
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CompositeLit:
			if name, ok := named(n.Type); !ok || name != "Request" {
				return true
			}
			sites++
			keys := map[string]ast.Expr{}
			for _, elt := range n.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok {
						keys[key.Name] = kv.Value
					}
				}
			}
			dir, hasDir := keys["Dir"]
			switch {
			case !hasDir:
				report(n, "Request without a Dir")
			case isLiteral(dir):
				report(n, "Request with a literal Dir")
			}
			if _, ok := keys["Env"]; !ok {
				report(n, "Request without an Env (nil is an empty environment)")
			}
		case *ast.CallExpr:
			name, ok := named(n.Fun)
			if !ok {
				return true
			}
			at, ok := dirArgument[name]
			if !ok {
				return true
			}
			sites++
			if len(n.Args) <= at {
				report(n, "%s without a dir", name)
			} else if isLiteral(n.Args[at]) {
				report(n, "%s with a literal dir", name)
			}
		}
		return true
	})
	return sites, findings
}

func isLiteral(expr ast.Expr) bool {
	_, ok := expr.(*ast.BasicLit)
	return ok
}

// TestEveryRunnerCallNamesItsDir walks the module's production code and fails
// on any runner call that leaves its working directory out.
func TestEveryRunnerCallNamesItsDir(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not found at %s: %v", root, err)
	}
	fset := token.NewFileSet()
	total := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "testdata", "node_modules", "vendor":
				return filepath.SkipDir
			}
			// A nested module (desktop) builds apart, with a runner of its own.
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		sites, findings := requestSiteFindings(fset, file, filepath.Dir(path) == filepath.Join(root, "internal", "runner"))
		total += sites
		for _, finding := range findings {
			t.Error(finding)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Positive control: the walk reached the call sites. A count below this
	// means the walk or the matching broke, not that the sites went away: the
	// tree had 64 when this was written, and the floor leaves room for a
	// refactor to remove some.
	if total < 40 {
		t.Fatalf("found %d runner call sites; the walk or the matching is broken", total)
	}
}

// TestRequestSiteFindingsCatchesEachOmission checks the checker on fixtures:
// each omission is reported, and a named dir is not.
func TestRequestSiteFindingsCatchesEachOmission(t *testing.T) {
	const source = `package fixture

import kr "github.com/webkaz-labs/kagikae/internal/runner"

func f(ctx, dir any) {
	kr.Run(ctx, kr.Request{Name: "git", Env: kr.Environ()})
	kr.Run(ctx, kr.Request{Name: "git", Dir: "", Env: kr.Environ()})
	kr.Run(ctx, kr.Request{Name: "git", Dir: dir})
	kr.Run(ctx, kr.Command("/", "security"))
	kr.QueryBounded(ctx, "/bin/sh", "-c", "true")
	kr.RunOwnedStdio(ctx, "/bin/x", "", nil, nil, nil)
	kr.RunLeasedStdio(ctx)
	kr.Run(ctx, kr.Request{Name: "git", Dir: dir, Env: kr.Environ()})
	kr.Run(ctx, kr.Command(kr.SystemDir, "security"))
	kr.QueryBounded(ctx, dir, "/bin/sh")
	kr.Run(ctx, kr.ProcCommand("/", "security"))
	kr.Run(ctx, kr.ProcCommand(kr.SystemDir, "security"))
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	sites, findings := requestSiteFindings(fset, file, false)
	// Every line of f's body is one site, 12 in all; the first 7 and the 11th
	// are findings.
	want := []string{
		"fixture.go:6:14: Request without a Dir",
		"fixture.go:7:14: Request with a literal Dir",
		"fixture.go:8:14: Request without an Env (nil is an empty environment)",
		"fixture.go:9:14: Command with a literal dir",
		"fixture.go:10:2: QueryBounded with a literal dir",
		"fixture.go:11:2: RunOwnedStdio with a literal dir",
		"fixture.go:12:2: RunLeasedStdio without a dir",
		"fixture.go:16:14: ProcCommand with a literal dir",
	}
	if sites != 12 || strings.Join(findings, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites %d, findings:\n%s\nwant 12 and:\n%s", sites, strings.Join(findings, "\n"), strings.Join(want, "\n"))
	}
}
