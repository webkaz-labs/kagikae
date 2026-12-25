package cmd

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	claudeDeadlineRevisionCommand = "__claude-login-revision"
	claudeDeadlineRequestLimit    = 8192
)

// claudeScheduledRevisionBudget bounds one revision worker exchange of a scheduled
// pass. At a low priority on a loaded machine, the start of the worker alone can take
// several times claudeDeadlineRevisionBudget. The pass can hold the account's leases
// during three exchanges, and kae run waits only a few seconds for them.
const claudeScheduledRevisionBudget = 2 * time.Second

// claudeDeadlineRevisionBudget bounds one revision worker exchange. A variable
// only so a test that runs the exchange in process can outlast a loaded host.
var claudeDeadlineRevisionBudget = 200 * time.Millisecond

type claudeDeadlineRevisionRequest struct {
	Config         string
	ConfiguredData string
	Account        string
	Owner          string
	Ordinary       bool `json:",omitzero"`
	Observe        bool `json:",omitzero"`
}

var probeClaudeLoginRevision = (*App).boundedClaudeLoginRevision

type claudeDeadlineRevisionResponse struct {
	keychain.LoginItemRevision
	Deadline *claude.LoginDeadline `json:",omitempty"`
	Failure  string                `json:",omitempty"`
}

func (app *App) boundedClaudeLoginRevision(ctx context.Context, configured, name, owner string) (keychain.LoginItemRevision, error) {
	response, err := app.boundedClaudeStoreRevision(ctx, configured, name, owner, false, false)
	return response.LoginItemRevision, err
}

func (app *App) boundedClaudeStoreRevision(ctx context.Context, configured, name, owner string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
	budget := claudeDeadlineRevisionBudget
	if observe {
		budget = time.Second
	}
	budget = cmp.Or(app.claudeRevisionBudget, budget)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if ctx.Err() != nil {
		return claudeDeadlineRevisionResponse{}, ctx.Err()
	}
	if app.claudeChildRoutingOverride() {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	self, err := os.Executable()
	if err != nil {
		return claudeDeadlineRevisionResponse{}, err
	}
	configPath, err := filepath.Abs(app.ConfigPath)
	if err != nil {
		return claudeDeadlineRevisionResponse{}, err
	}
	request := claudeDeadlineRevisionRequest{Config: configPath, ConfiguredData: configured, Account: name, Owner: owner, Ordinary: ordinary, Observe: observe}
	env := []string{"HOME=" + app.Env.Home}
	for _, name := range []string{"XDG_DATA_HOME", "USER", "LOGNAME", "SECURITYSESSIONID", "__CF_USER_TEXT_ENCODING"} {
		if value := app.Env.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	var response claudeDeadlineRevisionResponse
	err = runner.RunOwnedProtocolPipeGroup(ctx, self, app.Env.Home, env, []string{claudeDeadlineRevisionCommand}, func(in io.WriteCloser, out io.Reader) error {
		if err := json.MarshalWrite(in, request); err != nil {
			return err
		}
		if err := in.Close(); err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(out, claudeDeadlineReceiptLimit+1))
		if err != nil || len(raw) > claudeDeadlineReceiptLimit {
			return os.ErrInvalid
		}
		return json.Unmarshal(raw, &response, json.RejectUnknownMembers(true))
	})
	if err == nil && ctx.Err() == nil && ordinary && observe && response.Deadline == nil &&
		response.LoginItemRevision == (keychain.LoginItemRevision{}) {
		switch response.Failure {
		case constants.ClaudeOrdinaryObservationConsent, constants.ClaudeOrdinaryObservationItem,
			constants.ClaudeOrdinaryObservationSnapshot, constants.ClaudeOrdinaryObservationKeychainRead,
			constants.ClaudeOrdinaryObservationGrant, constants.ClaudeOrdinaryObservationChanged:
			return response, nil
		}
	}
	if err != nil || ctx.Err() != nil || response.Failure != "" || response.Identity == [32]byte{} || response.Modified.IsZero() || response.Modified.Nanosecond() != 0 ||
		observe != (response.Deadline != nil) || (observe && !response.Deadline.Reported) {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	return response, nil
}

// The legacy Keychain and OS account lookups are synchronous. Run them in a
// disposable process and keep the request and item metadata on private pipes.
func runClaudeDeadlineRevision(ctx context.Context, args []string, newApp func(string) *App) int {
	if runtime.GOOS != "darwin" || len(args) != 0 {
		return constants.ExitUnsupported
	}
	in := os.NewFile(3, "Claude revision request")
	out := os.NewFile(4, "Claude revision response")
	defer in.Close()
	defer out.Close()
	for _, pipe := range []*os.File{in, out} {
		info, err := pipe.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return constants.ExitUnsafeRefused
		}
	}
	return exchangeClaudeDeadlineRevision(ctx, in, out, newApp)
}

func exchangeClaudeDeadlineRevision(ctx context.Context, in io.Reader, out io.Writer, loadApp func(string) *App) int {
	raw, err := io.ReadAll(io.LimitReader(in, claudeDeadlineRequestLimit+1))
	var request claudeDeadlineRevisionRequest
	if err != nil || len(raw) > claudeDeadlineRequestLimit || json.Unmarshal(raw, &request, json.RejectUnknownMembers(true)) != nil ||
		(request.Observe && !request.Ordinary) || !filepath.IsAbs(request.Config) || !config.ValidFileName(request.Account) || !validDedicatedChromeHex(request.Owner, 32) {
		return constants.ExitUnsafeRefused
	}
	app := loadApp(request.Config)
	if app.ConfigErr != nil || app.Paths.DataDir != request.ConfiguredData ||
		request.Ordinary && !app.automaticReloginEnvironment(constants.ToolClaude) {
		return constants.ExitUnsafeRefused
	}
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return constants.ExitUnsafeRefused
	}
	capture, err := pinned.readAccountMetadata(ctx, constants.ToolClaude, request.Account)
	if err != nil || capture.Name != request.Account || capture.CapturedAt.IsZero() {
		return constants.ExitUnsafeRefused
	}
	var owner func(context.Context, account.Account) string
	var response claudeDeadlineRevisionResponse
	if request.Ordinary {
		owner = pinned.ordinaryClaudeDeadlineOwner
		if owner(ctx, capture) != request.Owner {
			return constants.ExitUnsafeRefused
		}
		response, err = pinned.ordinaryClaudeLoginRevision(ctx, capture, request.Observe)
	} else {
		_, home, homeErr := pinned.selectedClaudeLoginHome(request.Account)
		if homeErr != nil {
			return constants.ExitUnsafeRefused
		}
		owner = func(ctx context.Context, capture account.Account) string {
			return pinned.claudeDeadlineOwner(ctx, capture, home)
		}
		if owner(ctx, capture) != request.Owner {
			return constants.ExitUnsafeRefused
		}
		response.LoginItemRevision, err = selectedClaudeBrowserRevision(ctx, pinned, home)
	}
	if err != nil || owner(ctx, capture) != request.Owner ||
		pinned.checkClaudeConfiguredData(request.ConfiguredData) != nil || ctx.Err() != nil {
		return constants.ExitUnsafeRefused
	}
	if json.MarshalWrite(out, response) != nil {
		return constants.ExitUnsafeRefused
	}
	return constants.ExitOK
}

