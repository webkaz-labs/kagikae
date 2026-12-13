package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The enum check derives each enum's tokens from the code that writes the field,
// so a token a producer starts writing fails until the schema names it. The scan
// type-checks the producer packages and follows every write to a report field
// (a composite-literal key or an assignment) back to constants: through local
// variables, parameters (the arguments of every call), conversions and the
// return statements of called functions. What it cannot follow stays an
// unresolved expression, which the enum's row must name and explain.

// producerPackages are the packages whose non-test files write report fields or
// hold the functions that compute their tokens.
var producerPackages = []string{
	"github.com/webkaz-labs/kagikae/internal/cmd",
	"github.com/webkaz-labs/kagikae/internal/usagelimit",
	"github.com/webkaz-labs/kagikae/internal/constants",
}

// fieldTokens is what the scan found for one field: the constant strings, and
// the expressions it could not resolve to a constant.
type fieldTokens struct {
	values     map[string]bool
	unresolved map[string]bool
}

type scannedPackage struct {
	info  *types.Info
	files []*ast.File
}

// producerIndex is the scanned code: field writes, function bodies by full
// name, the assignments of each local variable and the calls of each function.
type producerIndex struct {
	writes  map[string][]scannedExpr // "<package>.<Type>.<Field>"
	funcs   map[string]scannedFunc   // types.Func.FullName
	assigns map[*types.Var][]scannedExpr
	params  map[*types.Var]paramRef
	calls   map[string][]scannedCall // callee FullName
	// fields maps a field's declaration position to its key, so a field seen
	// through another package's export data finds the same key.
	fields map[string]string
	fset   *token.FileSet
	// deps are the packages the producers and the kae binary depend on.
	deps []string
}

const kaeBinaryPackage = "github.com/webkaz-labs/kagikae"

// fieldKey is "<package>.<Type>.<Field>" for a field of a named struct type in a
// scanned package, or "".
func (index *producerIndex) fieldKey(field *types.Var) string {
	return index.fields[index.declaredAt(field)]
}

// declaredAt is where a field is declared, the same through source and export data.
func (index *producerIndex) declaredAt(field *types.Var) string {
	position := index.fset.Position(field.Pos())
	return fmt.Sprintf("%s:%d:%s", filepath.Base(position.Filename), position.Line, field.Name())
}

type scannedExpr struct {
	expr ast.Expr
	info *types.Info
	// result is which result of a multi-value call expr is.
	result int
}

type scannedFunc struct {
	body *ast.BlockStmt
	info *types.Info
}

type paramRef struct {
	fn    string
	index int
}

type scannedCall struct {
	call *ast.CallExpr
	info *types.Info
}

var producerScan = struct {
	sync.Once
	index *producerIndex
	err   error
}{}

func producers(t *testing.T) *producerIndex {
	t.Helper()
	producerScan.Do(func() { producerScan.index, producerScan.err = scanProducers() })
	if producerScan.err != nil {
		t.Fatal(producerScan.err)
	}
	return producerScan.index
}

// homeBeforeTestMain is HOME before TestMain isolates it: the go command the scan
// runs must use the shared module and build caches, not fill an empty cache
// under the isolated HOME.
var homeBeforeTestMain = os.Getenv("HOME")

