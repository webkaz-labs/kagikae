//go:build !darwin || !cgo

package terminalreturn

import "testing"

func TestObserveUnavailable(t *testing.T) {
	if _, ok := Observe(123); ok {
		t.Fatal("accepted a process on an unsupported build")
	}
}
