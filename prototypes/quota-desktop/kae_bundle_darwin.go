package main

import (
	"context"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/bundlehelper"
)

func resolveBundledKae(pin string) (string, func(string) error, error) {
	path, err := bundlehelper.Resolve("kae", nil)
	if err != nil {
		return "", nil, err
	}
	verified, err := bundlehelper.VerifyKae(context.Background(), path, pin)
	if err != nil {
		return "", nil, err
	}
	return path, func(binary string) error {
		if binary != path {
			return bundlehelper.ErrUnsafeExecutable
		}
		return verified.Recheck()
	}, nil
}
