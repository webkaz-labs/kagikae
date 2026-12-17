package topic

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	verifiedLunaBinarySHA256  = "5e7a081c4a60ae01cceda4c418fb1ee2ba433b157bf0dc723f85e6b540fa4ac9"
	verifiedLunaCatalogSHA256 = "9192f056145e8d7eb753e7b901fd5de25cf6754a8da2b2da000bb9d141d614bf"
	maxLunaBinaryBytes        = 1 << 30
	maxLunaCatalogBytes       = 64 << 10
	guardedLunaInstructions   = "Return a short label from the listed operation records."
	lunaAuthDescriptor        = "/dev/fd/3"
)

// The optional build must select the independently verified production artifact.
var guardedLunaBinarySHA256 string

type GuardedLunaExecutor struct {
	binary, authFile, catalogFile string
	english                       bool
	binarySHA256, catalogSHA256   string
	authIdentity                  syscall.Stat_t
	run                           runner.StdinRun
}

func NewGuardedLunaExecutor(binary, authFile, catalogFile string, english bool) (GuardedLunaExecutor, error) {
	if guardedLunaBinarySHA256 != verifiedLunaBinarySHA256 || !filepath.IsAbs(binary) || !filepath.IsAbs(catalogFile) ||
		!filepath.IsAbs(authFile) || filepath.Base(authFile) != "auth.json" {
		return GuardedLunaExecutor{}, errors.New("guarded Luna transport unavailable")
	}
	identity, err := lunaAuthStat(authFile)
	if err != nil {
		return GuardedLunaExecutor{}, errors.New("guarded Luna login unavailable")
	}
	return GuardedLunaExecutor{
		binary: binary, authFile: authFile, catalogFile: catalogFile, english: english,
		binarySHA256: guardedLunaBinarySHA256, catalogSHA256: verifiedLunaCatalogSHA256, run: runner.StdinCommandRenewal,
		authIdentity: identity,
	}, nil
}

