// Package claude implements the Claude Code adapter. Auth mode switches the
// /claudeAiOauth credential (credentials file or macOS Keychain payload) plus
// /oauthAccount, the identity cache inside the mixed-state ~/.claude.json.
//
// The cache is switched because Claude Code's self-heal of it is TTL-gated, not
// unconditional: on startup it refetches the profile and rewrites emailAddress
// only when the cached object is incomplete or its profileFetchedAt is more than
// 24h old, and a token refresh renews profileFetchedAt without rewriting
// emailAddress or accountUuid. A credential in daily use therefore refreshes
// well inside the TTL, and a switched token would leave the previous account's
// identity displayed indefinitely.
//
// Two consequences kae depends on. The switched identity's lifetime is the
// snapshot's: kae applies the profileFetchedAt that was live at capture time, so
// a snapshot older than 24h makes claude refetch on its next start (it then
// writes the right email for the applied token by itself). And because that
// refetch rewrites profileFetchedAt and the plan fields, a live-vs-applied
// identity comparison must be keyed to IdentityKeys instead of comparing bytes.
// See docs/ADAPTERS.md.
package claude

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// KeychainService is the base of Claude Code's macOS Keychain item service
// name — and the whole name only while the credential base dir is empty, i.e.
// neither CLAUDE_SECURESTORAGE_CONFIG_DIR nor CLAUDE_CONFIG_DIR is set. Anything
// that needs the name for a specific environment must go through keychainService,
// never this constant.
const KeychainService = "Claude Code-credentials"

// EnvSecureStorageDir replaces CLAUDE_CONFIG_DIR as the input to *both* the
// keychain service name and the plaintext credential's directory whenever it is
// present in the environment, while sessions, settings and the identity file keep
// following CLAUDE_CONFIG_DIR. That separation is the mechanism kae's
// per-account credential store is built on: one credential shared by every
// directory bound to an account, with everything else still private per
// directory (docs/ADAPTERS.md § Per-account credential store).
//
// Set to the *empty string* it does something else entirely — it drops the
// per-config-dir suffix, collapsing every config dir onto one shared item — which
// would make `kae use <other>` silently change what a bound directory runs while
// its fragment still claims the bound account. driver() refuses that value and
// only that value; kae never writes it.
const EnvSecureStorageDir = "CLAUDE_SECURESTORAGE_CONFIG_DIR"

// EnvCustomOAuthURL points claude at a non-production OAuth endpoint, and a
// non-empty value renames *both* stores: the build's OAuth suffix becomes
// "-custom-oauth", and that suffix sits inside the keychain service name
// ("Claude Code" + suffix + "-credentials" + the per-config-dir suffix) *and*
// inside the identity file name (".claude-custom-oauth.json", in the same config
// dir claudeJSONPath resolves). The bundle shows that the suffix
// comes from one function whose only environment-visible input is this variable,
// and claude enumerates all four suffixes ("", "-staging-oauth", "-local-oauth",
// "-custom-oauth") when it looks for its own identity files. docs/VALIDATION.md
// § "Upstream Behaviour Assumptions" carries the source lines and the procedure
// that reads them.
//
// The empty string is *not* the dangerous case here, unlike EnvSecureStorageDir:
// claude tests this value for truthiness, so an empty value changes nothing and
// refusing on it would be a false refusal.
//
// kae refuses rather than models the suffix because the other three values come
// from the build channel, which a released binary hard-codes to "prod" and which
// is not readable from the environment at all (docs/ROADMAP.md). Modelling the
// name would cover exactly one of the suffix's sources and stay silently wrong
// for the rest — and a credential captured against one OAuth endpoint is not the
// same account universe as another, which kae's snapshots do not record.
const EnvCustomOAuthURL = "CLAUDE_CODE_CUSTOM_OAUTH_URL"

// These variables let Claude exchange an explicit refresh grant during auth login.
const (
	EnvOAuthRefreshToken = "CLAUDE_CODE_OAUTH_REFRESH_TOKEN"
	EnvOAuthScopes       = "CLAUDE_CODE_OAUTH_SCOPES"
)

// fallbackKeychainAccount is the literal Claude Code uses when $USER is not a
// usable account attribute.
const fallbackKeychainAccount = "claude-code-user"

