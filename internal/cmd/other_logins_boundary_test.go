package cmd

// Every place in internal/cmd that writes a credential into a store kae writes, or
// into a login a tool reads, either refuses a login that holds other saved logins or
// is classified below. The test enumerates calls of the write seams named in
// boundaryCallees, resolved by type (go/types), counted per function; a new call, or
// a call removed, fails it until boundarySites says what it is. It does not find a
// write made through some other call, so a new seam belongs in boundaryCallees.

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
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
	// sitePreserved overwrites a login after the old document was kept in a
	// preservation record, so nothing is lost; a relogin or an app login is outside the
	// refusal and is not refused.
	sitePreserved = "preserved-before-overwrite"
	// siteOther writes another tool's credential, an identity-only artifact, a name
	// of an existing snapshot, or a file that holds no login.
	siteOther = "other-tool-or-identity-only"
)

// snapshotWriters are the functions that write an account's snapshot: its secrets through
// secret.Backend.Set, or its record through account.Save. Each decides under the account's
// snapshot lock whether the login may replace the saved one (docs/CREDENTIAL-RULES.md
// § One writer per snapshot), or says why it needs none. Any other Set in boundarySites
// writes something else; a new function that writes a snapshot belongs in saveLaterLogin.
var snapshotWriters = map[string]string{
	"account.go buildAccountRename secret.Backend.Set":          "writes a name that no command reads yet",
	"account.go buildAccountRename account.Save":                "writes a name that no command reads yet",
	"account.go buildAccountSetIdentity account.Save":           "writes the identity label and no login",
	"capture.go persistSnapshot secret.Backend.Set":             "refuses an older login under the lock",
	"capture.go persistSnapshot account.Save":                   "refuses an older login under the lock",
	"dircred_harvest.go recordHarvestTime account.Save":         "called under the lock by saveLaterLoginLocked",
	"snapshot_store.go saveLaterLoginLocked secret.Backend.Set": "saves only a later login under the lock",
}

type boundarySite struct {
	kind  string
	count int // calls of the callee in the function
	why   string
}

const (
	cmdPath          = "github.com/webkaz-labs/kagikae/internal/cmd"
	secretPath       = "github.com/webkaz-labs/kagikae/internal/secret"
	accountPath      = "github.com/webkaz-labs/kagikae/internal/account"
	patchPath        = "github.com/webkaz-labs/kagikae/internal/patch"
	preservationPath = "github.com/webkaz-labs/kagikae/internal/preservation"
)

// boundaryCallees are the seams enumerated: a Set on any value whose type implements
// secret.Backend, Save on a preservation.Store, the two atomic file writers of
// internal/patch, and the functions of this package named here.
var boundaryCallees = map[string]bool{
	"applyLive": true, "persistSnapshot": true,
	"writeManagedCodexCredential": true, "writeManagedCodexCredentialAt": true, "bootstrapCodexSharedAuth": true,
}

