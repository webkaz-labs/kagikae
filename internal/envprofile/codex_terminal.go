package envprofile

import (
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// CodexTerminalDefaultEnv identifies built-in context excluded from the shared server.
func CodexTerminalDefaultEnv(key string, terminal bool) bool {
	switch key {
	case "HERDR_BIN_PATH", "HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH",
		"HERDR_TAB_ID", "HERDR_WORKSPACE_ID", "HERDR_SESSION",
		"ORCA_ENVIRONMENT", "ORCA_TERMINAL_HANDLE", constants.CodexExecutorURLEnv:
		return terminal
	default:
		return strings.HasPrefix(key, "HC_") || strings.HasPrefix(key, "_HC_")
	}
}

// ValidCodexTerminalEnvName reports whether a task-context name can be passed to the executor.
func ValidCodexTerminalEnvName(name string) bool {
	if !ValidVarName(name) || CodexTerminalDefaultEnv(name, true) {
		return false
	}
	switch name {
	case "PATH", "HOME", "SHELL", "USER", "LOGNAME", "PWD", "OLDPWD", "SHLVL", "_",
		"TERM", "TERM_PROGRAM", "COLORTERM", "TMPDIR", "TMP", "TEMP", "ENV", "BASH_ENV",
		"CDPATH", "IFS", "SHELLOPTS", "BASHOPTS", "ZDOTDIR", "FPATH", "PYTHONPATH", "PYTHONHOME",
		"NODE_OPTIONS", "NODE_PATH", "RUBYOPT", "PERL5OPT":
		return false
	}
	for _, prefix := range []string{"CODEX_", "KAE_", "OPENAI_", "ANTHROPIC_", "LD_", "DYLD_", "XDG_", "GIT_CONFIG", "GIT_SSH"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	for part := range strings.SplitSeq(name, "_") {
		switch part {
		case "AUTH", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "CREDENTIALS", "KEY", "KEYS":
			return false
		}
	}
	return true
}
