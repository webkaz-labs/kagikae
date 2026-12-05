package cmd

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"html"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

var foregroundDedicatedChrome = focusDedicatedChrome

func launchManualDedicatedChrome(ctx context.Context, root, url string, profile *reloginChromeProfile, allowed func(context.Context) bool) error {
	account := chromeAccountLabel(profile)
	// Chrome exposes the supplied name as AXTitle. Qualify it per launch so a
	// different approval window for this account cannot match.
	windowName := "kagikae · " + account + " · " + rand.Text()[:16]
	flags := []string{"--new-window", "--window-position=60,72", "--window-name=" + windowName}
	if err := launchChromeProfileWithTabs(ctx, root, "Default", true, flags, url, chromeAccountTab(account)); err != nil {
		return err
	}
	foregroundDedicatedChrome(ctx, root, windowName, allowed)
	return nil
}

func chromeAccountLabel(profile *reloginChromeProfile) string {
	provider := "Claude"
	if profile.tool == constants.ToolCodex {
		provider = "Codex"
	}
	return provider + " / " + profile.account
}

func chromeAccountTab(account string) string {
	account = html.EscapeString(account)
	label := html.EscapeString(l10n.Sprintf("Sign-in account"))
	hint := html.EscapeString(l10n.Sprintf("Use this account in the official sign-in tab next to this one."))
	body := "<!doctype html><meta charset=utf-8><meta name=referrer content=no-referrer>" +
		"<meta name=color-scheme content='light dark'><title>" + account + "</title>" +
		"<main style='max-width:32rem;margin:4rem auto;padding:0 1.5rem;font:16px system-ui'>" +
		"<p>" + label + "</p><h1>" + account + "</h1><p>" + hint + "</p></main>"
	return "data:text/html;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte(body))
}
