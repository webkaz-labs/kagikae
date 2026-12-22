package cursor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func cursorEnv() adapter.Env {
	return adapter.Env{GOOS: "darwin", Getenv: func(string) string { return "" }, WorkDir: cursorWorkDir}
}

// cursorWorkDir is the command's working directory, which cursor-agent status runs in.
const cursorWorkDir = "/code/main-app"

func TestCursorIdentityLoggedIn(t *testing.T) {
	fake := &runnertest.Fake{Stdout: "✓ Logged in as you@example.com\n", Code: 0}
	var got string
	var err error
	runner.With(fake, func() { got, err = Cursor{}.Identity(context.Background(), cursorEnv()) })
	if err != nil || got != "you@example.com" {
		t.Fatalf("Identity = %q, err = %v; want you@example.com", got, err)
	}
	if fake.Name != "cursor-agent" || len(fake.Args) != 1 || fake.Args[0] != "status" || fake.Dir != cursorWorkDir {
		t.Fatalf("ran %q %v in %q; want cursor-agent status in %q", fake.Name, fake.Args, fake.Dir, cursorWorkDir)
	}
}

func TestCursorIdentityFailures(t *testing.T) {
	cases := map[string]*runnertest.Fake{
		"logged out (exit 1)": {Stderr: "not logged in", Code: 1},
		"no marker":           {Stdout: "Status: unknown\n", Code: 0},
		"empty identity":      {Stdout: "✓ Logged in as \n", Code: 0},
	}
	for name, fake := range cases {
		t.Run(name, func(t *testing.T) {
			var err error
			runner.With(fake, func() { _, err = Cursor{}.Identity(context.Background(), cursorEnv()) })
			if err == nil {
				t.Fatalf("%s: expected a detection error", name)
			}
		})
	}
}

// A status command that never answers is a detection failure, not a wait without end.
func TestCursorIdentityStopsWaiting(t *testing.T) {
	defer func(limit time.Duration) { statusLimit = limit }(statusLimit)
	statusLimit = time.Millisecond
	runner.With(silentCursorAgent{}, func() {
		if got, err := (Cursor{}).Identity(t.Context(), cursorEnv()); err == nil || !strings.Contains(err.Error(), "did not answer in time") {
			t.Errorf("Identity = %q, %v; want a time limit", got, err)
		}
	})
}

type silentCursorAgent struct{}

func (silentCursorAgent) Run(ctx context.Context, _ runner.Request) runner.Result {
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
	}
	return runner.Result{Code: -1}
}

// makeJWT builds a minimal unsigned-looking JWT whose payload carries exp.
func makeJWT(exp int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d}`, exp))
	return header + "." + payload + ".sig"
}

func TestCursorFreshnessOpaqueJWT(t *testing.T) {
	exp := time.Date(2028, 9, 9, 9, 9, 9, 0, time.UTC)
	info := Cursor{}.Freshness([]byte(makeJWT(exp.Unix())))
	if !info.Known || info.HasRefresh || !info.ExpiresAt.Equal(exp) {
		t.Fatalf("Freshness = %+v (want exp %v, no refresh)", info, exp)
	}
}

func TestCursorFreshnessNonJWT(t *testing.T) {
	if info := (Cursor{}).Freshness([]byte("not-a-jwt")); info.Known {
		t.Fatalf("Freshness on non-JWT = %+v (want Known=false)", info)
	}
}

func TestCursorLinuxFixtureDoesNotEnableCredentialAccess(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "config")
	dir := filepath.Join(config, "cursor")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	const raw = `{"accessToken":"synthetic-access","refreshToken":"synthetic-refresh","apiKey":"synthetic-key","bedrockCredentials":{"secretAccessKey":"synthetic-bedrock"}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	env := adapter.Env{GOOS: "linux", Home: home, Getenv: func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return config
		}
		return ""
	}}
	if specs, err := (Cursor{}).Artifacts(context.Background(), env); !errors.Is(err, adapter.ErrUnsupported) || len(specs) != 0 {
		t.Fatal("synthetic file enabled an unverified platform")
	}
	checks := (Cursor{}).Doctor(context.Background(), env)
	if len(checks) != 1 || !strings.Contains(checks[0].Message.Error(), "verified on macOS only") {
		t.Fatalf("diagnostic must name verification boundary: %+v", checks)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != raw {
		t.Fatal("unsupported adapter touched Linux fixture")
	}
}
