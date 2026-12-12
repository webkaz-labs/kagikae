package cmd

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// iterSynced resolves st.Synced into (envVar, dir) pairs in canonical tool
// order, skipping tools that have no entry in synced and tools with no stable
// home-isolation env var (e.g. agy/cursor).
func (app *App) iterSynced(st *state.State) []envDir {
	var out []envDir
	for _, tool := range constants.Tools {
		account, ok := st.Synced[tool]
		if !ok {
			continue
		}
		if envVar := isolationEnvVar(tool); envVar != "" {
			out = append(out, envDir{envVar, app.Paths.GlobalIsolatedHomeDir(tool, account)})
			if entry, ok := globalManagedCredentialEntry(st, tool, account); ok {
				out = append(out, entry)
			} else if entry, ok := app.credentialEntry(tool, account); ok {
				out = append(out, entry)
			}
		}
	}
	return out
}

// globalManagedCredentialEntry is the credential entry of a global binding that
// opted into the managed login: the generation its record names, applied only
// while the record names the synced account. The fragment therefore stays
// derived from state alone (docs/ADAPTERS.md § Managed login source).
func globalManagedCredentialEntry(st *state.State, tool, account string) (envDir, bool) {
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
	if !ok || tool != constants.ToolClaude || record.Account != account || record.LoginDir == "" {
		return envDir{}, false
	}
	return envDir{credentialEnvVar(tool), record.LoginDir}, true
}

// renderGlobalFragment renders the kae-owned global mise fragment for global
// isolated mode (kae use -i): an [env] block pointing each globally isolated
// tool's home-isolation env var at its private home, plus — for a tool that can
// address its credential separately — the credential variable at the *account's*
// store, which is not private to the home (credentialEntry). Unlike the per-directory
// fragment it carries no KAE_PROFILE and no kae: metadata records — state.json
// `synced` and the global managed-login record are the source of truth, so the
// fragment is purely derived. Tools are emitted in canonical order for stable,
// diffable output.
func (app *App) renderGlobalFragment(st *state.State) string {
	var b strings.Builder
	fmt.Fprintln(&b, "# kagikae-managed mise fragment — do not edit by hand.")
	fmt.Fprintln(&b, globalIsolatedOwnershipLine)
	fmt.Fprintln(&b, "# Your mise.toml is never touched.")
	fmt.Fprintln(&b, "[env]")
	for _, e := range app.iterSynced(st) {
		fmt.Fprintf(&b, "%s = %q\n", e.envVar, e.dir)
	}
	return b.String()
}

// regenGlobalFragment replaces the isolated settings while retaining recognized
// completion. An empty regular file is removed; an existing symlink stays intact.
func (app *App) regenGlobalFragment(st *state.State) error {
	f, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil {
		return err
	}
	_, hook, _, err := splitGlobalMise(f.content)
	if err != nil {
		return err
	}
	isolated := ""
	if len(st.Synced) > 0 {
		isolated = app.renderGlobalFragment(st)
	}
	return f.write(isolated + hook)
}

// globalFragmentConsistent compares only the isolated portion with synced state.
// A recognized completion registration remains valid when isolation is empty.
func (app *App) globalFragmentConsistent(st *state.State) (bool, error) {
	f, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil {
		return false, err
	}
	return app.globalFragmentContentConsistent(f.content, st)
}

func (app *App) globalFragmentContentConsistent(content string, st *state.State) (bool, error) {
	isolated, _, _, err := splitGlobalMise(content)
	if err != nil {
		return false, err
	}
	expected := ""
	if len(st.Synced) > 0 {
		expected = app.renderGlobalFragment(st)
	}
	isolated = strings.Replace(isolated, legacyGlobalIsolatedOwnershipLine, globalIsolatedOwnershipLine, 1)
	return isolated == expected, nil
}

// teardownSynced drops the given tools from state.synced and regenerates (or
// deletes) the global mise fragment — the documented teardown of kae use -i,
// run by kae use -s / bare kae use after it switches the real home in place. A
// no-op (no state write) when none of the tools is globally isolated and the
// derived fragment already agrees with state. A stale/crash-left fragment is
// regenerated from current state under the same lock even on that fast path.
func (app *App) teardownSynced(tools []string) error {
	_, err := app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		changed := false
		for _, tool := range tools {
			if _, ok := st.Synced[tool]; ok {
				delete(st.Synced, tool)
				changed = true
			}
		}
		return changed
	})
	if err != nil {
		return err
	}
	return nil
}

// globalExportFallback renders the `export VAR=value` lines reproducing the
// global fragment's [env] block in the current shell, for when mise activation
// is not detected (so the binding takes effect immediately).
func (app *App) globalExportFallback(st *state.State) string {
	var b strings.Builder
	for _, e := range app.iterSynced(st) {
		fmt.Fprintf(&b, "export %s=%s\n", e.envVar, shellSingleQuote(e.dir))
	}
	return b.String()
}

// globalMiseEnv decodes the [env] table of the global fragment's isolated
// portion, as splitGlobalMise returns it.
func globalMiseEnv(isolated string) (map[string]string, error) {
	var doc struct {
		Env map[string]string `toml:"env"`
	}
	if _, err := toml.Decode(isolated, &doc); err != nil {
		return nil, err
	}
	return doc.Env, nil
}
