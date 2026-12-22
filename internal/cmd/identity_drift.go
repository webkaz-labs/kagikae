package cmd

import (
	"bytes"
	"context"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// identityRecordChecks validates recorded identity payloads independently of active
// state or live stores. An unusable recorded label cannot attribute any copy, so
// report the account once and leave comparisons to identityDriftChecks.
func (app *App) identityRecordChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil // no inventory to classify
	}
	checks := []adapter.Check{}
	specsByTool := map[string][]artifact.Spec{}
	for _, acc := range accounts {
		if toolFilter != "" && acc.Tool != toolFilter {
			continue
		}
		specs, resolved := specsByTool[acc.Tool]
		if !resolved {
			// Resolve once per tool, including failures: every snapshot uses the
			// same adapter and environment in this diagnostic frame.
			specsByTool[acc.Tool] = nil
			ad, err := adapter.ForTool(acc.Tool)
			if err != nil {
				continue
			}
			specs, err = ad.Artifacts(ctx, app.Env)
			if err != nil {
				continue
			}
			specsByTool[acc.Tool] = specs
		}
		for _, sp := range specs {
			if !sp.IdentityOnly {
				continue
			}
			art, ok := acc.Artifacts[sp.Name]
			if !ok || !art.Present {
				continue
			}
			stored, found, err := be.Get(ctx, art.SecretRef)
			if err != nil || !found {
				continue // missing or unreadable payloads are not invalid records
			}
			if _, valid := freshness.DecodeObject(stored); valid {
				continue
			}
			checks = append(checks, adapter.Check{
				Tool: acc.Tool, Code: constants.CheckIdentityRecordInvalid, Status: constants.StatusWarn,
				Message: msgf("%s/%s: recorded identity is not an account record; kae cannot use it to attribute credentials; %s",
					acc.Tool, acc.Name, verifiedCaptureRemedy(acc.Tool, acc.Name)),
			})
			break // one finding per account, even with several identity artifacts
		}
	}
	return checks
}

// identityDriftChecks compares each tool's live identity-only artifacts against
// what the active account's snapshot holds. kae applies the identity artifact
// together with the credential, so the live value is expected to still be the one
// kae wrote; a divergence means it was rewritten outside kae — a manual login in
// that tool, or upstream changing how it maintains the field.
//
// That second case is the reason this check exists. Every other guard kae has is
// *structural*: it refuses when the live layout is not the expected one. The
// failure that motivated this one changed no layout at all — Claude Code's
// self-heal of /oauthAccount turned out to be gated behind a 24h TTL that every
// token refresh renews — so all the structure guards stayed green while the UI
// kept naming the previous account, and nobody noticed until a human did. A
// drifting identity is the offline signal that an upstream *behaviour* assumption
// (docs/VALIDATION.md "Upstream Behaviour Assumptions") may no longer hold.
//
// Only the identifying keys are compared (identityDiffers). The same TTL means
// the rest of the payload legitimately changes under kae's feet, and comparing it
// made this check accuse itself.
//
// Offline by construction: stored bytes against live bytes, no probe and no
// network, so nothing about the login leaves the machine. The payload is PII (an
// email address), so a finding names only the tool, account, and artifact — never
// the value on either side.
func (app *App) identityDriftChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	st, err := app.loadState()
	if err != nil {
		return nil
	}
	checks := []adapter.Check{}
	for _, tool := range app.enabledTools() {
		if toolFilter != "" && tool != toolFilter {
			continue
		}
		active := st.Active[tool]
		if active == "" {
			continue // nothing applied yet: kae has no expected identity to compare
		}
		// Inside a kae-owned isolated home (kae pin, kae use -i) this shell's live
		// state is not what a global switch applied, so the two sides of this
		// comparison are different frames: the live identity is the *bound*
		// directory's, and state.Active names the *global* account. Comparing them
		// would warn on every bound directory whose binding is not also the global
		// selection, which is the normal case.
		//
		// Note what is no longer a reason: the per-directory materializers do apply
		// the identity now (writeDirIdentity), so there *is* something of kae's own to
		// compare against here — it is just not this account's. The bound frame gets its
		// own pass instead, `pinIdentityChecks`, whose comment is normative for what it
		// reports.
		if app.toolIsolated(tool) {
			continue
		}
		acc, found, err := account.Load(app.Paths.AccountDir(tool, active))
		if err != nil || !found {
			continue
		}
		ad, err := adapter.ForTool(tool)
		if err != nil {
			continue
		}
		specs, err := ad.Artifacts(ctx, app.Env)
		if err != nil {
			continue // unsupported platform or refused layout; other checks report it
		}
		if app.liveLoginOfAnotherOwner(ctx, be, active, acc, specs) {
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckIdentityDrift, Status: constants.StatusWarn,
				Message: otherOwnerMessage(tool, active),
			})
		}
		for _, sp := range specs {
			if !sp.IdentityOnly {
				continue
			}
			art, ok := acc.Artifacts[sp.Name]
			if !ok || !art.Present {
				// Captured before kae switched identities, so there is nothing to
				// compare against — but say so rather than staying silent: until it
				// is recorded, every switch to this account removes the live cache
				// and leans on the tool to refetch it. Status ok, not warn: the
				// display still ends up right, and recording it is a one-time step.
				checks = append(checks, adapter.Check{
					Tool: tool, Code: constants.CheckIdentityDrift, Status: constants.StatusOK,
					Message: identityUntrackedMessage(tool, active, sp.Name),
				})
				continue
			}
			live, err := artifact.ReadLive(ctx, app.Env.Keychain(), sp)
			if err != nil {
				continue // unreadable live state is auth_present's finding, not this one
			}
			// A stored payload that is unreadable or gone is not drift — there is
			// nothing to compare against — and `secret_missing` reports that state with
			// the remedy that fits it.
			differs, err := identityArtifactDiffers(ctx, be, art.SecretRef, art.Present, sp, live)
			if err != nil || !differs {
				continue
			}
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckIdentityDrift, Status: constants.StatusWarn,
				Message: identityDriftMessage(tool, active, sp.Name, live.Present),
			})
		}
	}
	return checks
}

