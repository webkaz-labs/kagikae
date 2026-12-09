package claude

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// StoreQuotaWorkerCommand is the internal kae subcommand that owns one
// managed-store SDK read. It is started detached from the caller, inherits
// the caller's account leases and outlives a caller that stops waiting.
const StoreQuotaWorkerCommand = "__claude-store-quota"

// Test seams: the worker argv and environment additions, and the detached runner.
var (
	storeQuotaWorkerArgs     = []string{StoreQuotaWorkerCommand}
	storeQuotaWorkerExtraEnv []string
	runStoreQuotaWorker      = runner.RunDetachedLeasedTask
)

const storeQuotaRequestLimit = 1 << 16

// storeQuotaRequest names what the worker runs. It carries no directory to
// remove and no environment: the worker makes its own work directory and
// builds the client's environment from these fields.
type storeQuotaRequest struct {
	Binary, Store, Home string
	// Session holds the login-session variables of appendClaudeSessionEnv.
	Session []string
	// LockDir and Account name the two leases the worker must inherit.
	LockDir, Account string
}

// Lease name prefixes in the canonical Claude data directory. The account
// name follows the prefix, so the two kinds never share a file name and no
// account name is reserved.
const (
	NativeLeasePrefix     = "claude-native-"
	StoreQuotaLeasePrefix = "claude-store-quota-"
)

// StoreQuotaLeases are the caller's held leases for one account: the shared
// managed-login lease and the exclusive store-read lease, both in Dir.
type StoreQuotaLeases struct {
	Dir, Account   string
	Native, Reader *lock.Lock
}

func (l StoreQuotaLeases) valid() bool {
	return validStoreLeaseNames(l.Dir, l.Account) && l.Native != nil && l.Reader != nil &&
		l.Native.GuardFile() != nil && l.Reader.GuardFile() != nil
}

func (l StoreQuotaLeases) held() []*lock.Lock { return []*lock.Lock{l.Native, l.Reader} }

func validStoreLeaseNames(dir, account string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir && config.ValidFileName(account)
}

// storeLeaseNames are the inherited descriptors' lock names, in ExtraFiles order.
func storeLeaseNames(account string) [2]string {
	return [2]string{NativeLeasePrefix + account, StoreQuotaLeasePrefix + account}
}

var storeQuotaSessionKeys = []string{"USER", "LOGNAME", "SECURITYSESSIONID", "__CF_USER_TEXT_ENCODING"}

// storeQuotaChildEnv is the client's whole environment for a store read.
func storeQuotaChildEnv(home, work, store string, session []string) []string {
	return append([]string{
		"HOME=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"TMPDIR=" + work, "CLAUDE_CODE_TMPDIR=" + work, "LANG=en_US.UTF-8",
		"CLAUDE_CONFIG_DIR=" + filepath.Join(work, "config"), EnvSecureStorageDir + "=" + store,
		"DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1",
	}, session...)
}

// storeLoginItemPresent is the unattended reader's exact-route presence
// check. It reads no password. Test seam.
var storeLoginItemPresent = keychain.HasLoginItemSilently

// storeQuotaLoginKeychain is the effective login user's exact login Keychain
// for the user's HOME.
func storeQuotaLoginKeychain(home string) string {
	return filepath.Join(home, "Library", "Keychains", "login.keychain-db")
}

// prepareStoreQuotaHome makes the client's HOME below work. With a login
// path, its only entry is Library/Keychains/login.keychain-db linking to it:
// the system security tool resolves that Keychain as the login and default
// store, and nothing else in the user's home is reachable through HOME.
func prepareStoreQuotaHome(work, login string) (string, error) {
	home := filepath.Join(work, "home")
	if err := os.Mkdir(home, 0o700); err != nil || login == "" {
		return home, err
	}
	keychains := filepath.Join(home, "Library", "Keychains")
	if err := os.MkdirAll(keychains, 0o700); err != nil {
		return home, err
	}
	return home, os.Symlink(login, filepath.Join(keychains, filepath.Base(login)))
}

