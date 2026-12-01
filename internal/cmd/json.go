package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func encodeJSON(value any) int {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, "kae:", err)
		return constants.ExitError
	}
	return constants.ExitOK
}

// finishWatch preserves the shared error fields while keeping its JSON stream one
// complete JSON object per line, including a terminal failure.
func finishWatch(opts commonOpts, err error) int {
	if opts.Format != formatJSON {
		return finish(opts, err)
	}
	code := exitOf(err)
	_ = json.NewEncoder(os.Stdout).Encode(errorReport{SchemaVersion: constants.SchemaVersion, OK: false, ErrorCode: constants.ErrorCode(code), Message: err.Error()})
	return code
}
