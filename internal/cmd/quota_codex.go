package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type officialCodexQuotaReport struct {
	SchemaVersion int                 `json:"schema_version"`
	Tool          string              `json:"tool"`
	Account       string              `json:"account"`
	ReceivedAt    time.Time           `json:"received_at"`
	Windows       []usagelimit.Window `json:"windows"`
}

func runOfficialCodexQuota(ctx context.Context, app *App, opts commonOpts) int {
	report, err := app.readOfficialCodexQuota(ctx)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	fmt.Printf("%s/%s  %s\n", report.Tool, report.Account, quotaUsageText(report.Windows, nil, report.ReceivedAt))
	return constants.ExitOK
}

func (app *App) readOfficialCodexQuota(ctx context.Context) (officialCodexQuotaReport, error) {
	unavailable := l10n.Errorf("could not verify Codex quota for one registered account")
	if app.ConfigErr != nil {
		return officialCodexQuotaReport{}, app.ConfigErr
	}
	ad := codex.Codex{}
	binary, err := app.Env.LookPath(ad.Binary())
	env, validEnv := ad.OfficialQuotaEnv(app.Env)
	if err != nil || !filepath.IsAbs(binary) || !validEnv {
		return officialCodexQuotaReport{}, unavailable
	}

	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return officialCodexQuotaReport{}, err
	}
	defer releaseLocks(locks)
	captured, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || len(captured) == 0 {
		return officialCodexQuotaReport{}, unavailable
	}
	backend, err := app.secretBackend()
	if err != nil {
		return officialCodexQuotaReport{}, unavailable
	}
	work, err := os.MkdirTemp("", "kae-codex-quota-")
	if err != nil {
		return officialCodexQuotaReport{}, unavailable
	}
	defer os.RemoveAll(work)

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var principal codex.OfficialQuotaPrincipal
	var label string
	exchange, err := runner.ReadOfficialCodexQuota(ctx, binary, work, env, func(before []byte) bool {
		var ok bool
		principal, ok = ad.ParseOfficialQuotaPrincipal(before)
		if !ok {
			return false
		}
		label = matchOfficialCodexCapture(ctx, backend, captured, ad, principal)
		return label != ""
	})
	if err != nil || label == "" || ctx.Err() != nil {
		return officialCodexQuotaReport{}, unavailable
	}
	after, ok := ad.ParseOfficialQuotaPrincipal(exchange.After)
	if !ok || !principal.Same(after) {
		return officialCodexQuotaReport{}, unavailable
	}
	windows, ok := ad.ParseOfficialQuota(exchange.Quota, principal.Workspace)
	now := app.Now().UTC()
	windows = usagelimit.Fresh(windows, now)
	if !ok || len(windows) == 0 {
		return officialCodexQuotaReport{}, unavailable
	}
	return officialCodexQuotaReport{constants.SchemaVersion, constants.ToolCodex, label, now, windows}, nil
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
