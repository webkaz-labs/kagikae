package topic

import (
	"context"
	"errors"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const HelperTimeout = 15 * time.Second

type Executor struct {
	HelperPath string
	Run        runner.StdinRun
	English    bool
}

// Summarize makes one bounded request, with no retry, fallback, queue or cache.
// A successful helper process can still report semantic model unavailability.
func (e Executor) Summarize(ctx context.Context, input Input) Result {
	data, err := Encode(input)
	if err != nil {
		return failure(AvailabilityError, ReasonInvalidInput)
	}
	if e.HelperPath == "" {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, HelperTimeout)
	defer cancel()
	run := e.Run
	if run == nil {
		run = runner.StdinCommand
	}
	request := runner.StdinRequest{Binary: e.HelperPath, Input: data}
	if e.English {
		request.Args = []string{"--english"}
	}
	out, err := run(ctx, request)
	return decodeProcessResult(ctx, input, out, err)
}

func decodeProcessResult(ctx context.Context, input Input, out runner.ReadResult, err error) Result {
	if ctx.Err() != nil {
		return cancelledResult(ctx.Err())
	}
	if err != nil {
		if errors.Is(err, runner.ErrStdinUnavailable) {
			return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
		}
		if errors.Is(err, runner.ErrStdinOutputLimit) {
			return failure(AvailabilityError, ReasonInvalidOutput)
		}
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	if out.ExitCode != 0 {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	result, err := Decode(out.Stdout, input)
	if err != nil {
		return failure(AvailabilityError, ReasonInvalidOutput)
	}
	return result
}

func cancelledResult(err error) Result {
	if errors.Is(err, context.DeadlineExceeded) {
		return failure(AvailabilityError, ReasonTimeout)
	}
	return failure(AvailabilityError, ReasonCancelled)
}
