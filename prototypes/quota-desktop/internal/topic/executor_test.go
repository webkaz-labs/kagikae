package topic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestExecutorBoundaryAndAvailability(t *testing.T) {
	for _, tc := range []struct {
		name         string
		out          runner.ReadResult
		err          error
		english      bool
		availability Availability
		reason       Reason
	}{
		{name: "available", out: runner.ReadResult{Stdout: []byte(availableReply)}, availability: AvailabilityAvailable, reason: ReasonNone},
		{name: "bundled English", english: true, out: runner.ReadResult{Stdout: []byte(availableReply)}, availability: AvailabilityAvailable, reason: ReasonNone},
		{name: "semantic_unavailable", out: runner.ReadResult{Stdout: []byte(`{"schema_version":1,"availability":"unavailable","reason":"model_unavailable","topic":"","evidence_ids":[]}`)}, availability: AvailabilityUnavailable, reason: ReasonModelUnavailable},
		{name: "semantic_failed", out: runner.ReadResult{Stdout: []byte(`{"schema_version":1,"availability":"error","reason":"generation_failed","topic":"","evidence_ids":[]}`)}, availability: AvailabilityError, reason: ReasonGenerationFailed},
		{name: "missing", err: runner.ErrStdinUnavailable, availability: AvailabilityUnavailable, reason: ReasonHelperUnavailable},
		{name: "helper_failed", err: errors.New("raw token=private diagnostic"), availability: AvailabilityError, reason: ReasonHelperFailed},
		{name: "exit_failed", out: runner.ReadResult{ExitCode: 7, Stdout: []byte(availableReply)}, availability: AvailabilityError, reason: ReasonHelperFailed},
		{name: "oversize", err: runner.ErrStdinOutputLimit, availability: AvailabilityError, reason: ReasonInvalidOutput},
		{name: "malformed", out: runner.ReadResult{Stdout: []byte(`not json`)}, availability: AvailabilityError, reason: ReasonInvalidOutput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			e := Executor{HelperPath: "/fixed/helper", English: tc.english, Run: func(ctx context.Context, req runner.StdinRequest) (runner.ReadResult, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > HelperTimeout {
					t.Fatal("unbounded helper call")
				}
				expected, _ := Encode(input())
				var args []string
				if tc.english {
					args = []string{"--english"}
				}
				if req.Binary != "/fixed/helper" || !slices.Equal(req.Args, args) || !bytes.Equal(req.Input, expected) {
					t.Fatal("helper argv/input boundary changed")
				}
				return tc.out, tc.err
			}}
			got := e.Summarize(context.Background(), input())
			if calls != 1 || got.Availability != tc.availability || got.Reason != tc.reason {
				t.Fatalf("result=%+v calls=%d", got, calls)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "private") {
				t.Fatal("raw diagnostic escaped")
			}
		})
	}
}

func TestExecutorCancellationAndInvalidInput(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		expected := ReasonCancelled
		if timeout {
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), time.Nanosecond)
			expected = ReasonTimeout
		}
		e := Executor{HelperPath: "/fixed/helper", Run: func(ctx context.Context, _ runner.StdinRequest) (runner.ReadResult, error) {
			if !timeout {
				cancel()
			}
			<-ctx.Done()
			return runner.ReadResult{}, ctx.Err()
		}}
		got := e.Summarize(ctx, input())
		cancel()
		if got.Reason != expected {
			t.Fatalf("result=%+v", got)
		}
	}
	e := Executor{Run: func(context.Context, runner.StdinRequest) (runner.ReadResult, error) {
		t.Fatal("invalid input/missing helper invoked child")
		return runner.ReadResult{}, nil
	}}
	if e.Summarize(context.Background(), Input{}).Reason != ReasonInvalidInput {
		t.Fatal("invalid input not rejected")
	}
	if e.Summarize(context.Background(), input()).Reason != ReasonHelperUnavailable {
		t.Fatal("missing helper not unavailable")
	}
}