func scanProducers() (*producerIndex, error) {
	locate := exec.Command("go", "env", "GOMODCACHE", "GOCACHE")
	locate.Env = append(os.Environ(), "HOME="+homeBeforeTestMain)
	caches, err := locate.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	modcache, gocache, _ := strings.Cut(strings.TrimSpace(string(caches)), "\n")
	list := exec.Command("go", "list", "-deps", "-export", "-json=ImportPath,Dir,GoFiles,Export")
	// The kae binary's package rides along so its dependencies are listed too.
	list.Args = append(append(list.Args, producerPackages...), kaeBinaryPackage)
	// GOPROXY=off: the scan never fetches; a missing module is an error.
	list.Env = append(os.Environ(), "GOMODCACHE="+modcache, "GOCACHE="+gocache, "GOPROXY=off", "GOFLAGS=-mod=readonly")
	var stderr bytes.Buffer
	list.Stderr = &stderr
	out, err := list.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -deps -export: %w\n%s", err, stderr.String())
	}
	type listed struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
	}
	index := &producerIndex{
		writes: map[string][]scannedExpr{}, funcs: map[string]scannedFunc{}, assigns: map[*types.Var][]scannedExpr{},
		params: map[*types.Var]paramRef{}, calls: map[string][]scannedCall{},
		fields: map[string]string{},
	}
	exports := map[string]string{}
	var targets []listed
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listed
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		exports[p.ImportPath] = p.Export
		index.deps = append(index.deps, p.ImportPath)
		if slices.Contains(producerPackages, p.ImportPath) {
			targets = append(targets, p)
		}
	}
	fset := token.NewFileSet()
	index.fset = fset
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	for _, p := range targets {
		var files []*ast.File
		for _, name := range p.GoFiles {
			file, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				return nil, err
			}
			files = append(files, file)
		}
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{},
			Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		pkg, err := (&types.Config{Importer: imp}).Check(p.ImportPath, fset, files, info)
		if err != nil {
			return nil, fmt.Errorf("type-check %s: %w", p.ImportPath, err)
		}
		index.add(pkg, files, info)
	}
	return index, nil
}

func (index *producerIndex) add(pkg *types.Package, files []*ast.File, info *types.Info) {
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		switch obj := scope.Lookup(name).(type) {
		case *types.TypeName:
			if structType, ok := obj.Type().Underlying().(*types.Struct); ok {
				for i := range structType.NumFields() {
					field := structType.Field(i)
					index.fields[index.declaredAt(field)] = pkg.Name() + "." + name + "." + field.Name()
				}
			}
		}
	}
	write := func(field *types.Var, expr ast.Expr) {
		if key := index.fieldKey(field); key != "" && (isStringType(field.Type()) || nilable(field.Type())) {
			index.writes[key] = append(index.writes[key], scannedExpr{expr, info, 0})
		}
	}
	assign := func(lhs ast.Expr, rhs ast.Expr, result int) {
		switch lhs := lhs.(type) {
		case *ast.SelectorExpr:
			if selection := info.Selections[lhs]; selection != nil && selection.Kind() == types.FieldVal {
				write(selection.Obj().(*types.Var), rhs)
			}
		case *ast.Ident:
			obj, _ := info.Defs[lhs].(*types.Var)
			if obj == nil {
				obj, _ = info.Uses[lhs].(*types.Var)
			}
			if obj != nil && !obj.IsField() {
				index.assigns[obj] = append(index.assigns[obj], scannedExpr{rhs, info, result})
			}
		}
	}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				callee := info.Defs[fn.Name].(*types.Func)
				index.funcs[callee.FullName()] = scannedFunc{fn.Body, info}
				i := 0
				for _, field := range fn.Type.Params.List {
					for _, name := range field.Names {
						if obj, ok := info.Defs[name].(*types.Var); ok {
							index.params[obj] = paramRef{callee.FullName(), i}
						}
						i++
					}
					if len(field.Names) == 0 {
						i++
					}
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				structType, ok := types.Unalias(info.Types[node].Type).Underlying().(*types.Struct)
				if !ok {
					return true
				}
				set := map[*types.Var]bool{}
				for i, element := range node.Elts {
					if kv, ok := element.(*ast.KeyValueExpr); ok {
						if key, ok := kv.Key.(*ast.Ident); ok {
							if field, ok := info.Uses[key].(*types.Var); ok {
								write(field, kv.Value)
								set[field] = true
							}
						}
					} else if i < structType.NumFields() {
						write(structType.Field(i), element)
						set[structType.Field(i)] = true
					}
				}
				// A field the literal leaves out holds its zero value.
				for i := range structType.NumFields() {
					if field := structType.Field(i); !set[field] && nilable(field.Type()) {
						if key := index.fieldKey(field); key != "" {
							index.writes[key] = append(index.writes[key], scannedExpr{nil, info, zeroValue})
						}
					}
				}
			case *ast.AssignStmt:
				for i := range node.Lhs {
					if len(node.Lhs) == len(node.Rhs) {
						assign(node.Lhs[i], node.Rhs[i], 0)
					} else if len(node.Rhs) == 1 {
						assign(node.Lhs[i], node.Rhs[0], i)
					}
				}
			case *ast.ValueSpec:
				for i := range node.Names {
					if len(node.Values) == 0 {
						if obj, ok := info.Defs[node.Names[i]].(*types.Var); ok {
							index.assigns[obj] = append(index.assigns[obj], scannedExpr{nil, info, zeroValue})
						}
					} else if len(node.Names) == len(node.Values) {
						assign(node.Names[i], node.Values[i], 0)
					} else if len(node.Values) == 1 {
						assign(node.Names[i], node.Values[0], i)
					}
				}
			case *ast.StructType:
				// Fields of an unnamed struct type get a key by position.
				for _, field := range node.Fields.List {
					for _, name := range field.Names {
						if obj, ok := info.Defs[name].(*types.Var); ok && index.fieldKey(obj) == "" {
							index.fields[index.declaredAt(obj)] = pkg.Name() + ".struct@" + index.declaredAt(obj)
						}
					}
				}
			case *ast.CallExpr:
				if callee := calleeOf(info, node); callee != nil {
					index.calls[callee.FullName()] = append(index.calls[callee.FullName()], scannedCall{node, info})
				}
			}
			return true
		})
	}
}

