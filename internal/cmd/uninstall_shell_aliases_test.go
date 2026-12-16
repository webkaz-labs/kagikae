package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// kae uninstall removes the shell aliases an earlier kae registered in mise's
// global config and keeps the rest of the file byte for byte. The fixtures spell
// out what those versions wrote.
func TestUninstallRemovesRegisteredShellAliases(t *testing.T) {
	const (
		dotted = "# >>> kae mise shared-login >>>\n" +
			"shell_alias.claude = \"command kae run --current claude --\"\n" +
			"shell_alias.codex = \"command kae run --current codex --\"\n" +
			"# <<< kae mise shared-login <<<\n"
		block = "\n# >>> kae mise shared-login >>>\n" +
			"claude = \"command kae run --current claude --\"\n" +
			"codex = \"command kae run --current codex --\"\n" +
			"# <<< kae mise shared-login <<<\n"
		fragment = "# Managed by kae mise shared-login.\n[shell_alias]\n" +
			"claude = \"command kae run --current claude --\"\n" +
			"codex = \"command kae run --current codex --\"\n"
		local  = "config.local.toml"
		legacy = "conf.d/kagikae-shared-login.toml"
		env    = "[env]\nPERSONAL_SETTING = 'kept'\n"
	)
	for _, tc := range []struct {
		name, file, content, action, want string
	}{
		{"opens the file", local, dotted + env, constants.UninstallEdit, env},
		{"the only content", local, dotted, constants.UninstallEdit, ""},
		{"under a heading", local, "[shell_alias] # mine" + block + "\nll = 'ls -la'\n" + env, constants.UninstallEdit, "[shell_alias] # mine\nll = 'ls -la'\n" + env},
		{"earlier fragment", legacy, fragment, constants.UninstallRemove, ""},
		{"no registration", local, env, "", env},
		{"changed block", local, dotted[:len(dotted)-1] + " mine\n" + env, constants.UninstallManual, dotted[:len(dotted)-1] + " mine\n" + env},
		{"block inside a string", local, "note = '''\n" + dotted + "'''\n", constants.UninstallManual, "note = '''\n" + dotted + "'''\n"},
		{"changed fragment", legacy, fragment + "ll = 'ls -la'\n", constants.UninstallManual, fragment + "ll = 'ls -la'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			miseDir := t.TempDir()
			app := testApp(t, map[string]string{"MISE_CONFIG_DIR": miseDir})
			path := filepath.Join(miseDir, tc.file)
			writeFile(t, path, tc.content)
			plan := app.discoverUninstallIntegrations(t.Context(), commonOpts{DryRun: true}, nil)
			operations := slices.DeleteFunc(plan.operations, func(op uninstallOperation) bool {
				return op.item.Kind != constants.UninstallShellAliases
			})
			if tc.action == "" {
				if len(operations) != 0 {
					t.Fatalf("planned %+v", operations)
				}
				return
			}
			if len(operations) != 1 || operations[0].item.Action != tc.action || operations[0].item.Path != path {
				t.Fatalf("planned %+v, want %s of %s", operations, tc.action, path)
			}
			if tc.action != constants.UninstallManual {
				if err := app.applyUninstall(operations[0]); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == constants.UninstallRemove {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the fragment remains: %v", err)
				}
				return
			}
			if got := readFile(t, path); got != tc.want {
				t.Fatalf("left %q, want %q", got, tc.want)
			}
		})
	}
}
