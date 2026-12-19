package overview

import "time"

// testViewHeight is the height of the windows the screen tests render.
const testViewHeight = 620

// connectedApp is a connected app with a fresh Claude account, one whose saved
// credential has expired, and an opencode account without a reading.
func connectedApp(japanese bool) *App {
	a := testApp()
	a.Japanese = japanese
	a.live = true
	usage := a.Accounts[0].Usage
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", ReloginCommand: claudeCommand("main"), Usage: usage, QuotaState: "sampled", QuotaObservedAt: testNow},
		{
			Tool: "claude", Name: "side", GlobalMode: "shared", ReloginCommand: claudeCommand("side"), Usage: usage, QuotaState: "sampled", QuotaObservedAt: testNow,
			Credential: "stale", ReloginBy: testNow.Add(-2 * time.Hour), ReloginWarningStore: reloginWarningSavedCredential,
		},
		{Tool: "opencode", Name: "main", GlobalMode: "shared"},
	}
	return a
}
