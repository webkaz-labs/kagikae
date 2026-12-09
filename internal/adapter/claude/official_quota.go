package claude

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

var (
	ErrQuotaClientUnavailable  = l10n.Errorf("could not verify the Claude Code executable and version")
	ErrQuotaVersionUnsupported = l10n.Errorf("Claude quota requires Claude Code %d.%d.%d or later, or one of %s",
		minimumStoreQuotaVersion[0], minimumStoreQuotaVersion[1], minimumStoreQuotaVersion[2],
		l10n.List(slices.Concat(officialUsageCommandVersions[:], earlierOfficialSDKQuotaVersions[:])))
	ErrQuotaLoginUnavailable        = l10n.Errorf("could not confirm a Claude subscription login")
	quotaRelease                    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	officialUsageCommandVersions    = [...]string{"2.1.327", "2.1.330"}
	earlierOfficialSDKQuotaVersions = [...]string{"2.1.332", "2.1.337"}
	minimumStoreQuotaVersion        = [...]uint64{2, 1, 339}
)

// ErrStoreQuotaCredentialFallback reports an entry at a credential path
// inside the worker's private directory.
var ErrStoreQuotaCredentialFallback = l10n.Errorf("Quota reading discarded after a temporary credential entry was detected")

const officialQuotaOutputLimit = 1 << 20

var errOfficialQuota = l10n.Errorf("quota unavailable")