// A **relative** CLAUDE_CONFIG_DIR resolves against whichever process reads it,
// and kae is invoked from anywhere in the project while claude runs from the
// user's shell. claude uses the value verbatim — the resolver is
// `(process.env.CLAUDE_CONFIG_DIR ?? join(homedir(), ".claude")).normalize("NFC")`,
// Unicode normalization and nothing else — so the two read different directories
// whenever their working directories differ. There is no default to fall back to
// while the variable is set, so kae keeps the value and warns.
//
// Half of it is safe, and saying so is what keeps the warning honest: the
// keychain service hashes that same raw string, so both processes resolve the
// **same item**. What diverges is every file artifact — the identity cache, and
// the credential itself under the file driver.
const relativeConfigDirWarning = "CLAUDE_CONFIG_DIR is relative: claude resolves it against its own" +
	" working directory, so kae writes the identity cache (and, under the file driver, the" +
	" credential) where claude does not read it — set an absolute path. The keychain item is" +
	" unaffected: its service name hashes the variable's raw value, not a resolved path."

// The same hazard for the variable that displaces it for the credential alone
// (credentialBaseDir). Only the file half diverges here, and it is the whole file
// half: with this variable set, the credential no longer follows CLAUDE_CONFIG_DIR
// at all, so the warning above is not saying this one.
const relativeSecureStorageDirWarning = EnvSecureStorageDir + " is relative: claude resolves it against" +
	" its own working directory, so under the file driver kae writes the credential where claude" +
	" does not read it — set an absolute path. The keychain item is unaffected: its service name" +
	" hashes the variable's raw value, not a resolved path."

// relativeConfigDirWarnings is the Detect/Doctor payload for a relative
// CLAUDE_CONFIG_DIR or a relative CLAUDE_SECURESTORAGE_CONFIG_DIR: one warning
// per variable that is set and relative. Both surfaces read it so neither can
// drift.
func relativeConfigDirWarnings(env adapter.Env) []l10n.Msg {
	warnings := adapter.RelativeEnvWarning(env, "CLAUDE_CONFIG_DIR", l10n.Msgf(relativeConfigDirWarning))
	return append(warnings,
		adapter.RelativeEnvWarning(env, EnvSecureStorageDir, l10n.Msgf(relativeSecureStorageDirWarning))...)
}

// missingUserWarning is about a claude kae does not start: it names its item
// without the USER kae supplied to itself (adapter.Env.UserSupplied).
const missingUserWarning = "USER is not set or empty, so a Claude started here without kae does not read the" +
	" Keychain item kae uses, that of your macOS user name; run export USER=\"$(id -un)\" before you start it." +
	" A Claude that kae starts gets USER from kae."

// missingUserWarnings is the Detect/Doctor payload for a kae started without
// USER, where the credential is a keychain item. A user name claude refuses as an
// account is left out: kae's item is not that name's then, and setting USER to it
// changes nothing the message says.
func missingUserWarnings(env adapter.Env) []l10n.Msg {
	if drv, err := driver(env); err != nil || drv != constants.DriverClaudeKeychainPatch ||
		!env.UserSupplied || keychainAccount(env) == fallbackKeychainAccount {
		return nil
	}
	return []l10n.Msg{l10n.Msgf(missingUserWarning)}
}

// keychainAccountPattern is the validation Claude Code applies to the account
// attribute before using it.
var keychainAccountPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// keychainService returns the Keychain service name Claude Code resolves for
// this environment. The name is a rule, not a constant, and kae's own isolation
// modes are what trigger the interesting branch:
//
//	credential base dir empty  ->  "Claude Code-credentials"
//	credential base dir set    ->  "Claude Code-credentials-<sha8>"
//
// The base dir is CLAUDE_SECURESTORAGE_CONFIG_DIR when set, else
// CLAUDE_CONFIG_DIR (credentialBaseDir) — the same displacement claude applies,
// and the reason a bound directory can hold one account's shared credential
// while its sessions stay private.
//
// where <sha8> is the first 8 hex characters of sha256 over the env string,
// NFC-normalized. There is no path resolution or cleaning in that hash, so a
// trailing slash is a different item — callers must hash exactly the string they
// put in the environment, which is why kae hashes the directory it writes into
// the mise fragment rather than a re-derived path.
//
// The NFC step is not cosmetic on macOS: a decomposed path (a home or
// XDG_DATA_HOME carrying non-ASCII characters, which the filesystem may hand
// back in NFD) would hash differently here than in claude, and kae would write an
// item claude never reads — the very failure this function exists to prevent.
// Normalization applies to the hash input only; the path itself stays byte-exact
// so it still resolves on disk, which is what claude does too.
//
// Modelling this as a constant is what made a bound directory silently drift out
// of kae's control: kae wrote `<pinDir>/.credentials.json`, claude read the
// per-directory keychain item instead (reads are keychain-first and its first
// token refresh creates that item and deletes the file), and every offline guard
// stayed green while the session ran the previous account. docs/VALIDATION.md
// § "Upstream Behaviour Assumptions" carries the rule and a login-free procedure
// for re-verifying it.
//
// Deliberately not modelled: the build's OAuth suffix, which sits between
// "Claude Code" and "-credentials" and is empty only for the production build
// (docs/ROADMAP.md).
// dirScoped reports whether the returned name is namespaced at all — by the
// credential base dir, which is the credential variable when set and the config dir
// otherwise. It is what makes the item safe to write for one binding rather than for
// every process on the machine; it does not say *which* of the two named it.
func keychainService(env adapter.Env) (name string, dirScoped bool) {
	dir := credentialBaseDir(env)
	if dir == "" {
		return KeychainService, false
	}
	sum := sha256.Sum256([]byte(norm.NFC.String(dir)))
	return fmt.Sprintf("%s-%x", KeychainService, sum[:4]), true
}

