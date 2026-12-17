package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	MaxStdinInput  = 32 << 10
	MaxStdinOutput = 8 << 10
)

var (
	ErrStdin            = errors.New("local helper response could not be read")
	ErrStdinUnavailable = errors.New("local helper is unavailable")
	ErrStdinOutputLimit = errors.New("local helper output exceeded its limit")
)

type StdinRequest struct {
	Binary        string
	Args          []string
	Input         []byte
	Dir           string
	Env           []string
	ExtraFiles    []*os.File
	IsolateCaller bool
}
type StdinRun func(context.Context, StdinRequest) (ReadResult, error)

func validStdinRequest(ctx context.Context, request StdinRequest) bool {
	if !filepath.IsAbs(request.Binary) || filepath.Clean(request.Binary) != request.Binary || len(request.Input) > MaxStdinInput {
		return false
	}
	if request.Dir != "" && (!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir) {
		return false
	}
	_, ok := ctx.Deadline()
	return ok
}

func configureStdinCommand(cmd *exec.Cmd, request StdinRequest) {
	cmd.ExtraFiles = request.ExtraFiles
	cmd.Dir = request.Dir
	if request.IsolateCaller {
		cmd.Env, cmd.Dir = []string{}, "/"
	} else if request.Env != nil {
		cmd.Env = request.Env
	} else {
		cmd.Env = withoutQuotaHandoff(cmd.Environ())
	}
}

// StdinCommand invokes one fixed helper with fixed argv and no shell. The caller supplies
// a finite deadline; only this owned child is cancelled and waited for.
func StdinCommand(ctx context.Context, request StdinRequest) (ReadResult, error) {
	invalid := ReadResult{ExitCode: -1}
	if !validStdinRequest(ctx, request) {
		return invalid, ErrStdin
	}
	cmd := exec.CommandContext(ctx, request.Binary, request.Args...)
	configureStdinCommand(cmd, request)
	cmd.Stdin = bytes.NewReader(request.Input)
	cmd.WaitDelay = 100 * time.Millisecond
	out := boundedOutput{limit: MaxStdinOutput}
	var warning diagnosticPresence
	cmd.Stdout = &out
	cmd.Stderr = &warning
	err := cmd.Run()
	result := ReadResult{Warning: bool(warning), ExitCode: 0}
	if err != nil {
		result.ExitCode = -1
		if cmd.ProcessState != nil {
			result.ExitCode = cmd.ProcessState.ExitCode()
		}
	}
	if ctx.Err() != nil {
		return result, ErrStdin
	}
	if out.exceeded {
		return result, ErrStdinOutputLimit
	}
	if err != nil {
		if cmd.ProcessState == nil {
			return result, ErrStdinUnavailable
		}
		return result, ErrStdin
	}
	result.Stdout = out.buffer.Bytes()
	return result, nil
}
