//go:build !darwin

package main

import "errors"

func resolveBundledKae(string) (string, func(string) error, error) {
	return "", nil, errors.New("bundled kae requires macOS")
}

func stableKae(string, string) (string, func(string) error) { return "", nil }

func bundledKaeRoots(string) ([]string, error) { return nil, errors.New("bundled kae requires macOS") }
