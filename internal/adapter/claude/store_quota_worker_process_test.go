//go:build darwin

package claude

import (
	"bufio"
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// A fictional end-to-end managed-store read across real processes: the
// caller exits while the client renews; the detached worker keeps the
// leases, the client's pipes and the work directory, the client saves the
// renewed login, and the next read uses it.

const (
	storeWorkerProcessEnv = "KAE_TEST_STORE_WORKER"
	storeCallerProcessEnv = "KAE_TEST_STORE_CALLER"
	// storeWorkerExitLimitEnv shortens the worker's waits and sets its exit limit.
	storeWorkerExitLimitEnv = "KAE_TEST_STORE_WORKER_EXIT_LIMIT"
	// storeWorkerTeardownEnv names a fixture's teardown marker to the worker.
	storeWorkerTeardownEnv = "KAE_TEST_STORE_TEARDOWN"
	storeFixtureTeardown   = "teardown"
	fakeAccount            = `{"accountUuid":"user-main","emailAddress":"you@example.com","organizationUuid":"org-main"}`
)

type fakeStoreRoot string

func (r fakeStoreRoot) path(name string) string { return filepath.Join(string(r), name) }
func (r fakeStoreRoot) read(name string) string {
	raw, _ := os.ReadFile(r.path(name))
	return strings.TrimSpace(string(raw))
}
func (r fakeStoreRoot) generation() int { n, _ := strconv.Atoi(r.read("secret")); return n }
func (r fakeStoreRoot) event(line string) {
	f, err := os.OpenFile(r.path("events"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
}

// awaitProviderRelease waits for the test to let the fake provider answer. It
// gives up after a limit longer than any test's wait, so a renewal whose test
// stopped does not keep a fake process alive.
func (r fakeStoreRoot) awaitProviderRelease() bool {
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(r.path("provider-release")); err == nil {
			return true
		}
	}
	return false
}

func writeStoreOwner(store string, pid, parent int) error {
	dir := filepath.Join(store, storeRefreshLock)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil {
		return err
	}
	host, _ := os.Hostname()
	birth := float64(st.Btim.Sec)*1000 + float64(st.Btim.Nsec)/1e6
	raw, _ := json.Marshal(map[string]any{
		"pid": pid, "parentPid": parent, "pidDomain": "darwin", "pidSpace": host,
		"lockBirthtimeMs": birth, "legacyLockBirthtimeMs": birth,
	})
	return os.WriteFile(dir+".owner", raw, 0o600)
}

// fakeClaudeClient models the stock client's observed protocol: the renewal
// lock appears before the quota reply, the renewed pair is saved when the
// provider answers, and an input EOF during the renewal exits without saving
// and leaves the owner record.
func fakeClaudeClient(args []string) int {
	root := fakeStoreRoot(filepath.Dir(filepath.Dir(os.Args[0])))
	exitOnTeardown(root.path(storeFixtureTeardown))
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("2.1.339 (Claude Code)")
		return 0
	}
	store, config := os.Getenv(EnvSecureStorageDir), os.Getenv("CLAUDE_CONFIG_DIR")
	if len(args) == 1 && args[0] == "--renew-member" {
		return fakeRenewalMember(root, store)
	}
	root.event("client: start " + strconv.Itoa(os.Getpid()))
	_ = os.WriteFile(root.path("client-work"), []byte(filepath.Dir(config)), 0o600)
	// The worker's lease descriptors must not reach the client.
	for _, name := range storeLeaseNames("main") {
		var want, open unix.Stat_t
		if unix.Stat(lock.Path(root.path("locks"), name), &want) != nil {
			continue
		}
		for fd := range 256 {
			if unix.Fstat(fd, &open) == nil && open.Dev == want.Dev && open.Ino == want.Ino {
				root.event("client: inherited lease " + name)
			}
		}
	}
	lines := make(chan string)
	eof := make(chan struct{})
	go func() {
		scan := bufio.NewScanner(os.Stdin)
		for scan.Scan() {
			lines <- scan.Text()
		}
		close(eof)
	}()
	renewing, saved := false, make(chan struct{})
	for {
		select {
		case line := <-lines:
			switch {
			case strings.Contains(line, `"initialize"`):
				fmt.Println(`{"type":"control_response","response":{"subtype":"success","request_id":"initialize","response":{}}}`)
			case strings.Contains(line, `"get_usage"`):
				mode := root.read("mode")
				switch mode {
				case "member":
					// A separate member of this group renews; this process
					// answers and exits while the renewal is in flight.
					if err := startFakeRenewalMember(store); err != nil {
						return 1
					}
				case "renew":
					if err := writeStoreOwner(store, os.Getpid(), os.Getppid()); err != nil {
						root.event("client: lock failed " + err.Error())
						return 1
					}
					renewing = true
					root.event("client: renewal started")
					go func() {
						if !root.awaitProviderRelease() {
							os.Exit(1)
						}
						_ = os.WriteFile(root.path("secret"), []byte(strconv.Itoa(root.generation()+1)), 0o600)
						root.event("client: renewal saved")
						// The worker closes the input once the lock is gone, so
						// the save is announced before that.
						close(saved)
						_ = os.Remove(filepath.Join(store, storeRefreshLockOwner))
						_ = os.Remove(filepath.Join(store, storeRefreshLock))
					}()
				}
				_ = os.WriteFile(filepath.Join(config, ".claude.json"), []byte(`{"oauthAccount":`+fakeAccount+`}`), 0o600)
				fmt.Printf(`{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":%d,"resets_at":null},"seven_day":{"utilization":40,"resets_at":"2099-01-03T00:00:00Z"}}}}}`+"\n", root.generation())
				if renewing {
					root.event("client: usage answered")
				}
				if mode == "member" {
					root.event("client: exit while the member renews")
					return 0
				}
			}
		case <-eof:
			if renewing {
				select {
				case <-saved:
				default:
					_ = os.Remove(filepath.Join(store, storeRefreshLock))
					root.event("client: input closed during renewal, exiting without saving")
					return 0
				}
			}
			switch root.read("eof") {
			case "ignore":
				root.event("client: ignoring input EOF")
				time.Sleep(time.Hour)
			case "close-output":
				_ = os.Stdout.Close()
				root.event("client: closed stdout and stayed alive")
				time.Sleep(time.Hour)
			case "member", "member-no-owner":
				// The renewal starts in a separate member after the input
				// closes; this process exits once the member holds the lock.
				if err := startFakeRenewalMember(store); err != nil {
					return 1
				}
				root.event("client: exit while the member renews")
				return 0
			case "descendant":
				// A descendant in the client's group keeps the output open.
				keeper := osexec.Command("/bin/sleep", "300")
				keeper.Stdout = os.Stdout
				if keeper.Start() == nil {
					_ = os.WriteFile(root.path("descendant"), []byte(strconv.Itoa(keeper.Process.Pid)), 0o600)
					root.event("client: exit leaving a descendant on the output")
				}
				return 0
			}
			root.event("client: normal exit")
			return 0
		}
	}
}

// exitOnTeardown ends a fixture process once its test writes the fixture's
// teardown marker, or once the fixture's directory is gone, whatever stage
// the read reached.
func exitOnTeardown(marker string) {
	if marker == "" {
		return
	}
	go func() {
		for {
			_, err := os.Stat(marker)
			_, dirErr := os.Stat(filepath.Dir(marker))
			if err == nil || errors.Is(dirErr, os.ErrNotExist) {
				os.Exit(3)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func startFakeRenewalMember(store string) error {
	member := osexec.Command(os.Args[0], "--renew-member")
	if err := member.Start(); err != nil {
		return err
	}
	for !storeRefreshPending(store) {
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

// fakeRenewalMember holds the store's renewal lock with its own PID and
// parent, as the stock client records it, and saves the renewed pair when the
// provider answers. Its output does not keep the client's pipe open.
func fakeRenewalMember(root fakeStoreRoot, store string) int {
	var err error
	if root.read("eof") == "member-no-owner" {
		err = os.Mkdir(filepath.Join(store, storeRefreshLock), 0o700)
	} else {
		err = writeStoreOwner(store, os.Getpid(), os.Getppid())
	}
	if err != nil {
		return 1
	}
	root.event("member: renewal started " + strconv.Itoa(os.Getpid()))
	if !root.awaitProviderRelease() {
		return 1
	}
	if err := os.WriteFile(root.path("secret"), []byte(strconv.Itoa(root.generation()+1)), 0o600); err != nil {
		return 1
	}
	root.event("member: renewal saved")
	_ = os.Remove(filepath.Join(store, storeRefreshLockOwner))
	_ = os.Remove(filepath.Join(store, storeRefreshLock))
	return 0
}

type storeCallerResult struct {
	Err     string
	Windows int
	Used    float64
}

// storeCallerProcess is the outer kae process. It stops waiting when its
// input closes, as a CLI or app would on its deadline, and then exits at once.
func storeCallerProcess(root string) int {
	r := fakeStoreRoot(root)
	storeQuotaWorkerArgs = []string{"-test.run=^$"}
	storeQuotaWorkerExtraEnv = r.workerEnv()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	result := storeCallerResult{}
	got, err := readFakeStoreContext(ctx, r)
	if err != nil {
		result.Err = err.Error()
	}
	result.Windows = len(got.Windows)
	if len(got.Windows) > 0 {
		result.Used = got.Windows[0].UsedPercent
	}
	raw, _ := json.Marshal(result)
	_ = os.WriteFile(r.path("caller-result"), raw, 0o600)
	return 0
}

// workerEnv is the detached worker's test environment: it serves the worker
// and ends on this fixture's teardown marker.
func (r fakeStoreRoot) workerEnv() []string {
	return []string{storeWorkerProcessEnv + "=1", storeWorkerTeardownEnv + "=" + r.path(storeFixtureTeardown)}
}

func readFakeStore(r fakeStoreRoot, deadline time.Duration) (StoreQuota, error) {
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	return readFakeStoreContext(ctx, r)
}

func readFakeStoreContext(ctx context.Context, r fakeStoreRoot) (StoreQuota, error) {
	account, err := lock.AcquireShared(r.path("locks"), NativeLeasePrefix+"main")
	if err != nil {
		return StoreQuota{}, err
	}
	defer account.Close()
	reader, err := lock.Acquire(r.path("locks"), StoreQuotaLeasePrefix+"main")
	if err != nil {
		return StoreQuota{}, err
	}
	defer reader.Close()
	work, err := os.MkdirTemp(string(r), "work-")
	if err != nil {
		return StoreQuota{}, err
	}
	// The worker makes its work directory below TMPDIR, inside the fixture.
	env := adapter.Env{Home: r.path("home"), GOOS: "darwin", Getenv: func(key string) string {
		if key == "TMPDIR" {
			return r.path("tmp")
		}
		return ""
	}}
	leases := StoreQuotaLeases{Dir: r.path("locks"), Account: "main", Native: account, Reader: reader}
	return Claude{}.ReadStoreQuota(ctx, env, r.path("bin/claude"), work, r.path("store"), leases)
}

func newFakeStoreRoot(t *testing.T, mode string) fakeStoreRoot {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := fakeStoreRoot(dir)
	for _, sub := range []string{"bin", "home", "store", "locks", "tmp"} {
		if err := os.Mkdir(r.path(sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path("bin/claude"), binary, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"secret": "1", "mode": mode} {
		if err := os.WriteFile(r.path(name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func waitFor(t *testing.T, what string, limit time.Duration, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStoreQuotaWorkerOutlivesTheCaller(t *testing.T) {
	r := newFakeStoreRoot(t, "renew")
	self, _ := os.Executable()
	caller := osexec.Command(self, "-test.run=^$")
	caller.Env = append(os.Environ(), storeCallerProcessEnv+"="+string(r))
	caller.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	caller.Stdout, caller.Stderr = &out, &out
	stopWaiting, err := caller.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	var callerErr error
	exited := make(chan struct{})
	go func() { callerErr = caller.Wait(); close(exited) }()
	var client int
	t.Cleanup(func() {
		// Let any run end before the root is removed: the provider answers and
		// the caller stops waiting. After a failure, or when the worker or the
		// client outlives that, the fixture's own processes end on the
		// teardown marker.
		_ = os.WriteFile(r.path("provider-release"), nil, 0o600)
		_ = stopWaiting.Close()
		teardown := func() { _ = os.WriteFile(r.path(storeFixtureTeardown), nil, 0o600) }
		if t.Failed() {
			teardown()
		}
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Errorf("cleanup: the caller did not exit")
			_ = caller.Process.Kill()
			<-exited
		}
		eventually := func(done func() bool) bool {
			for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					return false
				}
			}
			return true
		}
		free := func() bool {
			for _, name := range storeLeaseNames("main") {
				held, err := lock.Acquire(r.path("locks"), name)
				if err != nil {
					return false
				}
				held.Release()
			}
			return true
		}
		if !eventually(free) {
			t.Errorf("cleanup: the leases were still held after the provider answered")
			teardown()
			if !eventually(free) {
				t.Errorf("cleanup: the leases were still held after the teardown")
			}
		}
		if client > 1 && !eventually(func() bool { return processGone(client) }) {
			t.Errorf("cleanup: client %d did not exit", client)
			teardown()
			if !eventually(func() bool { return processGone(client) }) {
				t.Errorf("cleanup: client %d did not exit after the teardown", client)
			}
		}
	})
	// The caller stops waiting only once the client holds its renewal lock, so
	// the cancellation always falls inside the renewal however slowly the
	// client starts.
	waitFor(t, "the client to hold its renewal lock", 20*time.Second, func() bool {
		select {
		case <-exited:
			t.Fatalf("the caller exited before the renewal: %v %s", callerErr, out.String())
		default:
		}
		return strings.Contains(r.read("events"), "client: usage answered") && storeRefreshPending(r.path("store"))
	})
	client, _ = strconv.Atoi(strings.TrimPrefix(strings.SplitN(r.read("events"), "\n", 2)[0], "client: start "))
	select {
	case <-exited:
		t.Fatalf("the caller returned before it stopped waiting: %v %s", callerErr, out.String())
	default:
	}
	_ = stopWaiting.Close()
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		t.Fatal("the caller did not return after it stopped waiting")
	}
	if callerErr != nil {
		t.Fatalf("caller process: %v %s", callerErr, out.String())
	}
	var result storeCallerResult
	if err := json.Unmarshal([]byte(r.read("caller-result")), &result); err != nil {
		t.Fatal(err)
	}
	if result.Err != runner.ErrDetachedTaskWaitEnded.Error() || result.Windows != 0 {
		t.Fatalf("caller result during the renewal: %+v", result)
	}
	// The caller has exited. The worker still holds the reader lease, the
	// client still renews, and the private work directory is still there.
	for name, misuse := range map[string]string{
		StoreQuotaLeasePrefix + "main": "a second read could start while the worker ran",
		NativeLeasePrefix + "main":     "re-login could take the account lease while the worker ran",
	} {
		if held, err := lock.Acquire(r.path("locks"), name); !errors.Is(err, lock.ErrBusy) {
			if err == nil {
				held.Release()
			}
			t.Fatalf("%s: %v", misuse, err)
		}
	}
	if !storeRefreshPending(r.path("store")) {
		t.Fatal("the renewal lock disappeared with the caller")
	}
	if _, err := os.Stat(r.read("client-work")); err != nil {
		t.Fatalf("work directory removed before the client finished: %v", err)
	}
	_ = os.WriteFile(r.path("provider-release"), nil, 0o600)
	waitFor(t, "the worker to release its leases", 10*time.Second, func() bool {
		held, err := lock.Acquire(r.path("locks"), StoreQuotaLeasePrefix+"main")
		if err == nil {
			held.Release()
		}
		return err == nil
	})
	events := r.read("events")
	if r.generation() != 2 || storeRefreshPending(r.path("store")) || !strings.Contains(events, "renewal saved") ||
		!strings.Contains(events, "normal exit") || strings.Contains(events, "without saving") || strings.Contains(events, "inherited lease") {
		t.Fatalf("renewal was not saved: generation=%d pending=%v events:\n%s", r.generation(), storeRefreshPending(r.path("store")), events)
	}
	waitFor(t, "the worker to remove its work directory", 5*time.Second, func() bool {
		_, err := os.Stat(r.read("client-work"))
		return errors.Is(err, os.ErrNotExist)
	})
	t.Logf("WORKER_EVENTS\n%s", events)

	// The next read uses the renewed fictional login.
	_ = os.WriteFile(r.path("mode"), []byte("plain"), 0o600)
	storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{"-test.run=^$"}, r.workerEnv()
	t.Cleanup(func() { storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{StoreQuotaWorkerCommand}, nil })
	next, err := readFakeStore(r, 15*time.Second)
	if err != nil || len(next.Windows) != 2 || next.Windows[0].UsedPercent != 2 || next.IdentityDigest != OAuthIdentityDigest([]byte(fakeAccount)) {
		t.Fatalf("next read: %+v, %v", next, err)
	}
	t.Logf("NEXT_READ used=%v windows=%d", next.Windows[0].UsedPercent, len(next.Windows))
}

func TestStoreQuotaWorkerRejectsALeftoverRenewalLock(t *testing.T) {
	shortStoreRefreshWait(t)
	r := newFakeStoreRoot(t, "plain")
	// An earlier client stopped during its renewal and left its owner record.
	if err := os.WriteFile(filepath.Join(r.path("store"), storeRefreshLockOwner), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{"-test.run=^$"}, []string{storeWorkerProcessEnv + "=1"}
	t.Cleanup(func() { storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{StoreQuotaWorkerCommand}, nil })
	started := time.Now()
	got, err := readFakeStore(r, 15*time.Second)
	if !errors.Is(err, errOfficialQuota) || got.Windows != nil || time.Since(started) > 10*time.Second {
		t.Fatalf("leftover lock: %+v, %v after %v", got, err, time.Since(started))
	}
	if !strings.Contains(r.read("events"), "normal exit") {
		t.Fatalf("the client was not closed normally:\n%s", r.read("events"))
	}
}

func runStoreWorkerProcess(t *testing.T, stdin io.Reader, files ...*os.File) int {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := osexec.Command(self, "-test.run=^$")
	worker.Env = append(os.Environ(), storeWorkerProcessEnv+"=1")
	worker.Stdin, worker.ExtraFiles = stdin, files
	out, err := worker.CombinedOutput()
	var exit *osexec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		t.Fatalf("worker: %v %s", err, out)
	}
	return 0
}

// The worker starts nothing and removes nothing unless the request is its
// own form and the two expected leases arrive held, as descriptors 3 and 4.
func TestStoreQuotaWorkerRefusesAnUnverifiedHandoff(t *testing.T) {
	r := newFakeStoreRoot(t, "plain")
	valid, err := json.Marshal(storeQuotaRequest{
		Binary: r.path("bin/claude"), Store: r.path("store"), Home: r.path("home"),
		LockDir: r.path("locks"), Account: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	victim := r.path("victim")
	if err := os.Mkdir(victim, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(victim, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	general, _ := json.Marshal(map[string]any{"Binary": r.path("bin/claude"), "Work": victim, "Store": r.path("store"), "Env": []string{"HOME=" + victim}})
	withEnv, _ := json.Marshal(map[string]any{
		"Binary": r.path("bin/claude"), "Store": r.path("store"), "Home": r.path("home"),
		"Session": []string{"NODE_OPTIONS=--require=/x"}, "LockDir": r.path("locks"), "Account": "main",
	})
	hold := func(t *testing.T, account string) []*os.File {
		native, err := lock.AcquireShared(r.path("locks"), NativeLeasePrefix+account)
		if err != nil {
			t.Fatal(err)
		}
		reader, err := lock.Acquire(r.path("locks"), StoreQuotaLeasePrefix+account)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { native.Release(); reader.Release() })
		return []*os.File{native.GuardFile(), reader.GuardFile()}
	}
	unheld := func(t *testing.T) []*os.File {
		var files []*os.File
		for _, name := range storeLeaseNames("main") {
			file, err := os.Open(lock.Path(r.path("locks"), name))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { file.Close() })
			files = append(files, file)
		}
		return files
	}
	requestFile := r.path("request.json")
	if err := os.WriteFile(requestFile, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		stdin func(*testing.T) io.Reader
		files func(*testing.T) []*os.File
		want  int
	}{
		{name: "a caller-named directory to remove", stdin: func(*testing.T) io.Reader { return bytes.NewReader(general) }, files: func(t *testing.T) []*os.File { return hold(t, "main") }, want: 2},
		{name: "a caller-chosen client environment", stdin: func(*testing.T) io.Reader { return bytes.NewReader(withEnv) }, files: func(t *testing.T) []*os.File { return hold(t, "main") }, want: 2},
		{name: "no inherited leases", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: func(*testing.T) []*os.File { return nil }, want: 2},
		{name: "lock files that are not held", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: unheld, want: 2},
		{name: "reader is locked on a different open file description", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: func(t *testing.T) []*os.File {
			files := hold(t, "main")
			files[1] = unheld(t)[1]
			return files
		}, want: 2},
		{name: "reader lock is shared", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: func(t *testing.T) []*os.File {
			files := hold(t, "main")
			if err := unix.Flock(int(files[1].Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			return files
		}, want: 2},
		{name: "another account's leases", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: func(t *testing.T) []*os.File { return hold(t, "side") }, want: 2},
		{name: "a request from a file", stdin: func(t *testing.T) io.Reader {
			file, err := os.Open(requestFile)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { file.Close() })
			return file
		}, files: func(t *testing.T) []*os.File { return hold(t, "main") }, want: 2},
		{name: "the expected handoff", stdin: func(*testing.T) io.Reader { return bytes.NewReader(valid) }, files: func(t *testing.T) []*os.File { return hold(t, "main") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(r.path("events"))
			if got := runStoreWorkerProcess(t, tc.stdin(t), tc.files(t)...); got != tc.want {
				t.Fatalf("worker exit %d, want %d; events:\n%s", got, tc.want, r.read("events"))
			}
			started := strings.Contains(r.read("events"), "client: start")
			if started != (tc.want == 0) {
				t.Fatalf("client started = %v; events:\n%s", started, r.read("events"))
			}
			if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
				t.Fatalf("the worker removed a caller-named directory: %v", err)
			}
		})
	}
}

func processGone(pid int) bool {
	return pid > 1 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// After the input closes, a client that ignores EOF, or a descendant that keeps
// the output open, is stopped after the exit limit, but never while the
// client's renewal is in flight. The worker then releases both leases and
// removes its work directory.
func TestStoreQuotaWorkerEndsAClientThatOutlivesItsInput(t *testing.T) {
	for _, tc := range []struct {
		name, mode, eof string
		release         time.Duration
	}{
		{name: "client ignores EOF", mode: "plain", eof: "ignore"},
		{name: "client closes output and stays alive", mode: "plain", eof: "close-output"},
		{name: "descendant keeps the output open", mode: "plain", eof: "descendant"},
		{name: "client renews, then ignores EOF", mode: "renew", eof: "ignore", release: 700 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeStoreRoot(t, tc.mode)
			_ = os.WriteFile(r.path("eof"), []byte(tc.eof), 0o600)
			storeQuotaWorkerArgs = []string{"-test.run=^$"}
			storeQuotaWorkerExtraEnv = []string{storeWorkerProcessEnv + "=1", storeWorkerExitLimitEnv + "=200ms"}
			t.Cleanup(func() { storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{StoreQuotaWorkerCommand}, nil })
			if tc.release > 0 {
				go func() {
					time.Sleep(tc.release)
					_ = os.WriteFile(r.path("provider-release"), nil, 0o600)
				}()
			}
			started := time.Now()
			got, err := readFakeStore(r, 20*time.Second)
			elapsed := time.Since(started)
			events := r.read("events")
			t.Logf("EVENTS after %v (%v)\n%s", elapsed.Round(time.Millisecond), err, events)
			if tc.eof == "close-output" && !strings.Contains(events, "client: closed stdout and stayed alive") {
				t.Fatal("the client did not reach the stdout-close branch")
			}
			if !errors.Is(err, errOfficialQuota) || got.Windows != nil || elapsed > 10*time.Second {
				t.Fatalf("read = %+v, %v after %v", got, err, elapsed)
			}
			client, _ := strconv.Atoi(strings.TrimPrefix(strings.SplitN(events, "\n", 2)[0], "client: start "))
			if !processGone(client) {
				t.Fatalf("client %d still runs", client)
			}
			if raw := r.read("descendant"); raw != "" {
				descendant, _ := strconv.Atoi(raw)
				waitFor(t, "the descendant to be stopped", 5*time.Second, func() bool { return processGone(descendant) })
			}
			if tc.mode == "renew" {
				if r.generation() != 2 || !strings.Contains(events, "renewal saved") || strings.Contains(events, "without saving") {
					t.Fatalf("the renewal was cut short: generation=%d", r.generation())
				}
			}
			for _, name := range storeLeaseNames("main") {
				held, err := lock.Acquire(r.path("locks"), name)
				if err != nil {
					t.Fatalf("lease %s still held: %v", name, err)
				}
				held.Release()
			}
			if _, err := os.Stat(r.read("client-work")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("work directory left after a confirmed stop: %v", err)
			}
		})
	}
}

// When the runner cannot confirm that the client's group stopped, the worker
// keeps its work directory, and keeps running (holding its leases) while the
// group still has members.
func TestStoreQuotaWorkerKeepsItsWorkWhenTheGroupDidNotStop(t *testing.T) {
	shortStoreRefreshWait(t)
	reply := `{"type":"control_response","response":{"subtype":"success","request_id":"initialize","response":{}}}` + "\n" +
		`{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":1,"resets_at":null}}}}}` + "\n"
	for _, tc := range []struct {
		name    string
		linger  time.Duration
		minWait time.Duration
	}{
		{name: "group already gone", linger: 0},
		{name: "group member lingers", linger: 600 * time.Millisecond, minWait: 500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member := osexec.Command("/bin/sleep", "30")
			member.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := member.Start(); err != nil {
				t.Fatal(err)
			}
			reaped := make(chan struct{})
			go func() { _, _ = member.Process.Wait(); close(reaped) }()
			t.Cleanup(func() { _ = member.Process.Kill(); <-reaped })
			group := storeQuotaOutputGroup
			storeQuotaOutputGroup = func(io.Reader) int { return member.Process.Pid }
			t.Cleanup(func() { storeQuotaOutputGroup = group })
			var work string
			inProcessStoreWorker(t, func(_ context.Context, _, dir string, _, _ []string, exchange func(io.WriteCloser, io.Reader) error) error {
				work = dir
				_ = exchange(&sdkQuotaTestInput{}, strings.NewReader(reply))
				go func() {
					time.Sleep(tc.linger)
					_ = member.Process.Kill()
				}()
				if tc.linger == 0 {
					_ = member.Process.Kill()
					<-reaped
				}
				return runner.ErrOwnedGroupStillRunning
			})
			store := t.TempDir()
			request, _ := json.Marshal(storeQuotaRequest{Binary: "/bin/sh", Store: store, Home: t.TempDir(), LockDir: t.TempDir(), Account: "main"})
			started := time.Now()
			raw, err := runStoreQuotaWorker(t.Context(), "", nil, nil, []*lock.Lock{{}}, request)
			elapsed := time.Since(started)
			var receipt storeQuotaReceipt
			if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Rejected == "" || receipt.Windows != nil {
				t.Fatalf("receipt %s, %v", raw, err)
			}
			if _, err := os.Stat(filepath.Join(work, "config")); err != nil {
				t.Fatalf("work directory removed after an unconfirmed stop: %v", err)
			}
			_ = os.RemoveAll(work)
			if elapsed < tc.minWait {
				t.Fatalf("the worker returned after %v while the group lingered", elapsed)
			}
			t.Logf("STRAGGLER %s: returned after %v, kept %s", tc.name, elapsed.Round(time.Millisecond), filepath.Base(work))
		})
	}
}

// The SDK child answers and exits while a separate member of its group holds
// the renewal. The worker must neither stop the group nor let the runner's
// group cleanup end the member before it saves; the next read uses the
// renewed login.
func TestStoreQuotaWorkerKeepsAGroupMemberRenewalAfterTheChildExits(t *testing.T) {
	// The member starts after the input closed, so the limit must outlast the start of
	// a process on a loaded machine.
	const exitLimit = 2 * time.Second
	storeQuotaWorkerArgs = []string{"-test.run=^$"}
	storeQuotaWorkerExtraEnv = []string{storeWorkerProcessEnv + "=1", storeWorkerExitLimitEnv + "=" + exitLimit.String()}
	t.Cleanup(func() { storeQuotaWorkerArgs, storeQuotaWorkerExtraEnv = []string{StoreQuotaWorkerCommand}, nil })
	for _, tc := range []struct{ name, mode, eof string }{
		{name: "renewal before the reply", mode: "member"},
		{name: "renewal after the input closed", mode: "plain", eof: "member"},
		{name: "renewal lock without an owner record", mode: "plain", eof: "member-no-owner"},
	} {
		t.Run(tc.name, func(t *testing.T) { testGroupMemberRenewal(t, tc.mode, tc.eof, exitLimit) })
	}
}

func testGroupMemberRenewal(t *testing.T, mode, eof string, exitLimit time.Duration) {
	r := newFakeStoreRoot(t, mode)
	_ = os.WriteFile(r.path("eof"), []byte(eof), 0o600)
	type readResult struct {
		quota StoreQuota
		err   error
	}
	result := make(chan readResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		quota, err := readFakeStore(r, 20*time.Second)
		result <- readResult{quota: quota, err: err}
	}()
	t.Cleanup(func() {
		_ = os.WriteFile(r.path("provider-release"), nil, 0o600)
		<-done
	})
	waitFor(t, "the client to exit with a renewal pending", 8*time.Second, func() bool {
		events := r.read("events")
		first, _, _ := strings.Cut(events, "\n")
		pid, err := strconv.Atoi(strings.TrimPrefix(first, "client: start "))
		if err != nil || !strings.Contains(events, "client: exit while the member renews") {
			return false
		}
		proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		const zombie = 5 // XNU SZOMB
		return err == nil && int(proc.Proc.P_pid) == pid && proc.Proc.P_stat == zombie
	})
	// Keep the renewal in flight past the exit limit.
	select {
	case early := <-result:
		t.Fatalf("read returned while the member was renewing: %+v, %v", early.quota, early.err)
	case <-time.After(exitLimit + 200*time.Millisecond):
	}
	if err := os.WriteFile(r.path("provider-release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	read := <-result
	got, err := read.quota, read.err
	events := r.read("events")
	t.Logf("MEMBER_EVENTS (%v)\n%s", err, events)
	if !strings.Contains(events, "client: exit while the member renews") || !strings.Contains(events, "member: renewal saved") ||
		r.generation() != 2 || storeRefreshPending(r.path("store")) {
		t.Fatalf("the member's renewal was cut short: generation=%d pending=%v", r.generation(), storeRefreshPending(r.path("store")))
	}
	if err != nil || len(got.Windows) != 2 || got.Windows[0].UsedPercent != 1 {
		t.Fatalf("read during the member's renewal = %+v, %v", got, err)
	}
	for _, name := range storeLeaseNames("main") {
		held, err := lock.Acquire(r.path("locks"), name)
		if err != nil {
			t.Fatalf("lease %s still held: %v", name, err)
		}
		held.Release()
	}
	_ = os.WriteFile(r.path("mode"), []byte("plain"), 0o600)
	_ = os.WriteFile(r.path("eof"), nil, 0o600)
	next, err := readFakeStore(r, 15*time.Second)
	if err != nil || len(next.Windows) != 2 || next.Windows[0].UsedPercent != 2 {
		t.Fatalf("next read: %+v, %v", next, err)
	}
	t.Logf("MEMBER_NEXT_READ used=%v", next.Windows[0].UsedPercent)
}
