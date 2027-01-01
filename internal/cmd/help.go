package cmd

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// The help of one command (docs/CLI.md § Help) is cut out of what already exists:
// its lines of helpUsage, as the selected language renders them, and the flag set
// its parser uses. Only the examples are written for it.

// commandExamples holds command lines to copy, per command, verbatim in every
// language. help_test.go checks the command and every flag in them.
var commandExamples = map[string][]string{
	"doctor":       {"kae doctor", "kae doctor claude --json"},
	"add":          {"kae add claude main", "kae add --no-login codex main"},
	"use":          {"kae use main", "kae use claude side", "kae use claude side --dry-run"},
	"pin":          {"kae pin main", "kae pin -i main", "kae pin claude side"},
	"pin-plugins":  {"kae pin-plugins status --json", "kae pin-plugins set ask --expected 0 -- orch-hooks@dotfiles", "kae pin-plugins apply --dry-run"},
	"unpin":        {"kae unpin"},
	"uninstall":    {"kae uninstall --dry-run"},
	"relogin":      {"kae relogin", "kae relogin claude main", "kae relogin codex main"},
	"run":          {"kae run claude side", "kae run codex side -- codex exec \"hello\"", "kae run -i claude side -- claude"},
	"env":          {"kae env set claude main ANTHROPIC_API_KEY", "kae env unset claude main ANTHROPIC_API_KEY", "kae env list"},
	"companion":    {"kae companion add main git email=you@example.com name=\"Your Name\"", "kae companion add main gh GH_TOKEN", "kae companion rm main gh", "kae companion list", "kae companion show"},
	"mise":         {"kae mise init", "kae mise init -P main --auto --write"},
	"accounts":     {"kae accounts --full"},
	"account":      {"kae account rename claude main side", "kae account rm claude side", "kae account set-identity claude main you@example.com"},
	"profile":      {"kae profile save main", "kae profile set main claude main", "kae profile unset main claude", "kae profile default main", "kae profile rm side", "kae profile list"},
	"ls":           {"kae ls", "kae ls claude", "kae ls --pins", "kae ls claude --current"},
	"open":         {"kae open repo", "kae open claude --pick"},
	"cd":           {"kae cd claude", "kae cd codex --project"},
	"app":          {"kae app open codex side", "kae app list", "kae app rm codex side"},
	"status":       {"kae status --full"},
	"preservation": {"kae preservation list", "kae preservation restore <id>", "kae preservation rm <id>"},
	"backup":       {"kae backup list"},
	"resume":       {"kae resume codex", "kae resume codex side", "kae resume codex --json"},
	"sessions":     {"kae sessions claude", "kae sessions codex"},
	"quota":        {"kae quota watch", "kae quota codex", "kae quota claude", "kae quota list --tool claude --json", "kae quota pick --tool claude --json --explain", "kae quota history", "kae quota clear --dry-run"},
	"statusline":   {"kae statusline claude --diagnose"},
	"approve":      {"kae approve claude --dry-run", "kae approve claude main side"},
	"rollback":     {"kae rollback --dry-run", "kae rollback"},
	"completion":   {"eval \"$(kae completion zsh)\"", "kae completion zsh --install"},
	"schema":       {"kae schema --json"},
	"help":         {"kae help use", "kae help quota watch"},
}

// helpRequest answers a command line that holds a help flag among kae's own
// arguments (before any `--`, and not as another flag's value): the help of the
// command, or the full help when flags come first. ok is false when the line asks
// for no help, or names no command with help, which then runs as typed.
func helpRequest(args []string) (code int, ok bool) {
	command, sub, rest := "", "", args
	if !strings.HasPrefix(args[0], "-") {
		command, rest = args[0], args[1:]
	}
	out := io.Writer(os.Stdout)
	if command == cdPathCommand {
		// The kae shell function moves to what this prints on stdout.
		command, out = "cd", os.Stderr
	}
	flags := flagSetFor(command)
	for i := 0; i < len(rest) && rest[i] != "--"; i++ {
		name, _, hasValue, isFlag := splitFlagArg(rest[i])
		known := flags.Lookup(name)
		switch {
		case !isFlag:
			if sub == "" {
				sub = rest[i]
			}
		case known != nil:
			if flagTakesValue(known) && !hasValue {
				i++
			}
		case (name == "help" || name == "h") && !hasValue:
			if command == "" {
				printHelp()
				return constants.ExitOK, true
			}
			return constants.ExitOK, command != "help" && printCommandHelp(out, command, sub)
		}
	}
	return constants.ExitOK, false
}

