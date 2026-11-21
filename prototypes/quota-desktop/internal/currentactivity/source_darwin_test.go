//go:build darwin

package currentactivity

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

const (
	fixtureHeader  = "{\"type\":\"session_meta\",\"payload\":{\"id\":\"main\",\"cwd\":\"SENTINEL_PATH\"}}\n"
	fixtureRequest = "{\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\",\"name\":\"functions.exec\",\"call_id\":\"SENTINEL_ID\",\"arguments\":\"SENTINEL_ARGUMENTS\"}}\n"
)

func sourceFixture(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "sessions", "2026", "11", "17")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-test-main.jsonl")
	if err := os.WriteFile(path, []byte(fixtureHeader+fixtureRequest), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func TestWorkingDirectoryFromVerifiedFirstMetadata(t *testing.T) {
	for _, tc := range []struct {
		name string
		cwd  any
		want string
	}{
		{"null", nil, ""},
		{"wrong type", 1, ""},
		{"relative", "code/side-project", ""},
		{"unclean", "/code/../side-project", ""},
		{"control", "/code/side\nproject", ""},
		{"too long", "/" + strings.Repeat("a", 4096), ""},
		{"maximum length", "/" + strings.Repeat("a", 4095), "/" + strings.Repeat("a", 4095)},
		{"root", "/", "/"},
		{"uninspected directory", "/not-created/side-project", "/not-created/side-project"},
		{"spaces and Unicode", "/code/作業 場所", "/code/作業 場所"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			header, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": "main", "cwd": tc.cwd}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(header, []byte("\n"+fixtureRequest)...), 0o600); err != nil {
				t.Fatal(err)
			}
			s := New(Config{SessionID: "main", Store: root})
			defer s.Close()
			result := s.Read(context.Background())
			if result.Batch.Availability != activity.Partial || result.WorkingDirectory != tc.want || len(result.Batch.Events) != 2 {
				t.Fatalf("unexpected metadata projection: %s / %q", result.Reason, result.WorkingDirectory)
			}
			encoded, _ := json.Marshal(result)
			if tc.want != "" && strings.Contains(string(encoded), tc.want) {
				t.Fatal("working directory escaped serialized record result")
			}
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
			if failed := s.Read(context.Background()); failed.Batch.Availability != activity.Unavailable || failed.WorkingDirectory != "" {
				t.Fatal("failed binding retained working directory")
			}
			s.Close()
			if s.Read(context.Background()).WorkingDirectory != "" {
				t.Fatal("closed source retained working directory")
			}
		})
	}
}

func TestWorkingDirectoryIgnoresOtherFieldsAndSessionMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, header, tail, want string
		unavailable              bool
	}{
		{"missing", `{"type":"session_meta","cwd":"/outside/top","payload":{"id":"main","progress":{"cwd":"/outside/progress"}}}`, fixtureRequest + "{\"type\":\"event_msg\",\"payload\":{\"cwd\":\"/outside/event\"}}\n", "", false},
		{"selected first metadata", `{"type":"session_meta","cwd":"/outside/top","payload":{"id":"main","cwd":"/code/side-project"}}`, fixtureRequest, "/code/side-project", false},
		{"wrong identity", `{"type":"session_meta","payload":{"id":"side","cwd":"/outside/side"}}`, fixtureRequest, "", true},
		{"wrong first kind", `{"type":"event_msg","payload":{"id":"main","cwd":"/outside/event"}}`, fixtureRequest, "", true},
		{"injected later metadata", `{"type":"session_meta","payload":{"id":"main","cwd":"/code/side-project"}}`, "{\"type\":\"session_meta\",\"payload\":{\"id\":\"main\",\"cwd\":\"/outside/later\"}}\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			if err := os.WriteFile(path, []byte(tc.header+"\n"+tc.tail), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), "rollout-test-side.jsonl"), []byte(`{"type":"session_meta","payload":{"id":"side","cwd":"/outside/side"}}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			s := New(Config{SessionID: "main", Store: root})
			defer s.Close()
			result := s.Read(context.Background())
			if (result.Batch.Availability == activity.Unavailable) != tc.unavailable || result.WorkingDirectory != tc.want {
				t.Fatalf("metadata source confused: %s / %q", result.Reason, result.WorkingDirectory)
			}
		})
	}
}