type claudeSelectedLogin struct {
	capture   account.Account
	owner     string
	revision  keychain.LoginItemRevision
	checkedAt time.Time
}

func (app *App) beginClaudeLaunchDeadline(ctx context.Context, configured, name, home string) *claudeSelectedLogin {
	if app.Env.GOOS != "darwin" || ctx.Err() != nil || app.checkClaudeConfiguredData(configured) != nil {
		return nil
	}
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil || capture.Name != name || capture.CapturedAt.IsZero() {
		return nil
	}
	return app.beginClaudeSelectedLogin(ctx, configured, home, capture)
}

func (app *App) beginClaudeSelectedLogin(ctx context.Context, configured, home string, capture account.Account) *claudeSelectedLogin {
	return app.beginClaudeSelectedLoginAs(ctx, configured, capture, app.claudeDeadlineOwner(ctx, capture, home))
}

// beginClaudeSelectedLoginAs records the selected login's revision for an
// owner the caller has already resolved.
func (app *App) beginClaudeSelectedLoginAs(ctx context.Context, configured string, capture account.Account, owner string) *claudeSelectedLogin {
	if owner == "" {
		return nil
	}
	probeStarted := app.Now().UTC()
	revision, err := probeClaudeLoginRevision(app, ctx, configured, capture.Name, owner)
	checkedAt := app.Now().UTC()
	if err != nil || revision.Modified.IsZero() || !revisionSettledBefore(revision, probeStarted) ||
		checkedAt.Before(probeStarted) || ctx.Err() != nil {
		return nil
	}
	return &claudeSelectedLogin{capture: capture, owner: owner, revision: revision, checkedAt: checkedAt}
}

func (proof claudeSelectedLogin) current(ctx context.Context, app *App, configured string, observedAt time.Time) bool {
	current, _ := proof.recheck(ctx, app, configured, observedAt)
	return current
}

func (proof claudeSelectedLogin) recheck(ctx context.Context, app *App, configured string, observedAt time.Time) (current, changed bool) {
	started := app.Now().UTC()
	if observedAt.Before(proof.checkedAt) || started.Before(observedAt) ||
		app.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return false, false
	}
	revision, err := probeClaudeLoginRevision(app, ctx, configured, proof.capture.Name, proof.owner)
	if err != nil || app.Now().UTC().Before(started) || app.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return false, false
	}
	return revision == proof.revision, revision != proof.revision
}

func (proof claudeSelectedLogin) saveDeadline(ctx context.Context, app *App, configured, home string, deadline claude.LoginDeadline, observedAt time.Time) {
	if observedAt.Before(proof.checkedAt) || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, claudeDeadlineRevisionBudget)
	defer cancel()
	current := func(ctx context.Context) bool {
		return proof.current(ctx, app, configured, observedAt)
	}
	app.saveClaudeLoginDeadline(ctx, proof.capture, home, proof.revision, deadline, observedAt, proof.owner, constants.ClaudeRevisionObserverLaunch, current)
}
