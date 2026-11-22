//go:build darwin && cgo

package terminalreturn

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalDeviceRejectsSymlink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "device")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}
	if _, ok := terminalDevice(link); ok {
		t.Fatal("accepted symlink to a character device")
	}
}