// ReadOfficialQuota uses Claude's default login in a neutral directory.
func (c Claude) ReadOfficialQuota(ctx context.Context, env adapter.Env, work string) ([]usagelimit.Window, error) {
	q, err := c.officialQuotaChild(env, work)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	preflight, cancelPreflight := context.WithTimeout(ctx, 6*time.Second)
	defer cancelPreflight()
	release, err := q.release(preflight)
	if err != nil {
		return nil, err
	}
	useSDK := supportsStoreQuotaRelease(release) || slices.Contains(earlierOfficialSDKQuotaVersions[:], release)
	if !useSDK && !slices.Contains(officialUsageCommandVersions[:], release) {
		return nil, ErrQuotaVersionUnsupported
	}
	err = q.run(preflight, []string{"auth", "status", "--json"}, func(out io.Reader) error {
		return readOfficialQuotaLogin(out, "")
	})
	if err != nil {
		return nil, ErrQuotaLoginUnavailable
	}
	var windows []usagelimit.Window
	if useSDK {
		windows, _, err = q.sdkQuota(ctx)
	} else {
		args := officialQuotaArgs()
		err = q.run(ctx, append(args, "--", "/usage"), func(out io.Reader) error {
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

// StoreQuota is an SDK reading together with the account of the profile that
// Claude fetched in the same process with the same credential.
type StoreQuota struct {
	Windows        []usagelimit.Window
	IdentityDigest string
	Started        bool
}

// ReadStoreQuota reads quota with the credential stored for the exact credential
// base directory store. work must be a new private directory. Claude writes its
// account cache into a new configuration below it, so the only profile there is
// the one fetched with that credential during this read. The caller compares
// IdentityDigest with the registration and checks that the store did not change
// across the call.
//
// The client's HOME is private: the worker links only the exact login
// Keychain of env.Home into it, so a plaintext credential in the default
// Claude home stays out of reach.
//
// work holds only the version preflight; the caller removes it on return.
// leases are held by the caller; the read hands them to a detached worker,
// which checks them, keeps them until the client exits and runs the client in
// a private directory of its own. Close, not Release, the caller's copies
// afterwards.
func (c Claude) ReadStoreQuota(ctx context.Context, env adapter.Env, binary, work, store string, leases StoreQuotaLeases) (StoreQuota, error) {
	if !filepath.IsAbs(store) || filepath.Clean(store) != store || !filepath.IsAbs(binary) ||
		!filepath.IsAbs(work) || !filepath.IsAbs(env.Home) || !leases.valid() {
		return StoreQuota{}, ErrQuotaClientUnavailable
	}
	binary, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return StoreQuota{}, ErrQuotaClientUnavailable
	}
	binaryInfo, err := os.Stat(binary)
	if err != nil || !binaryInfo.Mode().IsRegular() || binaryInfo.Mode().Perm()&0o111 == 0 {
		return StoreQuota{}, ErrQuotaClientUnavailable
	}
	binaryCurrent := func() bool {
		current, err := os.Lstat(binary)
		return err == nil && os.SameFile(binaryInfo, current) && current.Size() == binaryInfo.Size() &&
			current.ModTime().Equal(binaryInfo.ModTime())
	}
	config := filepath.Join(work, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		return StoreQuota{}, errOfficialQuota
	}
	// The version preflight needs no Keychain: its HOME is empty.
	preflightHome, err := prepareStoreQuotaHome(work, "")
	if err != nil {
		return StoreQuota{}, errOfficialQuota
	}
	session := appendClaudeSessionEnv(nil, env)
	q := officialQuotaChild{
		binary: binary, work: work,
		runStdio: func(ctx context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
			return runner.RunLeasedStdio(ctx, binary, dir, env, args, leases.held(), exchange)
		},
		env: storeQuotaChildEnv(preflightHome, work, store, session),
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	preflight, cancelPreflight := context.WithTimeout(ctx, 6*time.Second)
	defer cancelPreflight()
	release, err := q.release(preflight)
	if err != nil {
		return StoreQuota{}, err
	}
	if !supportsStoreQuotaRelease(release) {
		return StoreQuota{}, ErrQuotaVersionUnsupported
	}
	if !binaryCurrent() {
		return StoreQuota{}, ErrQuotaClientUnavailable
	}
	// The SDK client runs in a detached worker that inherits the leases. The
	// caller's deadline only ends this wait; the worker keeps the client, its
	// pipes and its own work directory until a renewal it may start is over.
	request, err := json.Marshal(storeQuotaRequest{
		Binary: binary, Store: store, Home: env.Home, Session: session,
		LockDir: leases.Dir, Account: leases.Account,
	})
	if err != nil {
		return StoreQuota{}, errOfficialQuota
	}
	workerEnv := append([]string{"HOME=" + env.Home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}, session...)
	if tmp := env.Getenv("TMPDIR"); filepath.IsAbs(tmp) {
		workerEnv = append(workerEnv, "TMPDIR="+tmp)
	}
	workerEnv = append(workerEnv, storeQuotaWorkerExtraEnv...)
	raw, err := runStoreQuotaWorker(ctx, env.Home, workerEnv, storeQuotaWorkerArgs, leases.held(), request)
	if errors.Is(err, runner.ErrDetachedTaskWaitEnded) {
		return StoreQuota{Started: true}, err
	}
	var receipt storeQuotaReceipt
	if err != nil || json.Unmarshal(raw, &receipt, json.RejectUnknownMembers(true)) != nil {
		return StoreQuota{}, errOfficialQuota
	}
	result := StoreQuota{Started: receipt.Started}
	if receipt.Rejected == storeQuotaRejectedCredentialFallback {
		return result, ErrStoreQuotaCredentialFallback
	}
	if receipt.Rejected != "" {
		return result, errOfficialQuota
	}
	if !binaryCurrent() {
		return result, ErrQuotaClientUnavailable
	}
	result.Windows, result.IdentityDigest = receipt.Windows, receipt.IdentityDigest
	return result, nil
}

func supportsStoreQuotaRelease(release string) bool {
	parts := strings.Split(release, ".")
	var version [len(minimumStoreQuotaVersion)]uint64
	if len(parts) != len(version) {
		return false
	}
	for i, part := range parts {
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return false
		}
		version[i] = number
	}
	return slices.Compare(version[:], minimumStoreQuotaVersion[:]) >= 0
}

type officialQuotaChild struct {
	binary, work string
	env          []string
	runStdio     func(context.Context, string, string, []string, []string, func(io.WriteCloser, io.Reader) error) error
}

func (c Claude) officialQuotaChild(env adapter.Env, work string) (officialQuotaChild, error) {
	binary, err := env.LookPath(c.Binary())
	if err != nil || !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) {
		return officialQuotaChild{}, ErrQuotaClientUnavailable
	}
	childEnv := []string{
		"HOME=" + env.Home, "PATH=" + env.Getenv("PATH"), "TMPDIR=" + work,
		"CLAUDE_CODE_TMPDIR=" + work,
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
	return officialQuotaChild{binary: binary, work: work, env: childEnv, runStdio: runner.RunOwnedStdio}, nil
}

func (q officialQuotaChild) run(ctx context.Context, args []string, read func(io.Reader) error) error {
	return q.runStdio(ctx, q.binary, q.work, q.env, args, func(in io.WriteCloser, out io.Reader) error {
		if err := in.Close(); err != nil {
			return errOfficialQuota
		}
		return read(out)
	})
}

// release returns the client's version string.
func (q officialQuotaChild) release(ctx context.Context) (string, error) {
	var release string
	err := q.run(ctx, []string{"--version"}, func(out io.Reader) error {
		version, err := io.ReadAll(io.LimitReader(out, 256))
		found, isClaude := strings.CutSuffix(strings.TrimSpace(string(version)), " (Claude Code)")
		if err != nil || len(version) == 256 || !isClaude || !quotaRelease.MatchString(found) {
			return errOfficialQuota
		}
		release = found
		return nil
	})
	if err != nil {
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return "", err
		}
		return "", ErrQuotaClientUnavailable
	}
	return release, nil
}

func officialQuotaArgs() []string {
	return []string{
		"--print", "--verbose", "--output-format", "stream-json", "--no-session-persistence",
		"--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--tools", "", "--no-chrome",
	}
}

func (q officialQuotaChild) sdkQuota(ctx context.Context) ([]usagelimit.Window, bool, error) {
	return q.sdkQuotaWithCompletion(ctx, nil)
}

// sdkQuotaWithCompletion runs the SDK exchange. completion, when set, is
// called at the client's start and returns await, run after the quota reply
// before the input closes, and after, run when the exchange has ended but
// before the runner stops the client's process group.
func (q officialQuotaChild) sdkQuotaWithCompletion(ctx context.Context, completion func(io.Reader) (await, after func())) ([]usagelimit.Window, bool, error) {
	args := append(officialQuotaArgs(), "--input-format", "stream-json")
	q.env = append(slices.Clip(q.env), "CLAUDE_CODE_ENTRYPOINT=sdk-ts")
	var windows []usagelimit.Window
	var started bool
	err := q.runStdio(ctx, q.binary, q.work, q.env, args, func(in io.WriteCloser, out io.Reader) error {
		var await, after func()
		if completion != nil {
			await, after = completion(out)
		}
		if after != nil {
			defer after()
		}
		var readErr error
		windows, readErr = exchangeSDKQuotaWithCompletion(in, out, func() { started = true }, await)
		return readErr
	})
	return windows, started, err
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
		Limits []jsontext.Value `json:"limits"`
	} `json:"rate_limits"`
}

func officialQuotaWindow(minutes int, percent, resetsAt jsontext.Value) (usagelimit.Window, bool) {
	used, ok := usagelimit.ParsePercent(percent)
	if !ok {
		return usagelimit.Window{}, false
	}
	var reset time.Time
	if resetsAt.Kind() != jsontext.KindNull {
		if json.Unmarshal(resetsAt, &reset) != nil || reset.IsZero() {
			return usagelimit.Window{}, false
		}
		reset = reset.UTC()
		if year := reset.Year(); year < 0 || year > 9999 {
			return usagelimit.Window{}, false
		}
	}
	return usagelimit.Window{ID: usagelimit.IDForMinutes(minutes), UsedPercent: used, ResetsAt: reset, Minutes: minutes}, true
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
	for _, raw := range report.RateLimits.Limits {
		var limit struct {
			Kind     string         `json:"kind"`
			Percent  jsontext.Value `json:"percent"`
			ResetsAt jsontext.Value `json:"resets_at"`
		}
		if json.Unmarshal(raw, &limit) != nil {
			continue
		}
		var minutes int
		switch limit.Kind {
		case "session":
			minutes = 300
		case "weekly_all":
			minutes = 10080
		default:
			continue
		}
		if seen[limit.Kind] {
			return nil, errOfficialQuota
		}
		seen[limit.Kind] = true
		if window, ok := officialQuotaWindow(minutes, limit.Percent, limit.ResetsAt); ok {
			windows = append(windows, window)
		}
	}
	if len(windows) == 0 {
		return nil, errOfficialQuota
	}
	return usagelimit.Normalize(windows), nil
}
