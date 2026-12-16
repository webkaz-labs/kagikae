package cmd

import (
	"path/filepath"
	"reflect"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The claude and codex aliases an earlier kae registered in mise's global
// config. kae no longer writes them; kae uninstall recognizes these exact forms.
const (
	shellAliasClaude = "command kae run --current claude --"
	shellAliasCodex  = "command kae run --current codex --"
	shellAliasTable  = "claude = \"" + shellAliasClaude + "\"\ncodex = \"" + shellAliasCodex + "\"\n"
	shellAliasStart  = "# >>> kae mise shared-login >>>"
	shellAliasEnd    = "# <<< kae mise shared-login <<<"
	// shellAliasFragment is the whole conf.d/kagikae-shared-login.toml.
	shellAliasFragment = "# Managed by kae mise shared-login.\n[shell_alias]\n" + shellAliasTable
	// shellAliasBlock follows a [shell_alias] heading in config.local.toml, and
	// shellAliasDotted opens the file.
	shellAliasBlock  = "\n" + shellAliasStart + "\n" + shellAliasTable + shellAliasEnd + "\n"
	shellAliasDotted = shellAliasStart + "\n" +
		"shell_alias.claude = \"" + shellAliasClaude + "\"\n" +
		"shell_alias.codex = \"" + shellAliasCodex + "\"\n" + shellAliasEnd + "\n"
)

// inspectUninstallShellAliases plans the removal of those aliases.
func (app *App) inspectUninstallShellAliases(p *uninstallPlan) {
	confD := filepath.Dir(app.Paths.MiseGlobalFragmentFile())
	p.inspectFile(constants.UninstallShellAliases, filepath.Join(confD, "kagikae-shared-login.toml"), "", func(content string) ([]byte, bool) {
		return nil, content == shellAliasFragment
	})
	p.inspectFile(constants.UninstallShellAliases, filepath.Join(filepath.Dir(confD), "config.local.toml"), "", shellAliasRemainder)
}

// shellAliasRemainder returns content without the alias block, all of it when
// there is none; ok is false when the block is not one kae wrote.
func shellAliasRemainder(content string) (remainder []byte, ok bool) {
	starts, ends := strings.Count(content, shellAliasStart), strings.Count(content, shellAliasEnd)
	if starts == 0 && ends == 0 {
		return []byte(content), true
	}
	if starts != 1 || ends != 1 {
		return nil, false
	}
	for _, block := range []string{shellAliasDotted, shellAliasBlock} {
		before, after, found := strings.Cut(content, block)
		if found && shellAliasesAreTheOnlyDifference(before+after, content) {
			return []byte(before + after), true
		}
	}
	return nil, false
}

func shellAliasesAreTheOnlyDifference(without, with string) bool {
	var old, next map[string]any
	if _, err := toml.Decode(without, &old); err != nil {
		return false
	}
	if _, err := toml.Decode(with, &next); err != nil {
		return false
	}
	aliases, ok := next["shell_alias"].(map[string]any)
	if !ok || aliases["claude"] != shellAliasClaude || aliases["codex"] != shellAliasCodex {
		return false
	}
	delete(aliases, "claude")
	delete(aliases, "codex")
	if _, existed := old["shell_alias"]; !existed && len(aliases) == 0 {
		delete(next, "shell_alias")
	}
	return reflect.DeepEqual(old, next)
}