// keychainAccount returns the account attribute of the keychain item kae uses:
// $USER, or the OS username when that is absent or empty, and the fallback
// literal when the result is not a valid attribute.
//
// For a non-empty $USER this is Claude Code's own rule. The OS username is kae's
// own choice (docs/ADAPTERS.md § Credential storage resolution).
//
// It has to match, not merely be plausible: claude's reads are account-scoped
// (`find-generic-password -a <account> -s <service>`), so an item kae creates
// under a different account attribute is invisible to claude even when the
// service name is right — the same silent wrong-credential outcome as a wrong
// service name.
func keychainAccount(env adapter.Env) string {
	name := env.Getenv("USER")
	if name == "" {
		name = env.Username
	}
	if !keychainAccountPattern.MatchString(name) {
		return fallbackKeychainAccount
	}
	return name
}

// envConflicts override subscription login inside Claude Code.
//
// The host-managed entries are a third credential source: the bundle shows that
// with CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST truthy, claude reads the JSON file
// CLAUDE_CODE_HOST_CREDS_FILE names and injects its token into the variable
// CLAUDE_CODE_HOST_AUTH_ENV_VAR names — default ANTHROPIC_AUTH_TOKEN, but the
// host may name any variable, which is why kae warns on the mechanism rather than
// on the destination a static list cannot know. ANTHROPIC_UNIX_SOCKET is the same
// predicate's third arm (requests go to a host socket instead). None of these
// moves kae's stores, so they warn like the token variables rather than making the
// tool unsupported the way EnvCustomOAuthURL does.
var envConflicts = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	"ANTHROPIC_UNIX_SOCKET", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
	"CLAUDE_CODE_HOST_CREDS_FILE", "CLAUDE_CODE_HOST_AUTH_ENV_VAR",
}

type Claude struct{}

func init() { adapter.Register(Claude{}) }

func (Claude) ID() string { return constants.ToolClaude }

func (Claude) Binary() string { return "claude" }

func (Claude) CredentialOverrideWarnings(env adapter.Env) []l10n.Msg {
	warnings := adapter.EnvConflictWarnings(env, envConflicts)
	return append(warnings, adapter.EnvConflictWarnings(env, []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	})...)
}

// VerifiedVersion is the Claude Code release kae's behaviour assumptions were
// last checked on (docs/VALIDATION.md "Upstream Behaviour Assumptions"). **It is
// not evidence that every row there was re-run on it** — some rows carry an older
// build, and each says which, so read the row rather than this string. Several
// assumptions hang on a version whose only offline signal is this string, so a
// newer minor is worth re-measuring, and the procedures that need no login at all
// are marked as such there.
func (Claude) VerifiedVersion() string { return "2.1.355" }

// VerifiedOn is when those assumptions were last checked (docs/VALIDATION.md).
func (Claude) VerifiedOn() string { return "2026-12-23" }

// configDir honors CLAUDE_CONFIG_DIR as the live base path when already set.
// Auth mode never sets it.
func configDir(env adapter.Env) string {
	if dir := env.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(env.Home, ".claude")
}

// claudeJSONPath is the mixed-state identity file. With CLAUDE_CONFIG_DIR
// set, Claude Code keeps it inside that directory.
func claudeJSONPath(env adapter.Env) string {
	if dir := env.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	return filepath.Join(env.Home, ".claude.json")
}

// credentialBaseDir is the **env string** claude resolves its credential
// against: CLAUDE_SECURESTORAGE_CONFIG_DIR when that is set to a non-empty
// value, otherwise CLAUDE_CONFIG_DIR. It feeds both stores — the keychain
// service name's hash input and the plaintext file's directory — and nothing
// else: sessions, settings and the identity file go through configDir.
//
// It returns the variable's value, not a resolved path, because the keychain
// suffix hashes that string and its emptiness is what makes the name unsuffixed
// (keychainService). A caller that needs a filesystem path applies claude's own
// default itself, exactly as configDir does.
//
// The explicitly-empty value never reaches here; driver() refuses it
// (EnvSecureStorageDir).
func credentialBaseDir(env adapter.Env) string {
	if dir := env.Getenv(EnvSecureStorageDir); dir != "" {
		return dir
	}
	return env.Getenv("CLAUDE_CONFIG_DIR")
}

