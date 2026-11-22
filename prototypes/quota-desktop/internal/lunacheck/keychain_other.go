//go:build !darwin || !cgo

package lunacheck

type nativeRegistrationKeychain struct{}

func (nativeRegistrationKeychain) add(string, []byte) error { return errRegistrationStorage }

func (nativeRegistrationKeychain) load(string) ([]byte, error) { return nil, errRegistrationStorage }