func calleeOf(info *types.Info, call *ast.CallExpr) *types.Func {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		callee, _ := info.Uses[fun].(*types.Func)
		return callee
	case *ast.SelectorExpr:
		callee, _ := info.Uses[fun.Sel].(*types.Func)
		return callee
	}
	return nil
}

// fieldTokens resolves every write to one field ("cmd.claudeLoginObservation.Reason").
func (index *producerIndex) fieldTokens(key string) (*fieldTokens, bool) {
	writes, ok := index.writes[key]
	if !ok {
		return nil, false
	}
	tokens := &fieldTokens{values: map[string]bool{}, unresolved: map[string]bool{}}
	seen := map[resolving]bool{}
	for _, write := range writes {
		index.resolve(write.expr, write.info, write.result, tokens, seen)
	}
	return tokens, true
}

// zeroValue marks a scannedExpr with no expression: a struct literal or a var
// declaration that leaves the value at its zero.
const zeroValue = -1

// nilable is true for a slice, map or pointer, which encodes as null when nil.
func nilable(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Slice, *types.Map, *types.Pointer:
		return true
	}
	return false
}

// fieldNonNil reports whether every value the producers write to a slice, map
// or pointer field ("cmd.lsReport.Accounts") is provably non-nil: a composite
// literal, an address, make, an append that adds an element, or a variable,
// parameter, field or function result whose every value is one of those. A
// literal that leaves the field out, a var without a value, a nil and an
// expression the scan cannot follow are not.
func (index *producerIndex) fieldNonNil(key string) (bool, string) {
	writes, ok := index.writes[key]
	if !ok {
		return false, "no producer writes it"
	}
	seen := map[resolving]bool{}
	for _, write := range writes {
		if ok, why := index.nonNil(write.expr, write.info, write.result, seen); !ok {
			return false, why
		}
	}
	return true, ""
}