func credentialsPath(env adapter.Env) string {
	dir := credentialBaseDir(env)
	if dir == "" {
		// Neither variable set: claude's own default, which configDir already owns.
		dir = configDir(env)
	}
	return filepath.Join(dir, ".credentials.json")
}

// PlaintextFallback returns the plaintext credential file Claude Code reads and
// writes when it cannot use the Keychain, and whether an entry exists there. It
// answers on macOS under the Keychain driver only, where the file is never a kae
// artifact (docs/ADAPTERS.md § Credential storage resolution). It reads no
// content; an entry kae cannot stat counts as present.
func PlaintextFallback(env adapter.Env) (string, bool) {
	if !UsesKeychain(env) {
		return "", false
	}
	path := credentialsPath(env)
	_, err := os.Lstat(path)
	return path, !errors.Is(err, fs.ErrNotExist)
}

// UsesKeychain reports whether Claude's credential lives in the Keychain for env:
// macOS under the Keychain driver.
func UsesKeychain(env adapter.Env) bool {
	drv, err := driver(env)
	return err == nil && drv == constants.DriverClaudeKeychainPatch
}

// ReadPlaintextAttribution reads the account a plaintext credential file names,
// as ParseOAuthCredentialAttribution does, from a bounded regular file without
// following a symlink. Nothing else leaves this function.
func ReadPlaintextAttribution(path string) (OAuthCredentialAttribution, bool) {
	data, _, ok := readBoundedRegularFile(path, BrowserLoginIdentityLimit)
	defer clear(data)
	if !ok {
		return OAuthCredentialAttribution{}, false
	}
	return ParseOAuthCredentialAttribution(data)
}

// fileState is what opening a file for a bounded read found.
type fileState int

const (
	fileRead fileState = iota
	// fileAbsent: nothing exists at the path.
	fileAbsent
	// fileUnreadable: anything else that is not a readable regular file within
	// the bound, including a symlink at the path.
	fileUnreadable
)

// openRegularFile opens path without following a symlink at path and requires
// a regular file.
func openRegularFile(path string) (*os.File, os.FileInfo, fileState) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil, fileAbsent
		}
		return nil, nil, fileUnreadable
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fileUnreadable
	}
	return f, info, fileRead
}

// readBoundedRegularFile reads a regular file of at most limit bytes without
// following a symlink at path, with the FileInfo of the file it read.
func readBoundedRegularFile(path string, limit int64) ([]byte, os.FileInfo, bool) {
	data, info, state := readBoundedFile(path, limit)
	return data, info, state == fileRead
}

// readBoundedFile is readBoundedRegularFile for a caller that must tell a
// missing file from an unreadable one.
func readBoundedFile(path string, limit int64) ([]byte, os.FileInfo, fileState) {
	f, info, state := openRegularFile(path)
	if state != fileRead {
		return nil, nil, state
	}
	defer f.Close()
	if info.Size() > limit {
		return nil, nil, fileUnreadable
	}
	// The limited read is the bound for a file that grew after the stat: it
	// reads one byte past the limit to see it.
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, nil, fileUnreadable
	}
	return data, info, fileRead
}

// CanAttributeLocalLogin checks that the environment uses a known Claude login namespace.
func (c Claude) CanAttributeLocalLogin(env adapter.Env) bool {
	return unsupportedCredentialNamespace(env) == nil && len(c.CredentialOverrideWarnings(env)) == 0
}

