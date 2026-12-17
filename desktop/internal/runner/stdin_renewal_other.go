//go:build !darwin && !linux

package runner

import "context"

const (
	RenewalAnswerTimeout = 0
	RenewalSettle        = 0
)

// StdinCommandRenewal needs process groups; elsewhere the helper is unavailable.
func StdinCommandRenewal(context.Context, StdinRequest) (ReadResult, error) {
	return ReadResult{ExitCode: -1}, ErrStdinUnavailable
}
