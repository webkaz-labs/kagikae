package runner

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// OperationStage is a fixed one-byte transition on the private CLI progress pipe.
type OperationStage byte

const (
	CodexTurnWaiting                OperationStage = 1
	CodexTurnChecked                OperationStage = 2
	OperationChromeApprovalPending  OperationStage = 3
	OperationChromeApprovalFinished OperationStage = 4
	// The ordinary Claude login: the CLI dispatched the official invocation
	// after its final checks, then that invocation returned without a launch
	// failure. Neither observes Chrome, approval or a credential change.
	OperationClaudeLoginRunning  OperationStage = 5
	OperationClaudeLoginReturned OperationStage = 6
)

const operationProgressEnv = "KAE_OPERATION_PROGRESS_FD="

// attachOperationStages returns the cleanup to run after Wait, including when
// Start fails. Legacy CLIs may leave the descriptor open in their children.
func attachOperationStages(cmd *exec.Cmd, notify func(OperationStage)) func() {
	if notify == nil || runtime.GOOS == "windows" {
		return func() {}
	}
	read, write, err := os.Pipe()
	if err != nil {
		return func() {}
	}
	cmd.ExtraFiles = []*os.File{write}
	cmd.Env = append(cmd.Env, operationProgressEnv+"3")
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer read.Close()
		var value [1]byte
		for range 16 {
			if _, err := io.ReadFull(read, value[:]); err != nil {
				return
			}
			stage := OperationStage(value[0])
			switch stage {
			case CodexTurnWaiting, CodexTurnChecked, OperationChromeApprovalPending, OperationChromeApprovalFinished,
				OperationClaudeLoginRunning, OperationClaudeLoginReturned:
				notify(stage)
			default:
				return
			}
		}
	}()
	return func() {
		_ = write.Close()
		stop := time.AfterFunc(100*time.Millisecond, func() { _ = read.Close() })
		<-done
		stop.Stop()
	}
}