func unsupportedCredentialNamespace(env adapter.Env) error {
	// CLAUDE_SECURESTORAGE_CONFIG_DIR moves *both* credential stores at once — the
	// keychain service name's hash input and the directory holding
	// .credentials.json — displacing CLAUDE_CONFIG_DIR for both while sessions and
	// the identity file stay behind. A non-empty value is now modelled rather than
	// refused (credentialBaseDir): it is how one account's credential is shared by
	// every directory bound to it, and honoring a user-set one is the same policy
	// this adapter already applies to a user-set CLAUDE_CONFIG_DIR.
	//
	// The **empty** value is the one that stays refused, and it is a different
	// mechanism, not a smaller one: it removes the per-config-dir suffix entirely,
	// so every config dir collapses onto the one global item. A bound directory
	// under it runs whatever `kae use` last made globally active while its fragment
	// and identity still name the bound account — kae breaking its own binding
	// invariant, silently. kae never writes this value; refusing it is what keeps a
	// hand-set one from being read as isolation. Checked before the driver override
	// because it invalidates the file location too, not just the keychain one.
	if env.IsSet(EnvSecureStorageDir) && env.Getenv(EnvSecureStorageDir) == "" {
		return l10n.Errorf(
			"%w: %s is set to an empty value, which collapses every config dir onto claude's one"+
				" global credential item (unset it to let kae manage claude)",
			adapter.ErrUnsupported, EnvSecureStorageDir,
		)
	}
	// CLAUDE_CODE_CUSTOM_OAUTH_URL renames both stores through the build's OAuth
	// suffix — see EnvCustomOAuthURL. Checked before the driver override because the
	// override only redirects the credential to a file, while the suffix also moves
	// the identity file the oauth_account artifact patches.
	if env.Getenv(EnvCustomOAuthURL) != "" {
		return l10n.Errorf(
			"%w: %s is set, which renames claude's keychain item and identity file"+
				" (unset it to let kae manage claude)",
			adapter.ErrUnsupported, EnvCustomOAuthURL,
		)
	}
	return nil
}

func driver(env adapter.Env) (string, error) {
	if err := unsupportedCredentialNamespace(env); err != nil {
		return "", err
	}

	// KAE_CLAUDE_DRIVER=file forces the file-patch driver even on darwin so
	// smoke/container checks close the round-trip on .credentials.json and
	// never touch the real login keychain. Read here, the override applies to
	// both the capture (kae add) and apply (kae use) paths. The value may come
	// straight from the env or, when unset, from [tools.claude] driver via the
	// app-layer Getenv shim (see internal/cmd/app.go claudeDriverGetenv). Reject
	// any other value rather than silently ignoring a typo. See docs/ADAPTERS.md.
	if v := env.Getenv(constants.EnvKaeClaudeDriver); v != "" {
		if v == constants.DriverValueFile {
			return constants.DriverClaudeFilePatch, nil
		}
		return "", l10n.Errorf("%w: %s=%q is invalid (only %q is supported)",
			adapter.ErrUnsupported, constants.EnvKaeClaudeDriver, v, constants.DriverValueFile)
	}
	switch env.GOOS {
	case "darwin":
		return constants.DriverClaudeKeychainPatch, nil
	case "linux":
		return constants.DriverClaudeFilePatch, nil
	default:
		return "", l10n.Errorf("%w: claude auth switching is not supported on %s", adapter.ErrUnsupported, env.GOOS)
	}
}

// oauthAccountSpec switches /oauthAccount, claude's identity cache, inside the
// mixed-state ~/.claude.json — by JSON pointer only, so projects, mcpServers,
// onboarding and every other key in that file are untouched. IdentityOnly: it
// records who is logged in without being part of what authenticates, so losing
// it is safe (claude refetches the profile from the live token) and its presence
// alone is not a login.
const OAuthIdentityArtifact = "oauth_account"

var oauthIdentityKeys = []string{"accountUuid", "emailAddress", "organizationUuid"}

func oauthAccountSpec(env adapter.Env) artifact.Spec {
	return artifact.Spec{
		Name:         OAuthIdentityArtifact,
		Kind:         constants.KindJSONPointer,
		Target:       claudeJSONPath(env),
		Pointer:      "/oauthAccount",
		IdentityOnly: true,
		// The keys /login rewrites unconditionally, and exactly the ones a token
		// refresh never touches — so they are what "is this still the account kae
		// applied?" may look at. The rest of the object (profileFetchedAt, plan and
		// billing fields) is refreshed by claude on its own schedule and comparing
		// it would flag a correct switch as drift.
		IdentityKeys: append([]string(nil), oauthIdentityKeys...),
	}
}

func OAuthIdentityDigest(data []byte) string {
	return oauthIdentityRecord(data).Digest
}

// OAuthAccountIdentity identifies the account named by a Claude profile.
type OAuthAccountIdentity struct {
	User, Email, Organization, Digest string
}

// InOrganization is the same account in organization, with the digest of that.
func (identity OAuthAccountIdentity) InOrganization(organization string) OAuthAccountIdentity {
	profile, _ := json.Marshal(map[string]string{
		"accountUuid": identity.User, "emailAddress": identity.Email, "organizationUuid": organization,
	})
	return oauthIdentityRecord(profile)
}

