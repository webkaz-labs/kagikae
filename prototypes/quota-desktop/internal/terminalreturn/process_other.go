//go:build !darwin || !cgo

package terminalreturn

func readProcess(int) (processInfo, bool) { return processInfo{}, false }

func terminalDevice(string) (uint32, bool) { return 0, false }
