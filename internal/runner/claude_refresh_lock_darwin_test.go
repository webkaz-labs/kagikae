//go:build darwin

package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type lockFixture struct{ store string }

func newLockFixture(t *testing.T) lockFixture {
	t.Helper()
	store := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	return lockFixture{store}
}

func (f lockFixture) lockBirthMs(t *testing.T) float64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(filepath.Join(f.store, claudeRefreshLockDir), &st); err != nil {
		t.Fatal(err)
	}
	return float64(st.Btim.Sec)*1000 + float64(st.Btim.Nsec)/1e6
}

func (f lockFixture) acquire(t *testing.T) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(f.store, claudeRefreshLockDir), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (f lockFixture) writeOwner(t *testing.T, pid int, mutate func(map[string]any)) {
	t.Helper()
	host, _ := os.Hostname()
	birth := f.lockBirthMs(t)
	record := map[string]any{
		"pid": pid, "pidDomain": "darwin", "pidSpace": host, "lockBirthtimeMs": birth,
		"legacyLockBirthtimeMs": birth + 0.4, "parentPid": os.Getpid(),
	}
	if mutate != nil {
		mutate(record)
	}
	raw, _ := json.Marshal(record)
	if err := os.WriteFile(filepath.Join(f.store, claudeRefreshLockOwner), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// startSleeper starts a fictional SDK child as its own group leader, or joins group.
func startSleeper(t *testing.T, group int) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	return cmd
}

func mustSelf(t *testing.T, cmd *exec.Cmd) ClaudeRefreshSelf {
	t.Helper()
	self, ok := CaptureClaudeRefreshSelf(cmd.Process.Pid)
	if !ok {
		t.Fatal("the child was not captured")
	}
	return self
}

func TestClassifyClaudeRefreshLock(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, sdk *exec.Cmd)
		want  ClaudeRefreshLockOwner
	}
	other := func(t *testing.T) *exec.Cmd { return startSleeper(t, 0) }
	cases := []tc{
		{"held by the SDK child", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, nil)
		}, ClaudeRefreshLockSelf},
		{"held by a descendant in the SDK group", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			child := startSleeper(t, self.Group)
			f.acquire(t)
			f.writeOwner(t, child.Process.Pid, nil)
		}, ClaudeRefreshLockSelf},
		{"held by another live process that predates the lock", func(t *testing.T, f lockFixture, _ ClaudeRefreshSelf, _ *exec.Cmd) {
			p := other(t)
			time.Sleep(20 * time.Millisecond)
			f.acquire(t)
			f.writeOwner(t, p.Process.Pid, nil)
		}, ClaudeRefreshLockOther},
		{"holder PID started after the lock (reuse)", func(t *testing.T, f lockFixture, _ ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			time.Sleep(20 * time.Millisecond)
			p := other(t)
			f.writeOwner(t, p.Process.Pid, nil)
		}, ClaudeRefreshLockUnknown},
		{"holder process exited", func(t *testing.T, f lockFixture, _ ClaudeRefreshSelf, _ *exec.Cmd) {
			p := exec.Command("/usr/bin/true")
			if err := p.Run(); err != nil {
				t.Fatal(err)
			}
			f.acquire(t)
			f.writeOwner(t, p.Process.Pid, nil)
		}, ClaudeRefreshLockUnknown},
		{"SDK child PID now names a different process", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, nil)
		}, ClaudeRefreshLockUnknown}, // self.Birth is altered below
		{"no lock directory", func(*testing.T, lockFixture, ClaudeRefreshSelf, *exec.Cmd) {}, ClaudeRefreshLockUnknown},
		{"lock directory without owner (acquiring)", func(t *testing.T, f lockFixture, _ ClaudeRefreshSelf, _ *exec.Cmd) { f.acquire(t) }, ClaudeRefreshLockUnknown},
		{"owner without lock directory (releasing)", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, nil)
			if err := os.Remove(filepath.Join(f.store, claudeRefreshLockDir)); err != nil {
				t.Fatal(err)
			}
		}, ClaudeRefreshLockUnknown},
		{"owner describes a replaced lock directory", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { r["lockBirthtimeMs"] = r["lockBirthtimeMs"].(float64) - 5000 })
		}, ClaudeRefreshLockUnknown},
		{"malformed JSON", func(t *testing.T, f lockFixture, _ ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			_ = os.WriteFile(filepath.Join(f.store, claudeRefreshLockOwner), []byte("{\"pid\":"), 0o600)
		}, ClaudeRefreshLockUnknown},
		{"duplicate owner field", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, nil)
			path := filepath.Join(f.store, claudeRefreshLockOwner)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			body := append([]byte(`{"pid":2,`), raw[1:]...)
			if err := os.WriteFile(path, body, 0o600); err != nil {
				t.Fatal(err)
			}
		}, ClaudeRefreshLockUnknown},
		{"mismatched parent", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { r["parentPid"] = 0 })
		}, ClaudeRefreshLockUnknown},
		{"unknown field", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { r["format"] = 2 })
		}, ClaudeRefreshLockUnknown},
		{"missing field", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { delete(r, "parentPid") })
		}, ClaudeRefreshLockUnknown},
		{"other host", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { r["pidSpace"] = "another-host.invalid" })
		}, ClaudeRefreshLockUnknown},
		{"non-darwin domain", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			f.writeOwner(t, self.PID, func(r map[string]any) { r["pidDomain"] = "linux" })
		}, ClaudeRefreshLockUnknown},
		{"owner record is a symlink", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			target := filepath.Join(filepath.Dir(f.store), "elsewhere")
			host, _ := os.Hostname()
			raw, _ := json.Marshal(map[string]any{"pid": self.PID, "pidDomain": "darwin", "pidSpace": host, "lockBirthtimeMs": f.lockBirthMs(t), "legacyLockBirthtimeMs": 0, "parentPid": 1})
			_ = os.WriteFile(target, raw, 0o600)
			if err := os.Symlink(target, filepath.Join(f.store, claudeRefreshLockOwner)); err != nil {
				t.Fatal(err)
			}
		}, ClaudeRefreshLockUnknown},
		{"lock is a file, not a directory", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			_ = os.WriteFile(filepath.Join(f.store, claudeRefreshLockDir), nil, 0o600)
		}, ClaudeRefreshLockUnknown},
		{"oversize owner record", func(t *testing.T, f lockFixture, self ClaudeRefreshSelf, _ *exec.Cmd) {
			f.acquire(t)
			big := make([]byte, claudeRefreshOwnerMax+1)
			for i := range big {
				big[i] = ' '
			}
			_ = os.WriteFile(filepath.Join(f.store, claudeRefreshLockOwner), big, 0o600)
		}, ClaudeRefreshLockUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLockFixture(t)
			sdk := startSleeper(t, 0)
			self := mustSelf(t, sdk)
			c.setup(t, f, self, sdk)
			if c.name == "SDK child PID now names a different process" {
				self.Birth.Fraction++ // the recorded child is not the process that holds this PID
			}
			got, reason := ClassifyClaudeRefreshLock(f.store, self)
			t.Logf("OWNER_CASE %q -> %d (%s)", c.name, got, reason)
			if got != c.want {
				t.Fatalf("got %d (%s), want %d", got, reason, c.want)
			}
		})
	}
}