func (index *producerIndex) nonNil(expr ast.Expr, info *types.Info, result int, seen map[resolving]bool) (bool, string) {
	if result == zeroValue {
		return false, "a literal or declaration leaves it nil"
	}
	if seen[resolving{expr, result}] {
		return true, ""
	}
	seen[resolving{expr, result}] = true
	all := func(values []scannedExpr) (bool, string) {
		for _, value := range values {
			if ok, why := index.nonNil(value.expr, value.info, value.result, seen); !ok {
				return false, why
			}
		}
		return true, ""
	}
	if info.Types[expr].IsNil() {
		return false, "nil"
	}
	switch expr := expr.(type) {
	case *ast.CompositeLit:
		return true, ""
	case *ast.ParenExpr:
		return index.nonNil(expr.X, info, result, seen)
	case *ast.UnaryExpr:
		if expr.Op == token.AND {
			return true, ""
		}
	case *ast.SliceExpr:
		return index.nonNil(expr.X, info, 0, seen)
	case *ast.SelectorExpr:
		if selection := info.Selections[expr]; selection != nil && selection.Kind() == types.FieldVal {
			if writes, ok := index.writes[index.fieldKey(selection.Obj().(*types.Var))]; ok {
				return all(writes)
			}
		}
	case *ast.Ident:
		if obj, ok := info.Uses[expr].(*types.Var); ok {
			if param, ok := index.params[obj]; ok {
				var args []scannedExpr
				for _, call := range index.calls[param.fn] {
					if param.index < len(call.call.Args) {
						args = append(args, scannedExpr{call.call.Args[param.index], call.info, 0})
					}
				}
				return all(args)
			}
			if assigned, ok := index.assigns[obj]; ok {
				return all(assigned)
			}
		}
	case *ast.CallExpr:
		if ident, ok := expr.Fun.(*ast.Ident); ok {
			if _, builtin := info.Uses[ident].(*types.Builtin); builtin {
				switch ident.Name {
				case "make":
					return true, ""
				case "append":
					if len(expr.Args) > 1 && !expr.Ellipsis.IsValid() {
						return true, ""
					}
					return index.nonNil(expr.Args[0], info, 0, seen)
				}
			}
		}
		if tv := info.Types[expr.Fun]; tv.IsType() && len(expr.Args) == 1 {
			return index.nonNil(expr.Args[0], info, 0, seen)
		}
		if callee := calleeOf(info, expr); callee != nil {
			if fn, ok := index.funcs[callee.FullName()]; ok {
				var results []scannedExpr
				ast.Inspect(fn.body, func(node ast.Node) bool {
					if _, nested := node.(*ast.FuncLit); nested {
						return false
					}
					if ret, ok := node.(*ast.ReturnStmt); ok {
						switch {
						case result < len(ret.Results) && len(ret.Results) > 1 || result == 0 && len(ret.Results) == 1:
							results = append(results, scannedExpr{ret.Results[result], fn.info, 0})
						case len(ret.Results) == 1:
							results = append(results, scannedExpr{ret.Results[0], fn.info, result})
						}
					}
					return true
				})
				return all(results)
			}
		}
	}
	return false, "cannot follow " + types.ExprString(expr)
}

type resolving struct {
	expr   ast.Expr
	result int
}