// cmdHelp is `kae help [<command> [<subcommand>]]`.
func cmdHelp(args []string) int {
	_, words := splitArgs(args)
	if len(words) == 0 {
		printHelp()
		return constants.ExitOK
	}
	sub := ""
	if len(words) > 1 {
		sub = words[1]
	}
	if !printCommandHelp(os.Stdout, words[0], sub) {
		return unknownCommand(words[0])
	}
	return constants.ExitOK
}

func unknownCommand(name string) int {
	return usageError("unknown command: %s (see kae help)%s", name, didYouMean(name, commandCandidates()))
}

// printCommandHelp writes the help of one command, narrowed to sub when that is
// one of its subcommands. It reports false, having written nothing, for a command
// kae help does not list.
func printCommandHelp(w io.Writer, command, sub string) bool {
	if canon, ok := commandAliases[command]; ok {
		command = canon
	}
	heading, lines, narrowed := commandUsage(l10n.Sprintf(helpUsage), command, sub)
	if len(lines) == 0 {
		return false
	}
	fmt.Fprintln(w, heading)
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	if examples := examplesFor(command, sub); len(examples) > 0 {
		fmt.Fprintf(w, "\n%s\n  %s\n", l10n.Sprintf("Examples:"), strings.Join(examples, "\n  "))
	}
	flags := l10n.Sprintf("Flags:")
	if narrowed {
		// The group has one parser, so these are not the subcommand's own.
		flags = l10n.Sprintf("Flags of kae %s, all subcommands together:", command)
	}
	fmt.Fprintf(w, "\n%s\n", flags)
	printFlagList(w, snapshotFlags(flagSetFor(command)))
	return true
}

// commandUsage returns the heading of usage and the lines of command: every
// synopsis that starts with it, each with the description below it. When the
// command's second word is always a subcommand, sub keeps the synopses naming it and
// narrowed is true.
func commandUsage(usage, command, sub string) (heading string, lines []string, narrowed bool) {
	all := strings.Split(strings.TrimRight(usage, "\n"), "\n")
	type synopsis struct {
		subs  []string
		lines []string
	}
	var found []synopsis
	inside, grouped, named := false, true, false
	for _, line := range all[1:] {
		if strings.HasPrefix(line, "  "+toolName+" ") {
			words := strings.Fields(line)
			if inside = words[1] == command; inside {
				var subs []string
				if len(words) > 2 && !strings.ContainsAny(words[2][:1], "<[-|") {
					subs = strings.Split(words[2], "|")
				}
				grouped = grouped && subs != nil
				named = named || slices.Contains(subs, sub)
				found = append(found, synopsis{subs: subs})
			}
		}
		if inside {
			last := &found[len(found)-1]
			last.lines = append(last.lines, line)
		}
	}
	narrowed = grouped && named
	for _, s := range found {
		if !narrowed || slices.Contains(s.subs, sub) {
			lines = append(lines, s.lines...)
		}
	}
	return all[0], lines, narrowed
}

// examplesFor returns the examples of command, or only those of sub when it has any.
func examplesFor(command, sub string) []string {
	var narrowed []string
	for _, example := range commandExamples[command] {
		if words := strings.Fields(example); len(words) > 2 && words[2] == sub {
			narrowed = append(narrowed, example)
		}
	}
	if narrowed != nil {
		return narrowed
	}
	return commandExamples[command]
}
