//go:build !darwin

package cmd

import (
	"net"

	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func connectQuotaHandoff(string) *net.UnixConn         { return nil }
func quotaRecordDigest(*usagelimit.LocalRecord) string { return "" }
