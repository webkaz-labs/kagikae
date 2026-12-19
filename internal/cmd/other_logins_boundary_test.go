package cmd

// Every place in internal/cmd that moves a codex credential into a store kae
// writes, or into the live login, either refuses a login that holds other saved
// logins or is classified below as one that cannot meet it. A new write site fails
// this test until it is classified (the precedent is TestLiveWritesGoThroughTheSeam).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// How a write site stands to a login that holds other saved logins.
const (
	// siteChecked refuses such a login, in the function or in a callee it always calls.
	siteChecked = "checked"
	// siteRestore puts back a copy kae recorded earlier (a backup, a preserved copy),
	// which a refusal would turn into a lost recovery; it is not refused.
	siteRestore = "restore-excluded"
	// siteOther writes another tool's credential, an identity-only artifact, a name
	// of an existing snapshot, or a file that holds no login.
	siteOther = "other-tool-or-identity-only"
)

// boundarySites classifies every call of the write seams by the file and the
// function that makes it. A new call fails the test until it is added here.
var boundarySites = map[string]string{
	"companion.go runCompanionAdd Set":                                       siteOther, // a companion secret
	"env.go runEnvSet Set":                                                   siteOther, // an environment secret
	"account.go buildAccountRename Set":                                      siteOther, // moves an existing snapshot
	"capture.go captureSnapshot persistSnapshot":                             siteChecked,
	"capture.go persistSnapshot Set":                                         siteChecked, // refuses before it stores
	"dircred.go materializeDirCredential applyLive":                          siteChecked, // refuseStoreOtherLogins
	"dircred_harvest.go fileHarvest Set":                                     siteChecked,
	"dircred_identity.go retractDirIdentity applyLive":                       siteOther,
	"dircred_identity.go writeDirIdentity applyLive":                         siteOther,
	"dircred_store.go removeDirCredential applyLive":                         siteChecked, // refuses a store that holds other saved logins
	"freshness.go recaptureActiveBeforeSwitch persistSnapshot":               siteChecked,
	"login.go loginFlow persistSnapshot":                                     siteChecked,
	"ops.go applySnapshot applyLive":                                         siteChecked, // snapshotValues
	"ops.go clearUnrecordedIdentity applyLive":                               siteOther,
	"ops.go createBackup Set":                                                siteRestore, // records what is live
	"ops.go restoreRecord applyLive":                                         siteRestore,
	"preservation.go writePreservationCredential applyLive":                  siteRestore,
	"run.go runAuthTransaction persistSnapshot":                              siteChecked,
	"run_claude_managed_isolated.go writeHomeIdentity applyLive":             siteOther,
	"run_codex_config.go bootstrapCodexSharedAuth WriteFileAtomicNewRoot":    siteChecked, // its only caller checks the saved login
	"run_codex_config.go checkCodexSharedAuth WriteFileAtomicNewRoot":        siteOther,   // an empty marker file
	"run_codex_config.go checkCodexSharedAuth bootstrapCodexSharedAuth":      siteChecked,
	"run_codex_tui.go openCodexTUI WriteFileAtomicNewRoot":                   siteOther, // a reference file
	"switch_target_recapture.go recaptureTargetBeforeSwitch persistSnapshot": siteChecked,
}

// boundaryCalls are the calls whose enclosing functions are classified; Set only
// counts on the secret backend, which the code names be.
var boundaryCalls = map[string]bool{
	"applyLive": true, "persistSnapshot": true, "Set": true,
	"bootstrapCodexSharedAuth": true, "WriteFileAtomicNewRoot": true,
}

func TestEveryCredentialWriteSiteIsClassified(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var callee string
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					callee = f.Sel.Name
					if recv, ok := f.X.(*ast.Ident); callee == "Set" && (!ok || recv.Name != "be") {
						return true
					}
				case *ast.Ident:
					callee = f.Name
				}
				if boundaryCalls[callee] {
					found[name+" "+fn.Name.Name+" "+callee] = true
				}
				return true
			})
		}
	}
	for site := range found {
		if _, ok := boundarySites[site]; !ok {
			t.Errorf("%s writes a credential and is not classified: refuse a login that holds other saved logins, or classify it in boundarySites", site)
		}
	}
	for site := range boundarySites {
		if !found[site] {
			t.Errorf("%s is classified but no longer exists", site)
		}
	}
}
