//go:build !darwin

package topic

import (
	"context"
	"errors"
)

type GuardedLunaExecutor struct{}

func NewGuardedLunaExecutor(_, _, _ string, _ bool) (GuardedLunaExecutor, error) {
	return GuardedLunaExecutor{}, errors.New("guarded Luna transport unavailable")
}

func (GuardedLunaExecutor) Summarize(context.Context, []Operation) Result {
	return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
}