// boundarySites classifies every enumerated call by file, function and callee.
var boundarySites = map[string]boundarySite{
	"account.go buildAccountRename secret.Backend.Set":                                             {siteOther, 1, "moves an existing snapshot to its new name"},
	"capture.go captureSnapshot persistSnapshot":                                                   {siteChecked, 1, "persistSnapshot refuses"},
	"capture.go persistSnapshot secret.Backend.Set":                                                {siteChecked, 1, "refuses before it stores"},
	"claude_plaintext_move.go moveClaudePlaintextFallback preservation.Store.Save":                 {siteOther, 2, "claude's plaintext login"},
	"codex_app_config.go writeConfig patch.WriteFileAtomicRoot":                                    {siteOther, 1, "the app's config.toml"},
	"codex_app_home.go save patch.WriteFileAtomicRoot":                                             {siteOther, 1, "the app home's record file"},
	"codex_conversations_split.go preserveCodexLoginAt preservation.Store.Save":                    {siteOther, 1, "keeps the whole login that an earlier kae used"},
	"codex_conversations.go save patch.WriteFileAtomicRoot":                                        {siteOther, 1, "names of conversations by ID"},
	"codex_app_login.go writeCodexLoginCopy writeManagedCodexCredentialAt":                         {sitePreserved, 1, "replaces only a login copy kae made, which ReadAppLogin reads and refuses with other_sessions (CREDENTIAL-RULES § Login copies)"},
	"companion.go runCompanionAdd secret.Backend.Set":                                              {siteOther, 1, "a companion secret"},
	"dircred_identity.go retractDirIdentity applyLive":                                             {siteOther, 1, "an identity-only artifact"},
	"dircred_identity.go writeDirIdentity applyLive":                                               {siteOther, 1, "an identity-only artifact"},
	"dircred_store.go removeDirCredential applyLive":                                               {siteChecked, 1, "refuses a store that holds other saved logins"},
	"dircred.go materializeLockedDirCredential applyLive":                                          {siteChecked, 1, "refuseStoreOtherLogins"},
	"dircred.go Set secret.Backend.Set":                                                            {siteOther, 1, "claude's launch harvest wrapper, which delegates the write"},
	"env.go runEnvSet secret.Backend.Set":                                                          {siteOther, 1, "an environment secret"},
	"freshness.go recaptureActiveBeforeSwitch persistSnapshot":                                     {siteChecked, 1, "declines before, and persistSnapshot refuses"},
	"login.go loginFlow persistSnapshot":                                                           {siteChecked, 1, "persistSnapshot refuses"},
	"ops.go applySnapshot applyLive":                                                               {siteChecked, 1, "snapshotValues refuses a saved login that holds one"},
	"ops.go clearUnrecordedIdentity applyLive":                                                     {siteOther, 1, "an identity-only artifact"},
	"ops.go createBackup secret.Backend.Set":                                                       {siteRestore, 1, "records what is live"},
	"ops.go restoreRecord applyLive":                                                               {siteRestore, 1, "restores a recorded backup"},
	"preservation_codex_shared.go Set secret.Backend.Set":                                          {sitePreserved, 1, "the preservation records' own backend"},
	"preservation_codex_shared.go writeManagedCodexCredential writeManagedCodexCredentialAt":       {sitePreserved, 1, "the writer; its callers keep the old document first"},
	"preservation.go writePreservationCredential applyLive":                                        {siteRestore, 1, "restores a preserved copy"},
	"preservation.go writePreservationCredential writeManagedCodexCredential":                      {siteRestore, 1, "restores a preserved copy"},
	"relogin_codex_managed.go applyManagedCodexLogin writeManagedCodexCredentialAt":                {sitePreserved, 1, "a relogin keeps the old document in a preservation record first"},
	"relogin_codex_prepared.go set secret.Backend.Set":                                             {sitePreserved, 1, "a prepared relogin, applied by a preserved write"},
	"relogin_codex_resident_browser.go commitRunningCodexBrowserLogin preservation.Store.Save":     {sitePreserved, 1, "keeps the old document"},
	"relogin_codex_resident_browser.go commitRunningCodexBrowserLogin writeManagedCodexCredential": {sitePreserved, 1, "overwrites after the Save above"},
	"relogin.go runReloginFor preservation.Store.Save":                                             {sitePreserved, 1, "keeps the old document"},
	"run_claude_managed_isolated.go writeHomeIdentity applyLive":                                   {siteOther, 1, "an identity-only artifact of claude"},
	"run_codex_config.go bootstrapCodexSharedAuth patch.WriteFileAtomicNewRoot":                    {siteChecked, 1, "its only caller checks the saved login"},
	"run_codex_config.go checkCodexSharedAuth bootstrapCodexSharedAuth":                            {siteChecked, 1, "after the saved login check"},
	"run_codex_config.go checkCodexSharedAuth patch.WriteFileAtomicNewRoot":                        {siteOther, 3, "an empty marker file"},
	"run_codex_config.go recordCodexSharedSource patch.WriteFileAtomicRoot":                        {siteOther, 1, "the shared config's source record"},
	"run_codex_queue.go record patch.WriteFileAtomicRoot":                                          {siteOther, 1, "server generation and directory fingerprint with the SQLite path"},
	"run_codex_tui.go openCodexTUI patch.WriteFileAtomicNewRoot":                                   {siteOther, 1, "a reference file"},
	"run_codex_tui.go openCodexTUI patch.WriteFileAtomicRoot":                                      {siteOther, 1, "a manifest file"},
	"snapshot_store.go saveLaterLoginLocked secret.Backend.Set":                                    {siteChecked, 1, "its callers decline such a login, or move a saved one"},
	"run.go runAuthTransaction persistSnapshot":                                                    {siteChecked, 1, "declines before, and persistSnapshot refuses"},
	"switch_target_recapture.go recaptureTargetBeforeSwitch persistSnapshot":                       {siteChecked, 1, "persistSnapshot refuses"},
}

