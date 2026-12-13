package cmd

import (
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// quotaReasonRule is the state an unavailable_reason belongs to and the human
// watch's short phrase for it (docs/CLI.md § Watch stream). A nil phrase
// means the snapshot heading already explains the reason.
type quotaReasonRule struct {
	state  constants.QuotaWatchState
	phrase func() string
}

var quotaReasonRules = map[string]quotaReasonRule{
	constants.QuotaSavedAccessExpired:            {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("saved access token expired") }},
	constants.QuotaSavedCredentialUnreadable:     {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("could not read saved quota credential") }},
	constants.QuotaSavedCredentialMissing:        {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("no saved quota credential") }},
	constants.QuotaSavedCredentialUnusable:       {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("saved quota credential formed no request") }},
	constants.QuotaCaptureUnverified:             {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("could not confirm the saved login") }},
	constants.QuotaUsageCacheUnreadable:          {constants.QuotaWatchUnavailable, nil},
	constants.QuotaSourceUnsupported:             {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("no quota source for this tool") }},
	constants.QuotaNoWindows:                     {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("provider returned no quota windows") }},
	constants.QuotaClaudeStoreDisabled:           {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("managed Claude login source is off") }},
	constants.QuotaClaudeStoreLoginUnavailable:   {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("no verified managed Claude login") }},
	constants.QuotaClaudeStoreReadBusy:           {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("an earlier quota read is still running") }},
	constants.QuotaClaudeStoreLoginBusy:          {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("re-login or restore in progress") }},
	constants.QuotaClaudeStoreOwnerMismatch:      {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("managed Claude login belongs to another account") }},
	constants.QuotaClaudeStoreKeychainUnverified: {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("could not verify the login Keychain item") }},
	constants.QuotaClaudeStoreClientUnavailable:  {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("Claude Code unavailable or unsupported") }},
	constants.QuotaClaudeStoreClientTimeout:      {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("Claude Code did not answer in time") }},
	constants.QuotaClaudeStoreDeferred:           {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("deferred to the next tick") }},
	constants.QuotaClaudeStoreNotStarted:         {constants.QuotaWatchUnavailable, func() string { return l10n.Sprintf("managed Claude quota read could not start") }},
	constants.QuotaClaudeCredentialFallback:      {constants.QuotaRequestFailed, func() string { return l10n.Render(claude.ErrStoreQuotaCredentialFallback) }},
	constants.QuotaClaudeRevisionChanged:         {constants.QuotaRequestFailed, func() string { return l10n.Sprintf("Claude login changed during the quota read") }},
	constants.QuotaClaudeWorkerWaitEnded:         {constants.QuotaRequestFailed, func() string { return l10n.Sprintf("stopped waiting for the quota read; it may finish separately") }},
}

// quotaUnavailableReasonText is the human watch's short phrase for a reason.
func quotaUnavailableReasonText(reason string) string {
	if rule := quotaReasonRules[reason]; rule.phrase != nil {
		return rule.phrase()
	}
	return ""
}

// keepReasonWithState drops an unavailable_reason that no longer describes
// the row's state.
func (row *quotaAccount) keepReasonWithState() {
	if row.UnavailableReason == "" {
		return
	}
	want := constants.QuotaWatchUnavailable
	if rule, ok := quotaReasonRules[row.UnavailableReason]; ok {
		want = rule.state
	}
	if row.State != want {
		row.UnavailableReason = ""
	}
}

// setUnavailableReason records a reason and, for an unreadable saved
// credential, binds it to the registration's generation.
func (row *quotaAccount) setUnavailableReason(reason, generation string) {
	row.UnavailableReason = reason
	if reason == constants.QuotaSavedCredentialUnreadable {
		row.QuotaGeneration = generation
	}
}

// claudeStoreFailureReasons names a store read that ended before its client
// started.
var claudeStoreFailureReasons = map[claudeStoreQuotaFailure]string{
	claudeStoreQuotaReadBusy:           constants.QuotaClaudeStoreReadBusy,
	claudeStoreQuotaLoginBusy:          constants.QuotaClaudeStoreLoginBusy,
	claudeStoreQuotaOwnerMismatch:      constants.QuotaClaudeStoreOwnerMismatch,
	claudeStoreQuotaLoginUnavailable:   constants.QuotaClaudeStoreLoginUnavailable,
	claudeStoreQuotaKeychainUnverified: constants.QuotaClaudeStoreKeychainUnverified,
	claudeStoreQuotaClientUnavailable:  constants.QuotaClaudeStoreClientUnavailable,
	claudeStoreQuotaClientTimeout:      constants.QuotaClaudeStoreClientTimeout,
	claudeStoreQuotaDeferred:           constants.QuotaClaudeStoreDeferred,
	claudeStoreQuotaNotStarted:         constants.QuotaClaudeStoreNotStarted,
}
