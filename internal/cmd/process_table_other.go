//go:build !darwin && !linux

package cmd

func readProcessList() ([]processEntry, bool) { return nil, false }
