package claude

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const officialSDKQuotaVersion = "2.1.332"

var officialQuotaVersions = [...]string{"2.1.327", "2.1.330", officialSDKQuotaVersion}

func OfficialQuotaVersionList() l10n.Msg {
	return l10n.List(officialQuotaVersions[:])
}

const officialQuotaOutputLimit = 1 << 20

var errOfficialQuota = l10n.Errorf("quota unavailable")

// ReadOfficialQuota uses Claude's default login in a neutral directory.
func (c Claude) ReadOfficialQuota(ctx context.Context, env adapter.Env, work string) ([]usagelimit.Window, error) {
	binary, err := env.LookPath(c.Binary())
	if err != nil || !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) {
		return nil, errOfficialQuota
	}
	childEnv := []string{
		"HOME=" + env.Home, "PATH=" + env.Getenv("PATH"), "TMPDIR=" + work,
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "LANG=en_US.UTF-8",
	}
	for _, key := range []string{
		"USER", "LOGNAME", "SHELL", "__CF_USER_TEXT_ENCODING", "SECURITYSESSIONID",
		"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
	} {
		if value := env.Getenv(key); value != "" {
			childEnv = append(childEnv, key+"="+value)
		}
	}
	run := func(ctx context.Context, args []string, read func(io.Reader) error) error {
		return runner.RunOwnedStdio(ctx, binary, work, childEnv, args, func(in io.WriteCloser, out io.Reader) error {
			if err := in.Close(); err != nil {
				return errOfficialQuota
			}
			return read(out)
		})
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	preflight, cancelPreflight := context.WithTimeout(ctx, 6*time.Second)
	var useSDK bool
	err = run(preflight, []string{"--version"}, func(out io.Reader) error {
		version, err := io.ReadAll(io.LimitReader(out, 256))
		release, isClaude := strings.CutSuffix(strings.TrimSpace(string(version)), " (Claude Code)")
		if err != nil || len(version) == 256 || !isClaude || !slices.Contains(officialQuotaVersions[:], release) {
			return errOfficialQuota
		}
		useSDK = release == officialSDKQuotaVersion
		return nil
	})
	if err == nil {
		err = run(preflight, []string{"auth", "status", "--json"}, func(out io.Reader) error {
			return readOfficialQuotaLogin(out, "")
		})
	}
	cancelPreflight()
	if err != nil {
		return nil, errOfficialQuota
	}
	args := []string{
		"--print", "--verbose", "--output-format", "stream-json", "--no-session-persistence",
		"--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--tools", "", "--no-chrome",
	}
	var windows []usagelimit.Window
	if useSDK {
		args = append(args, "--input-format", "stream-json")
		childEnv = append(childEnv, "CLAUDE_CODE_ENTRYPOINT=sdk-ts")
		err = runner.RunOwnedStdio(ctx, binary, work, childEnv, args, func(in io.WriteCloser, out io.Reader) error {
			var readErr error
			windows, readErr = exchangeSDKQuota(in, out)
			return readErr
		})
	} else {
		err = run(ctx, append(args, "--", "/usage"), func(out io.Reader) error {
			var readErr error
			windows, readErr = parseOfficialQuota(out)
			return readErr
		})
	}
	if err != nil {
		return nil, errOfficialQuota
	}
	return windows, nil
}

func readOfficialQuotaLogin(out io.Reader, expectedConfig string) error {
	return readOfficialQuotaLoginAt(out, expectedConfig, time.Time{})
}

func readOfficialQuotaLoginAt(out io.Reader, expectedConfig string, now time.Time) error {
	deadline, err := officialQuotaLoginDeadline(out, expectedConfig, !now.IsZero())
	if err == nil && !now.IsZero() && !deadline.Latest.IsZero() && !deadline.Latest.After(now) {
		return ErrNativeConfigLoginExpired
	}
	return err
}

// LoginDeadline is Claude's estimate for the selected configuration. A reported
// zero time is an explicit null. Older clients can omit the field entirely.
type LoginDeadline struct {
	Latest   time.Time
	Reported bool
}

