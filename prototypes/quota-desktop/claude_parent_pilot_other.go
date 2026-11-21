//go:build !darwin

package main

import (
	"io"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func parseClaudeParentPilot(io.Reader, bool) *overview.App { return nil }