func TestCaptureClaudeRefreshSelfRequiresGroupLeader(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	if _, ok := CaptureClaudeRefreshSelf(cmd.Process.Pid); ok {
		t.Fatal("a child sharing the test's process group was accepted as its own group")
	}
}

// A client that closed its output and exited stays a zombie until it is
// reaped; it is not running, although its PID still answers signal 0.
func TestClaudeRefreshSelfRunningTreatsAZombieAsExited(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exec 1>&-; read line")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	self, ok := CaptureClaudeRefreshSelf(cmd.Process.Pid)
	if !ok || !self.Running() {
		t.Fatalf("a live child was not running: %+v %v", self, ok)
	}
	_ = input.Close()
	deadline := time.Now().Add(5 * time.Second)
	for self.Running() {
		if time.Now().After(deadline) {
			t.Fatal("the exited child still counts as running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(cmd.Process.Pid, 0); err != nil {
		t.Fatalf("the child was reaped before the check, so no zombie was observed: %v", err)
	}
	late, ok := CaptureClaudeRefreshSelf(cmd.Process.Pid)
	if !ok || late != self || !late.Exited() {
		t.Fatalf("capture after direct child exit = %+v, %v; want %+v, exited", late, ok, self)
	}
}

// startExitingLeader starts a fictional SDK child as its own group leader. It
// starts a member of its group and exits when its input closes, leaving the
// member reparented and itself unreaped until reap is called.
func startExitingLeader(t *testing.T) (self ClaudeRefreshSelf, member int, exit, reap func()) {
	t.Helper()
	leader := exec.Command("/bin/sh", "-c", "/bin/sleep 30 </dev/null >/dev/null & echo $!; read line")
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := leader.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := leader.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	var line string
	if _, err := fmt.Fscanln(output, &line); err != nil {
		t.Fatal(err)
	}
	member, err = strconv.Atoi(line)
	if err != nil {
		t.Fatal(err)
	}
	self, ok := CaptureClaudeRefreshSelf(leader.Process.Pid)
	if !ok {
		t.Fatal("the leader was not captured")
	}
	reaped := false
	reap = func() {
		if !reaped {
			reaped = true
			_ = leader.Wait()
		}
	}
	t.Cleanup(func() { _ = unix.Kill(member, unix.SIGKILL); _ = leader.Process.Kill(); reap() })
	exit = func() {
		_ = input.Close()
		deadline := time.Now().Add(5 * time.Second)
		for !self.Exited() {
			if time.Now().After(deadline) {
				t.Fatal("the leader did not exit")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return self, member, exit, reap
}

// A member of the SDK child's group renewing after the child exited is still
// the child's renewal while the child is unreaped, so the worker and its
// runner keep it alive. After the reap the group can no longer be proven.
func TestClassifyClaudeRefreshLockAfterTheSDKChildExits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reap  bool
		alive bool
		want  ClaudeRefreshLockOwner
	}{
		{name: "member renews while the child is alive", alive: true, want: ClaudeRefreshLockSelf},
		{name: "member renews after the child exited, unreaped", want: ClaudeRefreshLockSelf},
		{name: "member renews after the child was reaped", reap: true, want: ClaudeRefreshLockUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockFixture(t)
			self, member, exit, reap := startExitingLeader(t)
			f.acquire(t)
			f.writeOwner(t, member, func(record map[string]any) { record["parentPid"] = self.PID })
			if !tc.alive {
				exit()
			}
			if tc.reap {
				reap()
			}
			got, reason := ClassifyClaudeRefreshLock(f.store, self)
			t.Logf("EXITED_LEADER_CASE %q -> %d (%s)", tc.name, got, reason)
			if got != tc.want {
				t.Fatalf("owner = %d (%s), want %d", got, reason, tc.want)
			}
		})
	}
}
