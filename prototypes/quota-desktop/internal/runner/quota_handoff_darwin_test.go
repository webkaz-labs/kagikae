package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalWatchReceivesPrivateInputAndRetainsStdinRefresh(t *testing.T) {
	handoff := &QuotaHandoff{}
	handoff.replace(bytes.Repeat([]byte{'a'}, 4096))
	binary := filepath.Join(t.TempDir(), "inert-watch")
	script := `#!/bin/sh
[ "$*" = 'quota watch --local-only --json --refresh-stdin' ] || exit 3
[ "$KAE_QUOTA_SWITCH_HANDOFF" = 1 ] || exit 4
receipt=$(/bin/cat <&3) || exit 5
[ "${#receipt}" -eq 4096 ] || exit 6
if ( : >&4 ) 2>/dev/null; then exit 7; fi
printf '%s\n' '{"synthetic":true}'
IFS= read -r request || exit 8
[ -z "$request" ] || exit 9
printf '%s\n' '{"refreshed":true}'
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := handoff.StartLocalOverviewWatch(binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.RequestStop)
	refresh, ok := p.(RefreshableWatch)
	if !ok {
		t.Fatal("watch lacks stdin refresh")
	}
	expectInertWatchLine(t, p, `{"synthetic":true}`)
	if !refresh.RequestRefresh() {
		t.Fatal("watch rejected stdin refresh")
	}
	expectInertWatchLine(t, p, `{"refreshed":true}`)
	if result := waitInertRefreshWatch(t, p); result.Failed || result.Warning {
		t.Fatalf("refresh stream: %#v", result)
	}
}

func TestQuotaReceiptReaderBoundsOversizeAndMissingEOF(t *testing.T) {
	for _, tc := range []struct {
		name      string
		size      int
		writerEOF bool
		want      int
	}{
		{"at limit", 4096, true, 4096},
		{"oversize", 4097, true, 0},
		{"open after child exit", 6, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = read.Close(); _ = write.Close() })
			r := &quotaReceiptReader{pipe: read, done: make(chan []byte, 1)}
			go r.read()
			if _, err := write.Write(bytes.Repeat([]byte("x"), tc.size)); err != nil {
				t.Fatal(err)
			}
			if tc.writerEOF {
				_ = write.Close()
			}
			got := make(chan []byte, 1)
			go func() { got <- r.finish() }()
			select {
			case receipt := <-got:
				if len(receipt) != tc.want {
					t.Fatalf("receipt size = %d, want %d", len(receipt), tc.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("private output prevented completion after child exit")
			}
		})
	}
}