// MatchesDigest reports whether digest was captured from this account. A capture that
// recorded no organization matches the account in any organization: it cannot tell
// them apart. An address is part of the digest, so another one does not match.
func (identity OAuthAccountIdentity) MatchesDigest(digest string) bool {
	return digest != "" && (digest == identity.Digest || digest == identity.InOrganization("").Digest)
}

// ParseOAuthAccountIdentity requires a provider user and email. An organization,
// when present, is part of the identity digest as well.
func ParseOAuthAccountIdentity(data []byte) OAuthAccountIdentity {
	identity := oauthIdentityRecord(data)
	if identity.Email == "" || len(identity.Email) > 320 ||
		strings.ContainsFunc(identity.Email, invalidBrowserLoginRune) ||
		strings.ContainsFunc(identity.User, invalidBrowserLoginRune) ||
		strings.ContainsFunc(identity.Organization, invalidBrowserLoginRune) {
		return OAuthAccountIdentity{}
	}
	return identity
}

// OAuthAccountEmail reads the optional display identity of a captured profile.
// An email alone does not establish the credential's owner.
func OAuthAccountEmail(data []byte) string {
	var profile struct {
		Email string `json:"emailAddress"`
	}
	if json.Unmarshal(data, &profile) != nil {
		return ""
	}
	return profile.Email
}

func oauthIdentityRecord(data []byte) OAuthAccountIdentity {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return OAuthAccountIdentity{}
	}
	object := make(map[string]string, len(oauthIdentityKeys))
	for _, key := range oauthIdentityKeys {
		var value string
		if raw := fields[key]; raw != nil && json.Unmarshal(raw, &value) != nil {
			return OAuthAccountIdentity{}
		}
		object[key] = value
	}
	if object["accountUuid"] == "" {
		return OAuthAccountIdentity{}
	}
	normalized, _ := json.Marshal(object)
	return OAuthAccountIdentity{
		User: object["accountUuid"], Email: object["emailAddress"], Organization: object["organizationUuid"],
		Digest: fmt.Sprintf("%x", sha256.Sum256(normalized)),
	}
}

func LiveOAuthIdentityDigest(env adapter.Env) string {
	digest, _ := LiveOAuthIdentityRecord(env)
	return digest
}

// LiveOAuthIdentityRecord returns the local account-record digest and whether
// the record includes an organization.
func LiveOAuthIdentityRecord(env adapter.Env) (digest string, organizationKnown bool) {
	identity := oauthIdentityRecord(ReadOAuthIdentityArtifact(oauthAccountSpec(env)).Data)
	return identity.Digest, identity.Organization != "" && !strings.ContainsFunc(identity.Organization, invalidBrowserLoginRune)
}

// ReadOAuthIdentityArtifact reads the profile value from a bounded regular
// file without following a symlink at the profile path.
func ReadOAuthIdentityArtifact(spec artifact.Spec) artifact.Value {
	data, _, ok := readBoundedRegularFile(spec.Target, BrowserLoginIdentityLimit)
	if !ok {
		return artifact.Value{}
	}
	value, found, err := patch.GetPointer(data, spec.Pointer)
	if err != nil || !found {
		return artifact.Value{}
	}
	return artifact.Value{Data: value, Present: true}
}

// Artifacts returns the credential first, then the identity cache. Detect reads
// specs[0] as the credential (the per-directory materializer resolves it by name
// through credentialArtifactName instead), so the order is a contract of this
// adapter, pinned by TestClaudeArtifactsLinux/Darwin.
func (c Claude) Artifacts(_ context.Context, env adapter.Env) ([]artifact.Spec, error) {
	drv, err := driver(env)
	if err != nil {
		return nil, err
	}
	credential := artifact.Spec{
		Name:    "claude_ai_oauth",
		Kind:    constants.KindJSONPointer,
		Target:  credentialsPath(env),
		Pointer: "/claudeAiOauth",
	}
	if drv == constants.DriverClaudeKeychainPatch {
		service, dirScoped := keychainService(env)
		credential = artifact.Spec{
			Name:            "claude_ai_oauth",
			Kind:            constants.KindKeychain,
			Target:          service,
			Pointer:         "/claudeAiOauth",
			KeychainAccount: keychainAccount(env),
			// The account is a rule claude applies to every read
			// (`find-generic-password -a <account> -s <service>`), so kae must
			// scope to it rather than take the service's first item: an item left
			// under a former $USER is one claude cannot see, and reusing its
			// account would keep kae writing where claude never looks.
			KeychainMatchAccount: true,
			KeychainDirBindable:  dirScoped,
		}
	}
	return []artifact.Spec{credential, oauthAccountSpec(env)}, nil
}