// liveLoginOfAnotherOwner reports whether the live credential names another owner than
// acc, the snapshot of the active account, for a tool whose credential names its owner itself (loginDater); it has
// no identity-only artifact. An owner kae cannot read on either side is not a finding, and
// nor is a difference while a kae process holds the tool: a kae run -s keeps its own
// account live until its restore. The lock is looked at only then, and never waited for;
// once it is free, state.json and the live login are read again, because the process that
// held it can have ended since the first read.
func (app *App) liveLoginOfAnotherOwner(ctx context.Context, be secret.Backend, active string, acc account.Account, specs []artifact.Spec) bool {
	if _, ok := loginDaterFor(acc.Tool); !ok {
		return false
	}
	differs := func(ctx context.Context) bool {
		values, _, err := readLiveValues(ctx, app.Env.Keychain(), specs)
		return err == nil && liveOwnerDiffers(ctx, be, acc.Tool, specs, acc, values)
	}
	if !differs(ctx) || lock.ExistingWriter(app.Paths.LocksDir(), acc.Tool) {
		return false
	}
	st, err := app.loadState()
	return err == nil && st.Active[acc.Tool] == active && differs(keychain.WithReadCache(ctx))
}

// selectedLoginOfAnotherOwner is liveLoginOfAnotherOwner for kae status, which resolves
// neither the backend nor the artifacts itself.
func (app *App) selectedLoginOfAnotherOwner(ctx context.Context, active string, acc account.Account) bool {
	if _, ok := loginDaterFor(acc.Tool); !ok {
		return false
	}
	be, err := app.secretBackend()
	if err != nil {
		return false
	}
	be = secret.Cached(be)
	ad, err := adapter.ForTool(acc.Tool)
	if err != nil {
		return false
	}
	specs, err := ad.Artifacts(ctx, app.Env)
	return err == nil && app.liveLoginOfAnotherOwner(ctx, be, active, acc, specs)
}

func otherOwnerMessage(tool, accountName string) message {
	return msgf("account %s: the live %s login is another account's, so something outside kae signed in; to go back to %s, run: kae use %s %s (its backup keeps the other login); to register that login instead, run: kae add --no-login %s <account>",
		accountName, tool, accountName, tool, accountName, tool)
}

// identityArtifactDiffers compares a live identity with a usable recorded object
// for doctor's global frame. Missing stored payloads belong to secret_missing;
// invalid objects belong to identity_record_invalid. An unreadable stored payload
// skips comparison and returns its error. Read that side before comparing presence,
// so a missing live cache cannot duplicate either finding. This diagnostic gate
// does not change identityDiffers or attribution.
func identityArtifactDiffers(ctx context.Context, be secret.Backend, storedRef string, storedPresent bool, sp artifact.Spec, live artifact.Value) (bool, error) {
	if !storedPresent {
		return live.Present, nil
	}
	stored, found, err := be.Get(ctx, storedRef)
	if err != nil || !found {
		return false, err
	}
	if _, valid := freshness.DecodeObject(stored); !valid {
		return false, nil
	}
	if !live.Present {
		return true, nil
	}
	return identityDiffers(sp, stored, live.Data), nil
}

