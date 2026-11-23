package claudeactivity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

const selectedProject = "-fictional-side-project"

func transcriptFixture(t *testing.T) (FileSelection, string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "config")
	selection := FileSelection{ConfigRoot: root, ProjectComponent: selectedProject, SessionID: sessionMain, LaunchCWD: cwdMain}
	project := filepath.Join(root, "projects", selectedProject)
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	return selection, filepath.Join(project, sessionMain+".jsonl")
}

func transcriptRecord(session, cwd string) string {
	return fixtureRecord("assistant", session, fmt.Sprintf(`,"cwd":%q`, cwd),
		fixtureUse("toolu_main", "Read", `{"file_path":"/fictional/side-project/docs/guide.md","ignored":"SYNTHETIC_PRIVATE_TEXT"}`))
}

func writeTranscriptFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantUnavailableFile(t *testing.T, selection FileSelection, wantErr error) {
	t.Helper()
	batch, err := ReadSelectedFile(selection, observedAt)
	if err != wantErr || batch.Session.Ref.ID != sessionMain || batch.Availability != activity.Unavailable || len(batch.Events) != 0 {
		t.Fatalf("wanted unavailable selected history, got %+v, %v", batch, err)
	}
}

func TestReadSelectedFile(t *testing.T) {
	t.Parallel()
	selection, path := transcriptFixture(t)
	writeTranscriptFixture(t, path, transcriptRecord(sessionMain, cwdMain))
	batch, err := ReadSelectedFile(selection, observedAt)
	if err != nil || batch.Session.Ref.ID != sessionMain || batch.Availability != activity.Partial || len(batch.Events) != 1 {
		t.Fatalf("wanted one selected event, got %+v, %v", batch, err)
	}
	event := batch.Events[0]
	if event.Kind != activity.Action || event.Operation != activity.Read || event.Phase != activity.Started || event.Label != "docs/guide.md" {
		t.Fatalf("wanted the redacted read action, got %+v", event)
	}

	selection.ProjectComponent = "-fictional-main-project"
	wantUnavailableFile(t, selection, nil)
	selection.ProjectComponent = "../projects/" + selectedProject
	wantUnavailableFile(t, selection, errSelection)
}