// storeQuotaHomeIntact reports whether the client's HOME still links to the
// verified login path.
func storeQuotaHomeIntact(home, login string) bool {
	target, err := os.Readlink(filepath.Join(home, "Library", "Keychains", filepath.Base(login)))
	return err == nil && target == login
}

// storeQuotaLoginHome reports whether home is the effective login user's
// home, whose login Keychain the unattended reader's route checks name.
// Test seam.
var storeQuotaLoginHome = func(home string, session []string) bool {
	uid := os.Getuid()
	if uid <= 0 || os.Geteuid() != uid {
		return false
	}
	login, err := user.LookupId(strconv.Itoa(uid))
	return err == nil && loginHomeMatches(login, strconv.Itoa(uid), home, session)
}

// loginHomeMatches applies the managed renewal's login-user rule: the user's
// own record, a clean absolute home that is not the root and session names
// that agree with it.
func loginHomeMatches(login *user.User, uid, home string, session []string) bool {
	if login == nil || login.Uid != uid || login.Username == "" || login.HomeDir != home ||
		!filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" {
		return false
	}
	for _, name := range []string{"USER", "LOGNAME"} {
		if value := sessionValue(session, name); value != "" && value != login.Username {
			return false
		}
	}
	return true
}

func sessionValue(session []string, key string) string {
	for _, entry := range session {
		if name, value, _ := strings.Cut(entry, "="); name == key {
			return value
		}
	}
	return ""
}

// storeLoginRouteVerified checks that home is the login user's and that its
// exact login Keychain holds the store's item, with the unattended reader;
// it never relaxes that reader's alias refusal.
func storeLoginRouteVerified(home, store string, session []string) bool {
	if !storeQuotaLoginHome(home, session) {
		return false
	}
	account := keychainAccount(adapter.Env{Getenv: func(key string) string { return sessionValue(session, key) }})
	found, err := storeLoginItemPresent(storeQuotaLoginKeychain(home), NativeConfigKeychainNamespace(store), account)
	return err == nil && found
}

func validStoreQuotaSession(session []string) bool {
	seen := map[string]bool{}
	for _, entry := range session {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || seen[key] || !slices.Contains(storeQuotaSessionKeys, key) {
			return false
		}
		seen[key] = true
	}
	return true
}

type storeQuotaReceipt struct {
	Windows        []usagelimit.Window `json:",omitempty"`
	IdentityDigest string              `json:",omitempty"`
	Started        bool                `json:",omitzero"`
	// Rejected names why the worker discarded the reading; empty on success.
	// Only storeQuotaRejectedCredentialFallback has a meaning for the caller.
	Rejected string `json:",omitempty"`
}

const storeQuotaRejectedCredentialFallback = "private_credential_path_found"

// Claude Code 2.1.339 serializes OAuth renewal with these entries inside the
// credential store directory. They are observations of that release, not a
// public contract.
const (
	storeRefreshLock      = ".oauth_refresh.lock"
	storeRefreshLockOwner = storeRefreshLock + ".owner"
)

// Timing seams. storeRefreshSettle is how long the worker looks for a
// renewal lock after the quota reply before it closes the client's input. An
// empty observation is not proof that no renewal will start; the reading is
// only accepted with the caller's revision checks.
var (
	storeRefreshSettle   = time.Second
	storeRefreshPoll     = 50 * time.Millisecond
	storeQuotaReplyLimit = time.Minute
	// storeQuotaExitLimit bounds the wait for the exchange to end after the
	// input closed and no renewal of this client was seen.
	storeQuotaExitLimit = 10 * time.Second
	// storeQuotaStragglerLimit bounds how long the worker keeps the leases for
	// a process group the runner could not stop.
	storeQuotaStragglerLimit = 10 * time.Minute
	storeQuotaOutputGroup    = runner.OwnedOutputProcessGroup
)