func officialQuotaLoginDeadline(out io.Reader, expectedConfig string, readDeadline bool) (LoginDeadline, error) {
	data, err := io.ReadAll(io.LimitReader(out, officialQuotaOutputLimit+1))
	var status struct {
		LoggedIn         bool           `json:"loggedIn"`
		AuthMethod       string         `json:"authMethod"`
		APIProvider      string         `json:"apiProvider"`
		SubscriptionType string         `json:"subscriptionType"`
		ConfigDirectory  jsontext.Value `json:"configDirectory"`
		LoginExpiresAt   jsontext.Value `json:"loginExpiresAt"`
	}
	if err != nil || len(data) > officialQuotaOutputLimit || json.Unmarshal(data, &status) != nil || !status.LoggedIn ||
		status.AuthMethod != "claude.ai" || status.APIProvider != "firstParty" || strings.TrimSpace(status.SubscriptionType) == "" {
		return LoginDeadline{}, errOfficialQuota
	}
	if expectedConfig != "" {
		var actualConfig string
		if json.Unmarshal(status.ConfigDirectory, &actualConfig) != nil || actualConfig != expectedConfig {
			return LoginDeadline{}, errOfficialQuota
		}
	}
	if !readDeadline || len(status.LoginExpiresAt) == 0 {
		return LoginDeadline{}, nil
	}
	var expiresAt *time.Time
	if json.Unmarshal(status.LoginExpiresAt, &expiresAt) != nil {
		return LoginDeadline{}, errOfficialQuota
	}
	if expiresAt == nil {
		return LoginDeadline{Reported: true}, nil
	}
	if expiresAt.IsZero() {
		return LoginDeadline{}, errOfficialQuota
	}
	return LoginDeadline{Reported: true, Latest: expiresAt.UTC()}, nil
}

type officialQuotaReport struct {
	RateLimits struct {
		Limits []struct {
			Kind     string         `json:"kind"`
			Percent  jsontext.Value `json:"percent"`
			ResetsAt jsontext.Value `json:"resets_at"`
		} `json:"limits"`
	} `json:"rate_limits"`
}

func parseOfficialQuota(out io.Reader) ([]usagelimit.Window, error) {
	body := &io.LimitedReader{R: out, N: officialQuotaOutputLimit + 1}
	scan := bufio.NewScanner(body)
	scan.Buffer(nil, officialQuotaOutputLimit+1)
	var report *officialQuotaReport
	for scan.Scan() {
		var event struct {
			Type    string         `json:"type"`
			Usage   jsontext.Value `json:"usage_report"`
			IsError bool           `json:"is_error"`
		}
		if json.Unmarshal(scan.Bytes(), &event) != nil || event.Type == "" || event.IsError {
			return nil, errOfficialQuota
		}
		if event.Type == "assistant" || len(event.Usage) != 0 {
			if report != nil || event.Type != "assistant" || json.Unmarshal(event.Usage, &report) != nil || report == nil {
				return nil, errOfficialQuota
			}
		}
	}
	if scan.Err() != nil || body.N <= 0 || report == nil {
		return nil, errOfficialQuota
	}
	windows := make([]usagelimit.Window, 0, 2)
	seen := make(map[string]bool, 2)
	for _, limit := range report.RateLimits.Limits {
		var minutes int
		switch limit.Kind {
		case "session":
			minutes = 300
		case "weekly_all":
			minutes = 10080
		default:
			continue
		}
		id := usagelimit.IDForMinutes(minutes)
		used, ok := usagelimit.ParsePercent(limit.Percent)
		var reset time.Time
		if seen[id] || !ok || json.Unmarshal(limit.ResetsAt, &reset) != nil || reset.IsZero() {
			return nil, errOfficialQuota
		}
		seen[id] = true
		windows = append(windows, usagelimit.Window{ID: id, UsedPercent: used, ResetsAt: reset.UTC(), Minutes: minutes})
	}
	if len(windows) == 0 {
		return nil, errOfficialQuota
	}
	return usagelimit.Normalize(windows), nil
}