func TestReadSelectedFileRefusesUnboundOrIncompleteTranscript(t *testing.T) {
	t.Parallel()
	good := transcriptRecord(sessionMain, cwdMain)
	padding := `{"type":"system","padding":"` + strings.Repeat("x", 4096) + "\"}\n"
	for _, tc := range []struct{ name, data string }{
		{"conflicting UUID", good + transcriptRecord(sessionSide, cwdMain)},
		{"mismatched launch directory", transcriptRecord(sessionMain, "/fictional/main-app")},
		{"over byte limit with a valid recent record", strings.Repeat(padding, MaxBytes/len(padding)+1) + good},
		{"unfinished record", good + `{"type":"assistant"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.data)
			wantUnavailableFile(t, selection, nil)
		})
	}
}

func TestReadSelectedFileWithRecentKeepsTheExactBinding(t *testing.T) {
	t.Parallel()
	selection, path := transcriptFixture(t)
	use := transcriptRecord(sessionMain, cwdMain)
	response := fixtureRecord("user", sessionMain, fmt.Sprintf(`,"cwd":%q`, cwdMain), fixtureResult("toolu_main", ""))
	writeTranscriptFixture(t, path, strings.Repeat("x", MaxBytes)+"\n"+use+response)
	wantUnavailableFile(t, selection, nil)
	batch, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
	if err != nil || batch.Availability != activity.Partial || len(batch.Events) != 2 ||
		batch.Events[0].ID != fmt.Sprintf("claude-recent-%d-0", MaxBytes+1) || batch.Events[1].Phase != activity.Finished ||
		batch.Events[1].ActionID != batch.Events[0].ID {
		t.Fatalf("expected the recent matched pair: %+v, err=%v", batch, err)
	}
	selection.LaunchCWD = "/fictional/main-app"
	batch, err = ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
	if err != nil || batch.Availability != activity.Unavailable || len(batch.Events) != 0 {
		t.Fatalf("wrong launch directory projected activity: %+v, err=%v", batch, err)
	}
}

func TestCancelledParentReadDiscardsRecords(t *testing.T) {
	selection, path := transcriptFixture(t)
	writeTranscriptFixture(t, path, transcriptRecord(sessionMain, cwdMain))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	batch, err := ReadSelectedFileWithRecent(ctx, selection, observedAt)
	if !errors.Is(err, context.Canceled) || batch.Availability != activity.Unavailable || len(batch.Events) != 0 {
		t.Fatalf("cancelled read returned activity: %+v, %v", batch, err)
	}
}

func TestReadSelectedStandaloneFileHandlesOversizedRecordsInSmallTranscript(t *testing.T) {
	t.Parallel()
	scope := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	use := fixtureRecord("assistant", sessionMain, scope, fixtureUse("toolu_main", "Bash", `{"command":"pwd"}`))
	response := fixtureRecord("user", sessionMain, scope, fixtureResult("toolu_main", ""))
	longRecord := func(session string) string {
		return fmt.Sprintf("{\"type\":\"system\",\"sessionId\":%q,\"cwd\":%q,\"data\":%q}\n", session, cwdMain, strings.Repeat("x", MaxLineBytes))
	}
	for _, tc := range []struct {
		name, input string
		events      int
	}{
		{"matching oversized record", longRecord(sessionMain) + use + response, 2},
		{"conflicting oversized record", longRecord(sessionSide) + use + response, 0},
		{"incomplete transcript", longRecord(sessionMain) + use + strings.TrimSuffix(response, "\n"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.input)
			batch, err := ReadSelectedStandaloneFile(t.Context(), selection, observedAt)
			if err != nil || len(batch.Events) != tc.events {
				t.Fatalf("events=%d, wanted %d; %v", len(batch.Events), tc.events, err)
			}
			if tc.events == 0 && batch.Availability != activity.Unavailable {
				t.Fatal("unsafe input did not remain unavailable")
			}
			if tc.events == 2 && (batch.Availability != activity.Partial || batch.Events[0].Operation != activity.Command ||
				batch.Events[1].Phase != activity.Finished || batch.Events[1].ActionID != batch.Events[0].ID) {
				t.Fatal("matching command and result did not survive the oversized record")
			}
			if tc.events == 2 {
				herdr, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
				if err != nil || herdr.Availability != activity.Unavailable || len(herdr.Events) != 0 {
					t.Fatal("the standalone fallback changed the Herdr parent-only reader")
				}
			}
		})
	}
}

func TestReadSelectedParentDoesNotAttributeOtherActionsOrAmbiguousResults(t *testing.T) {
	t.Parallel()
	scope := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	parent := fixtureRecord("assistant", sessionMain, scope, fixtureUse("toolu_parent", "Read", "{}"))
	malformed := fixtureRecord("assistant", sessionMain, scope, `[{"type":"tool_use","id":"toolu_parent","name":"Bash"}]`)
	result := fixtureRecord("user", sessionMain, scope, fixtureResult("toolu_parent", `,"is_error":true`))
	actorScope := scope + `,"agentId":"a123fixture"`
	other := fixtureRecord("assistant", sessionMain, actorScope, fixtureUse("toolu_actor", "Bash", "{}"))
	otherResult := fixtureRecord("user", sessionMain, actorScope, fixtureResult("toolu_actor", `,"is_error":true`))
	for _, tc := range []struct{ name, prefix string }{
		{"complete", ""},
		{"recent", strings.Repeat("x", MaxBytes) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.prefix+parent+malformed+result+other+otherResult)
			batch, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
			if err != nil || batch.Availability != activity.Partial || len(batch.Events) != 1 {
				t.Fatalf("wanted one parent start: %+v, %v", batch, err)
			}
			if event := batch.Events[0]; event.Operation != activity.Read || event.Phase != activity.Started || event.Result != nil {
				t.Fatalf("wanted an unpaired parent read: %+v", event)
			}
		})
	}
}

func TestReadSelectedFileRefusesSymlinks(t *testing.T) {
	t.Parallel()
	for _, location := range []string{"leaf", "project", "projects", "root"} {
		t.Run(location, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, transcriptRecord(sessionMain, cwdMain))
			link := path
			switch location {
			case "project":
				link = filepath.Dir(path)
			case "projects":
				link = filepath.Dir(filepath.Dir(path))
			case "root":
				link = selection.ConfigRoot
			}
			target := link + "-real"
			if err := os.Rename(link, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(target), link); err != nil {
				t.Fatal(err)
			}
			wantUnavailableFile(t, selection, nil)
		})
	}
}

func TestReadSelectedFileRefusesFIFO(t *testing.T) {
	t.Parallel()
	selection, path := transcriptFixture(t)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	wantUnavailableFile(t, selection, nil)
}

func TestTranscriptStampDistinguishesChangesFromMissingEvidence(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"same-size rewrite with restored mtime", "same-inode append", "replacement", "missing path"} {
		t.Run(mutation, func(t *testing.T) {
			_, path := transcriptFixture(t)
			good := transcriptRecord(sessionMain, cwdMain)
			writeTranscriptFixture(t, path, good)
			oldTime := time.Unix(1, 0)
			if err := os.Chtimes(path, oldTime, oldTime); err != nil {
				t.Fatal(err)
			}
			file, stamp, ok := ownedfile.Open(path, false)
			if !ok {
				t.Fatal("could not open the fixture transcript")
			}
			defer file.Close()
			if checkTranscriptStamp(file, path, stamp, ownedfile.Open) != transcriptMatch {
				t.Fatal("rejected unchanged transcript")
			}

			want := transcriptChanged
			switch mutation {
			case "same-size rewrite with restored mtime":
				writeTranscriptFixture(t, path, strings.Replace(good, "guide.md", "other.md", 1))
				if err := os.Chtimes(path, oldTime, oldTime); err != nil {
					t.Fatal(err)
				}
			case "same-inode append":
				writer, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, writeErr := writer.WriteString(good)
				if closeErr := writer.Close(); writeErr != nil || closeErr != nil {
					t.Fatalf("append failed: %v, close: %v", writeErr, closeErr)
				}
			case "replacement":
				replacement := path + "-replacement"
				writeTranscriptFixture(t, replacement, good)
				if err := os.Rename(replacement, path); err != nil {
					t.Fatal(err)
				}
			case "missing path":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				want = transcriptUnverified
			}
			if got := checkTranscriptStamp(file, path, stamp, ownedfile.Open); got != want {
				t.Fatalf("transcript state = %v, want %v", got, want)
			}
		})
	}
}