// resolve adds the constants result (of a multi-value call; else 0) of expr can
// evaluate to; "" is the omitted field.
func (index *producerIndex) resolve(expr ast.Expr, info *types.Info, result int, tokens *fieldTokens, seen map[resolving]bool) {
	if result == zeroValue || seen[resolving{expr, result}] {
		return
	}
	seen[resolving{expr, result}] = true
	if tv := info.Types[expr]; tv.Value != nil && tv.Value.Kind() == constant.String {
		if value := constant.StringVal(tv.Value); value != "" {
			tokens.values[value] = true
		}
		return
	}
	switch expr := expr.(type) {
	case *ast.ParenExpr:
		index.resolve(expr.X, info, result, tokens, seen)
		return
	case *ast.SelectorExpr:
		// A field read is every value written to that field.
		if selection := info.Selections[expr]; selection != nil && selection.Kind() == types.FieldVal {
			if writes, ok := index.writes[index.fieldKey(selection.Obj().(*types.Var))]; ok {
				for _, write := range writes {
					index.resolve(write.expr, write.info, write.result, tokens, seen)
				}
				return
			}
		}
	case *ast.Ident:
		if obj, ok := info.Uses[expr].(*types.Var); ok {
			if param, ok := index.params[obj]; ok {
				for _, call := range index.calls[param.fn] {
					if param.index < len(call.call.Args) {
						index.resolve(call.call.Args[param.index], call.info, 0, tokens, seen)
					}
				}
				return
			}
			if assigned, ok := index.assigns[obj]; ok {
				for _, value := range assigned {
					if lit, ok := value.expr.(*ast.FuncLit); ok {
						tokens.unresolved["func literal "+expr.Name] = true
						_ = lit
						continue
					}
					index.resolve(value.expr, value.info, value.result, tokens, seen)
				}
				return
			}
		}
	case *ast.CompositeLit:
		// A slice of tokens is each element.
		for _, element := range expr.Elts {
			index.resolve(element, info, 0, tokens, seen)
		}
		return
	case *ast.CallExpr:
		if ident, ok := expr.Fun.(*ast.Ident); ok && ident.Name == "append" {
			if _, builtin := info.Uses[ident].(*types.Builtin); builtin {
				for _, arg := range expr.Args {
					index.resolve(arg, info, 0, tokens, seen)
				}
				return
			}
		}
		if tv := info.Types[expr.Fun]; tv.IsType() && len(expr.Args) == 1 {
			index.resolve(expr.Args[0], info, 0, tokens, seen)
			return
		}
		var body *ast.BlockStmt
		bodyInfo := info
		if callee := calleeOf(info, expr); callee != nil {
			if fn, ok := index.funcs[callee.FullName()]; ok {
				body, bodyInfo = fn.body, fn.info
			}
		} else if ident, ok := expr.Fun.(*ast.Ident); ok {
			if obj, ok := info.Uses[ident].(*types.Var); ok {
				for _, value := range index.assigns[obj] {
					if lit, ok := value.expr.(*ast.FuncLit); ok {
						body, bodyInfo = lit.Body, value.info
					}
				}
			}
		}
		if body != nil {
			ast.Inspect(body, func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				if ret, ok := node.(*ast.ReturnStmt); ok {
					switch {
					case result < len(ret.Results) && len(ret.Results) > 1 || result == 0 && len(ret.Results) == 1:
						index.resolve(ret.Results[result], bodyInfo, 0, tokens, seen)
					case len(ret.Results) == 1:
						index.resolve(ret.Results[0], bodyInfo, result, tokens, seen)
					}
				}
				return true
			})
			return
		}
	}
	tokens.unresolved[types.ExprString(expr)] = true
}

// isStringType is true for a string field or a field of string tokens.
func isStringType(t types.Type) bool {
	if slice, ok := t.Underlying().(*types.Slice); ok {
		t = slice.Elem()
	}
	basic, ok := t.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

func sortedTokenSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	slices.Sort(out)
	return out
}

// withTools adds every tool to reasons with reason.
func withTools(reasons map[string]string, reason string) map[string]string {
	for _, tool := range constants.Tools {
		reasons[tool] = reason
	}
	return reasons
}

var quotaReaderTools = []string{constants.ToolClaude, constants.ToolCodex}

