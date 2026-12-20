package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// settingsRenewalStates are the renewal group's states for the settings
// renders: each sets both providers' reports on a connected app.
var settingsRenewalStates = []struct {
	name  string
	apply func(t *testing.T, a *App)
}{
	{"on", func(t *testing.T, a *App) {
		a.automaticRenewal.report = decodedRenewal(t, automaticStatusJSON("enabled", "", "", automaticCheckMain), false)
		a.automaticRenewal.report.running = true
		a.claudeRenewal.report = decodedRenewal(t, automaticStatusJSON("active", "", "", automaticCheckMain, automaticCheckMain2,
			strings.Replace(automaticCheckMain, `"main"`, `"side"`, 1)), true)
	}},
	{"off", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "disabled"}
		a.claudeRenewal.report = automaticRenewalReport{status: "disabled"}
	}},
	{"pending", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "pending"}
		a.claudeRenewal.report = automaticRenewalReport{status: "pending"}
	}},
	{"stopped", func(t *testing.T, a *App) {
		a.automaticRenewal.report = decodedRenewal(t, automaticStatusJSON("enabled", "job_binding_stale", automaticStopped, automaticCheckMain), false)
		a.claudeRenewal.report = decodedRenewal(t, automaticStatusJSON("unsupported", "job_binding_stale", automaticStopped,
			automaticCheckMain, automaticCheckMain2), true)
	}},
	{"not-registered", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "enabled"}
		a.claudeRenewal.report = decodedRenewal(t, automaticStatusJSON("unsupported", "job_not_registered", "", automaticCheckMain), true)
	}},
	{"failed", func(t *testing.T, a *App) {
		a.automaticRenewal.failed, a.claudeRenewal.failed = true, true
	}},
	{"cleanup-pending", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "unsupported"}
		a.claudeRenewal.report = automaticRenewalReport{status: "disabled", reason: "job_cleanup_failed"}
		a.claudeRenewal.resumeFailed = true
	}},
	{"version-mismatch", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "enabled", running: true}
		a.claudeRenewal.report = automaticRenewalReport{status: "active"}
		a.cliVersion.version = "v0.26.1"
	}},
	{"persistent-unavailable", func(t *testing.T, a *App) {
		a.automaticRenewal.report = automaticRenewalReport{status: "enabled", running: true}
		a.claudeRenewal.report = automaticRenewalReport{status: "active"}
		a.persistentKae = &persistentKae{unavailable: true}
	}},
}

func decodedRenewal(t *testing.T, raw []byte, claude bool) automaticRenewalReport {
	t.Helper()
	report, ok := decodeToolAutomaticRenewal(raw, claude)
	if !ok {
		t.Fatalf("fixture %s did not decode", raw)
	}
	return report
}

// settingsRenewalApp is a connected app on its Settings tab whose renewal
// and version reads never run, with a release app and its kae.
func settingsRenewalApp(t *testing.T) *App {
	t.Helper()
	a, _ := managementNavigationFixture(t)
	a.Japanese, a.cliIntent = true, true
	a.Collector = &Collector{}
	a.collectionState = "stopped"
	a.ConfigureAutomaticRenewal(runner.SwitchRun(a.Reader.run))
	a.managementSection = managementSettings
	a.ConfigureAppVersion("0.27.0", "", false)
	a.ConfigureCLIVersion(a.Reader)
	a.cliVersion = cliVersion{reader: a.Reader, version: "v0.27.0"}
	return a
}

// TestSettingsRenewalRenders draws Settings in each renewal state, in Japanese,
// light and dark, at the narrow and wide widths. With KAE_SETTINGS_RENDER_DIR
// naming an absolute directory it writes the images there for visual review.
func TestSettingsRenewalRenders(t *testing.T) {
	dir := os.Getenv("KAE_SETTINGS_RENDER_DIR")
	for _, state := range settingsRenewalStates {
		for _, width := range []int{360, 820} {
			for _, dark := range []bool{false, true} {
				a := settingsRenewalApp(t)
				state.apply(t, a)
				tt := ui.NewTesterWith(a.ManagementView, width, 1400, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
				tt.SetLocale("ja")
				if _, ok := tt.AccessByRole(ui.RoleHeading, a.text("automaticRenewal")); !ok {
					t.Fatalf("%s at %d: no renewal group: %v", state.name, width, tt.Texts())
				}
				appearance := "light"
				if dark {
					appearance = "dark"
				}
				if dir != "" {
					writeTestPNG(t, dir, fmt.Sprintf("settings-renewal-%s-ja-%s-%d", state.name, appearance, width), tt.Image())
				}
			}
		}
	}
}
