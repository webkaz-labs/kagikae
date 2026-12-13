package cmd

import "github.com/webkaz-labs/kagikae/internal/constants"

// Reports hold their messages as l10n.Msg, which encodes to a string and
// deliberately has no UnmarshalText. A test that reads a --json report back
// decodes into these wire forms, which shadow the message fields with strings:
// the outer field wins over the embedded one of the same JSON name.

type statusReportWire struct {
	statusReport
	Tools []toolStatusWire `json:"tools"`
}

type toolStatusWire struct {
	toolStatus
	Warnings []string `json:"warnings"`
}

type doctorReportWire struct {
	doctorReport
	Checks []checkWire `json:"checks"`
}

type checkWire struct {
	Tool    string              `json:"tool"`
	Code    constants.CheckCode `json:"code"`
	Status  string              `json:"status"`
	Message string              `json:"message"`
}

type switchReportWire struct {
	switchReport
	Results []switchResultWire `json:"results"`
}

type switchResultWire struct {
	switchResult
	Warnings []string `json:"warnings"`
}