func TestReadAppendAndClose(t *testing.T) {
	root, path := sourceFixture(t)
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	first := s.Read(context.Background())
	if first.Batch.Availability != activity.Partial || len(first.Batch.Events) != 2 {
		t.Fatalf("read failed: %#v", first)
	}
	if _, err := activity.Project(first.Batch.Session.Ref, first.Batch); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(first)
	for _, sentinel := range []string{"SENTINEL", path, root, "functions.exec"} {
		if strings.Contains(string(raw), sentinel) {
			t.Fatalf("raw data escaped: %s", raw)
		}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(fixtureRequest)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if next := s.Read(context.Background()); len(next.Batch.Events) != 3 || next.Batch.Availability != activity.Partial {
		t.Fatalf("append failed: %#v", next)
	}
	s.Close()
	if s.file != nil || s.binding != nil || s.config != (Config{}) || s.Read(context.Background()).Reason != "closed" {
		t.Fatal("close retained source")
	}
}

type appendAfterTail struct {
	sourceFile
	path     string
	t        *testing.T
	appended bool
}

func (f *appendAfterTail) ReadAt(data []byte, offset int64) (int, error) {
	n, err := f.sourceFile.ReadAt(data, offset)
	if offset > 0 && !f.appended {
		f.appended = true
		writer, openErr := os.OpenFile(f.path, os.O_APPEND|os.O_WRONLY, 0)
		if openErr != nil {
			f.t.Fatal(openErr)
		}
		_, writeErr := writer.WriteString(fixtureRequest)
		_ = writer.Close()
		if writeErr != nil {
			f.t.Fatal(writeErr)
		}
	}
	return n, err
}

func TestSameInodeAppendDuringReadPreservesSampleAndNextRefresh(t *testing.T) {
	root, path := sourceFixture(t)
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	if first := s.Read(context.Background()); first.Batch.Availability != activity.Partial {
		t.Fatalf("fixture unavailable: %s", first.Reason)
	}
	s.file = &appendAfterTail{sourceFile: s.file, path: path, t: t}
	during := s.Read(context.Background())
	if during.Batch.Availability != activity.Partial || len(during.Batch.Events) != 2 {
		t.Fatalf("same-inode append stopped bounded sample: %s (%d)", during.Reason, len(during.Batch.Events))
	}
	if next := s.Read(context.Background()); next.Batch.Availability != activity.Partial || len(next.Batch.Events) != 3 {
		t.Fatalf("append not observed on next refresh: %s (%d)", next.Reason, len(next.Batch.Events))
	}
}

func TestUnsafeOrChangedSourcesStopWithoutReplacement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before bool
		change func(*testing.T, string, string)
	}{
		{"final symlink", true, func(t *testing.T, root, path string) {
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".saved", path); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor symlink", true, func(t *testing.T, root, path string) {
			dir := filepath.Join(root, "sessions", "2026")
			if err := os.Rename(dir, dir+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir+".saved", dir); err != nil {
				t.Fatal(err)
			}
		}},
		{"ambiguous", true, func(t *testing.T, root, path string) {
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), "rollout-other-main.jsonl"), []byte(fixtureHeader), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong embedded ID", true, func(t *testing.T, root, path string) {
			if err := os.WriteFile(path, []byte(strings.Replace(fixtureHeader, "main", "side", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"duplicate header", true, func(t *testing.T, root, path string) {
			if err := os.WriteFile(path, []byte(fixtureHeader+fixtureHeader), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"shrink", false, func(t *testing.T, root, path string) {
			if err := os.Truncate(path, int64(len(fixtureHeader))); err != nil {
				t.Fatal(err)
			}
		}},
		{"rotation", false, func(t *testing.T, root, path string) {
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(fixtureHeader+fixtureRequest), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"header rewrite", false, func(t *testing.T, root, path string) {
			if err := os.WriteFile(path, []byte(strings.Replace(fixtureHeader, "SENTINEL_PATH", "REPLACED_PATH", 1)+fixtureRequest), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"same size rewrite", false, func(t *testing.T, root, path string) {
			if err := os.WriteFile(path, []byte(fixtureHeader+strings.Replace(fixtureRequest, "SENTINEL_ARGUMENTS", "REPLACED_ARGUMENTS", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor replacement", false, func(t *testing.T, root, path string) {
			day := filepath.Dir(path)
			if err := os.Rename(day, day+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(day, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(day+".saved", filepath.Base(path)), path); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor symlink after binding", false, func(t *testing.T, root, path string) {
			day := filepath.Dir(path)
			if err := os.Rename(day, day+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(day+".saved", day); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			s := New(Config{SessionID: "main", Store: root})
			defer s.Close()
			if !tc.before {
				if s.Read(context.Background()).Batch.Availability != activity.Partial {
					t.Fatal("fixture unavailable")
				}
			}
			tc.change(t, root, path)
			result := s.Read(context.Background())
			if result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 {
				t.Fatalf("unsafe source accepted: %#v", result)
			}
			if later := s.Read(context.Background()); later.Reason != result.Reason || later.Batch.Availability != activity.Unavailable {
				t.Fatal("stopped source retried")
			}
		})
	}
}

func TestMissingContextAndCancellation(t *testing.T) {
	for _, config := range []Config{{}, {SessionID: "../main", Store: t.TempDir()}, {SessionID: "main", Store: "relative"}} {
		s := New(config)
		if s.Read(context.Background()).Batch.Availability != activity.Unavailable {
			t.Fatal("invalid context accepted")
		}
		s.Close()
	}
	root, _ := sourceFixture(t)
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s.Read(ctx).Reason != "cancelled" {
		t.Fatal("cancel ignored")
	}
	if s.Read(context.Background()).Batch.Availability != activity.Partial {
		t.Fatal("cancel poisoned unbound source")
	}
}

func TestBoundedTailKeepsCompleteRecentEvidence(t *testing.T) {
	root, path := sourceFixture(t)
	data := fixtureHeader + strings.Repeat("x", maxTail+17) + "\n" + fixtureRequest + `{"type":"response_item","payload":`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	result := s.Read(context.Background())
	if result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 || result.Batch.Events[0].Kind != activity.ToolRequest || result.Batch.Events[1].Kind != activity.Gap {
		t.Fatalf("tail fragment affected complete record: %#v", result)
	}
}

func TestHeaderAndLayoutBoundsFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, string, string)
	}{
		{"header byte bound", func(t *testing.T, root, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("x", maxHeader+1)+"\n"+fixtureRequest), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"fourth directory level", func(t *testing.T, root, path string) {
			if err := os.Mkdir(filepath.Join(filepath.Dir(path), "18"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"nondate directory", func(t *testing.T, root, path string) {
			if err := os.Mkdir(filepath.Join(root, "sessions", "main"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			tc.change(t, root, path)
			s := New(Config{SessionID: "main", Store: root})
			defer s.Close()
			if result := s.Read(context.Background()); result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 {
				t.Fatalf("bound accepted: %#v", result)
			}
		})
	}
}

func TestDeclaredCodexHomeReadsOnlySessionsSubtree(t *testing.T) {
	root, _ := sourceFixture(t)
	if err := syscall.Mkfifo(filepath.Join(root, "auth.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-sentinel-config", filepath.Join(root, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-sentinel-cache", filepath.Join(root, "cache", "rollout-test-main.jsonl")); err != nil {
		t.Fatal(err)
	}
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	if result := s.Read(context.Background()); result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 {
		t.Fatalf("declared Codex home lookup failed or inspected sibling canaries: %s", result.Reason)
	}
}

func TestUnrelatedSameDayRolloutDoesNotInvalidateBoundSource(t *testing.T) {
	root, path := sourceFixture(t)
	historical := filepath.Join(root, "sessions", "2025")
	if err := os.Mkdir(historical, 0o700); err != nil {
		t.Fatal(err)
	}
	s := New(Config{SessionID: "main", Store: root})
	defer s.Close()
	if result := s.Read(context.Background()); result.Batch.Availability != activity.Partial {
		t.Fatalf("fixture unavailable: %s", result.Reason)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "rollout-test-side.jsonl"), []byte("SENTINEL_OTHER_SESSION"), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := s.Read(context.Background()); result.Batch.Availability != activity.Partial || len(result.Batch.Events) != 2 {
		t.Fatalf("unrelated same-day rollout invalidated source: %s", result.Reason)
	}
	if err := os.Rename(historical, historical+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-sentinel-history", historical); err != nil {
		t.Fatal(err)
	}
	if result := s.Read(context.Background()); result.Batch.Availability != activity.Partial {
		t.Fatalf("refresh revisited unbound historical directory: %s", result.Reason)
	}
}

func TestStrictOpenRejectsEverySymlinkComponentAndSpecialFiles(t *testing.T) {
	root, path := sourceFixture(t)
	if file, _, reason := checkedOpen(path, false); reason != "" {
		t.Fatalf("regular fixture rejected: %s", reason)
	} else {
		_ = file.Close()
	}
	for _, tc := range []struct{ name, target string }{
		{"final", path}, {"ancestor", filepath.Dir(path)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := filepath.Join(root, tc.name)
			if err := os.Symlink(tc.target, link); err != nil {
				t.Fatal(err)
			}
			if tc.name == "ancestor" {
				link = filepath.Join(link, filepath.Base(path))
			}
			if file, _, reason := checkedOpen(link, false); reason == "" {
				_ = file.Close()
				t.Fatal("symlink followed")
			}
		})
	}
	fifo := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if file, _, reason := checkedOpen(fifo, false); reason == "" {
		_ = file.Close()
		t.Fatal("special file accepted")
	}
}

func TestDeclaredRootCanonicalizationAndOwnerCheck(t *testing.T) {
	root, _ := sourceFixture(t)
	link := filepath.Join(t.TempDir(), "declared-store")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	s := New(Config{SessionID: "main", Store: link})
	defer s.Close()
	if result := s.Read(context.Background()); result.Batch.Availability != activity.Partial {
		t.Fatalf("explicit root canonicalization failed: %s", result.Reason)
	}
	if _, valid := ownedfile.StampOf(syntheticFileInfo{stat: &syscall.Stat_t{Uid: uint32(os.Getuid() + 1)}}); valid {
		t.Fatal("foreign owner accepted")
	}
}

type syntheticFileInfo struct{ stat *syscall.Stat_t }

func (syntheticFileInfo) Name() string       { return "main" }
func (syntheticFileInfo) Size() int64        { return 0 }
func (syntheticFileInfo) Mode() os.FileMode  { return 0o600 }
func (syntheticFileInfo) ModTime() time.Time { return time.Time{} }
func (syntheticFileInfo) IsDir() bool        { return false }
func (info syntheticFileInfo) Sys() any      { return info.stat }

func TestHeaderProbeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name       string
		newline    int
		malformed  bool
		incomplete bool
		want       string
	}{
		{name: "newline at probe last byte", newline: 4095},
		{name: "newline immediately after probe", newline: 4096},
		{name: "newline at maximum", newline: maxHeader},
		{name: "newline over maximum", newline: maxHeader + 1, want: "metadata_header_incomplete"},
		{name: "small incomplete", newline: 100, incomplete: true, want: "metadata_header_incomplete"},
		{name: "large incomplete", newline: 4096, incomplete: true, want: "metadata_header_incomplete"},
		{name: "small malformed", newline: 4095, malformed: true, want: "metadata_header_invalid"},
		{name: "large malformed", newline: 4096, malformed: true, want: "metadata_header_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			header := strings.TrimSuffix(fixtureHeader, "\n")
			if tc.malformed {
				header = strings.Replace(header, `"session_meta"`, `"invalid_meta"`, 1)
			}
			header += strings.Repeat(" ", tc.newline-len(header))
			data := header
			if !tc.incomplete {
				data += "\n" + fixtureRequest
			}
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			source := New(Config{SessionID: "main", Store: root})
			defer source.Close()
			result := source.Read(context.Background())
			if tc.want != "" {
				if result.Reason != tc.want || result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 {
					t.Fatalf("got reason %s, availability %s, events %d", result.Reason, result.Batch.Availability, len(result.Batch.Events))
				}
				if source.Read(context.Background()).Reason != tc.want {
					t.Fatal("failed header did not stop source")
				}
			} else if result.Batch.Availability != activity.Partial || result.Reason != "incomplete_coverage" || len(result.Batch.Events) != 2 || result.Batch.Events[0].Kind != activity.ToolRequest || result.Batch.Events[1].Kind != activity.Gap || source.binding.headerEnd != int64(tc.newline+1) {
				t.Fatalf("valid boundary rejected/misprojected: %s events=%d", result.Reason, len(result.Batch.Events))
			}
		})
	}
}

// Inject header read errors and cancellation without changing the selected source.
type headerReadOverride struct {
	sourceFile
	readAt func([]byte, int64) (int, error)
}

func (f *headerReadOverride) ReadAt(data []byte, off int64) (int, error) { return f.readAt(data, off) }

func TestHeaderProbeReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name, want    string
		failAt        int
		short, cancel bool
	}{
		{name: "probe IO error", want: "source_unavailable", failAt: 1},
		{name: "fallback IO error", want: "source_unavailable", failAt: 2},
		{name: "short probe without newline", want: "metadata_header_incomplete", failAt: 1, short: true},
		{name: "cancel before fallback", want: "cancelled", failAt: 1, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			header := strings.TrimSuffix(fixtureHeader, "\n")
			data := header + strings.Repeat(" ", 4096-len(header)) + "\n" + fixtureRequest
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			source := New(Config{SessionID: "main", Store: root})
			defer source.Close()
			if reason := source.selectSource(context.Background()); reason != "" {
				t.Fatal(reason)
			}
			held := source.file
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			source.file = &headerReadOverride{sourceFile: held, readAt: func(data []byte, off int64) (int, error) {
				calls++
				if calls == tc.failAt {
					if tc.cancel {
						n, err := held.ReadAt(data, off)
						cancel()
						return n, err
					}
					if tc.short {
						return 0, nil
					}
					return 0, io.ErrUnexpectedEOF
				}
				return held.ReadAt(data, off)
			}}
			result := source.Read(ctx)
			if result.Reason != tc.want || result.Batch.Availability != activity.Unavailable || len(result.Batch.Events) != 0 || calls != tc.failAt {
				t.Fatalf("got %s availability=%s events=%d calls=%d", result.Reason, result.Batch.Availability, len(result.Batch.Events), calls)
			}
			if tc.cancel {
				source.file = held
				if retry := source.Read(context.Background()); retry.Batch.Availability != activity.Partial || len(retry.Batch.Events) != 2 {
					t.Fatal("cancellation poisoned source")
				}
			} else if retry := source.Read(context.Background()); retry.Reason != tc.want || calls != tc.failAt {
				t.Fatal("failed source retried IO")
			}
		})
	}
}

func TestSourceTopicProjectionRequiresOptInAndVerifiedMetadata(t *testing.T) {
	const rootMatch = "/code/side-project"
	const header = "{\"type\":\"session_meta\",\"payload\":{\"id\":\"main\",\"cwd\":\"/code/side-project\"}}\n"
	const payload = `{"type":"response_item","payload":{"type":"function_call","name":"read_file","arguments":"{\"path\":\"/code/side-project/internal/overview/session_detail.go\"}"}}` + "\n"
	for _, tc := range []struct {
		name    string
		header  string
		enabled bool
		project string
		want    string
	}{
		{"separate route stays unconfigured", header, false, rootMatch, ""},
		{"verified header", header, true, rootMatch, "internal/overview/session_detail.go"},
		{"missing approved project", header, true, "", "read"},
		{"different approved project", header, true, "/code", "read"},
		{"absent anchor", strings.ReplaceAll(header, rootMatch, ""), true, rootMatch, "read"},
		{"wrong identity", strings.ReplaceAll(header, "main", "side"), true, rootMatch, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := sourceFixture(t)
			if err := os.WriteFile(path, []byte(tc.header+payload), 0o600); err != nil {
				t.Fatal(err)
			}
			source := New(Config{SessionID: "main", Store: root})
			defer source.Close()
			if tc.enabled {
				source.EnableTopicProjection(tc.project)
			}
			result := source.Read(t.Context())
			input := result.TopicInput.Events
			if tc.want == "" {
				if len(input) != 0 {
					t.Fatal("source published disallowed topic input")
				}
				return
			}
			if len(input) != 1 || input[0].Label != tc.want || input[0].Kind != "read" {
				t.Fatalf("unexpected topic projection: %+v", input)
			}
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "TopicInput") || strings.Contains(string(data), "session_detail.go") {
				t.Fatal("topic or target serialized with neutral records")
			}
		})
	}
}