// reportEnums binds each enum in the schema to the fields that write it. A
// field's tokens are the constants the scan resolves; via names, for each
// expression the scan cannot follow, the code-held list its values come from;
// unreached names a scanned token the report cannot carry, with the reason.
var reportEnums = []struct {
	pointer   string
	fields    []string
	via       map[string][]string
	unreached map[string]string
}{
	{pointer: "#/$defs/error_report/properties/error_code", fields: []string{"cmd.errorReport.ErrorCode"}},
	{
		pointer: "#/$defs/tool", fields: []string{"cmd.accountItem.Tool", "cmd.globalSelection.Tool"},
		// Tool fields carry a configured account's tool or a target the router
		// matched against constants.Tools.
		via: map[string][]string{"acc.Tool": constants.Tools, "tool": constants.Tools},
	},
	{
		pointer: "#/$defs/quota_tool", fields: []string{"cmd.quotaAccount.Tool", "cmd.quotaAccountPick.Tool", "cmd.quotaLaunchToolPick.Tool"},
		// Quota rows and picks exist only for the tools with a quota reader
		// (the tools acquireQuotaProvider locks).
		via: map[string][]string{"acc.Tool": quotaReaderTools, "tool": quotaReaderTools, "mode.tool": quotaReaderTools},
	},
	{pointer: "#/$defs/credential", fields: []string{"cmd.accountItem.Credential"}},
	{pointer: "#/$defs/quota_account_credential", fields: []string{"cmd.quotaAccountView.Credential"}},
	{pointer: "#/$defs/relogin_warning_store", fields: []string{"cmd.accountItem.ReloginWarningStore", "cmd.quotaAccount.ReloginWarningStore", "cmd.quotaAccountView.ReloginWarningStore"}},
	{pointer: "#/$defs/time_basis", fields: []string{"cmd.usageObservation.TimeBasis", "usagelimit.Forecast.Basis"}},
	{pointer: "#/$defs/usage_delivery", fields: []string{"cmd.usageObservation.Delivery", "cmd.quotaAccountView.Delivery"}},
	{pointer: "#/$defs/usage/properties/source", fields: []string{"cmd.usageJSON.Source"}},
	{pointer: "#/$defs/global_selection/properties/mode", fields: []string{"cmd.globalSelection.Mode"}},
	{pointer: "#/$defs/login_observation/properties/state", fields: []string{"cmd.claudeLoginObservation.State"}},
	{pointer: "#/$defs/login_observation/properties/reason", fields: []string{"cmd.claudeLoginObservation.Reason"}},
	{pointer: "#/$defs/forecast/properties/state", fields: []string{"usagelimit.Forecast.State"}},
	{pointer: "#/$defs/quota_account_status", fields: []string{"cmd.quotaAccountView.Status"}},
	{pointer: "#/$defs/quota_account_source", fields: []string{"cmd.quotaAccountView.Source", "cmd.quotaLaunchAccount.Source"}},
	{pointer: "#/$defs/quota_pick_report/properties/status", fields: []string{"cmd.quotaAccountPick.Status"}},
	{pointer: "#/$defs/quota_pick_report/properties/recheck_timing", fields: []string{"cmd.quotaAccountPick.RecheckTiming"}},
	{pointer: "#/$defs/launch_tool_pick/properties/status", fields: []string{"cmd.quotaLaunchToolPick.Status"}},
	{pointer: "#/$defs/launch_tool_pick/properties/recheck_timing", fields: []string{"cmd.quotaLaunchToolPick.RecheckTiming"}},
	{pointer: "#/$defs/quota_watch_snapshot/properties/event", fields: []string{"cmd.quotaSnapshot.Event"}},
	{pointer: "#/$defs/quota_watch_snapshot/properties/phase", fields: []string{"cmd.quotaSnapshot.Phase"}},
	{pointer: "#/$defs/quota_watch_snapshot/properties/selection_state", fields: []string{"cmd.quotaSnapshot.SelectionState"}},
	{pointer: "#/$defs/quota_watch_account/properties/state", fields: []string{"cmd.quotaAccount.State"}},
	{pointer: "#/$defs/quota_watch_account/properties/request_authentication", fields: []string{"cmd.quotaAccount.RequestAuthentication"}},
	{pointer: "#/$defs/quota_watch_account/properties/managed_login", fields: []string{"cmd.quotaAccount.ManagedLogin"}},
	{pointer: "#/$defs/quota_watch_account/properties/live_file_status", fields: []string{"cmd.quotaAccount.LiveFileStatus"}},
	{pointer: "#/$defs/plaintext_move/properties/outcome", fields: []string{"cmd.claudePlaintextMove.Outcome"}},
	{
		pointer: "#/$defs/place_row/properties/group", fields: []string{"cmd.placeRow.Group"},
		// A target word or a tool prefix resolveLsTarget matched.
		via: map[string][]string{
			"bound[0]": constants.Tools, "matches[0]": constants.Tools, "tool": constants.Tools,
			"positionals[0]": append(slices.Clone(constants.PlaceGroups), constants.Tools...),
		},
		unreached: map[string]string{constants.PlaceGroupAccount: "kae ls account prints an account report, not places"},
	},
	{pointer: "#/$defs/place_row/properties/kind", fields: []string{"cmd.placeRow.Kind"}},
	{pointer: "#/$defs/place_row/properties/source", fields: []string{"cmd.placeRow.Source"}},
	{
		pointer: "#/$defs/place_row/properties/mode", fields: []string{"cmd.placeRow.Mode"},
		// PinMode.Place converts a binding's mode; reportedPinMode returns only these.
		via: map[string][]string{"m": constants.PinMode("").Tokens()},
	},
	{pointer: "#/$defs/place_row/properties/applies/items", fields: []string{"cmd.placeRow.Applies"}},
	{pointer: "#/$defs/bound_directory/properties/mode", fields: []string{"cmd.boundDir.Mode"}},
	{
		pointer: "#/$defs/ls_group_report/properties/group", fields: []string{"cmd.groupLsReport.Group"},
		via: map[string][]string{"positionals[0]": constants.PlaceGroups, "bound[0]": constants.Tools, "matches[0]": constants.Tools},
		// The scan does not see runLsRequest's switch, which sends only repo and kae here.
		unreached: withTools(map[string]string{
			constants.PlaceGroupAccount: "kae ls account prints an account report",
			constants.PlaceGroupPin:     "kae ls pin prints the bound-directory report",
		}, "a tool target prints a tool report"),
	},
}