// identityDiffers compares two payloads of the same identity artifact on the keys
// that name the account (spec IdentityKeys) and ignores the rest.
//
// Byte comparison — the right predicate for a credential, where one differing bit
// is a different credential — is the wrong one here, because an identity payload
// carries fields the tool rewrites on its own: claude renews
// /oauthAccount.profileFetchedAt (and the plan fields with it) whenever its 24h
// cache TTL lapses and it refetches the profile. kae applies the timestamp that
// was live at capture time, so any snapshot older than a day makes claude refetch
// on its next start and rewrite it — and a byte comparison then reported a
// correctly switched account as drift, told the user to re-apply the very bytes
// that caused it, and blamed an upstream change that had not happened.
//
// Without IdentityKeys, or when either side is not a JSON object (so there is
// nothing to key on), it falls back to the byte comparison rather than declaring
// two payloads it cannot read equal.
func identityDiffers(sp artifact.Spec, stored, live []byte) bool {
	storedObj, storedOK := freshness.DecodeObject(stored)
	liveObj, liveOK := freshness.DecodeObject(live)
	if len(sp.IdentityKeys) == 0 || !storedOK || !liveOK {
		return !bytes.Equal(stored, live)
	}
	for _, key := range sp.IdentityKeys {
		// Both sides are canonical JSON produced by the same pointer read, so a
		// value comparison needs no re-encoding. A key missing on one side only
		// (nil vs a value) is a difference.
		if !bytes.Equal(storedObj[key], liveObj[key]) {
			return true
		}
	}
	return false
}

// identityComparable reports whether two identity payloads are both account **records**,
// which is what has to hold before identityDiffers may be trusted for *attribution*.
//
// The gate exists because identityDiffers falls back to a byte comparison for anything it
// cannot key on — right for the drift check, which must not call two unreadable payloads
// equal, and wrong in both directions for attribution: a payload that is well-formed JSON
// but not an object (`/oauthAccount: null` is the reachable shape) names no account, so it
// can neither prove a conflict nor confirm a match, and two identical such payloads agree
// about nothing. Measured 2026-08-05 on the per-directory path, where both mistakes were
// live.
//
// It lives here, beside the comparison it qualifies, because every attribution guard needs
// it and each frames its own refusal around it (dirIdentityConfirms names a reason,
// liveLoginMatchesBackup answers a bool). Two hand-kept copies is how one of them would
// later be the site that is missing it.
func identityComparable(stored, live []byte) bool {
	_, storedIsRecord := freshness.DecodeObject(stored)
	_, liveIsRecord := freshness.DecodeObject(live)
	return storedIsRecord && liveIsRecord
}

// identityRecordsVerdict is what comparing two identity records for attribution can
// say (compareIdentityRecords).
type identityRecordsVerdict int

const (
	// identityRecordsUnreadable: not both account records, so they name nobody and
	// can neither prove a conflict nor confirm a match.
	identityRecordsUnreadable identityRecordsVerdict = iota
	// identityRecordsDiffer: two account records naming different accounts.
	identityRecordsDiffer
	// identityRecordsAgree: two account records naming the same account.
	identityRecordsAgree
)

// compareIdentityRecords is the attribution comparison of a recorded identity
// against a live one, which every guard that confirms or refuses an account on that
// evidence shares (dirIdentityConfirms, liveLoginMatchesBackup, liveIdentityConfirms).
//
// Evidence either way has to be a comparison of two account **records**, so
// identityComparable is asked before identityDiffers. A payload that is well-formed
// JSON but not an object names no account, and identityDiffers falls back to a byte
// comparison for exactly those — right for the drift check, and wrong for attribution
// in **both** directions. Measured 2026-08-05: a store whose `/oauthAccount` was
// `null`, a string, a number or an array was reported by `doctor` as naming *another
// account* when it names none; and two identical such payloads took the confirming
// path, letting the harvest attribute a copy on the strength of two sides agreeing
// about nothing. Asking the gate first is what keeps one verdict from being stricter
// than the other.
func compareIdentityRecords(sp artifact.Spec, stored, live []byte) identityRecordsVerdict {
	switch {
	case !identityComparable(stored, live):
		return identityRecordsUnreadable
	case identityDiffers(sp, stored, live):
		return identityRecordsDiffer
	default:
		return identityRecordsAgree
	}
}

// identityUntrackedMessage asks the user to verify the live account before
// filling a snapshot's missing identity; a missing cache does not establish it.
func identityUntrackedMessage(tool, accountName, artifactName string) message {
	return msgf("account %s: no %s identity recorded yet; start %s only after verifying its account and global store, then %s", accountName, artifactName, tool, verifiedCaptureRemedy(tool, accountName))
}

// identityDriftMessage frames a live identity artifact that no longer matches the
// applied snapshot. An absent live value is stated as such — the tool may simply
// not have rebuilt it yet — while a different value is the wrong-account-on-screen
// case. Neither form contains the payload: an identity is PII, and the tool,
// account, and artifact name are enough to act on.
func identityDriftMessage(tool, accountName, artifactName string, livePresent bool) message {
	tail := msgf(
		"to re-apply it, run: kae use %s %s. If it drifts again, an upstream behaviour assumption may have changed (docs/VALIDATION.md \"Upstream Behaviour Assumptions\")",
		tool, accountName,
	)
	if !livePresent {
		return msgf(
			"account %s: the live %s identity is missing while this account is active; %s may rebuild it on its next run — otherwise %s",
			accountName, artifactName, tool, tail,
		)
	}
	return msgf(
		"account %s: the live %s identity differs from the one kae applied, so %s can name the wrong account; something outside kae rewrote it (a manual login, or a change in how %s maintains it) — %s",
		accountName, artifactName, tool, tool, tail,
	)
}
