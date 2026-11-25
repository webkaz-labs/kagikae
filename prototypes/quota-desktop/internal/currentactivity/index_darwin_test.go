package currentactivity

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/bundlehelper"
)

type testIndexProtocol struct {
	next   func(int) indexSample
	count  int
	closed bool
	clean  bool
	err    error
}

func (p *testIndexProtocol) sample() (indexSample, error) {
	p.count++
	return p.next(p.count), nil
}

func (p *testIndexProtocol) finish(clean bool) error {
	p.closed, p.clean = true, clean
	return p.err
}

func selectedIndexFixture(t *testing.T) (Config, string, string, string) {
	t.Helper()
	root, original := sourceFixture(t)
	restored := filepath.Join(filepath.Dir(original), "rollout-restored-alt.jsonl")
	const header = "{\"type\":\"session_meta\",\"payload\":{\"id\":\"main\"}}\n"
	for path, tool := range map[string]string{original: "exec_command", restored: "read_file"} {
		body := header + strings.Replace(fixtureRequest, "functions.exec", "functions."+tool, 1)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, leaf := range []string{"state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm"} {
		if err := os.WriteFile(filepath.Join(root, leaf), []byte("owned synthetic index component"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	helper := filepath.Join(root, "test-helper")
	content := []byte("fictional helper bytes")
	if err := os.WriteFile(helper, content, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := bundledIndexHelperSHA256
	t.Cleanup(func() { bundledIndexHelperSHA256 = saved })
	bundledIndexHelperSHA256 = fmt.Sprintf("%x", sha256.Sum256(content))
	return Config{SessionID: "main", Store: root}, helper, original, restored
}

func TestBundledIndexNeverFallsBack(t *testing.T) {
	for _, fault := range []string{"digest-absent", "digest-invalid", "digest-mismatch", "helper-missing", "confinement-rejected"} {
		t.Run(fault, func(t *testing.T) {
			config, helper, _, _ := selectedIndexFixture(t)
			source := NewBundledIndex(config, config.Store)
			defer source.Close()
			if fault == "digest-absent" {
				bundledIndexHelperSHA256 = ""
			}
			if fault == "digest-invalid" {
				bundledIndexHelperSHA256 = "not-a-digest"
			}
			if fault == "digest-mismatch" {
				bundledIndexHelperSHA256 = strings.Repeat("0", 64)
			}
			if BundledIndexEnabled() != (fault != "digest-absent") {
				t.Fatal("build selector failed open")
			}
			if fault == "helper-missing" {
				helper += "-missing"
			}
			source.index.resolve = func() (string, error) { return helper, nil }
			launches := 0
			source.index.start = func(context.Context, Config, string, string) (indexProtocol, error) {
				launches++
				return nil, errors.New("confinement rejected")
			}
			for range 2 {
				result := source.Read(context.Background())
				if result.Reason != "source_unavailable" || result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 {
					t.Fatal("selected index fell back or projected", result.Reason)
				}
			}
			wantLaunches := 0
			if fault == "confinement-rejected" {
				wantLaunches = 1
			}
			if launches != wantLaunches {
				t.Fatalf("unexpected helper attempts %d", launches)
			}
			legacy := New(config)
			defer legacy.Close()
			result := legacy.Read(context.Background())
			if result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 || result.Batch.Events[0].Label != "command" {
				t.Fatal("control legacy route did not find the original path")
			}
		})
	}
}

func TestDesktopLinkUsesOnlyIndexedRolloutAndMatchingHeader(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	thread, ok := ParseDesktopLink("codex://threads/" + id)
	if !ok {
		t.Fatal("fixture link rejected")
	}
	for _, scenario := range []string{"selected", "wrong header", "missing lookup", "index advanced", "retargeted on retry", "header rewritten on retry", "index advanced twice", "cancelled on retry"} {
		t.Run(scenario, func(t *testing.T) {
			_, helper, _, _ := selectedIndexFixture(t)
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			store := filepath.Join(home, ".codex")
			sessionDir := filepath.Join(store, "sessions", "2026", "11", "25")
			if err := os.MkdirAll(sessionDir, 0o700); err != nil {
				t.Fatal(err)
			}
			selected := filepath.Join(sessionDir, "rollout-indexed.jsonl")
			decoy := filepath.Join(sessionDir, "rollout-decoy-"+id+".jsonl")
			for _, file := range []string{"state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm"} {
				if err := os.WriteFile(filepath.Join(store, file), []byte("synthetic index component"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for path, label := range map[string]string{selected: "read_file", decoy: "exec_command"} {
				embeddedID := id
				if path == selected && scenario == "wrong header" {
					embeddedID = "22222222-2222-4222-8222-222222222222"
				}
				body := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q}}\n", embeddedID) +
					strings.Replace(fixtureRequest, "functions.exec", "functions."+label, 1)
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			source := NewDesktopLinkSource(thread, home)
			defer source.Close()
			source.index.resolve = func() (string, error) { return helper, nil }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			retry := scenario != "selected" && scenario != "wrong header" && scenario != "missing lookup"
			protocol := &testIndexProtocol{next: func(n int) indexSample {
				sample := indexSample{version: 2, path: selected}
				if retry && n >= 2 {
					sample.version++
				}
				if n == 4 && scenario == "index advanced twice" {
					sample.version++
				}
				if n == 3 {
					switch scenario {
					case "retargeted on retry":
						sample.path = decoy
					case "cancelled on retry":
						cancel()
					case "header rewritten on retry":
						body, err := os.ReadFile(selected)
						if err != nil {
							t.Fatal(err)
						}
						changed := strings.Replace(string(body), `"payload":{"id":`, `"payload":{"cwd":"/code/other","id":`, 1)
						if err := os.WriteFile(selected, []byte(changed), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				return sample
			}}
			launches := 0
			source.index.start = func(_ context.Context, supplied Config, readHome, _ string) (indexProtocol, error) {
				launches++
				if supplied != (Config{SessionID: id, Store: store}) || readHome != home {
					t.Fatal("link selected the wrong index identity or store")
				}
				if scenario == "missing lookup" {
					return nil, errors.New("missing synthetic index row")
				}
				return protocol, nil
			}
			result := source.Read(ctx)
			wantSamples := 2
			switch scenario {
			case "missing lookup":
				wantSamples = 0
			case "wrong header":
				wantSamples = 1
			case "retargeted on retry", "header rewritten on retry", "cancelled on retry":
				wantSamples = 3
			case "index advanced", "index advanced twice":
				wantSamples = 4
			}
			if launches != 1 || protocol.count != wantSamples || (wantSamples != 0 && !protocol.closed) {
				t.Fatalf("lookup opened %d helper(s), took %d samples, want %d samples on one helper: %s", launches, protocol.count, wantSamples, result.Reason)
			}
			if scenario == "cancelled on retry" && (result.Reason != "cancelled" || source.binding != nil || source.file != nil) {
				t.Fatal("cancelled initial read retained a tentative binding", result.Reason)
			}
			if scenario == "selected" || scenario == "index advanced" {
				if result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 || result.Batch.Events[0].Label != "read" {
					t.Fatalf("matching index did not select only its recorded operations: %s", result.Reason)
				}
			} else if result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 {
				t.Fatal("unverified index selection projected records or fell back to the decoy")
			}
		})
	}
}

func TestBundledIndexHelperSizeCap(t *testing.T) {
	_, helper, _, _ := selectedIndexFixture(t)
	if _, err := bundlehelper.Verify(context.Background(), helper, bundledIndexHelperSHA256); err != nil {
		t.Fatal("valid pinned helper rejected", err)
	}
	oversized := make([]byte, (16<<20)+1)
	if err := os.WriteFile(helper, oversized, 0o700); err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(oversized))
	_, err := bundlehelper.Verify(context.Background(), helper, pin)
	if !errors.Is(err, bundlehelper.ErrUnsafeExecutable) {
		t.Fatal("oversized file was not rejected before hashing", err)
	}
}

func TestBundledIndexSamplesAndBinding(t *testing.T) {
	for _, mode := range []string{"restored", "stable-historical", "path-changed", "version-changed", "sidecar-replaced", "helper-replaced", "helper-exit-error"} {
		t.Run(mode, func(t *testing.T) {
			config, helper, original, restored := selectedIndexFixture(t)
			source := NewBundledIndex(config, config.Store)
			defer source.Close()
			source.index.resolve = func() (string, error) { return helper, nil }
			protocol := &testIndexProtocol{next: func(n int) indexSample {
				sample := indexSample{version: 2, path: restored}
				if mode == "stable-historical" {
					sample.path = original
				}
				if n == 2 {
					switch mode {
					case "path-changed":
						sample.path = original
					case "version-changed":
						sample.version++
					case "sidecar-replaced", "helper-replaced":
						path := helper
						if mode == "sidecar-replaced" {
							path = filepath.Join(config.Store, "state_5.sqlite-wal")
						}
						replacement := path + "-replacement"
						if err := os.WriteFile(replacement, []byte("replacement bytes"), 0o700); err != nil {
							t.Fatal(err)
						}
						if err := os.Rename(replacement, path); err != nil {
							t.Fatal(err)
						}
					}
				}
				return sample
			}}
			if mode == "helper-exit-error" {
				protocol.err = errors.New("unclean process exit")
			}
			launches := 0
			source.index.start = func(_ context.Context, supplied Config, home, executable string) (indexProtocol, error) {
				launches++
				if supplied != config || home != config.Store || executable != helper {
					t.Fatal("index launch changed the supplied binding")
				}
				return protocol, nil
			}
			result := source.Read(context.Background())
			if !protocol.closed || protocol.count != 2 || launches != 1 {
				t.Fatal("two samples did not share and close one helper")
			}
			if mode == "restored" || mode == "stable-historical" {
				label := "read"
				if mode == "stable-historical" {
					label = "command"
				}
				if !protocol.clean || result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 ||
					result.Batch.Events[0].Label != label {
					t.Fatal("wrong projection for supplied path", result.Reason)
				}
				return
			}
			if mode == "version-changed" && protocol.clean {
				t.Fatal("strict indexed read accepted a changed generation")
			}
			if result.Reason != "source_changed" || result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 ||
				source.file != nil || source.binding != nil || source.index != nil {
				t.Fatal("discontinuous sample published or retained a binding", result.Reason)
			}
			if next := source.Read(context.Background()); next.Reason != result.Reason || launches != 1 {
				t.Fatal("stopped source relaunched the helper")
			}
		})
	}
}

func TestBundledIndexRefreshDoesNotRebind(t *testing.T) {
	config, helper, original, restored := selectedIndexFixture(t)
	source := NewBundledIndex(config, config.Store)
	defer source.Close()
	source.index.resolve = func() (string, error) { return helper, nil }
	path := original
	var parents []*testIndexProtocol
	source.index.start = func(context.Context, Config, string, string) (indexProtocol, error) {
		protocol := &testIndexProtocol{next: func(int) indexSample {
			return indexSample{version: 2, path: path}
		}}
		parents = append(parents, protocol)
		return protocol, nil
	}
	opened := source.Read(context.Background())
	if opened.Batch.Availability != activity.Partial || len(opened.Batch.Events) != 2 ||
		opened.Batch.Events[0].Label != "command" || parents[0].count != 2 || !parents[0].clean {
		t.Fatal("initial acquisition did not bind the original rollout")
	}
	path = restored
	refresh := source.Read(context.Background())
	if refresh.Reason != "source_changed" || len(refresh.Batch.Events) != 0 || len(parents) != 2 ||
		parents[1].count != 1 || !parents[1].closed || source.binding != nil {
		t.Fatal("refresh switched the bound rollout")
	}
}

func TestIndexSampleBounds(t *testing.T) {
	widest := "/" + strings.Repeat("x", indexMaxPath-1)
	good := "9223372036854775807\t" + widest
	if sample, err := parseIndexSample(good); err != nil || sample.path != widest {
		t.Fatal("maximum supported frame refused", err)
	}
	for _, line := range []string{good + "x", "9223372036854775808\t/x", "+1\t/x", "00\t/x", "-1\t/x", "1\t", "1\tx", "1\t/x\r", "1\t/x\t", "1\t/x/../y", "1\t/\xff"} {
		if _, err := parseIndexSample(line); err == nil {
			t.Fatal("invalid index frame accepted")
		}
	}
	for _, frame := range []string{good, good + "x\n"} {
		child := &indexChild{output: bufio.NewReaderSize(strings.NewReader(frame), indexMaxLine)}
		if _, err := child.line(); err == nil {
			t.Fatal("incomplete or oversized frame accepted")
		}
	}
}

func TestIndexChildCancellationReaps(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	notify, signal, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer notify.Close()
	defer signal.Close()
	cmd := exec.CommandContext(ctx, executable, "-test.run", "^TestIndexProtocolChild$")
	cmd.Env = []string{"KAE_INDEX_TEST_CHILD=1", "HOME=" + t.TempDir()}
	cmd.ExtraFiles = []*os.File{signal}
	child, err := startIndexChild(cmd)
	if err != nil {
		t.Fatal(err)
	}
	_ = signal.Close()
	done := make(chan error, 1)
	go func() {
		_, err := child.sample()
		done <- err
	}()
	if _, err := io.ReadFull(notify, make([]byte, 1)); err != nil {
		cancel()
		_ = child.finish(false)
		t.Fatal("sample never entered child", err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled sample returned a path")
	}
	if err := child.finish(false); err == nil || cmd.ProcessState == nil {
		t.Fatal("cancelled child was not reaped")
	}
}

func TestIndexProtocolChild(t *testing.T) {
	if os.Getenv("KAE_INDEX_TEST_CHILD") != "1" {
		return
	}
	fmt.Println("READY")
	request := bufio.NewReader(os.Stdin)
	if line, err := request.ReadString('\n'); err != nil || line != "Q\n" {
		os.Exit(2)
	}
	signal := os.NewFile(3, "fixture notification")
	_, _ = signal.Write([]byte{1})
	_ = signal.Close()
	_, _ = io.Copy(io.Discard, request)
	os.Exit(0)
}