func TestEveryCredentialWriteSiteIsClassified(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if ok, err := build.Default.MatchFile(".", name); err != nil || !ok {
			continue // another platform's file
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, file)
	}
	imp := importer.ForCompiler(fset, "source", nil)
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}}
	// Files of other platforms (such as _darwin.go on a linux host) are not enumerated.
	var typeErrors []error
	conf := types.Config{Importer: imp, Error: func(err error) { typeErrors = append(typeErrors, err) }}
	conf.Check(cmdPath, fset, parsed, info)
	if len(typeErrors) > 0 {
		t.Fatalf("type check of internal/cmd failed, so the enumeration is incomplete: %v", typeErrors[0])
	}
	secretPkg, err := imp.Import(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	backend, ok := secretPkg.Scope().Lookup("Backend").Type().Underlying().(*types.Interface)
	if !ok {
		t.Fatal("secret.Backend is not an interface")
	}
	implementsBackend := func(typ types.Type) bool {
		return types.Implements(typ, backend) || types.Implements(types.NewPointer(typ), backend)
	}
	namedIn := func(typ types.Type, path, name string) bool {
		if ptr, ok := typ.(*types.Pointer); ok {
			typ = ptr.Elem()
		}
		named, ok := typ.(*types.Named)
		return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == path && named.Obj().Name() == name
	}

	found, saves := map[string]int{}, map[string]bool{}
	for _, file := range parsed {
		name := filepath.Base(fset.Position(file.Pos()).Filename)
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
				callee := ""
				switch f := call.Fun.(type) {
				case *ast.Ident:
					if obj := info.Uses[f]; obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == cmdPath && boundaryCallees[f.Name] {
						callee = f.Name
					}
				case *ast.SelectorExpr:
					if sel := info.Selections[f]; sel != nil {
						switch {
						case f.Sel.Name == "Set" && implementsBackend(sel.Recv()):
							callee = "secret.Backend.Set"
						case f.Sel.Name == "Save" && namedIn(sel.Recv(), preservationPath, "Store"):
							callee = "preservation.Store.Save"
						case boundaryCallees[f.Sel.Name] && sel.Obj().Pkg() != nil && sel.Obj().Pkg().Path() == cmdPath:
							callee = f.Sel.Name
						}
					} else if obj := info.Uses[f.Sel]; obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == patchPath &&
						(f.Sel.Name == "WriteFileAtomicNewRoot" || f.Sel.Name == "WriteFileAtomicRoot") {
						callee = "patch." + f.Sel.Name
					} else if obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == accountPath && obj.Name() == "Save" {
						saves[name+" "+fn.Name.Name+" account.Save"] = true
					}
				}
				if callee != "" {
					found[name+" "+fn.Name.Name+" "+callee]++
				}
				return true
			})
		}
	}
	if len(parsed) == 0 || len(found) == 0 {
		t.Fatalf("nothing enumerated: %d files, %d sites", len(parsed), len(found))
	}
	if os.Getenv("LIST_SITES") != "" {
		for site, n := range found {
			t.Logf("SITE %s = %d", site, n)
		}
	}
	for site, n := range found {
		want, ok := boundarySites[site]
		switch {
		case !ok:
			t.Errorf("%s (%d calls) writes a credential and is not classified: refuse a login that holds other saved logins, or classify it in boundarySites", site, n)
		case want.count != n:
			t.Errorf("%s has %d calls, classified for %d: classify the new call", site, n, want.count)
		}
	}
	for site := range saves {
		if snapshotWriters[site] == "" {
			t.Errorf("%s writes a snapshot outside its lock: use saveLaterLogin, or say in snapshotWriters why it needs none", site)
		}
	}
	for site := range snapshotWriters {
		if found[site] == 0 && !saves[site] {
			t.Errorf("%s is a snapshot writer but no longer exists", site)
		}
	}
	for site := range boundarySites {
		if found[site] == 0 {
			t.Errorf("%s is classified but no longer exists", site)
		}
	}
}
