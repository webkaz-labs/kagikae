package runner

import (
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	quotaHandoffEnv   = "KAE_QUOTA_SWITCH_HANDOFF"
	quotaHandoffLimit = 4096
	quotaHandoffWait  = 100 * time.Millisecond
	quotaReadySize    = 1 + 8
	quotaReadyWait    = time.Second
)

// QuotaHandoff keeps the latest opaque receipt for one app lifetime.
type QuotaHandoff struct {
	mu      sync.Mutex
	receipt []byte
	closed  bool
}

func (h *QuotaHandoff) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	h.receipt = nil
}

func (h *QuotaHandoff) enabled() bool {
	if h == nil || runtime.GOOS != "darwin" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed
}

func (h *QuotaHandoff) replace(receipt []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.receipt = receipt
	}
}

func withoutQuotaHandoff(env []string) []string {
	return slices.DeleteFunc(env, func(value string) bool {
		name, _, _ := strings.Cut(value, "=")
		return strings.EqualFold(name, quotaHandoffEnv)
	})
}

type quotaReceiptReader struct {
	pipe, ready *os.File
	done        chan []byte
}

// start leaves the input empty until the child acknowledges that its private
// descriptors are close-on-exec. Legacy children may pass empty pipes to descendants.
func (h *QuotaHandoff) start(cmd *exec.Cmd, capture bool) (*quotaReceiptReader, error) {
	if !h.enabled() {
		return nil, cmd.Start()
	}
	input, output, err := os.Pipe()
	if err != nil {
		return nil, cmd.Start()
	}
	defer input.Close()
	ready, childReady, err := os.Pipe()
	if err != nil {
		_ = output.Close()
		return nil, cmd.Start()
	}
	defer childReady.Close()

	var receiptPipe, childReceipt *os.File
	if capture {
		receiptPipe, childReceipt, err = os.Pipe()
		if err != nil {
			_ = output.Close()
			_ = ready.Close()
			return nil, cmd.Start()
		}
		defer childReceipt.Close()
	}
	cmd.ExtraFiles = []*os.File{input, childReceipt, childReady}
	cmd.Env = append(cmd.Env, quotaHandoffEnv+"=1")
	if err := cmd.Start(); err != nil {
		_ = output.Close()
		_ = ready.Close()
		if receiptPipe != nil {
			_ = receiptPipe.Close()
		}
		return nil, err
	}
	var reader *quotaReceiptReader
	if capture {
		reader = &quotaReceiptReader{pipe: receiptPipe, ready: ready, done: make(chan []byte, 1)}
	}
	childPID := uint64(cmd.Process.Pid)
	go func() {
		acknowledged := awaitQuotaHandoffReadiness(ready, childPID)
		if acknowledged {
			h.writeReceipt(output)
		}
		_ = output.Close()
		if reader == nil {
			return
		}
		if !acknowledged {
			_ = reader.pipe.Close()
			reader.done <- nil
			return
		}
		reader.read()
	}()
	return reader, nil
}

func awaitQuotaHandoffReadiness(ready *os.File, childPID uint64) bool {
	defer ready.Close()
	if err := ready.SetReadDeadline(time.Now().Add(quotaReadyWait)); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(ready, quotaReadySize+1))
	return err == nil && len(data) == quotaReadySize && data[0] == 1 && binary.BigEndian.Uint64(data[1:]) == childPID
}

func (h *QuotaHandoff) writeReceipt(pipe *os.File) {
	if err := pipe.SetWriteDeadline(time.Now().Add(quotaHandoffWait)); err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && len(h.receipt) != 0 {
		_, _ = pipe.Write(h.receipt)
	}
}

func (r *quotaReceiptReader) read() {
	defer r.pipe.Close()
	receipt, err := io.ReadAll(io.LimitReader(r.pipe, quotaHandoffLimit+1))
	if err != nil || len(receipt) == 0 || len(receipt) > quotaHandoffLimit {
		receipt = nil
	}
	r.done <- receipt
}

// finish is called after the child exits. A descendant holding the descriptor
// open cannot prolong the operation or supply an incomplete receipt.
func (r *quotaReceiptReader) finish() []byte {
	if r == nil {
		return nil
	}
	timer := time.NewTimer(quotaHandoffWait)
	defer timer.Stop()
	select {
	case receipt := <-r.done:
		return receipt
	case <-timer.C:
		if r.ready != nil {
			_ = r.ready.Close()
		}
		_ = r.pipe.Close()
		<-r.done
		return nil
	}
}
