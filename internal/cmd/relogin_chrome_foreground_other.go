//go:build !darwin

package cmd

import "context"

func focusDedicatedChrome(context.Context, string, string, func(context.Context) bool) bool {
	return false
}
