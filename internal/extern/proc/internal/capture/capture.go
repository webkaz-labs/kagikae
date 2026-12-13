// Package capture is the bounded buffer a run captures an output stream into,
// shared by proc.Local and proctest.Fake so the two keep the same limit.
package capture

import "sync"

// Buffer keeps the first limit bytes written to it and, on the first byte past
// them, calls stop once. It drops the rest without an error, so the child is
// stopped by the run rather than by a broken pipe.
type Buffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
	over  bool
	stop  func()
}

// New is a Buffer of limit bytes that calls stop when it fills.
func New(limit int, stop func()) *Buffer { return &Buffer{limit: limit, stop: stop} }

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.over {
		return len(p), nil
	}
	if room := b.limit - len(b.buf); len(p) > room {
		b.buf = append(b.buf, p[:room]...)
		b.over = true
		b.stop()
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

// Read is what the Buffer kept and whether it passed its limit.
func (b *Buffer) Read() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf), b.over
}
