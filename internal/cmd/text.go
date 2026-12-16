package cmd

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/text/width"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// noColorRequested is --no-color or a non-empty NO_COLOR.
func noColorRequested(noColorFlag bool) bool {
	return noColorFlag || os.Getenv("NO_COLOR") != ""
}

// colorEnabled reports whether semantic color should be used for human text.
func colorEnabled(noColorFlag bool) bool {
	if noColorRequested(noColorFlag) {
		return false
	}
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// paint wraps s in the semantic color for a status token.
func paint(status, s string, color bool) string {
	if !color {
		return s
	}
	var code string
	switch status {
	case constants.StatusOK:
		code = "32" // green
	case constants.StatusWarn:
		code = "33" // yellow
	case constants.StatusError:
		code = "31" // red
	default:
		return s
	}
	return sgr(code, s)
}

// bold and dim are emphasis without a status meaning: table headers and row
// titles stand out, labels and unknown cells recede.
func bold(s string, color bool) string {
	if !color {
		return s
	}
	return sgr("1", s)
}

func dim(s string, color bool) string {
	if !color {
		return s
	}
	return sgr("2", s)
}

func sgr(code, s string) string {
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// toolAccountList renders a tool→account map as "claude:main codex:side" for
// human output, in constants.Tools order so the same mapping always reads the
// same way regardless of map iteration. Shared by the profile lines of `kae ls`
// and `kae status` and by the bound-directory rows of `kae ls --pins`.
//
// constants.Tools is a closed set and the input is not: `kae ls --pins` reads its
// map out of a directory's mise fragment, which an older kae may have written for
// a tool since retired (gemini, dropped in v0.6.0). Anything unrecognized is
// appended, sorted, rather than dropped — a silently shorter cell would make the
// text view disagree with the same map in `--json`, and the stale name is exactly
// what tells the user why to re-pin.
func toolAccountList(accounts map[string]string) string {
	mapping := make([]string, 0, len(accounts))
	for _, tool := range boundTools(accounts) {
		mapping = append(mapping, tool+":"+accounts[tool])
	}
	return strings.Join(mapping, " ")
}

// boundTools is the ordering half of the rule above, shared because a second caller
// re-derived it and got the retired-tool half wrong: `kae relogin`'s refusal names
// what the directory *does* bind, and a list that silently dropped a name would
// answer "it binds claude" about a fragment that also binds something kae has since
// retired — the one name that explains why the directory needs re-pinning.
func boundTools(accounts map[string]string) []string {
	ordered := make([]string, 0, len(accounts))
	for _, tool := range constants.Tools {
		if _, ok := accounts[tool]; ok {
			ordered = append(ordered, tool)
		}
	}
	unknown := []string{}
	for tool := range accounts {
		if !slices.Contains(constants.Tools, tool) {
			unknown = append(unknown, tool)
		}
	}
	sort.Strings(unknown)
	return append(ordered, unknown...)
}

// terminalColumns is the width a human table must fit, or zero for no limit.
// A variable so tests can pose as a narrow terminal.
var terminalColumns = stdoutColumns

// localMinute renders a time for people, in the machine's time zone.
func localMinute(at time.Time) string { return at.Local().Format("2006-01-02 15:04 MST") }

// printTable renders rows with left-aligned, space-padded columns. When the
// terminal is narrower than the table, a wrapped row would scatter its cells
// across lines, so each row becomes a block instead: the first two cells as a
// title line, then one indented "Header  value" line per remaining non-empty
// cell. Output that is not a terminal keeps the table. With color, headers
// and titles are bold and "-" cells are dim.
func printTable(header []string, rows [][]string, color bool) {
	printTableLayout(header, rows, color, func(_ int) { printStacked(header, rows, color, 0, false) })
}

func printTableLayout(header []string, rows [][]string, color bool, stack func(int)) {
	limit := terminalColumns()
	if !printFittingTable(header, rows, color, limit) {
		stack(limit)
	}
}

func printFittingTable(header []string, rows [][]string, color bool, limit int) bool {
	widths := make([]int, len(header))
	for i, h := range header {
		widths[i] = displayWidth(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if i < len(widths) && displayWidth(cell) > widths[i] {
				widths[i] = displayWidth(cell)
			}
		}
	}
	total := 2 * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	if limit > 0 && total > limit && len(header) > 2 {
		return false
	}
	printRow := func(cells []string, style func(string) string) {
		parts := make([]string, len(cells))
		for i, cell := range cells {
			pad := widths[i] - displayWidth(cell)
			if pad < 0 {
				pad = 0
			}
			parts[i] = style(cell) + strings.Repeat(" ", pad)
		}
		fmt.Println(strings.TrimRight(strings.Join(parts, "  "), " "))
	}
	printRow(header, func(cell string) string { return bold(cell, color) })
	for _, row := range rows {
		printRow(row, func(cell string) string { return dimUnknown(cell, color) })
	}
	return true
}

// column identifies a table column independently of the words that head it: a
// caller chooses columns by id, and columnHeader turns an id into the header text
// in the selected language only when the table is printed. Choosing by header
// text would stop working the moment a header is translated.
type column int

const (
	colTool column = iota
	colAccount
	colIdentity
	colActive
	colDriver
	colAuth
	colCredential
	colNotes
	colCaptured
	colSavedCredential
	colLoginEstimate
	colGlobalSelection
	colManagedLoginEstimate
)

// fullOnly reports whether a column is one that only --full shows
// (docs/CLI.md § Output Rules).
func (c column) fullOnly() bool { return c == colIdentity || c == colDriver }

// columnHeader is the header text of a column in the selected language. Each
// header is a constant format of its own, so the catalog test sees every word.
func columnHeader(c column) string {
	switch c {
	case colTool:
		return l10n.Sprintf("Tool")
	case colAccount:
		return l10n.Sprintf("Account")
	case colIdentity:
		return l10n.Sprintf("Identity")
	case colActive:
		return l10n.Sprintf("Active")
	case colGlobalSelection:
		return l10n.Sprintf("Global selection")
	case colDriver:
		return l10n.Sprintf("Driver")
	case colAuth:
		return l10n.Sprintf("Auth")
	case colCredential:
		return l10n.Sprintf("Credential")
	case colLoginEstimate:
		return l10n.Sprintf("Login ends by")
	case colSavedCredential:
		return l10n.Sprintf("Saved credential")
	case colManagedLoginEstimate:
		return l10n.Sprintf("Managed login estimate")
	case colNotes:
		return l10n.Sprintf("Notes")
	case colCaptured:
		return l10n.Sprintf("Captured")
	}
	panic(fmt.Sprintf("no header for column %d", int(c)))
}

// printAccountTable prints one of the account tables — status, accounts and the
// Accounts table of ls. Without full it drops the fullOnly columns (Identity and
// Driver) before printTable measures the width, so the narrower table is the one
// that is fitted to the terminal or stacked, and the headers are worded after that
// choice, so a wider header sets the width it really occupies. Every row has one
// cell per column, as each caller builds it; a shorter row is a caller bug and
// panics here.
func printAccountTable(cols []column, rows [][]string, full, color bool) {
	var keep []int
	header := []string{}
	for i, c := range cols {
		if full || !c.fullOnly() {
			keep = append(keep, i)
			header = append(header, columnHeader(c))
		}
	}
	narrowed := make([][]string, len(rows))
	for r, cells := range rows {
		narrowed[r] = make([]string, len(keep))
		for k, i := range keep {
			narrowed[r][k] = cells[i]
		}
	}
	if slices.Contains(cols, colManagedLoginEstimate) || slices.Contains(cols, colLoginEstimate) {
		printTableLayout(header, narrowed, color, func(width int) {
			printStacked(header, narrowed, color, width, true)
		})
		return
	}
	printTable(header, narrowed, color)
}

// dimUnknown recedes the "-" placeholder so known values carry the eye.
func dimUnknown(cell string, color bool) string {
	if cell == "-" {
		return dim(cell, color)
	}
	return cell
}

// printStacked is printTable's narrow layout.
func printStacked(header []string, rows [][]string, color bool, wrapWidth int, separateLongValues bool) {
	label := 0
	for _, h := range header[2:] {
		label = max(label, displayWidth(h))
	}
	for _, row := range rows {
		title := []string{}
		for _, cell := range row[:min(2, len(row))] {
			if cell != "" {
				title = append(title, cell)
			}
		}
		fmt.Println(bold(strings.Join(title, "  "), color))
		for i := 2; i < len(row) && i < len(header); i++ {
			if row[i] == "" {
				continue
			}
			if separateLongValues && displayWidth(row[i]) > wrapWidth-label-4 {
				label := ansi.WrapWc(dim(header[i], color), max(1, wrapWidth-2), "")
				fmt.Println("  " + strings.ReplaceAll(label, "\n", "\n  "))
				printStackedCell("", row[i], color, 0, wrapWidth)
				continue
			}
			printStackedCell(header[i], row[i], color, label, wrapWidth)
		}
	}
}

func printStackedCell(header, value string, color bool, labelWidth, wrapWidth int) {
	pad := strings.Repeat(" ", labelWidth-displayWidth(header))
	prefix := "  " + dim(header, color) + pad + "  "
	cell := dimUnknown(value, color)
	if available := wrapWidth - labelWidth - 4; available > 0 && displayWidth(cell) > available {
		cell = strings.ReplaceAll(ansi.WrapWc(cell, available, ""), "\n", "\n"+strings.Repeat(" ", labelWidth+4))
	}
	fmt.Println(prefix + cell)
}

// displayWidth is the number of terminal columns s occupies: SGR sequences,
// combining marks (a macOS NFD path spells "プ" as two runes) and zero-width
// joiners take none, East Asian wide and fullwidth runes take two, and every
// other rune one. Byte length would over-count "·" and misalign the next
// column.
func displayWidth(s string) int {
	n := 0
	for _, r := range stripANSI(s) {
		if unicode.In(r, unicode.Mn, unicode.Me) || r == '\u200d' {
			continue
		}
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			n += 2
		default:
			n++
		}
	}
	return n
}

var sgrRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

// stripANSI removes SGR sequences for width calculation.
func stripANSI(s string) string {
	return sgrRE.ReplaceAllString(s, "")
}

// displayPath shortens an absolute path under home to ~/... for output.
func (app *App) displayPath(path string) string {
	return adapter.DisplayPath(app.Env.Home, path)
}

// printResultWarnings lists an apply result's warnings as indented report lines.
func printResultWarnings(warnings []message) {
	for _, warning := range warnings {
		reportf("  warning: %s", warning)
	}
}
