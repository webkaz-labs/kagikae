package cmd

import (
	"context"
	"flag"
	"fmt"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// completionCommands is the first-word candidate set for shell completion: the
// public commands routed by root() (aliases and the hidden __complete backend
// omitted to keep the list tidy). Surfaced through `kae __complete commands`.
// Keep in lockstep with root().
var completionCommands = []string{
	"init", "edit", "doctor", "add", "use", "approve", "pin", "pin-plugins", "unpin", "uninstall", "relogin", "run", "env",
	"companion", "mise", "accounts", "ls", "open", "cd", "app", "account", "profile", "status",
	"backup", "preservation", "resume", "sessions", "quota", "statusline", "rollback", "completion", "schema", "version", "help",
}

// completionCommandAliases are the one-letter command aliases root() routes
// (u=use, p=pin, s=status, d=doctor, r=run). They are kept out of
// completionCommands (which feeds `kae __complete commands` and stays a tidy
// public list) but ARE in the did-you-mean match set, so a near miss of an
// alias is still caught. Keep in lockstep with root().
var completionCommandAliases = []string{"u", "p", "s", "d", "r"}

// commandCandidates is the did-you-mean match set for an unknown first word:
// the public commands plus their one-letter aliases. Built from the same
// completionCommands list `kae __complete commands` returns, so suggestions
// never drift from the real router.
func commandCandidates() []string {
	candidates := make([]string, 0, len(completionCommands)+len(completionCommandAliases))
	candidates = append(candidates, completionCommands...)
	candidates = append(candidates, completionCommandAliases...)
	return candidates
}

// cmdCompletion emits a shell completion script and optionally installs it:
//
//	kae completion <bash|zsh|fish> [--install | --no-function]
//
// The emitted script is dynamic — it calls `kae __complete` (complete.go) at
// completion time rather than baking a static word list, so candidates always
// track the live router/config/state. Printed, it also defines the kae shell
// function (shellFunctionScript), because printing is what the paths that source
// it in the current shell use (rc eval, the mise hook); --no-function prints the
// completion alone, the shape of a completion file. With --install, the script
// is registered interactively (completion_install.go): the shell's standard
// completions dir (default; the completion alone), a global mise [hooks.enter]
// (opt-in), or print-only (what the bare command prints).
func cmdCompletion(_ context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	var install, refresh, noFunction bool
	opts, ok := parseCommon("completion", flags, false, func(fs *flag.FlagSet) {
		registerCompletionFlags(fs, &install, &refresh, &noFunction)
	})
	if !ok {
		return constants.ExitUsage
	}
	// --refresh rewrites whatever is already registered, across shells, so it
	// takes no shell argument and does not combine with --install.
	if refresh {
		if install || noFunction || len(positionals) != 0 {
			return usageLine("completion --refresh")
		}
		return runCompletionRefresh(newApp(opts.ConfigPath), opts)
	}
	if len(positionals) != 1 || install && noFunction {
		return usageLine("completion <bash|zsh|fish> [--install | --no-function] | " + toolName + " completion --refresh")
	}
	shell := positionals[0]
	script, ok := completionScript(shell)
	if !ok {
		return usageError(unsupportedShellFormat, shell)
	}
	if !install {
		if noFunction {
			fmt.Print(script)
		} else {
			fmt.Print(completionEvalScript(shell))
		}
		return constants.ExitOK
	}
	app := newApp(opts.ConfigPath)
	return runCompletionInstall(app, opts, shell, script)
}

// completionScript returns the dynamic completion script for a shell — the
// completion alone, which is what a completion file holds; ok is false for an
// unsupported shell.
func completionScript(shell string) (string, bool) {
	switch shell {
	case "bash":
		return bashCompletionScript, true
	case "zsh":
		return zshCompletionScript, true
	case "fish":
		return fishCompletionScript, true
	default:
		return "", false
	}
}

// completionEvalScript is what `kae completion <shell>` prints: the completion
// script and then the kae shell function. Only the paths that source the output
// in the current shell (rc eval, the mise enter hook) get the function; a
// completion file is completionScript alone, since the shell loads it lazily, on
// the first completion, which would define the function mid-session. shell must
// be one completionScript accepts.
func completionEvalScript(shell string) string {
	script, _ := completionScript(shell)
	return script + shellFunctionScript(shell)
}

// shellFunctionScript is the kae shell function (docs/CLI.md § kae open and kae
// cd Semantics): it passes every command but cd to the binary, and for cd moves
// the shell to the path the hidden `kae __cd` prints — only when that exits 0
// with a path, otherwise returning its exit code with its stderr untouched.
func shellFunctionScript(shell string) string {
	if shell == "fish" {
		return fishShellFunction
	}
	return posixShellFunction
}

// posixShellFunction serves bash and zsh. The `function` keyword, not `kae()`,
// because a user's `alias kae=…` is expanded in `kae() {` — zsh then fails the
// whole eval, completion with it — and not after `function`. `command` skips the
// function itself; `builtin cd --` keeps a user's cd wrapper out, and the quotes
// keep a path with spaces one word.
const posixShellFunction = `# kae shell function: kae cd moves this shell; every other command runs kae.
function kae {
  if [ "${1-}" = cd ]; then
    shift
    local kae_dir
    kae_dir="$(command kae ` + cdPathCommand + ` "$@")" || return
    if [ -n "$kae_dir" ]; then
      builtin cd -- "$kae_dir"
    fi
  else
    command kae "$@"
  fi
}
`

// fishShellFunction is the best-effort fish form (fish is not a verified shell,
// docs/CLI.md § Shell completion). `set` returns the command substitution's
// status, which `or return` passes on. It moves with fish's `cd` function, not
// `builtin cd`, which would leave $dirprev and `cd -` behind.
const fishShellFunction = `# kae shell function: kae cd moves this shell; every other command runs kae.
function kae
    if test (count $argv) -gt 0; and test "$argv[1]" = cd
        set -e argv[1]
        set -l kae_dir (command kae ` + cdPathCommand + ` $argv)
        or return
        if test -n "$kae_dir"
            cd "$kae_dir"
        end
    else
        command kae $argv
    end
end
`

// The generated scripts route by word position to a `kae __complete` kind:
// word 1 → commands; the argument positions → tools/profiles/accounts/
// companions/companion-knobs. Account completion passes the preceding tool word
// so `kae use claude <TAB>` scopes to claude's accounts, and companion-knob
// completion passes the companion id (`kae companion add main git <TAB>` →
// git's knobs). The live lists come from the backend; the small,
// rarely-changing sub-verb sets (e.g. account rm/rename, companion add/rm/list/show,
// the shells for completion) are inlined here since they are not part of the
// `__complete` kind contract.

const reloginScopeChoices = constants.ReloginScopeDirectory + " " + constants.ReloginScopeGlobal + " " +
	constants.ReloginScopeIsolated + " " + constants.ReloginScopeSharedRun

const bashCompletionScript = `# kae bash completion — eval "$(kae completion bash)"
# Dynamic: candidates come from ` + "`kae __complete`" + `, so they track live state.
# Reconstruct arguments without evaluation: COMP_WORDS loses whether '=' was
# adjacent to a flag, separated by whitespace, or part of a longer value.
_kae_bash_words() {
  # Readline's cursor offset is bytes, including in a multibyte locale.
  local LC_ALL=C
  local line="${COMP_LINE:0:COMP_POINT}" ch quote='' token='' started=0 escaped=0 j
  kae_words=()
  for (( j=0; j<${#line}; j++ )); do
    ch="${line:j:1}"
    if [ "$escaped" -eq 1 ]; then
      escaped=0
      if [ "$ch" != $'\n' ]; then token+="$ch"; started=1; fi
      continue
    fi
    if [ "$quote" = "'" ]; then
      if [ "$ch" = "'" ]; then quote=''; else token+="$ch"; fi
      continue
    fi
    if [ "$ch" = '\' ]; then
      if [ "$quote" = '"' ]; then
        case "${line:j+1:1}" in
          '$'|` + "'`'" + `|'"'|'\'|$'\n') escaped=1 ;;
          *) token+="$ch" ;;
        esac
      else
        escaped=1
      fi
      continue
    fi
    if [ "$quote" = '"' ]; then
      if [ "$ch" = '"' ]; then quote=''; else token+="$ch"; fi
      continue
    fi
    case "$ch" in
      "'"|'"') quote="$ch"; started=1 ;;
      ' '|$'\t'|$'\n')
        if [ "$started" -eq 1 ]; then kae_words+=("$token"); token=''; started=0; fi
        ;;
      ';'|'|'|'&') kae_words=(); token=''; started=0 ;;
      *) token+="$ch"; started=1 ;;
    esac
  done
  # The last element is always the current argument, including an empty slot.
  kae_words+=("$token")
}
_kae() {
  local cur cmd i
  local -a kae_words
  local cursor=$COMP_CWORD
  kae_words=("${COMP_WORDS[@]}")
  if [ -n "${COMP_LINE-}" ]; then
    _kae_bash_words
    cursor=$((${#kae_words[@]} - 1))
  fi
  cur="${kae_words[cursor]}"
  if [ "$cursor" -eq 1 ]; then
    COMPREPLY=( $(compgen -W "$(kae __complete commands)" -- "$cur") )
    return
  fi
  cmd="${kae_words[1]}"
  COMPREPLY=()
  # Consume registered flag values before routing positionals. Like splitArgs,
  # a bare -- is a flag token; it does not change the parsing mode.
  local valued=" $(kae __complete valued-flags "$cmd" | tr '\n' ' ') "
  local pending=0 word dry_run=0 verify_browser=0 due=0 watch=0 automatic=0
  local -a pos=()
  for (( i=2; i<cursor; i++ )); do
    word="${kae_words[i]}"
    if [ "$word" = -- ] && { [ "$cmd" = run ] || [ "$cmd" = r ]; }; then return; fi
    if [ "$pending" -eq 1 ]; then
      pending=0
      continue
    fi
    case "$word" in
      --dry-run|-dry-run) dry_run=1 ;;
      --dry-run=*|-dry-run=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) dry_run=1 ;;
          0|f|F|FALSE|false|False) dry_run=0 ;;
        esac
        ;;
      --due|-due) due=1 ;;
      --due=*|-due=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) due=1 ;;
          0|f|F|FALSE|false|False) due=0 ;;
        esac
        ;;
      --automatic|-automatic) automatic=1; pending=1 ;;
      --automatic=*|-automatic=*) automatic=1 ;;
      --watch|-watch) watch=1 ;;
      --watch=*|-watch=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) watch=1 ;;
          0|f|F|FALSE|false|False) watch=0 ;;
        esac
        ;;
      --verify-browser|-verify-browser) verify_browser=1 ;;
      --verify-browser=*|-verify-browser=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) verify_browser=1 ;;
          0|f|F|FALSE|false|False) verify_browser=0 ;;
        esac
        ;;
      -*=*) ;;
      -*)
        case "$valued" in *" $word "*) pending=1 ;; esac
        ;;
      *) pos+=("$word") ;;
    esac
  done
  if [ "$pending" -eq 1 ]; then
    if [ "$cmd" = relogin ] && [ "$watch" -eq 1 ]; then return; fi
    case "$cmd:$word" in
      relogin:--automatic|relogin:-automatic)
        COMPREPLY=( $(compgen -W "status enable disable" -- "$cur") )
        ;;
      relogin:--scope|relogin:-scope)
        if [ "$due" -eq 1 ]; then return; fi
        if [ "$dry_run" -eq 1 ]; then
          COMPREPLY=( $(compgen -W "` + reloginScopeChoices + `" -- "$cur") )
        elif [ "$verify_browser" -eq 0 ]; then
          case "${pos[0]}" in
            claude) COMPREPLY=( $(compgen -W "directory global shared-config" -- "$cur") ) ;;
            codex) COMPREPLY=( $(compgen -W "shared-config" -- "$cur") ) ;;
          esac
        fi
        ;;
      relogin:--browser-login|relogin:-browser-login)
        COMPREPLY=( $(compgen -W "` + constants.ReloginPrepare + " " + constants.ReloginApply + " " + constants.ReloginDiscard + `" -- "$cur") )
        ;;
      quota:--tool|quota:-tool) COMPREPLY=( $(compgen -W "claude codex" -- "$cur") ) ;;
      quota:--account|quota:-account) COMPREPLY=( $(compgen -W "$(kae __complete quota-accounts)" -- "$cur") ) ;;
    esac
    return
  fi
  # An attached value is not a flag-name completion request.
  case "$cur" in -*=*) return ;; esac
  if [[ "$cur" == -* ]]; then
    COMPREPLY=( $(compgen -W "$(kae __complete flags "$cmd")" -- "$cur") )
    return
  fi
  local np=${#pos[@]}
  case "$cmd" in
    use|u|pin|p|run|r)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete profiles) $(kae __complete tools)" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[0]}")" -- "$cur") )
      fi
      ;;
    add|doctor|d)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete tools)" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[0]}")" -- "$cur") )
      fi
      ;;
    relogin)
      if [ "$due" -eq 1 ] || [ "$watch" -eq 1 ]; then return; fi
      if [ "$automatic" -eq 1 ]; then
        if [ "$np" -eq 0 ]; then COMPREPLY=( $(compgen -W "claude" -- "$cur") ); fi
        return
      fi
      if [ "$verify_browser" -eq 1 ]; then
        if [ "$np" -eq 0 ]; then
          COMPREPLY=( $(compgen -W "claude codex" -- "$cur") )
        elif [ "$np" -eq 1 ]; then
          case "${pos[0]}" in
            claude|codex) COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[0]}")" -- "$cur") ) ;;
          esac
        fi
      elif [ "$np" -eq 0 ] && [ "$dry_run" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "claude codex" -- "$cur") )
      elif [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete tools)" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        case "${pos[0]}" in
          claude|codex) COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[0]}")" -- "$cur") ) ;;
        esac
      fi
      ;;
    ls|open|cd)
      # <target>; after -s or -i only a tool, and an account only after -i.
      # open and cd take every target but account, whose rows are not places.
      local scope="" targets=ls-targets
      if [ "$cmd" != ls ]; then targets=place-targets; fi
      for (( i=2; i<cursor; i++ )); do
        case "${kae_words[i]}" in
          -i|--isolated|-isolated) scope=i ;;
          -s|--shared|-shared) scope=s ;;
          --places-only|-places-only|--places-only=true|-places-only=true) targets=tools ;;
        esac
      done
      if [ "$np" -eq 0 ] && [ -n "$scope" ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete tools)" -- "$cur") )
      elif [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete "$targets")" -- "$cur") )
      elif [ "$np" -eq 1 ] && [ "$scope" = i ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[0]}")" -- "$cur") )
      fi
      ;;
    account)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "rm rename set-identity" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete tools)" -- "$cur") )
      elif [ "$np" -eq 2 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[1]}")" -- "$cur") )
      fi
      ;;
    companion)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "add rm list show" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete profiles)" -- "$cur") )
      elif [ "$np" -eq 2 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete companions)" -- "$cur") )
      else
        COMPREPLY=( $(compgen -W "$(kae __complete companion-knobs "${pos[2]}")" -- "$cur") )
      fi
      ;;
    pin-plugins)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "status set apply" -- "$cur") )
      elif [ "$np" -eq 1 ] && [ "${pos[0]}" = "set" ]; then
        COMPREPLY=( $(compgen -W "off ask auto" -- "$cur") )
      fi
      ;;
    profile)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "list save set unset rm default" -- "$cur") )
      fi
      ;;
    env)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "set unset list" -- "$cur") )
      elif [ "${pos[0]}" != "list" ]; then
        # set|unset take <tool> <account> KEY…; list takes no arguments.
        if [ "$np" -eq 1 ]; then
          COMPREPLY=( $(compgen -W "$(kae __complete tools)" -- "$cur") )
        elif [ "$np" -eq 2 ]; then
          COMPREPLY=( $(compgen -W "$(kae __complete accounts "${pos[1]}")" -- "$cur") )
        fi
      fi
      ;;
    app)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "open list rm" -- "$cur") )
      elif [ "${pos[0]}" != list ]; then
        if [ "$np" -eq 1 ]; then
          COMPREPLY=( $(compgen -W "codex" -- "$cur") )
        elif [ "$np" -eq 2 ]; then
          COMPREPLY=( $(compgen -W "$(kae __complete accounts codex)" -- "$cur") )
        fi
      fi
      ;;
    preservation)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "list restore rm" -- "$cur") )
      elif [ "$np" -eq 1 ] && { [ "${pos[0]}" = restore ] || [ "${pos[0]}" = rm ]; }; then
        COMPREPLY=( $(compgen -W "$(kae __complete preservations "${pos[0]}")" -- "$cur") )
      fi
      ;;
    resume)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "codex" -- "$cur") )
      elif [ "$np" -eq 1 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts codex)" -- "$cur") )
      fi
      ;;
    sessions)
      if [ "$np" -eq 0 ]; then
        # --source selects a Codex source; claude takes no --source.
        case " ${kae_words[*]:2:cursor-2} " in
          *" --source"*|*" -source"*) COMPREPLY=( $(compgen -W "codex" -- "$cur") ) ;;
          *) COMPREPLY=( $(compgen -W "codex claude" -- "$cur") ) ;;
        esac
      fi
      ;;
    quota)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "watch codex claude list pick history clear" -- "$cur") )
      fi
      ;;
    statusline)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "claude" -- "$cur") )
      fi
      ;;
    approve)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "claude" -- "$cur") )
      elif [ "$np" -le 2 ] && [ "${pos[0]}" = claude ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete accounts claude)" -- "$cur") )
      fi
      ;;
    backup)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "list" -- "$cur") )
      fi
      ;;
    help)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "$(kae __complete commands)" -- "$cur") )
      fi
      ;;
    completion)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "bash zsh fish" -- "$cur") )
      fi
      ;;
    mise)
      if [ "$np" -eq 0 ]; then
        COMPREPLY=( $(compgen -W "init" -- "$cur") )
      fi
      ;;
  esac
}
complete -F _kae kae
`

const zshCompletionScript = `#compdef kae
# kae zsh completion — eval "$(kae completion zsh)"
# Dynamic: candidates come from ` + "`kae __complete`" + `, so they track live state.
_kae() {
  local cmd i
  local -a pos
  if (( CURRENT == 2 )); then
    compadd -- ${(f)"$(kae __complete commands)"}
    return
  fi
  cmd="${words[2]}"
  local -a valued
  valued=(${(f)"$(kae __complete valued-flags "$cmd")"})
  local pending=0 word dry_run=0 verify_browser=0 due=0 watch=0 automatic=0
  for (( i=3; i<CURRENT; i++ )); do
    word="${words[i]}"
    if [[ "$word" == -- && "$cmd" == (run|r) ]]; then return; fi
    if (( pending )); then
      pending=0
      continue
    fi
    case "$word" in
      --dry-run|-dry-run) dry_run=1 ;;
      --dry-run=*|-dry-run=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) dry_run=1 ;;
          0|f|F|FALSE|false|False) dry_run=0 ;;
        esac
        ;;
      --due|-due) due=1 ;;
      --due=*|-due=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) due=1 ;;
          0|f|F|FALSE|false|False) due=0 ;;
        esac
        ;;
      --automatic|-automatic) automatic=1; pending=1 ;;
      --automatic=*|-automatic=*) automatic=1 ;;
      --watch|-watch) watch=1 ;;
      --watch=*|-watch=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) watch=1 ;;
          0|f|F|FALSE|false|False) watch=0 ;;
        esac
        ;;
      --verify-browser|-verify-browser) verify_browser=1 ;;
      --verify-browser=*|-verify-browser=*)
        case "${word#*=}" in
          1|t|T|TRUE|true|True) verify_browser=1 ;;
          0|f|F|FALSE|false|False) verify_browser=0 ;;
        esac
        ;;
      -*=*) ;;
      -*)
        if (( ${valued[(Ie)$word]} )); then pending=1; fi
        ;;
      *) pos+=("$word") ;;
    esac
  done
  if (( pending )); then
    if [ "$cmd" = relogin ] && [ "$watch" -eq 1 ]; then return; fi
    case "$cmd:$word" in
      relogin:--automatic|relogin:-automatic) compadd -- status enable disable ;;
      relogin:--scope|relogin:-scope)
        if [ "$due" -eq 1 ]; then return; fi
        if (( dry_run )); then
          compadd -- ` + reloginScopeChoices + `
        elif (( !verify_browser )); then
          case "${pos[1]}" in
            claude) compadd -- directory global shared-config ;;
            codex) compadd -- shared-config ;;
          esac
        fi
        ;;
      relogin:--browser-login|relogin:-browser-login) compadd -- ` + constants.ReloginPrepare + " " + constants.ReloginApply + " " + constants.ReloginDiscard + ` ;;
      quota:--tool|quota:-tool) compadd -- claude codex ;;
      quota:--account|quota:-account) compadd -- ${(f)"$(kae __complete quota-accounts)"} ;;
    esac
    return
  fi
  case "${words[CURRENT]}" in -*=*) return ;; esac
  if [[ "${words[CURRENT]}" == -* ]]; then
    compadd -- ${(f)"$(kae __complete flags $cmd)"}
    return
  fi
  local np=${#pos[@]}
  case "$cmd" in
    use|u|pin|p|run|r)
      if (( np == 0 )); then
        compadd -- ${(f)"$(kae __complete profiles)"} ${(f)"$(kae __complete tools)"}
      elif (( np == 1 )); then
        compadd -- ${(f)"$(kae __complete accounts ${pos[1]})"}
      fi
      ;;
    add|doctor|d)
      if (( np == 0 )); then
        compadd -- ${(f)"$(kae __complete tools)"}
      elif (( np == 1 )); then
        compadd -- ${(f)"$(kae __complete accounts ${pos[1]})"}
      fi
      ;;
    relogin)
      if [ "$due" -eq 1 ] || [ "$watch" -eq 1 ]; then return; fi
      if (( automatic )); then
        if (( np == 0 )); then compadd -- claude; fi
        return
      fi
      if (( verify_browser )); then
        if (( np == 0 )); then
          compadd -- claude codex
        elif (( np == 1 )) && [[ "${pos[1]}" == (claude|codex) ]]; then
          compadd -- ${(f)"$(kae __complete accounts ${pos[1]})"}
        fi
      elif (( np == 0 && dry_run )); then
        compadd -- claude codex
      elif (( np == 0 )); then
        compadd -- ${(f)"$(kae __complete tools)"}
      elif (( np == 1 )) && [[ "${pos[1]}" == (claude|codex) ]]; then
        compadd -- ${(f)"$(kae __complete accounts ${pos[1]})"}
      fi
      ;;
    ls|open|cd)
      # <target>; after -s or -i only a tool, and an account only after -i.
      # open and cd take every target but account, whose rows are not places.
      local scope="" targets=ls-targets
      if [[ "$cmd" != ls ]]; then targets=place-targets; fi
      for (( i=3; i<CURRENT; i++ )); do
        case "${words[i]}" in
          -i|--isolated|-isolated) scope=i ;;
          -s|--shared|-shared) scope=s ;;
          --places-only|-places-only|--places-only=true|-places-only=true) targets=tools ;;
        esac
      done
      if (( np == 0 )) && [[ -n "$scope" ]]; then
        compadd -- ${(f)"$(kae __complete tools)"}
      elif (( np == 0 )); then
        compadd -- ${(f)"$(kae __complete $targets)"}
      elif (( np == 1 )) && [[ "$scope" == i ]]; then
        compadd -- ${(f)"$(kae __complete accounts ${pos[1]})"}
      fi
      ;;
    account)
      if (( np == 0 )); then
        compadd -- rm rename set-identity
      elif (( np == 1 )); then
        compadd -- ${(f)"$(kae __complete tools)"}
      elif (( np == 2 )); then
        compadd -- ${(f)"$(kae __complete accounts ${pos[2]})"}
      fi
      ;;
    companion)
      if (( np == 0 )); then
        compadd -- add rm list show
      elif (( np == 1 )); then
        compadd -- ${(f)"$(kae __complete profiles)"}
      elif (( np == 2 )); then
        compadd -- ${(f)"$(kae __complete companions)"}
      else
        compadd -- ${(f)"$(kae __complete companion-knobs ${pos[3]})"}
      fi
      ;;
    pin-plugins)
      if (( np == 0 )); then
        compadd -- status set apply
      elif (( np == 1 )) && [[ "${pos[1]}" == set ]]; then
        compadd -- off ask auto
      fi
      ;;
    profile)
      if (( np == 0 )); then
        compadd -- list save set unset rm default
      fi
      ;;
    env)
      if (( np == 0 )); then
        compadd -- set unset list
      elif [[ "${pos[1]}" != list ]]; then
        # set|unset take <tool> <account> KEY…; list takes no arguments.
        if (( np == 1 )); then
          compadd -- ${(f)"$(kae __complete tools)"}
        elif (( np == 2 )); then
          compadd -- ${(f)"$(kae __complete accounts ${pos[2]})"}
        fi
      fi
      ;;
    app)
      if (( np == 0 )); then
        compadd -- open list rm
      elif [[ "${pos[1]}" != list ]]; then
        if (( np == 1 )); then
          compadd -- codex
        elif (( np == 2 )); then
          compadd -- ${(f)"$(kae __complete accounts codex)"}
        fi
      fi
      ;;
    preservation)
      if (( np == 0 )); then
        compadd -- list restore rm
      elif (( np == 1 )) && [[ "${pos[1]}" == restore || "${pos[1]}" == rm ]]; then
        compadd -- ${(f)"$(kae __complete preservations ${pos[1]})"}
      fi
      ;;
    resume)
      if (( np == 0 )); then
        compadd -- codex
      elif (( np == 1 )); then
        compadd -- ${(f)"$(kae __complete accounts codex)"}
      fi
      ;;
    sessions)
      if (( np == 0 )); then
        # --source selects a Codex source; claude takes no --source.
        if [[ " ${words[3,CURRENT-1]} " == *" --source"* || " ${words[3,CURRENT-1]} " == *" -source"* ]]; then
          compadd -- codex
        else
          compadd -- codex claude
        fi
      fi
      ;;
    quota)
      if (( np == 0 )); then
        compadd -- watch codex claude list pick history clear
      fi
      ;;
    statusline)
      if (( np == 0 )); then
        compadd -- claude
      fi
      ;;
    approve)
      if (( np == 0 )); then
        compadd -- claude
      elif (( np <= 2 )) && [[ "${pos[1]}" == claude ]]; then
        compadd -- ${(f)"$(kae __complete accounts claude)"}
      fi
      ;;
    backup)
      if (( np == 0 )); then
        compadd -- list
      fi
      ;;
    help)
      if (( np == 0 )); then
        compadd -- ${(f)"$(kae __complete commands)"}
      fi
      ;;
    completion)
      if (( np == 0 )); then
        compadd -- bash zsh fish
      fi
      ;;
    mise)
      if (( np == 0 )); then
        compadd -- init
      fi
      ;;
  esac
}
compdef _kae kae
`

const fishCompletionScript = `# kae fish completion — kae completion fish | source
# Dynamic: candidates come from ` + "`kae __complete`" + `, so they track live state.
function __kae_complete
    set -l tokens (commandline -opc)
    set -l n (count $tokens)
    if test $n -le 1
        kae __complete commands
        return
    end
    set -l cmd $tokens[2]
    set -l valued (kae __complete valued-flags $cmd)
    set -l pending 0
    set -l dry_run 0
    set -l verify_browser 0
    set -l due 0
    set -l watch 0
    set -l automatic 0
    set -l pos
    for i in (seq 3 $n)
        set -l word $tokens[$i]
        if test "$word" = --; and contains -- $cmd run r; return; end
        if test $pending -eq 1
            set pending 0
            continue
        end
        if contains -- $word --dry-run -dry-run
            set dry_run 1
        else if string match -rq -- '^--?dry-run=' $word
            switch (string replace -r -- '^--?dry-run=' '' $word)
                case 1 t T TRUE true True
                    set dry_run 1
                case 0 f F FALSE false False
                    set dry_run 0
            end
        else if contains -- $word --due -due
            set due 1
        else if string match -rq -- '^--?due=' $word
            switch (string replace -r -- '^--?due=' '' $word)
                case 1 t T TRUE true True
                    set due 1
                case 0 f F FALSE false False
                    set due 0
            end
        else if contains -- $word --automatic -automatic
            set automatic 1
            set pending 1
        else if string match -rq -- '^--?automatic=' $word
            set automatic 1
        else if contains -- $word --watch -watch
            set watch 1
        else if string match -rq -- '^--?watch=' $word
            switch (string replace -r -- '^--?watch=' '' $word)
                case 1 t T TRUE true True
                    set watch 1
                case 0 f F FALSE false False
                    set watch 0
            end
        else if contains -- $word --verify-browser -verify-browser
            set verify_browser 1
        else if string match -rq -- '^--?verify-browser=' $word
            switch (string replace -r -- '^--?verify-browser=' '' $word)
                case 1 t T TRUE true True
                    set verify_browser 1
                case 0 f F FALSE false False
                    set verify_browser 0
            end
        else if string match -q -- '-*=*' $word
            continue
        else if string match -q -- '-*' $word
            if contains -- $word $valued
                set pending 1
            end
        else
            set -a pos $word
        end
    end
    if test $pending -eq 1
        if test "$cmd" = relogin; and test $watch -eq 1; return; end
        if test "$cmd" = quota; and contains -- $tokens[$n] --tool -tool
            printf '%s\n' claude codex
        else if test "$cmd" = quota; and contains -- $tokens[$n] --account -account
            kae __complete quota-accounts
        else if test "$cmd" = relogin; and contains -- $tokens[$n] --automatic -automatic
            printf '%s\n' status enable disable
        else if test "$cmd" = relogin; and contains -- $tokens[$n] --browser-login -browser-login
            printf '%s\n' ` + constants.ReloginPrepare + " " + constants.ReloginApply + " " + constants.ReloginDiscard + `
        else if test "$cmd" = relogin; and test $due -eq 0; and contains -- $tokens[$n] --scope -scope
            if test $dry_run -eq 1
                printf '%s\n' ` + reloginScopeChoices + `
            else if test $verify_browser -eq 0
                switch "$pos[1]"
                    case claude
                        printf '%s\n' directory global shared-config
                    case codex
                        printf '%s\n' shared-config
                end
            end
        end
        return
    end
    if string match -q -- '-*=*' (commandline -ct)
        return
    end
    if string match -q -- '-*' (commandline -ct)
        kae __complete flags $cmd
        return
    end
    set -l np (count $pos)
    switch $cmd
        case use u pin p run r
            if test $np -eq 0
                kae __complete profiles
                kae __complete tools
            else if test $np -eq 1
                kae __complete accounts $pos[1]
            end
        case add doctor d
            if test $np -eq 0
                kae __complete tools
            else if test $np -eq 1
                kae __complete accounts $pos[1]
            end
        case relogin
            if test $due -eq 1; or test $watch -eq 1; return; end
            if test $automatic -eq 1
                if test $np -eq 0; printf '%s\n' claude; end
                return
            end
            if test $verify_browser -eq 1
                if test $np -eq 0
                    printf '%s\n' claude codex
                else if test $np -eq 1; and contains -- $pos[1] claude codex
                    kae __complete accounts $pos[1]
                end
            else if test $np -eq 0; and test $dry_run -eq 1
                printf '%s\n' claude codex
            else if test $np -eq 0
                kae __complete tools
            else if test $np -eq 1; and contains -- $pos[1] claude codex
                kae __complete accounts $pos[1]
            end
        case ls open cd
            # <target>; after -s or -i only a tool, and an account only after -i.
            # open and cd take every target but account, whose rows are not places.
            set -l targets ls-targets
            if test $cmd != ls
                set targets place-targets
            end
            if contains -- --places-only $tokens; or contains -- -places-only $tokens; or contains -- --places-only=true $tokens; or contains -- -places-only=true $tokens
                set targets tools
            end
            set -l isolated 0
            set -l scoped 0
            if contains -- -i $tokens; or contains -- --isolated $tokens; or contains -- -isolated $tokens
                set isolated 1
                set scoped 1
            end
            if contains -- -s $tokens; or contains -- --shared $tokens; or contains -- -shared $tokens
                set scoped 1
            end
            if test $np -eq 0; and test $scoped -eq 1
                kae __complete tools
            else if test $np -eq 0
                kae __complete $targets
            else if test $np -eq 1; and test $isolated -eq 1
                kae __complete accounts $pos[1]
            end
        case account
            if test $np -eq 0
                printf '%s\n' rm rename set-identity
            else if test $np -eq 1
                kae __complete tools
            else if test $np -eq 2
                kae __complete accounts $pos[2]
            end
        case companion
            if test $np -eq 0
                printf '%s\n' add rm list show
            else if test $np -eq 1
                kae __complete profiles
            else if test $np -eq 2
                kae __complete companions
            else
                kae __complete companion-knobs $pos[3]
            end
        case pin-plugins
            if test $np -eq 0
                printf '%s\n' status set apply
            else if test $np -eq 1; and test "$pos[1]" = set
                printf '%s\n' off ask auto
            end
        case profile
            if test $np -eq 0
                printf '%s\n' list save set unset rm default
            end
        case env
            if test $np -eq 0
                printf '%s\n' set unset list
            else if test "$pos[1]" != list
                # set|unset take <tool> <account> KEY…; list takes no arguments.
                if test $np -eq 1
                    kae __complete tools
                else if test $np -eq 2
                    kae __complete accounts $pos[2]
                end
            end
        case app
            if test $np -eq 0
                printf '%s\n' open list rm
            else if test "$pos[1]" != list
                if test $np -eq 1
                    echo codex
                else if test $np -eq 2
                    kae __complete accounts codex
                end
            end
        case preservation
            if test $np -eq 0
                printf '%s\n' list restore rm
            else if test $np -eq 1; and contains -- "$pos[1]" restore rm
                kae __complete preservations $pos[1]
            end
        case resume
            if test $np -eq 0
                echo codex
            else if test $np -eq 1
                kae __complete accounts codex
            end
        case sessions
            if test $np -eq 0
                # --source selects a Codex source; claude takes no --source.
                if string match -rq -- '^--?source' $tokens[3..$n]
                    printf '%s\n' codex
                else
                    printf '%s\n' codex claude
                end
            end
        case quota
            if test $np -eq 0
                printf '%s\n' watch codex claude list pick history clear
            end
        case statusline
            if test $np -eq 0
                printf '%s\n' claude
            end
        case approve
            if test $np -eq 0
                printf '%s\n' claude
            else if test $np -le 2; and test "$pos[1]" = claude
                kae __complete accounts claude
            end
        case backup
            if test $np -eq 0
                printf '%s\n' list
            end
        case help
            if test $np -eq 0
                kae __complete commands
            end
        case completion
            if test $np -eq 0
                printf '%s\n' bash zsh fish
            end
        case mise
            if test $np -eq 0
                printf '%s\n' init
            end
    end
end
complete -c kae -f -a '(__kae_complete)'
`
