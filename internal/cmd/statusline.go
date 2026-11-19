package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const statuslineInputByteLimit = 1 << 20

func CmdStatusline(_ context.Context, args []string) int {
	if len(args) != 1 || args[0] != "claude" {
		return usageLine("statusline claude")
	}
	input, err := io.ReadAll(io.LimitReader(os.Stdin, statuslineInputByteLimit+1))
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if len(input) > statuslineInputByteLimit {
		return finish(commonOpts{}, l10n.Errorf("Claude statusline input exceeds the size limit"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return finish(commonOpts{}, l10n.Errorf("cannot find the home directory"))
	}
	configDir := (claudeadapter.Claude{}).UsageHome(adapter.Env{Home: home, Getenv: os.Getenv})
	summary, err := captureClaudeStatusline(input, configDir, time.Now())
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if summary != "" {
		fmt.Fprintln(os.Stdout, summary)
	}
	return constants.ExitOK
}

func captureClaudeStatusline(input []byte, configDir string, now time.Time) (string, error) {
	record, windows, ok := claudeadapter.UsageFromStatusline(input)
	if !ok {
		return "", nil
	}
	path := filepath.Join(configDir, "usage-exact.json")
	if err := patch.WriteFileAtomic(path, record, patch.CredentialFileMode); err != nil {
		return "", l10n.Errorf("cannot write Claude statusline usage")
	}
	return usagelimit.FormatAt(windows, now), nil
}
