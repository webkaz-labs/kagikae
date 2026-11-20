//go:build !darwin

package cmd

import (
	"os"

	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func openQuotaHandoffPipe(int, bool) *os.File          { return nil }
func quotaRecordDigest(*usagelimit.LocalRecord) string { return "" }
