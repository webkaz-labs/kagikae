package runner

import (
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

func (h *QuotaHandoff) snapshot() ([]byte, bool) {
	if h == nil || runtime.GOOS != "darwin" {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.receipt, !h.closed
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
	pipe *os.File
	done chan []byte
}

// start supplies an already complete input, including EOF for an empty receipt.
// Older children can ignore both inherited descriptors.
func (h *QuotaHandoff) start(cmd *exec.Cmd, capture bool) (*quotaReceiptReader, error) {
	receipt, enabled := h.snapshot()
	if !enabled {
		return nil, cmd.Start()
	}
	input, output, err := os.Pipe()
	if err != nil {
		return nil, cmd.Start()
	}
	defer input.Close()
	if len(receipt) > 0 {
		err = output.SetWriteDeadline(time.Now().Add(quotaHandoffWait))
		if err == nil {
			_, err = output.Write(receipt)
		}
	}
	_ = output.Close()
	if err != nil {
		return nil, cmd.Start()
	}

	files := []*os.File{input}
	var receiptPipe *os.File
	if capture {
		read, write, err := os.Pipe()
		if err != nil {
			return nil, cmd.Start()
		}
		defer write.Close()
		files = append(files, write)
		receiptPipe = read
	}
	cmd.ExtraFiles = files
	cmd.Env = append(cmd.Env, quotaHandoffEnv+"=1")
	if err := cmd.Start(); err != nil {
		if receiptPipe != nil {
			_ = receiptPipe.Close()
		}
		return nil, err
	}
	if receiptPipe == nil {
		return nil, nil
	}
	reader := &quotaReceiptReader{pipe: receiptPipe, done: make(chan []byte, 1)}
	go reader.read()
	return reader, nil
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
		_ = r.pipe.Close()
		<-r.done
		return nil
	}
}
