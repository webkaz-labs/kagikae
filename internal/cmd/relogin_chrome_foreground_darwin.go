package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"
)

const chromeBundleID = "com.google.Chrome"

type chromeForegroundProcess struct {
	pid   int32
	start unix.Timeval
}

var chromeProcargsSysctl = sync.OnceValue(func() func(*[3]int32, uint32, *byte, *uintptr, uintptr, uintptr) int32 {
	symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "sysctl")
	if err != nil {
		return nil
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_LOCAL); err != nil {
		return nil
	}
	var sysctl func(*[3]int32, uint32, *byte, *uintptr, uintptr, uintptr) int32
	purego.RegisterFunc(&sysctl, symbol)
	return sysctl
})

func focusDedicatedChrome(ctx context.Context, root, windowName string, allowed func(context.Context) bool) bool {
	if ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if chromeProcargsSysctl() == nil {
		return false
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	application := objc.ID(objc.GetClass("NSRunningApplication"))
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	runningApp := func(pid int32) objc.ID {
		return application.Send(objc.RegisterName("runningApplicationWithProcessIdentifier:"), pid)
	}

	uid := uint32(os.Geteuid())
	var args [64 << 10]byte
	find := func() []chromeForegroundProcess {
		return matchDedicatedChromeProcesses(ctx, root, uid, args[:])
	}
	var focused chromeForegroundProcess
	frontmost := func(target chromeForegroundProcess) bool {
		app := workspace.Send(objc.RegisterName("frontmostApplication"))
		if objc.Send[int32](app, objc.RegisterName("processIdentifier")) == target.pid &&
			isRegularChromeApplication(app) && sameChromeProcess(target, uid) {
			focused = target
			return true
		}
		return false
	}
	activate := func(target chromeForegroundProcess) bool {
		app := runningApp(target.pid)
		if !isRegularChromeApplication(app) || !sameChromeProcess(target, uid) || ctx.Err() != nil {
			return false
		}
		return objc.Send[bool](app, objc.RegisterName("activateWithOptions:"), uint(0))
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	wait := func() bool {
		select {
		case <-ticker.C:
			return ctx.Err() == nil
		case <-ctx.Done():
			return false
		}
	}
	permitted := func() bool { return (allowed == nil || allowed(ctx)) && ctx.Err() == nil }
	if !handoffChromeForeground(find, frontmost, activate, wait, permitted) {
		return false
	}
	placeChromeApprovalWindow(ctx, focused, uid, windowName, wait, permitted)
	return true
}

func matchDedicatedChromeProcesses(ctx context.Context, root string, uid uint32, args []byte) []chromeForegroundProcess {
	sysctl := chromeProcargsSysctl()
	if sysctl == nil {
		return nil
	}
	application := objc.ID(objc.GetClass("NSRunningApplication"))
	runningApp := func(pid int32) objc.ID {
		return application.Send(objc.RegisterName("runningApplicationWithProcessIdentifier:"), pid)
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", int(uid))
	if err != nil {
		return nil
	}
	var matches []chromeForegroundProcess
	for _, proc := range procs {
		if ctx.Err() != nil {
			return nil
		}
		target := chromeProcessIdentity(&proc, uid)
		if target.pid == 0 || !isRegularChromeApplication(runningApp(target.pid)) {
			continue
		}
		const kernProcargs2 = 49
		mib := [3]int32{unix.CTL_KERN, kernProcargs2, target.pid}
		n := uintptr(len(args))
		if sysctl(&mib, uint32(len(mib)), &args[0], &n, 0, 0) != 0 || n >= uintptr(len(args)) {
			clear(args[:])
			if !sameChromeProcess(target, uid) {
				continue
			}
			return nil
		}
		match, valid := matchChromeProcargs(args[:n], root)
		clear(args[:n])
		if !valid {
			return nil
		}
		if match {
			if !sameChromeProcess(target, uid) {
				return nil
			}
			matches = append(matches, target)
		}
	}
	return matches
}

func chromeProcessIdentity(proc *unix.KinfoProc, uid uint32) chromeForegroundProcess {
	const zombie = 5 // XNU SZOMB
	if proc.Eproc.Ucred.Uid != uid || proc.Proc.P_pid <= 0 || proc.Proc.P_stat == zombie ||
		proc.Proc.P_starttime.Sec <= 0 || unix.ByteSliceToString(proc.Proc.P_comm[:]) != "Google Chrome" {
		return chromeForegroundProcess{}
	}
	return chromeForegroundProcess{pid: proc.Proc.P_pid, start: proc.Proc.P_starttime}
}

func sameChromeProcess(target chromeForegroundProcess, uid uint32) bool {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", int(target.pid))
	return err == nil && chromeProcessIdentity(proc, uid) == target
}

func isRegularChromeApplication(app objc.ID) bool {
	const regularActivationPolicy = 0
	if app == 0 || objc.Send[bool](app, objc.RegisterName("isTerminated")) ||
		objc.Send[int](app, objc.RegisterName("activationPolicy")) != regularActivationPolicy {
		return false
	}
	bundle := app.Send(objc.RegisterName("bundleIdentifier"))
	bundlePath := app.Send(objc.RegisterName("bundleURL")).Send(objc.RegisterName("path"))
	executable := app.Send(objc.RegisterName("executableURL")).Send(objc.RegisterName("path"))
	return objc.Send[string](bundle, objc.RegisterName("UTF8String")) == chromeBundleID &&
		objc.Send[string](bundlePath, objc.RegisterName("UTF8String")) == chromeAppBundle &&
		objc.Send[string](executable, objc.RegisterName("UTF8String")) == chromeExecutable
}

func handoffChromeForeground(find func() []chromeForegroundProcess, frontmost, activate func(chromeForegroundProcess) bool, wait, allowed func() bool) bool {
	// Chrome can briefly start a second process that forwards to the existing
	// browser for this data directory. Require a stable single candidate.
	var previous chromeForegroundProcess
	for {
		matches := find()
		if len(matches) == 1 && matches[0] == previous {
			break
		}
		previous = chromeForegroundProcess{}
		if len(matches) == 1 {
			previous = matches[0]
		}
		if !wait() {
			return false
		}
	}
	matches := find()
	if len(matches) != 1 || matches[0] != previous {
		return false
	}
	if !allowed() {
		return false
	}
	if frontmost(previous) {
		return true
	}
	if !activate(previous) {
		return false
	}
	for {
		matches := find()
		if len(matches) != 1 || matches[0] != previous {
			return false
		}
		if frontmost(previous) {
			return true
		}
		if !wait() {
			return false
		}
	}
}

func matchChromeProcargs(data []byte, root string) (match, valid bool) {
	if len(data) < 4 {
		return false, false
	}
	argc := int(binary.NativeEndian.Uint32(data))
	executable, data, ok := bytes.Cut(data[4:], []byte{0})
	if !ok {
		return false, false
	}
	if !bytes.Equal(executable, []byte(chromeExecutable)) {
		return false, true
	}
	// KERN_PROCARGS2 stores the executable, NUL padding, and exactly argc
	// arguments before any environment bytes.
	data = bytes.TrimLeft(data, "\x00")
	if argc <= 0 || argc > len(data) {
		return false, false
	}
	arg0, data, ok := bytes.Cut(data, []byte{0})
	if !ok || !bytes.Equal(arg0, executable) && !bytes.Equal(arg0, []byte("Google Chrome")) {
		return false, false
	}
	profileSwitch, excluded, positional := false, false, false
	for range argc - 1 {
		var arg []byte
		arg, data, ok = bytes.Cut(data, []byte{0})
		if !ok {
			return false, false
		}
		if bytes.Equal(arg, []byte("--")) {
			positional = true
		}
		if positional || !bytes.HasPrefix(arg, []byte("-")) {
			continue
		}
		switchName, value, hasValue := bytes.Cut(arg, []byte("="))
		switch string(switchName) {
		case "--headless", "-headless", "--no-startup-window", "-no-startup-window", "--type", "-type":
			excluded = true
		case "--user-data-dir", "-user-data-dir":
			if profileSwitch || !bytes.Equal(switchName, []byte("--user-data-dir")) || !hasValue || !bytes.Equal(value, []byte(root)) {
				excluded = true
			}
			profileSwitch = true
		}
	}
	return profileSwitch && !excluded, true
}
