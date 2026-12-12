package cmd

import (
	"fmt"
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

const schemaSynopsis = "schema --json"

// CmdSchema prints the closed JSON Schema of kae's reports (docs/CLI.md § kae
// schema Semantics). The document is the output; it is JSON only.
func CmdSchema(args []string) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("schema", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 || opts.Format != formatJSON {
		return usageLine(schemaSynopsis)
	}
	if _, err := os.Stdout.Write(reportschema.Document); err != nil {
		fmt.Fprintln(os.Stderr, "kae:", err)
		return constants.ExitError
	}
	return constants.ExitOK
}