func (c Claude) Detect(ctx context.Context, env adapter.Env) (adapter.Info, error) {
	info := adapter.Info{Tool: constants.ToolClaude, Warnings: []l10n.Msg{}}
	drv, err := driver(env)
	if err != nil {
		return info, err
	}
	info.Driver = drv
	if _, err := env.LookPath("claude"); err == nil {
		info.BinaryPresent = true
	}
	specs, err := c.Artifacts(ctx, env)
	if err != nil {
		return info, err
	}
	v, err := artifact.ReadLive(ctx, env.Keychain(), specs[0])
	if err != nil {
		return info, err
	}
	info.AuthPresent = v.Present
	info.Warnings = append(info.Warnings, adapter.EnvConflictWarnings(env, envConflicts)...)
	info.Warnings = append(info.Warnings, relativeConfigDirWarnings(env)...)
	info.Warnings = append(info.Warnings, missingUserWarnings(env)...)
	return info, nil
}

// Identity reads oauthAccount.emailAddress from ~/.claude.json — claude's
// identity cache — so `kae add claude` (no name) can default the account name
// to the logged-in email. It is the one place claude records who is logged in;
// auth mode switches it as the oauth_account artifact, so it tracks the applied
// account instead of the one that happened to log in last.
func (Claude) Identity(_ context.Context, env adapter.Env) (string, error) {
	path := claudeJSONPath(env)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", l10n.Errorf("read %s: %w", path, err)
	}
	var doc struct {
		OAuthAccount struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", l10n.Errorf("parse %s: %w", path, patch.RedactParseError(err))
	}
	if doc.OAuthAccount.EmailAddress == "" {
		return "", l10n.Errorf("no oauthAccount.emailAddress in %s", path)
	}
	return doc.OAuthAccount.EmailAddress, nil
}

// Freshness reads claudeAiOauth's expiresAt (Unix ms), refreshToken and
// refreshTokenExpiresAt. The keychain payload wraps the object under
// claudeAiOauth; the file-driver snapshot stores the inner object directly, so
// both nestings are handled. Callers walk every stored artifact and take the
// first datable one, so a payload without expiresAt (the oauth_account identity
// cache) must report Known=false rather than a zero expiry, which would read as
// long expired.
//
// refreshTokenExpiresAt is persisted next to expiresAt and is the **login's own
// deadline**, not a second rolling token: expiresAt moves forward on every refresh,
// this one is set when `/login` runs and stays put. Claude Code warns on exactly it
// ("Your login expires in N days · run /login to renew"). It matters because without
// it an expired access token plus any refresh string reads as "recoverable" long
// after the login is not. The lifetime, upstream's warning threshold and its version
// history, and how to measure either are in the claude row of docs/VALIDATION.md.
//
// The tombstone is the other half. When a refresh fails with invalid_grant,
// Claude Code overwrites the credential in place with blank tokens and
// expiresAt 0 — an explicit death certificate. `Revoked` catches it, but note **how**,
// because this comment claimed the wrong mechanism for two releases and the line it
// described is now load-bearing: the zero is *not* translated into `Revoked`, the blank
// tokens are what set it. A zero deadline reaches kae as "no expiry recorded" and nothing
// distinguishes it from a value kae could not parse, since EpochToTime maps both to the
// zero time. So a payload with a zero deadline and a token still in it does **not** read
// as revoked — and since the per-directory sweep now keeps everything it cannot judge
// (readLiveCredential), such an item is retained rather than swept. Recorded in
// docs/ROADMAP.md; closing it means teaching `freshness` to tell a JSON number from a
// non-number, which is the only real work in it.
func (Claude) Freshness(payload []byte) freshness.Info {
	obj, _ := decodeOAuthCredential(payload)
	if _, ok := obj["expiresAt"]; !ok {
		return freshness.Info{}
	}
	hasAccess := freshness.NonEmptyString(obj["accessToken"])
	hasRefresh := freshness.NonEmptyString(obj["refreshToken"])
	return freshness.Info{
		Known:            true,
		ExpiresAt:        freshness.EpochToTime(freshness.NumberFrom(obj["expiresAt"])),
		MissingAccess:    !hasAccess,
		HasRefresh:       hasRefresh,
		RefreshExpiresAt: freshness.EpochToTime(freshness.NumberFrom(obj["refreshTokenExpiresAt"])),
		// Both tokens blank in a payload that still carries expiresAt: nothing is
		// left to authenticate or refresh with, which is what the tombstone is.
		Revoked: !hasAccess && !hasRefresh,
	}
}

// OAuthCredentialAttribution is the provider user and organization the
// official sign-in stores beside a Claude.ai OAuth grant, with the grant's
// scopes sorted and unique.
type OAuthCredentialAttribution struct {
	User, Organization string
	Scopes             []string
}

