package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// TestEveryCommandHasHelp: kae help <command>, <command> --help and <command> -h
// print the same help on stdout and exit 0, in both languages, for every public
// command and alias. Its synopsis lines are the full help's.
func TestEveryCommandHasHelp(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		if japanese {
			l10ntest.UseJapanese(t)
		}
		_, full := captureStdout(t, func() int { return root([]string{"help"}, testNewApp) })
		for _, command := range commandCandidates() {
			code, want, stderr := captureBoth(t, func() int { return root([]string{"help", command}, testNewApp) })
			if code != constants.ExitOK || stderr != "" {
				t.Fatalf("kae help %s = %d, %q", command, code, stderr)
			}
			if command != "help" { // kae help --help is the full help
				for _, flag := range []string{"--help", "-h", "-help"} {
					if code, got, stderr := captureBoth(t, func() int { return root([]string{command, flag}, testNewApp) }); code != constants.ExitOK || got != want || stderr != "" {
						t.Errorf("kae %s %s = %d, %q, %q; want kae help's text", command, flag, code, got, stderr)
					}
				}
			}
			usage, _, _ := strings.Cut(want, "\n\n")
			lines := strings.Split(usage, "\n")
			if len(lines) < 2 {
				t.Errorf("kae help %s has no synopsis:\n%s", command, want)
			}
			for _, line := range lines {
				if !strings.Contains(full, line+"\n") {
					t.Errorf("kae help %s: %q is not a line of the full help", command, line)
				}
			}
			if !strings.Contains(want, "\n  -config string\n") {
				t.Errorf("kae help %s lacks its flags:\n%s", command, want)
			}
		}
	}
}

// A help flag is found among kae's own arguments only, and a subcommand narrows
// the lines and examples of a group.
func TestHelpRequestScope(t *testing.T) {
	run := func(args ...string) (int, string, string) {
		t.Helper()
		return captureBoth(t, func() int { return root(args, testNewApp) })
	}
	_, watch, _ := run("quota", "watch", "--json", "--help")
	if !strings.Contains(watch, "kae quota watch --local-only") || strings.Contains(watch, "kae quota list") ||
		!strings.Contains(watch, "\nFlags of kae quota, all subcommands together:\n") {
		t.Errorf("quota watch --help must show watch alone:\n%s", watch)
	}
	if _, set, _ := run("env", "set", "-h"); !strings.Contains(set, "kae env set|unset|list ...") || strings.Contains(set, "kae env unset claude") {
		t.Errorf("env set -h:\n%s", set)
	}
	// The second word of relogin is an account's tool, not a subcommand.
	if _, relogin, _ := run("relogin", "codex", "--help"); !strings.Contains(relogin, "kae relogin [<tool>] ") || !strings.Contains(relogin, "\nFlags:\n") {
		t.Errorf("relogin codex --help must keep every form:\n%s", relogin)
	}
	if code, out, _ := run("--json", "--help"); code != constants.ExitOK || out != helpGolden(t) {
		t.Errorf("--json --help = %d:\n%s", code, out)
	}
	for _, args := range [][]string{
		{"run", "claude", "main", "--", "tool", "--help"}, // the child's flag
		{"run", "--resume", "--help"},                     // another flag's value
		{"switch", "--help"},                              // a removed command says what replaced it
	} {
		if _, ok := helpRequest(args); ok {
			t.Errorf("%q must not be answered with help", args)
		}
	}
	// The shell function moves to what __cd prints on stdout.
	if code, stdout, stderr := run(cdPathCommand, "--help"); code != constants.ExitOK || stdout != "" || !strings.Contains(stderr, "kae cd claude") {
		t.Errorf("%s --help = %d, %q, %q", cdPathCommand, code, stdout, stderr)
	}
	if code, stdout, stderr := run("help", "usee"); code != constants.ExitUsage || stdout != "" || !strings.Contains(stderr, `did you mean "use"`) {
		t.Errorf("help usee = %d, %q, %q", code, stdout, stderr)
	}
}

// The examples are the one part of a command's help written by hand, so their
// commands and flags are checked against the parser's.
func TestHelpExamplesUseExistingCommandsAndFlags(t *testing.T) {
	for command, takesPositional := range positionalCommands {
		if takesPositional && len(commandExamples[command]) == 0 {
			t.Errorf("%s has no example", command)
		}
	}
	for command, examples := range commandExamples {
		if !slices.Contains(completionCommands, command) {
			t.Errorf("examples for %q, which is not a command", command)
		}
		flags := flagSetFor(command)
		for _, example := range examples {
			own, _, _ := strings.Cut(example, " -- ")
			if !strings.Contains(own, "kae "+command) {
				t.Errorf("%s: %q does not run it", command, example)
			}
			for _, word := range strings.Fields(own) {
				if name, _, _, ok := splitFlagArg(word); ok && flags.Lookup(name) == nil {
					t.Errorf("%s: %q uses the unknown flag %s", command, example, word)
				}
			}
		}
	}
}
