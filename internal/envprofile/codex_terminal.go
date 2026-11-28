package envprofile

import (
	"slices"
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

var codexTerminalComparedEnv = []string{
	"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
	"http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"CODEX_CA_CERTIFICATE", "SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE",
}

var codexTerminalLocaleEnv = []string{"LANG", "LC_ALL", "LC_CTYPE"}

// CodexTerminalLocaleEnv returns the server locale settings eligible for explicit isolation.
func CodexTerminalLocaleEnv() []string { return slices.Clone(codexTerminalLocaleEnv) }

// CodexTerminalComparedEnv returns the server settings that must match for reuse.
func CodexTerminalComparedEnv() []string { return slices.Clone(codexTerminalComparedEnv) }

// CodexTerminalServerEnv identifies ambient settings available to the shared server.
func CodexTerminalServerEnv(name string) bool {
	switch name {
	case "PATH", "SHELL", "USER", "LOGNAME", "TMPDIR", "TMP", "TEMP", "XDG_CACHE_HOME":
		return true
	default:
		return slices.Contains(codexTerminalComparedEnv, name) || slices.Contains(codexTerminalLocaleEnv, name)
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
