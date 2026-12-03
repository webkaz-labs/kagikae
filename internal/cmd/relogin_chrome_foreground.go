package cmd

import "context"

var foregroundDedicatedChrome = focusDedicatedChrome

func launchManualDedicatedChrome(ctx context.Context, root, url string, allowed func(context.Context) bool) error {
	if err := launchChromeProfile(ctx, root, "Default", url, true); err != nil {
		return err
	}
	foregroundDedicatedChrome(ctx, root, allowed)
	return nil
}
