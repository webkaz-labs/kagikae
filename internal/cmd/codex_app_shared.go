package cmd

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// sharedChatGPT is what kae app list says about the shared ChatGPT app
// (docs/CLI.md § List and remove).
type sharedChatGPT struct {
	Tool constants.ToolName `json:"tool"`
	// Running is absent when kae cannot tell.
	Running *bool `json:"running,omitempty"`
	// Account is absent when kae cannot confirm whose login the app uses.
	Account string `json:"account,omitempty"`
	// StartedBeforeSwitch marks an app that was already open when kae last changed
	// the login, so it can still use the account of before that.
	StartedBeforeSwitch bool `json:"started_before_switch,omitempty"`
}

// readSharedChatGPT leaves the account out when light and naming it would take a
// read of the saved login, which macOS keeps in the Keychain.
func (app *App) readSharedChatGPT(ctx context.Context, bundle string, light bool) sharedChatGPT {
	shared := sharedChatGPT{Tool: constants.ToolCodex}
	pids, known := app.sharedChatGPTProcesses(ctx, bundle)
	if !known {
		return shared
	}
	shared.Running = new(len(pids) > 0)
	st, err := app.loadState()
	if err != nil {
		return shared
	}
	name := st.Active[constants.ToolCodex]
	if _, isolated := st.Synced[constants.ToolCodex]; isolated || name == "" {
		return shared
	}
	if saved, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, name)); err != nil || !found || saved.Name != name {
		return shared
	}
	var login string // the digest of the login of the last switch to name
	switched := time.Time{}
	if st.SessionAdoption != nil {
		if receipt := st.SessionAdoption.Codex; receipt != nil && receipt.Account == name {
			login, switched = receipt.TargetLogin, receipt.SwitchedAt
		}
	}
	if len(pids) > 0 {
		// Every change counts, not only a switch: kae run -s, kae rollback and kae
		// add --restore also leave an open app with the login it started with.
		changed, recorded := app.codexLoginChangedAt()
		started, ok := app.processStart(pids[0])
		if len(pids) > 1 || !ok || switched.IsZero() || !recorded {
			return shared
		}
		if !started.After(switched) || !started.After(changed) {
			shared.StartedBeforeSwitch = true
			return shared
		}
	}
	if (login != "" || !light) && app.codexHomeHoldsLogin(ctx, name, login) {
		shared.Account = name
	}
	return shared
}

// codexHomeHoldsLogin reports whether the login in the real Codex home is the one
// with the digest login or, when that is empty, the saved login of codex/name.
func (app *App) codexHomeHoldsLogin(ctx context.Context, name, login string) bool {
	ad := codex.Codex{}
	if login == "" {
		login, _ = ad.CredentialLoginDigest(app.sharedCodexCapture(ctx, name))
	}
	payload, current := app.readCodexSharedSourceLogin(ctx)
	if payload == nil {
		return false
	}
	live, ok := ad.CredentialLoginDigest(payload)
	return ok && live == login && current()
}

func (s sharedChatGPT) row() (name, running string) {
	name = l10n.Sprintf("shared (unconfirmed)")
	if s.Account != "" {
		name = l10n.Sprintf("shared (now %s)", s.Account)
	}
	if s.Running == nil {
		return name, l10n.Sprintf("unknown")
	}
	return name, codexAppRunningLabel(*s.Running)
}

func sharedChatGPTBeforeSwitchMessage() message {
	return msgf("The shared ChatGPT app was open before kae last changed the Codex login, so it may still use the previous account. Quit it, then run kae app open codex.")
}

// sharedChatGPTProcesses is the process ids of the open ChatGPT apps that are not
// kae's: the shared ChatGPT app. known is false when macOS does not answer, and when
// a kae command is opening or removing an app of kae's or one cannot be identified.
// kae's apps are read on both sides of the list, so one that quits or starts in
// between is not taken for the shared app. The lock is read before the second time:
// an open that ended by then has left the app where that read finds it.
func (app *App) sharedChatGPTProcesses(ctx context.Context, bundle string) (pids []int, known bool) {
	own := app.runningCodexApps()
	all, err := app.chatGPTInstances(ctx, bundle)
	if err != nil || app.codexAppLockHeld() {
		return nil, false
	}
	own = append(own, app.runningCodexApps()...)
	if slices.Contains(own, 0) {
		return nil, false
	}
	return slices.DeleteFunc(all, func(pid int) bool { return slices.Contains(own, pid) }), true
}

// frontSharedChatGPT brings the shared ChatGPT app to the front beside an app kae
// opened and reports whether macOS confirmed it. The start time of the process is
// the same before and after, so the process that came to the front is the one that
// was listed. Under a dry run it reports whether an open would try.
func (app *App) frontSharedChatGPT(ctx context.Context, bundle string, shared []int, dryRun bool) bool {
	if len(shared) != 1 {
		return false
	}
	pid := shared[0]
	birth, err := app.processBirth(pid)
	if err != nil {
		return false
	}
	if dryRun {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, app.desktopQueryLimit())
	defer cancel()
	if front, err := app.desktopController().Front(ctx, bundle, pid); err != nil || !front {
		return false
	}
	after, err := app.processBirth(pid)
	return err == nil && after == birth
}

// processStart is when pid started, from the "seconds.microseconds" that
// runner.ProcessBirth gives on macOS.
func (app *App) processStart(pid int) (time.Time, bool) {
	birth, err := app.processBirth(pid)
	if err != nil {
		return time.Time{}, false
	}
	seconds, fraction, _ := strings.Cut(birth, ".")
	s, secondsErr := strconv.ParseInt(seconds, 10, 64)
	us, fractionErr := strconv.ParseInt(fraction, 10, 64)
	return time.Unix(s, us*int64(time.Microsecond)), secondsErr == nil && fractionErr == nil && s > 0
}

func (app *App) processBirth(pid int) (string, error) {
	if app.processBirthForTest != nil {
		return app.processBirthForTest(pid)
	}
	return runner.ProcessBirth(pid)
}
