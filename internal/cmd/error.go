package cmd

import (
	"fmt"
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// usageError prints a usage error, localized, and returns the usage exit code.
// It forwards its unchanged format and args to stderrf, which keeps it a
// `go vet` printf wrapper; the newline is added by stderrf, not to the format.
func usageError(format string, args ...any) int {
	stderrf(format, args...)
	return constants.ExitUsage
}

// usageLine prints `usage: kae <synopsis>` and returns the usage exit code; the
// synopsis starts after the command name. Only the `usage:` prefix is
// translated; the synopsis is verbatim in every language (docs/CLI.md
// § Localization), and the catalog test does not read it. A synopsis followed by
// prose (companion add, env set) is not one: usageError takes that whole line as
// one catalog key.
func usageLine(synopsis string) int {
	return usageError("usage: %s", toolName+" "+synopsis)
}

// asksForUsage reports whether a noun group was typed without a subcommand or with a
// help flag, which it answers with its usage line.
func asksForUsage(args []string) bool {
	return len(args) == 0 || args[0] == "--help" || args[0] == "-h"
}

// noSubcommand is the usage error for a subcommand a noun group does not have but
// users expect: the group, the word they typed, the subcommands it does have and
// the remedy naming the command that exists.
func noSubcommand(group, typed, have string, remedy message) int {
	return usageError("kae %s has no %s subcommand (%s); %s", group, typed, have, remedy)
}

// warnf writes a `kae: warning:` line, localized. The prefix stays English
// (docs/CLI.md § Localization) and the catalog key is the text after it, without
// the newline. Like usageError it forwards its unchanged format and args to
// l10n.Sprintf, which keeps it a `go vet` printf wrapper; Fprintln adds the
// newline.
func warnf(format string, args ...any) {
	fmt.Fprintln(os.Stderr, "kae: warning: "+l10n.Sprintf(format, args...))
}

// notef is warnf for a `kae: note:` line.
func notef(format string, args ...any) {
	fmt.Fprintln(os.Stderr, "kae: note: "+l10n.Sprintf(format, args...))
}

// infof is warnf for the bare `kae:` line that continues a warning (the cause or
// the remedy on a second line).
func infof(format string, args ...any) {
	fmt.Fprintln(os.Stderr, "kae: "+l10n.Sprintf(format, args...))
}

// reportf writes a line of a report on stdout, localized: the stdout counterpart
// of warnf. Like usageError it forwards its unchanged format and args to
// l10n.Sprintf, which keeps it a `go vet` printf wrapper; Fprintln adds the
// newline, so a format ends without one. os.Stdout is read at call time so a test
// that swaps it sees the line.
func reportf(format string, args ...any) {
	fmt.Fprintln(os.Stdout, l10n.Sprintf(format, args...))
}

// reportMessage is reportf for text that already travels as a value (a message
// or an error that renders verbatim), which has no format for the catalog test
// to judge.
func reportMessage(m error) {
	fmt.Fprintln(os.Stdout, l10n.Render(m))
}

// stderrf writes a line on stderr with no `kae:` prefix, localized: a menu line
// before a prompt, or guidance that follows a report (a shell step to run). Like
// reportf it forwards its unchanged format and args to l10n.Sprintf, which keeps
// it a `go vet` printf wrapper; Fprintln adds the newline.
func stderrf(format string, args ...any) {
	fmt.Fprintln(os.Stderr, l10n.Sprintf(format, args...))
}

// promptf writes an interactive prompt on stderr, localized, without a newline so
// the answer is typed on the same line. The answers a prompt accepts do not
// depend on the language (docs/CLI.md § Localization). It forwards its unchanged
// format and args to l10n.Sprintf, which keeps it a `go vet` printf wrapper.
func promptf(format string, args ...any) {
	fmt.Fprint(os.Stderr, l10n.Sprintf(format, args...))
}

// warnMessage writes a `kae: warning:` line whose text already travels as a value
// (a message, or an error that renders verbatim): it has no format, so the catalog
// test has no sink to judge.
func warnMessage(m error) {
	fmt.Fprintln(os.Stderr, "kae: warning: "+l10n.Render(m))
}

// warnMessages is warnMessage for each of ms.
func warnMessages(ms []message) {
	for _, m := range ms {
		warnMessage(m)
	}
}

// noteMessage is warnMessage for a `kae: note:` line.
func noteMessage(m error) {
	fmt.Fprintln(os.Stderr, "kae: note: "+l10n.Render(m))
}

// message is kae text carried as a value (l10n.Msg). It is an alias so the call
// sites in this package keep their spelling.
type message = l10n.Msg

// msgf builds a message. It forwards its unchanged format and args to l10n.Msgf,
// which keeps it a `go vet` printf wrapper.
func msgf(format string, args ...any) message {
	return l10n.Msgf(format, args...)
}

// joinMessages joins messages with "; ", on the values, so each one still renders in
// the selected language. It has at least one element.
func joinMessages(ms []message) message {
	joined := ms[0]
	for _, m := range ms[1:] {
		joined = msgf("%s; %s", joined, m)
	}
	return joined
}

// unsupportedShellFormat is the usage error for a shell kae has no completion for.
const unsupportedShellFormat = "unsupported shell %q (supported: bash, zsh, fish)"

// errLaunchLogin wraps the failure to start a tool's own login flow.
func errLaunchLogin(tool string, err error) error {
	return l10n.Errorf("launch %s login: %w", tool, err)
}

// errResolveCwd wraps the failure to read the working directory.
func errResolveCwd(err error) error {
	return l10n.Errorf("resolve the current directory: %w", err)
}