func (e GuardedLunaExecutor) Summarize(ctx context.Context, operations []Operation) Result {
	prompt, input, err := guardedLunaPrompt(operations, e.english)
	if err != nil {
		return failure(AvailabilityError, ReasonInvalidInput)
	}
	if e.run == nil {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	result := e.runTrial(ctx, prompt, input)
	if ctx.Err() != nil {
		return cancelledResult(ctx.Err())
	}
	return result
}

func guardedLunaPrompt(operations []Operation, english bool) (string, Input, error) {
	if len(operations) == 0 || len(operations) > RecentEvents {
		return "", Input{}, ErrInvalidInput
	}
	input := Input{SchemaVersion: SchemaVersion, Events: make([]Event, len(operations))}
	for i, operation := range operations {
		id := fmt.Sprintf("action-%d", i+1)
		if operation.ID != id {
			return "", Input{}, ErrInvalidInput
		}
		input.Events[i] = Event{ID: id, Kind: operation.Kind, Label: operation.Kind}
	}
	if _, err := Encode(input); err != nil {
		return "", Input{}, err
	}
	language := "Japanese"
	if english {
		language = "English"
	}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Give a short %s work label for these listed operations. Use only this ordered list. Do not use tools or infer completion. Keep the label under 40 characters and cite one to three listed action IDs in evidence_ids. Do not include action IDs in the label. Return availability available with reason none, or error with reason generation_failed and an empty topic and evidence list.\n", language)
	for _, event := range input.Events {
		fmt.Fprintf(&prompt, "%s %s\n", event.ID, event.Kind)
	}
	return prompt.String(), input, nil
}

func (e GuardedLunaExecutor) runTrial(ctx context.Context, prompt string, input Input) Result {
	if ctx.Err() != nil {
		return cancelledResult(ctx.Err())
	}
	var coreLimit syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_CORE, &coreLimit) != nil || coreLimit.Cur != 0 {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	before, err := lunaAuthStat(e.authFile)
	if err != nil || before != e.authIdentity {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	root, err := os.MkdirTemp("/private/tmp", "kagikae-guarded-luna-")
	if err != nil {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	var settled <-chan struct{}
	defer func() { removeWhenSettled(root, settled) }()
	if !stageLunaAsset(ctx, e.catalogFile, filepath.Join(root, "models.json"), e.catalogSHA256, maxLunaCatalogBytes, 0o400, before) ||
		!stageLunaAsset(ctx, e.binary, filepath.Join(root, "codex-bin"), e.binarySHA256, maxLunaBinaryBytes, 0o500, before) {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	for _, name := range []string{"codex", "home", "sqlite", "tmp", "work"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			return failure(AvailabilityError, ReasonHelperFailed)
		}
	}
	authLink := filepath.Join(root, "codex", "auth.json")
	if os.WriteFile(filepath.Join(root, "summary.json"), []byte(codexTopicSchema), 0o400) != nil ||
		os.WriteFile(filepath.Join(root, "instructions.txt"), []byte(guardedLunaInstructions), 0o400) != nil ||
		os.WriteFile(filepath.Join(root, "sandbox.sb"), []byte(lunaSandboxProfile(root, authLink)), 0o400) != nil ||
		os.Symlink(lunaAuthDescriptor, authLink) != nil {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	fd, err := syscall.Open(e.authFile, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	credential := os.NewFile(uintptr(fd), "pinned-luna-auth")
	defer credential.Close()
	var opened syscall.Stat_t
	if syscall.Fstat(fd, &opened) != nil || !usableLunaAuth(&opened) || opened != before {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	req := guardedLunaRequest(root, prompt)
	req.ExtraFiles = []*os.File{credential}
	out, err := e.run(ctx, req)
	settled = out.Settled
	if current, err := lunaAuthStat(e.authFile); err != nil || current != before {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	result := decodeProcessResult(ctx, input, out, err)
	if result.Availability == AvailabilityAvailable && utf8.RuneCountInString(result.Topic) >= MaxTopicRunes {
		return failure(AvailabilityError, ReasonInvalidOutput)
	}
	if err == nil && out.ExitCode == 0 &&
		(result.Availability == AvailabilityUnavailable || result.Reason == ReasonInvalidInput) {
		return failure(AvailabilityError, ReasonInvalidOutput)
	}
	return result
}

func lunaAuthStat(auth string) (syscall.Stat_t, error) {
	var stat syscall.Stat_t
	if err := syscall.Lstat(auth, &stat); err != nil {
		return syscall.Stat_t{}, err
	}
	if !usableLunaAuth(&stat) {
		return syscall.Stat_t{}, errors.New("unsuitable Luna auth file")
	}
	return stat, nil
}

func usableLunaAuth(stat *syscall.Stat_t) bool {
	stat.Atimespec = syscall.Timespec{}
	return stat.Mode == syscall.S_IFREG|0o600 && stat.Uid == uint32(os.Getuid())
}

type lunaContextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r lunaContextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(data)
}

func stageLunaAsset(ctx context.Context, source, target, digest string, limit int64, mode os.FileMode, auth syscall.Stat_t) bool {
	fd, err := syscall.Open(source, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	in := os.NewFile(uintptr(fd), source)
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return false
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev == auth.Dev && stat.Ino == auth.Ino {
		return false
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	// The private staged bytes are both the bytes hashed and the bytes used.
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(out, hash), io.LimitReader(lunaContextReader{ctx, in}, limit+1))
	valid := copyErr == nil && written <= limit && fmt.Sprintf("%x", hash.Sum(nil)) == digest
	if valid {
		valid = out.Chmod(mode) == nil
	}
	return out.Close() == nil && valid
}

func lunaSandboxProfile(root, authLink string) string {
	literal := func(path string) string {
		var quoted strings.Builder
		encoder := json.NewEncoder(&quoted)
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(path)
		return strings.TrimSuffix(quoted.String(), "\n")
	}
	return fmt.Sprintf(`(version 1)
(allow default)
(deny appleevent-send)
(deny process-fork)
(deny process-exec)
(allow process-exec (literal %[2]s))
(deny mach-lookup)
(allow mach-lookup
    (global-name "com.apple.cfprefsd.agent")
    (global-name "com.apple.cfprefsd.daemon")
    (global-name "com.apple.mDNSResponder")
    (global-name "com.apple.SystemConfiguration.configd")
    (global-name "com.apple.trustd")
    (global-name "com.apple.trustd.agent"))
(deny file-read-data
    (require-all
        (require-any (subpath "/Users") (subpath "/private/tmp")
                     (subpath "/private/var/folders") (subpath "/private/var/root")
                     (subpath "/Volumes") (subpath "/Network")
                     (subpath "/System/Volumes/Data/Users"))
        (require-not (subpath %[1]s))))
(deny file-read-data
    (literal %[4]s)
    (literal %[5]s))
(deny file-write* (require-not (require-any (subpath %[1]s) (literal "/dev/null"))))
(deny file-write* (literal %[3]s))
`, literal(root), literal(filepath.Join(root, "codex-bin")), literal(authLink),
		literal(filepath.Join(root, "codex", "AGENTS.md")), literal(filepath.Join(root, "codex", "AGENTS.override.md")))
}

func guardedLunaRequest(root, prompt string) runner.StdinRequest {
	work := filepath.Join(root, "work")
	args := []string{
		"-f", filepath.Join(root, "sandbox.sb"), filepath.Join(root, "codex-bin"),
		"exec", "-m", "gpt-6-luna", "-C", work, "--skip-git-repo-check",
		"--ephemeral", "--ignore-user-config", "--ignore-rules", "--sandbox", "read-only",
		"--output-schema", filepath.Join(root, "summary.json"), "-",
	}
	for _, setting := range []string{
		fmt.Sprintf(`model_instructions_file=%q`, filepath.Join(root, "instructions.txt")),
		fmt.Sprintf(`model_catalog_json=%q`, filepath.Join(root, "models.json")),
		`cli_auth_credentials_store="file"`, `approval_policy="never"`,
		"project_doc_max_bytes=0", "skills.include_instructions=false",
		"tools.experimental_request_user_input.enabled=false", "tools.update_plan.enabled=false",
		"features.view_image=false", "features.image_generation=false", "features.goals=false",
		"features.current_time_reminder=false", "features.token_budget=false", "features.send_message_to_user_async=false",
		"include_permissions_instructions=false", "include_apps_instructions=false", "include_collaboration_mode_instructions=false",
		"include_environment_context=false", "include_environment_context_time=false", "features.shell_tool=false",
		`model_reasoning_effort="low"`, `model_verbosity="low"`,
		"features.code_mode=false", "features.code_mode_host=false", "features.code_mode_host_grpc=false", "features.code_mode_only=false",
		"features.multi_agent_v2=false", "agents.enabled=false", "features.deferred_tool_world_state=false",
		"features.sleep_tool=false", "features.incremental_tools=false", "features.incremental_tools_legacy=false",
		"features.incremental_tools_legacy_gcp=false", "features.unified_exec=false", "features.hooks=false",
		"features.apps=false", "features.plugins=false", "features.multi_agent=false", "features.web_search_cached=false",
		`web_search="disabled"`, "analytics.enabled=false",
	} {
		args = append(args, "-c", setting)
	}
	return runner.StdinRequest{
		Binary: "/usr/bin/sandbox-exec", Args: args, Dir: work, Input: []byte(prompt),
		Env: []string{
			"HOME=" + filepath.Join(root, "home"), "CODEX_HOME=" + filepath.Join(root, "codex"),
			"CODEX_SQLITE_HOME=" + filepath.Join(root, "sqlite"), "TMPDIR=" + filepath.Join(root, "tmp"),
			"PATH=/usr/bin:/bin", "KAE_LUNA_WIRE_PROMPT=" + prompt, "CODEX_CA_CERTIFICATE=/etc/ssl/cert.pem",
		},
	}
}
