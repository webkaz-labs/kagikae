package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type officialCodexQuotaReport struct {
	SchemaVersion int                                  `json:"schema_version"`
	Tool          string                               `json:"tool"`
	Account       string                               `json:"account"`
	ReceivedAt    time.Time                            `json:"received_at"`
	Windows       reportschema.List[usagelimit.Window] `json:"windows"`
	// OrdinaryUsageAllowed is present only when the verified response states it.
	OrdinaryUsageAllowed *bool `json:"ordinary_usage_allowed,omitempty"`
}

func runOfficialCodexQuota(ctx context.Context, app *App, opts commonOpts) int {
	report, err := app.readOfficialCodexQuota(ctx)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	usage, _ := quotaUsageText(report.Windows, nil, report.ReceivedAt)
	fmt.Printf("%s/%s  %s\n", report.Tool, report.Account, usage)
	return constants.ExitOK
}

func (app *App) readOfficialCodexQuota(ctx context.Context) (officialCodexQuotaReport, error) {
	unavailable := errf(constants.ExitError, "could not verify Codex quota for one registered account").
		withReason(constants.QuotaCodexReadingUnverified)
	if app.ConfigErr != nil {
		return officialCodexQuotaReport{}, app.ConfigErr
	}

	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return officialCodexQuotaReport{}, err
	}
	for _, held := range locks {
		// A standalone server that outlives the read keeps its copy locked.
		defer held.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ad := codex.Codex{}
	route, err := app.managedCodexQuotaRoute(ctx, ad)
	if err != nil {
		return officialCodexQuotaReport{}, err
	}
	defer route.client.Release()
	captured, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || len(captured) == 0 {
		return officialCodexQuotaReport{}, unavailable
	}
	backend, err := app.secretBackend()
	if err != nil {
		return officialCodexQuotaReport{}, unavailable
	}

	var label string
	authorize := func(before codex.OfficialQuotaPrincipal) bool {
		label = matchOfficialCodexCapture(ctx, backend, captured, ad, before)
		return label != ""
	}
	var quota codex.OfficialQuota
	if route.account != "" {
		var principal codex.OfficialQuotaPrincipal
		var connected bool
		quota, connected, err = codex.ReadManagedCodexQuota(ctx, app.codexAppServerDialer(route.generation), route.socket, func(before codex.OfficialQuotaPrincipal) bool {
			principal = before
			return route.matches(ctx, ad, before) && authorize(before) && label == route.account
		})
		if !connected {
			return officialCodexQuotaReport{}, codexQuotaServerUnverified()
		}
		if err == nil && !route.matches(ctx, ad, principal) {
			return officialCodexQuotaReport{}, unavailable
		}
	} else {
		binary, lookupErr := app.Env.LookPath(ad.Binary())
		env, validEnv := ad.OfficialQuotaEnv(app.Env, route.selected)
		if lookupErr != nil || !filepath.IsAbs(binary) || !validEnv {
			return officialCodexQuotaReport{}, unavailable
		}
		work, workErr := runner.NewKeptWork(os.TempDir(), "kae-codex-quota-")
		if workErr != nil {
			return officialCodexQuotaReport{}, unavailable
		}
		defer func() {
			if !errors.Is(err, runner.ErrOwnedGroupStillRunning) {
				_ = os.RemoveAll(work)
			}
		}()
		if !route.standaloneCurrent(ad) {
			return officialCodexQuotaReport{}, codexQuotaServerUnverified()
		}
		quota, err = codex.ReadOfficialCodexQuota(ctx, binary, work, env, locks, authorize)
	}
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return officialCodexQuotaReport{}, errf(constants.ExitError, "Codex has not finished this quota read, so kae left it running. Wait two minutes before you run kae quota codex again.").
			withReason(constants.QuotaCodexReadingUnverified)
	}
	if err != nil || label == "" || ctx.Err() != nil {
		return officialCodexQuotaReport{}, unavailable
	}
	now := app.Now().UTC()
	windows := usagelimit.Fresh(quota.Windows, now)
	if len(windows) == 0 {
		return officialCodexQuotaReport{}, unavailable
	}
	report := officialCodexQuotaReport{SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, Account: label, ReceivedAt: now, Windows: windows}
	if quota.OrdinaryUsage != codex.OrdinaryUsageUnknown {
		allowed := quota.OrdinaryUsage == codex.OrdinaryUsageAllowed
		report.OrdinaryUsageAllowed = &allowed
	}
	return report, nil
}

func matchOfficialCodexCapture(ctx context.Context, backend secret.Backend, captures []account.Account, ad codex.Codex, principal codex.OfficialQuotaPrincipal) string {
	var label string
	for _, capture := range captures {
		entry := capture.Artifacts["auth"]
		if capture.Tool != constants.ToolCodex || !config.ValidFileName(capture.Name) || capture.CapturedAt.IsZero() ||
			!entry.Present || entry.SecretRef != account.SecretRef(capture.Tool, capture.Name, "auth") {
			return ""
		}
		data, found, err := backend.Get(ctx, entry.SecretRef)
		if err != nil || !found || len(data) > quotaSourceFileLimit {
			return ""
		}
		coherent, same := ad.OfficialQuotaCaptureMatches(data, principal.User, principal.Workspace)
		if !coherent || same && label != "" {
			return ""
		}
		if same {
			label = capture.Name
		}
	}
	return label
}
