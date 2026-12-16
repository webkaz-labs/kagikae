package claude

// Prefixes of the runner.NewKeptWork directories whose client may outlive
// kae's wait.
const (
	officialQuotaWorkPrefix  = "kae-claude-quota-"
	ordinaryStatusWorkPrefix = "kae-claude-ordinary-status-"
	nativeRenewalWorkPrefix  = "kae-claude-renewal-"
)
