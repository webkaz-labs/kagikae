package claude

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The contract of the real process check: this test process's start, read
// with the sysctl, is the start ps reports, and a registry record naming it
// lists only with that start second.
func TestSessionRegistryRealProcessStart(t *testing.T) {
	pid := os.Getpid()
	started, live := processStart(pid)
	if !live {
		t.Fatal("this process is not live")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=")
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC0"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want, err := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "))
	if err != nil || started.Unix() != want.Unix() {
		t.Fatalf("sysctl start %v, ps %v (%v)", started, want, err)
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", SessionRegistryItem)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	record := registryRecordJSON(pid, "s-self", func(m map[string]any) { m["procStart"] = started.Format("Mon Jan _2 15:04:05 2006") })
	writeRegistryFile(t, dir, strconv.Itoa(pid)+".json", record, 0o644)
	reading := ReadSessionRegistry(home)
	if len(reading.Sessions) != 1 || reading.Sessions[0].SessionID != "s-self" || reading.Sessions[0].PID != pid {
		t.Fatalf("reading %+v", reading)
	}
	stale := registryRecordJSON(pid, "s-self", func(m map[string]any) {
		m["procStart"] = started.Add(-time.Second).Format("Mon Jan _2 15:04:05 2006")
	})
	writeRegistryFile(t, dir, strconv.Itoa(pid)+".json", stale, 0o644)
	if reading := ReadSessionRegistry(home); len(reading.Sessions) != 0 {
		t.Fatalf("a record with another start listed: %+v", reading)
	}
}
