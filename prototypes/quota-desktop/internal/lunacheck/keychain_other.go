//go:build !darwin || !cgo

package lunacheck

type nativeRegistrationKeychain struct{}

func (nativeRegistrationKeychain) hasSigningIdentity() bool { return false }

func (nativeRegistrationKeychain) add(string, []byte) error { return errRegistrationStorage }

func (nativeRegistrationKeychain) load(string) ([]byte, error) { return nil, errRegistrationStorage }

func (nativeRegistrationKeychain) remove(string) error { return errRegistrationStorage }
