package lunacheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const relaySandboxFixture = `(version 1)
(allow default)
(deny network*)
(allow network-outbound (remote ip (param "RELAY")))
(deny mach-lookup)
(allow mach-lookup (global-name "com.apple.cfprefsd.agent") (global-name "com.apple.cfprefsd.daemon"))
(deny appleevent-send)
(deny process-fork)
(deny process-exec)
(allow process-exec (literal (param "EXECUTABLE")))
(deny file-read-data (require-all
  (require-any (subpath "/Users") (subpath "/private/tmp") (subpath "/private/var/folders"))
  (require-not (require-any (subpath (param "ROOT")) (literal (param "EXECUTABLE"))))))
(deny file-write* (require-not (require-any (subpath (param "ROOT")) (literal "/dev/null"))))
(allow file-read* file-write* (subpath (param "ROOT")))`

func relaySandboxArgs(root, executable, relay string) []string {
	return []string{
		"-p", relaySandboxFixture, "-D", "ROOT=" + root,
		"-D", "EXECUTABLE=" + executable, "-D", "RELAY=localhost:" + strings.TrimPrefix(relay, "http://127.0.0.1:"), executable,
	}
}

// TestInstalledConfinedLunaRelay uses only fictional grants and loopback
// responses. Run explicitly with KAE_TEST_CODEX_BINARY set to a trusted
// installed Codex executable's absolute path.
func TestInstalledConfinedLunaRelay(t *testing.T) {
	binary := os.Getenv("KAE_TEST_CODEX_BINARY")
	if binary == "" {
		t.Skip("set KAE_TEST_CODEX_BINARY to run the installed-client fixture")
	}
	if !absoluteBinaryPath(binary) {
		t.Fatal("test executable must use an absolute path")
	}
	binary, err := filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		status   int
		response string
		verified bool
	}{
		{"completed", http.StatusOK, fixtureCompletedSSE, true},
		{"unauthorized", http.StatusUnauthorized, "", false},
		{"unavailable", http.StatusServiceUnavailable, "", false},
		{"redirect", http.StatusTemporaryRedirect, "", false},
		{"incomplete", http.StatusOK, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"fixture\"}}\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The fixture deadline must fire before Verify's own timeout so a
			// stalled turn cannot be mistaken for an expected protocol failure.
			ctx, cancel := context.WithTimeout(t.Context(), timeout/2)
			defer cancel()
			root, err := newProbeWorkspace()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(root); err != nil {
					t.Error(err)
				}
			})
			const grant = "fictional-fixture-only"
			var redirected, upstream atomic.Int32
			forbidden := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				redirected.Add(1)
			}))
			defer forbidden.Close()
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstream.Add(1)
				data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, relayFixtureLimit))
				want := `{"model":"gpt-6-luna","input":"This is a fictional connection check. Reply with READY.","stream":true,"store":false,"tools":[]}`
				if err != nil || r.Method != http.MethodPost || r.RequestURI != "/v1/responses" ||
					r.Header.Get("Authorization") != "Bearer "+grant || string(data) != want {
					t.Error("receiver did not get the exact fixed probe")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.status == http.StatusTemporaryRedirect {
					w.Header().Set("Location", forbidden.URL+"/forbidden")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.response)
			}))
			defer receiver.Close()
			childToken, handler, err := probeRelayFixture(receiver.URL+"/v1", grant, &http.Transport{DisableKeepAlives: true})
			if err != nil {
				t.Fatal(err)
			}
			relay := httptest.NewServer(handler)
			defer relay.Close()
			cmd, err := probeCommand(ctx, binary, root, childToken, relay.URL+"/v1")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Path = "/usr/bin/sandbox-exec"
			cmd.Args = append(append([]string{cmd.Path}, relaySandboxArgs(root, binary, relay.URL)...), cmd.Args[1:]...)
			if tc.verified {
				verifyRelaySandboxControls(t, ctx, root, binary, relay.URL, receiver.URL, forbidden.URL)
			}
			catalog := accountCatalog{accessToken: grant, transport: catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.String() != accountCatalogURL || r.Header.Get("Authorization") != "Bearer "+grant {
					t.Error("unexpected catalog request")
					return nil, ErrUnverified
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
					`{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`,
				))}, nil
			})}
			err = runProbeCommand(ctx, cmd, catalog, []string{scope})
			if ctx.Err() != nil || (tc.verified && err != nil) || (!tc.verified && !errors.Is(err, ErrUnverified)) ||
				cmd.ProcessState == nil || upstream.Load() != 1 || redirected.Load() != 0 {
				t.Fatalf("verified=%t want=%t reaped=%t receiver=%d redirected=%d context=%v",
					err == nil, tc.verified, cmd.ProcessState != nil, upstream.Load(), redirected.Load(), ctx.Err())
			}
		})
	}
}

func verifyRelaySandboxControls(t *testing.T, ctx context.Context, root, binary, relay, receiver, forbidden string) {
	t.Helper()
	outside, err := newProbeWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(outside); err != nil {
			t.Error(err)
		}
	})
	run := func(executable string, args ...string) bool {
		cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(relaySandboxArgs(root, executable, relay), args...)...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + filepath.Join(root, "home"), "PATH=/usr/bin:/bin"}
		return cmd.Run() == nil
	}
	insideFile, outsideFile := filepath.Join(root, "allowed"), filepath.Join(outside, "outside")
	for _, path := range []string{insideFile, outsideFile} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !run("/bin/cat", insideFile) || !run("/usr/bin/touch", insideFile) ||
		run("/bin/cat", outsideFile) || run("/usr/bin/touch", outsideFile) {
		t.Fatal("file confinement controls failed")
	}
	args := relaySandboxArgs(root, binary, relay)
	args[len(args)-1] = "/bin/cat"
	denied := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(args, insideFile)...)
	denied.Dir, denied.Env = root, []string{"HOME=" + filepath.Join(root, "home"), "PATH=/usr/bin:/bin"}
	if denied.Run() == nil {
		t.Fatal("process confinement allowed an unlisted executable")
	}
	connect := func(url string) bool {
		return run("/usr/bin/nc", "-G", "1", "-z", "127.0.0.1", strings.TrimPrefix(url, "http://127.0.0.1:"))
	}
	if !connect(relay) || connect(receiver) || connect(forbidden) {
		t.Fatal("network confinement controls failed")
	}
}

const fixtureCompletedSSE = `data: {"type":"response.created","response":{"id":"fixture_response"}}

data: {"type":"response.output_item.added","item":{"type":"message","id":"fixture_item","role":"assistant","content":[]}}

data: {"type":"response.output_item.done","item":{"type":"message","id":"fixture_item","role":"assistant","content":[{"type":"output_text","text":"READY"}]}}

data: {"type":"response.completed","response":{"id":"fixture_response","model":"gpt-6-luna","status":"completed","output":[]}}

`