// storeRefreshPending reports a renewal lock, or the owner record the client
// left behind when its input closed during a renewal. An unreadable entry
// counts as pending.
func storeRefreshPending(store string) bool {
	for _, name := range []string{storeRefreshLock, storeRefreshLockOwner} {
		if _, err := os.Lstat(filepath.Join(store, name)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// storeLockSnapshot identifies the lock entries present before the client
// started, so a leftover from an earlier process is not mistaken for this
// client's renewal.
type storeLockSnapshot map[string]os.FileInfo

func snapshotStoreLock(store string) storeLockSnapshot {
	snapshot := storeLockSnapshot{}
	for _, name := range []string{storeRefreshLock, storeRefreshLockOwner} {
		if info, err := os.Lstat(filepath.Join(store, name)); err == nil {
			snapshot[name] = info
		}
	}
	return snapshot
}

// unchanged reports that every present lock entry is the one seen before the
// client started, and that at least one is present.
func (s storeLockSnapshot) unchanged(store string) bool {
	present := false
	for _, name := range []string{storeRefreshLock, storeRefreshLockOwner} {
		info, err := os.Lstat(filepath.Join(store, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		before, ok := s[name]
		if err != nil || !ok || !os.SameFile(before, info) || !before.ModTime().Equal(info.ModTime()) {
			return false
		}
		present = true
	}
	return present
}

// storeRenewalWait supervises one client from its start until its exchange
// ends. Before the quota reply it stops a client that has shown no renewal of
// its own for storeQuotaReplyLimit; a renewal in progress resets that period,
// so a client that stalls after its renewal ends is still stopped. After the
// reply it decides when the input may close. After the input closes, or once
// the client exited, it stops the process group when the exchange has not
// ended storeQuotaExitLimit after the later of the close and the last renewal
// it saw, so a client that ignores EOF or a descendant that keeps the output
// open cannot hold the leases. It never stops the client or closes its input
// while the client or its group holds the store's renewal lock, or while a
// running member could own an unattributed lock that appeared during the read. A
// lock of another live client or a leftover from before the read ends the
// wait for the close. So does a lock of the client's own or unattributed one
// once the client's positive group has no running member: the runner made
// that group for the client alone and does not reuse its ID before the loop
// returns, so no renewal of it can still be running. One loop makes these
// decisions.
type storeRenewalWait struct {
	store  string
	self   runner.ClaudeRefreshSelf
	group  int
	before storeLockSnapshot
	owner  func(string, runner.ClaudeRefreshSelf) (runner.ClaudeRefreshLockOwner, string)
	// running reports whether a member of the group may still be running.
	running func(group int) bool
	exited  func() bool
	tick    func() <-chan time.Time
	now     func() time.Time
}

// supervise calls closable when the input may close and stop when the client
// must end. When the exchange ends, it waits for any observed renewal owned
// by the client group before letting the runner clean up that group.
func (w storeRenewalWait) supervise(replied, ended <-chan struct{}, closable, stop func()) {
	quiet, seen := w.now(), false
	var answered, closed time.Time
	for {
		exchangeEnded := false
		select {
		case <-ended:
			exchangeEnded = true
		default:
		}
		if answered.IsZero() {
			select {
			case <-replied:
				answered = w.now()
			default:
			}
		}
		owner, _ := w.owner(w.store, w.self)
		mine, other := owner == runner.ClaudeRefreshLockSelf, owner == runner.ClaudeRefreshLockOther
		pending := storeRefreshPending(w.store)
		leftover := pending && w.before.unchanged(w.store)
		ours := mine || pending && !leftover && !other
		running := ours && w.running(w.group)
		// Only a known group confirmed to have no live member counts as idle.
		// A failed enumeration still reports it running.
		idle := ours && w.group > 1 && !running
		exited := idle || w.exited()
		now := w.now()
		switch {
		// While the group may still be writing, give a new lock time to
		// acquire an owner record or to settle after reparenting.
		case ours && !idle && (mine || !exited || running):
			seen, quiet = true, now
		case exchangeEnded && exited:
			return
		case !closed.IsZero():
			if now.Sub(laterTime(closed, quiet)) >= storeQuotaExitLimit {
				stop()
				return
			}
		case exited, !answered.IsZero() && (seen || other || now.Sub(answered) >= storeRefreshSettle):
			closed = now
			closable()
		case now.Sub(quiet) >= storeQuotaReplyLimit:
			stop()
			return
		}
		<-w.tick()
	}
}

func laterTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// storeQuotaWorkerLeases verifies the inherited descriptors: one per lease,
// starting at 3, each the private lock file of that name in dir. The worker
// asserts the required lock mode on each inherited descriptor itself.
// It marks them close-on-exec so the client cannot inherit them; the worker
// keeps its copies until it exits.
func storeQuotaWorkerLeases(dir, account string) bool {
	for i, name := range storeLeaseNames(account) {
		fd := 3 + i
		var held, named unix.Stat_t
		if unix.Fstat(fd, &held) != nil || unix.Lstat(lock.Path(dir, name), &named) != nil ||
			held.Dev != named.Dev || held.Ino != named.Ino {
			return false
		}
		mode, busy := unix.LOCK_SH, lock.ExistingBusy
		if i == 1 {
			mode, busy = unix.LOCK_EX, lock.ExistingWriter
		}
		if !busy(dir, name) || unix.Flock(fd, mode|unix.LOCK_NB) != nil {
			return false
		}
		syscall.CloseOnExec(fd)
	}
	return true
}

// ServeStoreQuotaWorker runs one managed-store read in the detached worker.
// The entry point ignores SIGPIPE, SIGHUP and SIGINT first and checks that the
// request arrives on a pipe, so a caller that exits or a closed terminal does
// not end the worker. Nothing is started or removed unless the request is
// valid and the expected leases were inherited.
func ServeStoreQuotaWorker(in, out *os.File) int {
	for _, pipe := range []*os.File{in, out} {
		info, err := pipe.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return 2
		}
	}
	return serveStoreQuotaWorker(in, out, storeQuotaWorkerLeases)
}

func serveStoreQuotaWorker(in io.Reader, out io.Writer, inherited func(dir, account string) bool) int {
	raw, err := io.ReadAll(io.LimitReader(in, storeQuotaRequestLimit+1))
	var request storeQuotaRequest
	if err != nil || len(raw) > storeQuotaRequestLimit || json.Unmarshal(raw, &request, json.RejectUnknownMembers(true)) != nil ||
		!filepath.IsAbs(request.Binary) || !filepath.IsAbs(request.Store) || filepath.Clean(request.Store) != request.Store ||
		!filepath.IsAbs(request.Home) || !validStoreQuotaSession(request.Session) ||
		!validStoreLeaseNames(request.LockDir, request.Account) || !inherited(request.LockDir, request.Account) {
		return 2
	}
	info, err := os.Stat(request.Binary)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return 2
	}
	work, err := os.MkdirTemp("", "kae-claude-store-quota-")
	if err != nil {
		return 1
	}
	receipt, straggler := serveStoreQuota(request, work)
	if straggler == 0 {
		_ = os.RemoveAll(work)
	} else {
		// The group did not stop: keep the work directory it may still use, and
		// the leases while the group remains.
		awaitStoreQuotaStraggler(straggler)
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return 1
	}
	_, _ = io.Copy(out, bytes.NewReader(encoded))
	return 0
}

// awaitStoreQuotaStraggler waits while the client's process group still has
// members, up to storeQuotaStragglerLimit. The runner reports only that the
// group did not stop, so a member cannot be identified more closely than its
// group.
func awaitStoreQuotaStraggler(group int) {
	deadline := time.Now().Add(storeQuotaStragglerLimit)
	for group > 1 && time.Now().Before(deadline) && !errors.Is(unix.Kill(-group, 0), unix.ESRCH) {
		time.Sleep(storeRefreshPoll)
	}
}

// serveStoreQuota runs the client. It reports the client's process group when
// the runner could not confirm that the group stopped, and zero otherwise.
func serveStoreQuota(request storeQuotaRequest, work string) (storeQuotaReceipt, int) {
	root, err := os.OpenRoot(work)
	if err != nil {
		return storeQuotaReceipt{Rejected: "the work directory could not be opened"}, 0
	}
	defer root.Close()
	config := filepath.Join(work, "config")
	if root.Mkdir("config", 0o700) != nil {
		return storeQuotaReceipt{Rejected: "the work directory could not be prepared"}, 0
	}
	login := storeQuotaLoginKeychain(request.Home)
	if !storeLoginRouteVerified(request.Home, request.Store, request.Session) {
		return storeQuotaReceipt{Rejected: "the selected login Keychain item could not be verified"}, 0
	}
	home, err := prepareStoreQuotaHome(work, login)
	if err != nil {
		return storeQuotaReceipt{Rejected: "the work directory could not be prepared"}, 0
	}
	q := officialQuotaChild{
		binary: request.Binary, work: work, runStdio: runner.RunOwnedStdioGroup,
		env: storeQuotaChildEnv(home, work, request.Store, request.Session),
	}
	run, stop := context.WithCancel(context.Background())
	defer stop()
	before := snapshotStoreLock(request.Store)
	group := 0
	windows, started, err := q.sdkQuotaWithCompletion(run, func(out io.Reader) (func(), func()) {
		group = storeQuotaOutputGroup(out)
		self, captured := runner.CaptureClaudeRefreshSelf(group)
		if !captured {
			self = runner.ClaudeRefreshSelf{}
		}
		replied, closable := make(chan struct{}), make(chan struct{})
		ended, supervised := make(chan struct{}), make(chan struct{})
		var closeOnce sync.Once
		allowClose := func() { closeOnce.Do(func() { close(closable) }) }
		go func() {
			// A loop stopped before it allowed the close releases the wait too.
			defer close(supervised)
			defer allowClose()
			storeRenewalWait{
				store: request.Store, self: self, group: group, before: before,
				owner:   runner.ClassifyClaudeRefreshLock,
				running: runner.ClaudeRefreshGroupMayBeRunning,
				// A zombie that closed its output is not running; only a
				// captured client can be observed this way.
				exited: func() bool { return group == 0 || captured && self.Exited() },
				tick:   func() <-chan time.Time { return time.After(storeRefreshPoll) },
				now:    time.Now,
			}.supervise(replied, ended, allowClose, stop)
		}()
		await := func() {
			close(replied)
			<-closable
		}
		after := func() {
			close(ended)
			<-supervised
		}
		return await, after
	})
	receipt := storeQuotaReceipt{Started: started}
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		// The group may still write into these directories: they are not checked.
		receipt.Rejected = "the client's process group did not stop"
		return receipt, group
	}
	// Check only for entries rooted in the worker's private directory.
	fallback, unchecked := false, false
	for _, path := range []string{"config/.credentials.json", ".claude/.credentials.json", "home/.claude/.credentials.json"} {
		_, statErr := root.Lstat(path)
		fallback = fallback || statErr == nil
		unchecked = unchecked || statErr != nil && !errors.Is(statErr, fs.ErrNotExist)
	}
	switch {
	case fallback:
		receipt.Rejected = storeQuotaRejectedCredentialFallback
	case unchecked:
		receipt.Rejected = "a private directory could not be checked for a plaintext credential"
	case err != nil:
		receipt.Rejected = "the SDK exchange failed"
	case storeRefreshPending(request.Store):
		// A renewal still pending, or the owner record of one the client
		// stopped, means the store may not hold the login this reading used.
		receipt.Rejected = "a renewal lock remained after the client exited"
	default:
		identity, err := readClaudeBrowserIdentity(config)
		if err != nil || identity.WorkspaceDigest == "" {
			receipt.Rejected = "no profile was fetched with the store's login"
			break
		}
		if !storeQuotaHomeIntact(home, login) || !storeLoginRouteVerified(request.Home, request.Store, request.Session) {
			receipt.Rejected = "the login Keychain route changed during the read"
			break
		}
		receipt.Windows, receipt.IdentityDigest = windows, identity.WorkspaceDigest
	}
	return receipt, 0
}
