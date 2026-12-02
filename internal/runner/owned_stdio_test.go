package runner

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestOwnedProtocolPipeUsesPrivateDescriptors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	const payload = "protocol-fixture\n"
	var received []byte
	err := RunOwnedProtocolPipeGroup(ctx, "/bin/sh", t.TempDir(), []string{"PATH=/usr/bin:/bin"}, []string{
		"-c", `IFS= read -r input <&3 && printf '%s\n' "$input" >&4 && printf 'noise on stdout\n'`,
	}, func(in io.WriteCloser, out io.Reader) error {
		if _, err := io.WriteString(in, payload); err != nil {
			return err
		}
		var err error
		received, err = io.ReadAll(io.LimitReader(out, 256))
		return err
	})
	if err != nil || string(received) != payload {
		t.Fatalf("private pipe received %q, error %v", received, err)
	}
}