// TestReportSchemaEnumsMatchProducers fails when a producer writes a token its
// enum does not list, or the enum lists a token no producer writes.
func TestReportSchemaEnumsMatchProducers(t *testing.T) {
	index := producers(t)
	listed := map[string]bool{}
	for _, enum := range reportEnums {
		listed[enum.pointer] = true
		want := map[string]bool{}
		for _, field := range enum.fields {
			tokens, ok := index.fieldTokens(field)
			if !ok {
				t.Errorf("%s: no producer writes %s", enum.pointer, field)
				continue
			}
			for value := range tokens.values {
				want[value] = true
			}
			for expr := range tokens.unresolved {
				values, ok := enum.via[expr]
				if !ok {
					t.Errorf("%s: %s is written from %s, which the scan cannot follow; name its source list in via", enum.pointer, field, expr)
				}
				for _, value := range values {
					want[value] = true
				}
			}
		}
		for value := range enum.unreached {
			delete(want, value)
		}
		got := asStrings(schemaNode(t, enum.pointer)["enum"])
		slices.Sort(got)
		if wanted := sortedTokenSet(want); !slices.Equal(got, wanted) {
			t.Errorf("%s: schema enum %v, producers write %v", enum.pointer, got, wanted)
		}
	}
	// Every enum in the schema has a row, so each is bound to its producers.
	var walk func(path string, node any)
	walk = func(path string, node any) {
		object, ok := node.(map[string]any)
		if !ok {
			return
		}
		if _, ok := object["enum"]; ok && !listed[path] {
			t.Errorf("%s: an enum with no producer row in this test", path)
		}
		for _, key := range sortedKeys(object) {
			walk(path+"/"+key, object[key])
		}
	}
	walk("#", reportSchemaDoc(t))
}

// TestKaeBinaryLeavesOutTheSchemaValidator holds the validator a test-only
// dependency: depguard refuses the import in non-test files, and this sees the
// binary's whole dependency graph, so an indirect path is caught too.
func TestKaeBinaryLeavesOutTheSchemaValidator(t *testing.T) {
	index := producers(t)
	if !slices.Contains(index.deps, kaeBinaryPackage) {
		t.Fatalf("go list did not list %s", kaeBinaryPackage)
	}
	for _, dep := range index.deps {
		if strings.HasPrefix(dep, schemaValidatorModule) {
			t.Errorf("the kae binary depends on %s; the schema validator is test-only", dep)
		}
	}
}
