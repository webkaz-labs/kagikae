package overview

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const kaeVersionReport = `{"schema_version":1,"tool":"kae","version":"v0.27.0","major":0,"minor":27,"patch":0,"contract":"pre_stable","capabilities":[]}`

func TestDecodeCLIVersion(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"release", kaeVersionReport, "v0.27.0"},
		{"pre-release and a member a newer CLI adds", `{"schema_version":1,"tool":"kae","version":"v0.28.0-rc.1","build":"x"}`, "v0.28.0-rc.1"},
		{"another tool", `{"schema_version":1,"tool":"codex","version":"v0.27.0"}`, ""},
		{"another schema", `{"schema_version":2,"tool":"kae","version":"v0.27.0"}`, ""},
		{"no leading v", `{"schema_version":1,"tool":"kae","version":"0.27.0"}`, ""},
		{"two numbers", `{"schema_version":1,"tool":"kae","version":"v0.27"}`, ""},
		{"text after the version", `{"schema_version":1,"tool":"kae","version":"v0.27.0 extra"}`, ""},
		{"text output", "kae v0.27.0\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := decodeCLIVersion([]byte(tc.raw))
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("decodeCLIVersion = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
}

// Settings ends with the app's and kae's versions: kae's is read once when
// Settings opens, a failed read is tried again on the next visit, and a
// release app running another kae version gets a note.
func TestSettingsShowAppAndCLIVersions(t *testing.T) {
	for _, tc := range []struct {
		name              string
		release, revision string
		modified          bool
		connected, fails  bool
		report            string
		want              string
		mismatch, rereads bool
	}{
		{
			name: "release with its kae", release: "0.27.0", connected: true, report: kaeVersionReport,
			want: "kagikae 0.27.0、kae v0.27.0",
		},
		{
			name: "release with another kae", release: "0.27.0", connected: true,
			report: `{"schema_version":1,"tool":"kae","version":"v0.26.1"}`, want: "kagikae 0.27.0、kae v0.26.1", mismatch: true,
		},
		{
			name: "local build", revision: "0123456789abcdef0123456789abcdef01234567", modified: true, connected: true,
			report: `{"schema_version":1,"tool":"kae","version":"v0.26.1"}`, want: "kagikae ローカルビルド（0123456-dirty）、kae v0.26.1",
		},
		{
			name: "local build without a revision", revision: "not-a-revision", connected: true, report: kaeVersionReport,
			want: "kagikae ローカルビルド、kae v0.27.0",
		},
		{
			name: "unreadable version", release: "0.27.0", connected: true, report: "kae v0.27.0",
			want: "kagikae 0.27.0、kae の版を確認できません", rereads: true,
		},
		{
			name: "failed read", release: "0.27.0", connected: true, fails: true,
			want: "kagikae 0.27.0、kae の版を確認できません", rereads: true,
		},
		{name: "demo", release: "0.27.0", want: "kagikae 0.27.0、kae 未接続"},
		{name: "malformed release is a local build", release: "0.27", want: "kagikae ローカルビルド、kae 未接続"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.Manage = func() {}
			queue := make(chan func(), 4)
			a.Publish = func(fn func()) { queue <- fn }
			var calls [][]string
			if tc.connected {
				reader, err := NewReader("/fixture/bin/kae", func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
					calls = append(calls, req.Args)
					if tc.fails {
						return runner.ReadResult{ExitCode: 1}, errRead
					}
					return runner.ReadResult{Stdout: []byte(tc.report)}, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				a.ConfigureCLIVersion(reader)
			}
			a.ConfigureAppVersion(tc.release, tc.revision, tc.modified)
			a.setManagementSection(managementSettings)
			view := ui.NewTester(a.ManagementView, 820, 1000)
			if tc.connected {
				if !slices.ContainsFunc(view.Texts(), func(text string) bool { return strings.HasSuffix(text, "、kae の版を確認中") }) {
					t.Fatalf("no reading state: %v", view.Texts())
				}
				select {
				case fn := <-queue:
					fn()
				case <-time.After(5 * time.Second):
					t.Fatal("the version read did not finish")
				}
				view.Frame()
			}
			if !view.HasText(tc.want) {
				t.Fatalf("settings lack %q: %v", tc.want, view.Texts())
			}
			if got := view.HasText(a.text("versionMismatch")); got != tc.mismatch {
				t.Fatalf("mismatch note shown = %v, want %v", got, tc.mismatch)
			}
			a.setManagementSection(managementProfiles)
			a.setManagementSection(managementSettings)
			reads := 0
			if tc.connected {
				reads = 1
				if tc.rereads {
					reads = 2
					<-queue
				}
			}
			if len(calls) != reads {
				t.Fatalf("version reads = %v, want %d", calls, reads)
			}
			for _, args := range calls {
				if !slices.Equal(args, []string{"version", "--json"}) {
					t.Fatalf("version read argv = %v", args)
				}
			}
		})
	}
}

// Close stops a version read in flight and waits for it.
func TestCloseStopsCLIVersionRead(t *testing.T) {
	a := testApp()
	a.Publish = func(func()) {}
	started := make(chan struct{})
	reader, err := NewReader("/fixture/bin/kae", func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		close(started)
		<-ctx.Done()
		return runner.ReadResult{}, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureCLIVersion(reader)
	a.setManagementSection(managementSettings)
	<-started
	closed := make(chan struct{})
	go func() {
		a.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the version read")
	}
}
