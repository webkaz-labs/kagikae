package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/bundlehelper"
)

func resolveBundledKae(pin string) (string, func(string) error, error) {
	path, err := bundlehelper.Resolve("kae", nil)
	if err != nil {
		return "", nil, err
	}
	check, err := pinnedKaeGuard(path, pin)
	if err != nil {
		return "", nil, err
	}
	return path, check, nil
}

func stableKae(home, pin string) (string, func(string) error) {
	if !cleanCurrentPath(home) || home == "/" {
		return "", nil
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(home, ".local", "bin"))
	if err != nil {
		return "", nil
	}
	for parent := dir; parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if strings.EqualFold(filepath.Ext(parent), ".app") {
			return "", nil
		}
	}
	path := filepath.Join(dir, "kae")
	check, err := pinnedKaeGuard(path, pin)
	if err != nil {
		return "", nil
	}
	return path, check
}

func pinnedKaeGuard(path, pin string) (func(string) error, error) {
	verified, err := bundlehelper.VerifyKae(context.Background(), path, pin)
	if err != nil {
		return nil, err
	}
	return func(binary string) error {
		if binary != path {
			return bundlehelper.ErrUnsafeExecutable
		}
		return verified.Recheck()
	}, nil
}

func bundledKaeRoots(helper string) ([]string, error) {
	foundation, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	defer purego.Dlclose(foundation)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	stringClass := objc.GetClass("NSString")
	newString := objc.RegisterName("stringWithUTF8String:")
	plist := filepath.Join(filepath.Dir(filepath.Dir(helper)), "Info.plist")
	plistPath := objc.ID(stringClass).Send(newString, plist)
	info := objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionaryWithContentsOfFile:"), plistPath)
	if info == 0 {
		return nil, errors.New("missing bundle metadata")
	}
	return readBundledKaeRoots(func(key string) (string, bool, error) {
		name := objc.ID(stringClass).Send(newString, key)
		value := info.Send(objc.RegisterName("objectForKey:"), name)
		if value == 0 {
			return "", false, nil
		}
		if !objc.Send[bool](value, objc.RegisterName("isKindOfClass:"), stringClass) {
			return "", true, errors.New("bundle root must be a string")
		}
		const nsUTF8StringEncoding = 4
		n := objc.Send[uint](value, objc.RegisterName("lengthOfBytesUsingEncoding:"), nsUTF8StringEncoding)
		if n == 0 || n > 4096 {
			return "", true, errors.New("invalid bundle root length")
		}
		path := objc.Send[string](value, objc.RegisterName("UTF8String"))
		if uint(len(path)) != n {
			return "", true, errors.New("invalid bundle root encoding")
		}
		return path, true, nil
	})
}