// ParseOAuthCredentialAttribution reads accountUuid, organizationUuid and
// scopes from a stored credential, bare or wrapped in claudeAiOauth. It
// reports false unless both identifiers are present and the scopes include
// the inference grant: a sign-in that learned no account stores neither
// identifier (docs/ADAPTERS.md § Live auth locations).
func ParseOAuthCredentialAttribution(payload []byte) (OAuthCredentialAttribution, bool) {
	obj, valid := decodeOAuthCredential(payload)
	var attribution OAuthCredentialAttribution
	if !valid || json.Unmarshal(obj["accountUuid"], &attribution.User) != nil ||
		json.Unmarshal(obj["organizationUuid"], &attribution.Organization) != nil ||
		json.Unmarshal(obj["scopes"], &attribution.Scopes) != nil {
		return OAuthCredentialAttribution{}, false
	}
	for _, id := range []string{attribution.User, attribution.Organization} {
		if id == "" || len(id) > 256 || strings.ContainsFunc(id, invalidBrowserLoginRune) {
			return OAuthCredentialAttribution{}, false
		}
	}
	slices.Sort(attribution.Scopes)
	attribution.Scopes = slices.Compact(attribution.Scopes)
	if !slices.Contains(attribution.Scopes, "user:inference") {
		return OAuthCredentialAttribution{}, false
	}
	return attribution, true
}

// HasInferenceScope recognizes Claude.ai OAuth from its saved inference grant.
func HasInferenceScope(payload []byte) bool {
	obj, valid := decodeOAuthCredential(payload)
	var scopes []string
	return valid && json.Unmarshal(obj["scopes"], &scopes) == nil && slices.Contains(scopes, "user:inference")
}

func decodeOAuthCredential(payload []byte) (map[string]json.RawMessage, bool) {
	root, ok := freshness.DecodeObject(payload)
	if !ok {
		return nil, false
	}
	inner, exists := root["claudeAiOauth"]
	if !exists {
		return root, true
	}
	nested, ok := freshness.DecodeObject(inner)
	if !ok {
		return root, false
	}
	return nested, true
}

func (c Claude) Doctor(ctx context.Context, env adapter.Env) []adapter.Check {
	tool := constants.ToolClaude
	if _, err := driver(env); err != nil {
		// driver() fails either for an unsupported platform or for an invalid
		// KAE_CLAUDE_DRIVER value; its own message names the real cause, so
		// surface it verbatim rather than assuming a platform problem.
		return []adapter.Check{{
			Tool: tool, Code: constants.CheckUnsupported,
			Status: constants.StatusError, Message: l10n.Of(err),
		}}
	}
	checks := []adapter.Check{adapter.BinaryCheck(env, tool, "claude")}
	info, err := c.Detect(ctx, env)
	switch {
	case err != nil:
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckAuthPresent,
			Status: constants.StatusError, Message: l10n.Of(err),
		})
		if errors.Is(err, keychain.ErrInteractionNotAllowed) {
			// The read failed for a reason the process, not the item, decides; a
			// Claude started from here falls back to the plaintext file
			// (docs/ADAPTERS.md § Credential storage resolution).
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckKeychainInteraction, Status: constants.StatusWarn,
				Message: l10n.Msgf("the login Keychain refused access without user interaction (security exit 36):"+
					" this process is outside the macOS login session, for example under ssh or mosh,"+
					" so a Claude started from it cannot read the Keychain either and uses %s instead", adapter.DisplayPath(env.Home, credentialsPath(env))),
			})
		}
	case info.AuthPresent:
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckAuthPresent,
			Status: constants.StatusOK, Message: l10n.Msgf("live subscription credential found"),
		})
	default:
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckAuthPresent,
			Status: constants.StatusWarn, Message: l10n.Msgf("no live subscription credential (log in with claude first)"),
		})
	}
	checks = append(checks, adapter.Check{
		Tool: tool, Code: constants.CheckDriver,
		Status: constants.StatusOK, Message: l10n.Msgf("driver: %s", info.Driver),
	})
	checks = append(checks, adapter.EnvConflictChecks(env, tool, envConflicts)...)
	checks = append(checks, adapter.EnvConflictChecksFrom(tool, relativeConfigDirWarnings(env))...)
	checks = append(checks, adapter.EnvConflictChecksFrom(tool, missingUserWarnings(env))...)
	// The macOS driver is keychain-based, but a stray plaintext credential
	// file with loose permissions deserves the warning there too.
	if check, ok := adapter.FileModeCheck(env, tool, credentialsPath(env)); ok {
		checks = append(checks, check)
	}
	return checks
}
