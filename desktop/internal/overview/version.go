package overview

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const cliVersionTimeout = 10 * time.Second

var (
	releaseVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	// cliVersionPattern is kae version's tag: v, three numbers and an
	// optional pre-release.
	cliVersionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]{1,40})?$`)
	// codexVersionPattern is a Codex version, a pre-release or a build included.
	codexVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]{1,60})?$`)
	revisionPattern     = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// cliVersion is the version the connected kae reports (kae version --json),
// read once per reader when Settings opens.
type cliVersion struct {
	reader *Reader
	// reading is closed when the read in flight ends; cancel stops it.
	reading chan struct{}
	cancel  context.CancelFunc
	failed  bool
	version string
}

// ConfigureAppVersion records the app's own version: release is the version
// a release-shaped bundle was staged with (desktop/native/index/build.sh
// --release), empty for a local build; revision is the source revision the
// build recorded, if any. Values of another shape are ignored.
func (a *App) ConfigureAppVersion(release, revision string, modified bool) {
	a.appRelease, a.appRevision = "", ""
	if releaseVersionPattern.MatchString(release) {
		a.appRelease = release
	}
	if revisionPattern.MatchString(revision) {
		a.appRevision = revision[:7]
		if modified {
			a.appRevision += "-dirty"
		}
	}
}

// ConfigureCLIVersion names the reader whose kae Settings asks for its
// version; without one Settings shows kae as not connected.
func (a *App) ConfigureCLIVersion(reader *Reader) {
	a.closeCLIVersion()
	a.cliVersionReader, a.cliVersion = reader, cliVersion{}
}

// readCLIVersion asks the connected kae for its version once per reader; a
// failed read is tried again the next time Settings opens.
func (a *App) readCLIVersion() {
	v := &a.cliVersion
	reader := a.cliVersionReader
	if a.closed || reader == nil || a.Publish == nil || v.reading != nil || v.reader == reader && !v.failed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliVersionTimeout)
	done := make(chan struct{})
	*v = cliVersion{reader: reader, reading: done, cancel: cancel}
	publish := a.Publish
	go func() {
		result, err := reader.read(ctx, reader.dir, "version", "--json")
		version, ok := "", false
		if err == nil {
			version, ok = decodeCLIVersion(result.Stdout)
		}
		cancel()
		close(done)
		publish(func() {
			if a.closed || a.cliVersion.reading != done {
				return
			}
			a.cliVersion = cliVersion{reader: reader, version: version, failed: !ok}
		})
	}()
}

func (a *App) closeCLIVersion() {
	if done := a.cliVersion.reading; done != nil {
		a.cliVersion.cancel()
		<-done
		a.cliVersion.reading = nil
	}
}

// decodeCLIVersion reads the tool and version of kae version --json; other
// members a newer CLI adds are ignored.
func decodeCLIVersion(raw []byte) (string, bool) {
	var report struct {
		Schema  int    `json:"schema_version"`
		Tool    string `json:"tool"`
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Tool != "kae" ||
		!cliVersionPattern.MatchString(report.Version) {
		return "", false
	}
	return report.Version, true
}

// versionLine is the app's and the connected kae's versions on one line,
// and whether a release app and its kae differ.
func (a *App) versionLine() (string, bool) {
	app := "kagikae " + a.appRelease
	if a.appRelease == "" {
		app = a.text("appVersionLocal")
		if a.appRevision != "" {
			app = fmt.Sprintf(a.text("appVersionLocalRevision"), a.appRevision)
		}
	}
	v := a.cliVersion
	cli := a.text("cliVersionNotConnected")
	switch {
	case a.cliVersionReader == nil:
	case v.reader != a.cliVersionReader || v.reading != nil:
		cli = a.text("cliVersionReading")
	case v.failed:
		cli = a.text("cliVersionUnknown")
	default:
		cli = "kae " + v.version
	}
	differ := a.appRelease != "" && a.cliVersionReader != nil && v.reader == a.cliVersionReader && v.version != "" &&
		strings.TrimPrefix(v.version, "v") != a.appRelease
	return app + a.separator() + cli, differ
}

// versionFooter closes Settings with the app's and kae's versions, and a
// quiet note when a release app runs with another kae version.
func (a *App) versionFooter(c *ui.Context) {
	t := c.Theme()
	line, differ := a.versionLine()
	ui.Column(c).FillWidth().Gap(t.Space(.25)).Padding(t.Space(.5), t.Space(1)).Children(func() {
		ui.Text(c, line).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		if differ {
			ui.Text(c, a.text("versionMismatch")).FillWidth().FontSize(t.Rem(.75)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
	})
}
