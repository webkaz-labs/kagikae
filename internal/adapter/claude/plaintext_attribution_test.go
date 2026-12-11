package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const attributedCredential = `{"claudeAiOauth":{"accessToken":"x","scopes":["user:inference"],"accountUuid":"main-uuid","organizationUuid":"org-1"}}`

// padded is a valid attributed credential of exactly size bytes.
func padded(t *testing.T, size int) []byte {
	t.Helper()
	if size < len(attributedCredential) {
		t.Fatalf("size %d is below the payload", size)
	}
	return []byte(attributedCredential + strings.Repeat(" ", size-len(attributedCredential)))
}

// ReadPlaintextAttribution reads only a bounded regular file at the path itself.
// Each refused row holds a payload that would attribute if the guard were gone:
// the symlink's target, the FIFO's queued bytes and the oversized file.
func TestReadPlaintextAttributionReadsOnlyABoundedRegularFile(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, path string)
		want  bool
	}{
		{"regular file", func(t *testing.T, path string) { writeTestFile(t, path, []byte(attributedCredential)) }, true},
		{"regular file at the limit", func(t *testing.T, path string) { writeTestFile(t, path, padded(t, BrowserLoginIdentityLimit)) }, true},
		{"one byte over the limit", func(t *testing.T, path string) { writeTestFile(t, path, padded(t, BrowserLoginIdentityLimit+1)) }, false},
		{"a sparse file far over the limit", func(t *testing.T, path string) {
			writeTestFile(t, path, []byte(attributedCredential))
			if err := os.Truncate(path, 1<<40); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"symlink to a regular file", func(t *testing.T, path string) {
			target := filepath.Join(filepath.Dir(path), "target.json")
			writeTestFile(t, target, []byte(attributedCredential))
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"directory", func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"FIFO with a queued payload", func(t *testing.T, path string) {
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			reader, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			writer, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteString(attributedCredential); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { writer.Close(); reader.Close() })
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".credentials.json")
			tc.setup(t, path)
			// A read past the regular-file guard would wait on the FIFO's open
			// writer, so a call that does not return fails the row.
			type result struct {
				got OAuthCredentialAttribution
				ok  bool
			}
			returned := make(chan result, 1)
			go func() {
				got, ok := ReadPlaintextAttribution(path)
				returned <- result{got, ok}
			}()
			var got OAuthCredentialAttribution
			var ok bool
			select {
			case r := <-returned:
				got, ok = r.got, r.ok
			case <-time.After(5 * time.Second):
				t.Fatal("ReadPlaintextAttribution blocked")
			}
			if ok != tc.want || ok && (got.User != "main-uuid" || got.Organization != "org-1") {
				t.Fatalf("ReadPlaintextAttribution = %+v, %v; want ok %v", got, ok, tc.want)
			}
		})
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
