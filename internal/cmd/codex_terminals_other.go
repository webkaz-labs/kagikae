//go:build !darwin && !linux

package cmd

import "context"

func readCodexProcessFiles(context.Context, []int) (map[int]codexOpenPaths, bool) { return nil, false }
