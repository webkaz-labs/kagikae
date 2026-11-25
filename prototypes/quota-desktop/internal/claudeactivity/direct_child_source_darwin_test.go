package claudeactivity

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

func parentLaunchFixture(tool, actor string) string {
	scope := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	launch := scope + fmt.Sprintf(`,"toolUseResult":{"status":"async_launched","agentId":%q}`, actor)
	return fixtureRecord("assistant", sessionMain, scope, fixtureUse(tool, "Agent", "{}")) +
		fixtureRecord("user", sessionMain, launch, fixtureResult(tool, ""))
}

func actorFixture(actor string) string {
	scope := fmt.Sprintf(`,"cwd":%q,"agentId":%q,"isSidechain":true`, cwdMain, actor)
	return fixtureRecord("assistant", sessionMain, scope, fixtureUse("toolu_child", "Read", "{}")) +
		fixtureRecord("user", sessionMain, scope, fixtureResult("toolu_child", ""))
}

func wideClaudeContextFixture() string {
	return "{\"type\":\"system\",\"context\":\"" + strings.Repeat("x", 192<<10) + "\"}\n"
}

func directChildFixturePath(t *testing.T, parent, actor string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(parent), sessionMain, "subagents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "agent-"+actor+".jsonl")
}

func TestReadSelectedParentPilotReadsOnlySelectedChild(t *testing.T) {
	selection, path := transcriptFixture(t)
	const secondActor = "a456fixture"
	const parentUse = "toolu_fixture_parent"
	firstLaunch := strings.ReplaceAll(parentLaunchFixture(parentUse, childFixtureID),
		`"status":"async_launched"`, `"status":"async_launched","backgroundTaskId":null,"assistantAutoBackgrounded":null`)
	writeTranscriptFixture(t, path, transcriptRecord(sessionMain, cwdMain)+
		firstLaunch+parentLaunchFixture("toolu_fixture_sibling", secondActor))
	batch, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
	children := proof.Children
	if err != nil || batch.Availability != activity.Partial || len(children.LaunchTimes()) != 2 {
		t.Fatal("expected parent projection and two eligible launches before either child file exists", err)
	}
	selectedPath := directChildFixturePath(t, path, secondActor)
	writeTranscriptFixture(t, selectedPath, wideClaudeContextFixture()+actorFixture(secondActor))
	child, err := children.Read(t.Context(), 1)
	if err != nil || child.Availability != activity.Partial || child.Session.Parent == nil ||
		*child.Session.Parent != batch.Session.Ref || len(child.Events) != 2 || child.Events[1].Phase != activity.Finished {
		t.Fatal("selected child's own recorded response or exact parent binding is missing", err)
	}
	writeTranscriptFixture(t, directChildFixturePath(t, path, childFixtureID), actorFixture(childFixtureID))
	if later, err := children.Read(t.Context(), 0); err != nil || len(later.Events) != 0 {
		t.Fatal("a second action reached another child")
	}
}

func TestReadSelectedParentPilotKeepsRecentRowsWithoutGrant(t *testing.T) {
	scope := transcriptRecord(sessionMain, cwdMain) + parentLaunchFixture("toolu_fixture_parent", childFixtureID)
	for _, tc := range []struct{ name, input string }{
		{"bounded recent suffix", strings.Repeat("x", MaxBytes) + "\n" + scope},
		{"competing full-parent launch", scope + parentLaunchFixture("toolu_fixture_conflict", childFixtureID)},
		{"unsafe child component", transcriptRecord(sessionMain, cwdMain) + parentLaunchFixture("toolu_fixture_unsafe", "../outside")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.input)
			batch, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
			children := proof.Children
			if err != nil || batch.Availability != activity.Partial || children != nil {
				t.Fatal("parent rows were lost or an unverified child was selectable", err)
			}
		})
	}
}

func TestReadSelectedParentPilotWideLineInShortTranscript(t *testing.T) {
	launch := parentLaunchFixture("toolu_fixture_parent", childFixtureID)
	wideRecord := func(sessionID string, size int) string {
		return fmt.Sprintf("{\"type\":\"system\",\"sessionId\":%q,\"cwd\":%q,\"padding\":%q}\n", sessionID, cwdMain, strings.Repeat("x", size))
	}
	lineCapPadding := maxVerifiedLineBytes + 1 - len(wideRecord(sessionMain, 0))
	for _, tc := range []struct {
		name, record string
		want         bool
	}{
		{"matching 256 KiB record", wideRecord(sessionMain, 256<<10), true},
		{"conflicting identity in wide record", wideRecord(sessionSide, 256<<10), false},
		{"wide nonobject record", "null" + strings.Repeat(" ", MaxLineBytes) + "\n", false},
		{"narrow nonobject record before wide object", "null\n" + wideRecord(sessionMain, 256<<10), false},
		{"wide nested duplicate key", "{\"type\":\"system\",\"extra\":{\"key\":1,\"key\":2},\"pad\":\"" + strings.Repeat("x", MaxLineBytes) + "\"}\n", false},
		{"record at proof line limit", wideRecord(sessionMain, lineCapPadding), true},
		{"record exceeds proof line limit", wideRecord(sessionMain, lineCapPadding+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.record+launch)
			batch, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
			wantAvailability, wantChoices := activity.Unavailable, 0
			if tc.want {
				wantAvailability, wantChoices = activity.Partial, 1
			}
			if err != nil || batch.Availability != wantAvailability || len(proof.Children.LaunchTimes()) != wantChoices {
				t.Fatalf("parent availability=%v, child choices=%d, want %v and %d; %v",
					batch.Availability, len(proof.Children.LaunchTimes()), wantAvailability, wantChoices, err)
			}
			parentOnly, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
			if err != nil || !reflect.DeepEqual(parentOnly, batch) {
				t.Fatal("returning to the parent without a child grant changed its projection", err)
			}
		})
	}
}

func TestCancelledParentPilotCannotPublishAChildLink(t *testing.T) {
	selection, path := transcriptFixture(t)
	scope := transcriptRecord(sessionMain, cwdMain) + parentLaunchFixture("toolu_fixture_parent", childFixtureID)
	writeTranscriptFixture(t, path, strings.Repeat("x", MaxBytes)+"\n"+scope)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	published := false
	batch, proof, err := ReadSelectedParentPilot(ctx, selection, observedAt, func(recent activity.Batch) bool {
		published = len(recent.Events) > 0
		cancel()
		return true
	})
	if !published || !errors.Is(err, context.Canceled) || batch.Availability != activity.Unavailable ||
		len(batch.Events) != 0 || proof.Children != nil || proof.SizeLimited {
		t.Fatalf("cancelled parent proof retained a batch or grant: %+v, %+v, %v", batch, proof, err)
	}
}

func TestDirectChildSelectionRejectsUnsafeRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string, string)
		cancel  bool
		wantErr error
	}{
		{"parent replaced", func(t *testing.T, parent, child string) {
			info, err := os.Stat(parent)
			if err != nil {
				t.Fatal(err)
			}
			writeTranscriptFixture(t, parent, strings.Repeat("x", int(info.Size())))
			writeTranscriptFixture(t, child, actorFixture(childFixtureID))
		}, false, ErrParentChanged},
		{"parent appended", func(t *testing.T, parent, child string) {
			data, err := os.ReadFile(parent)
			if err != nil {
				t.Fatal(err)
			}
			writeTranscriptFixture(t, parent, string(data)+parentLaunchFixture("toolu_fixture_new", "a456fixture"))
			writeTranscriptFixture(t, child, actorFixture(childFixtureID))
		}, false, ErrParentChanged},
		{"missing child", func(_ *testing.T, _, _ string) {}, false, nil},
		{"symlink child", func(t *testing.T, _, child string) {
			target := child + ".fixture"
			writeTranscriptFixture(t, target, actorFixture(childFixtureID))
			if err := os.Symlink(target, child); err != nil {
				t.Fatal(err)
			}
		}, false, nil},
		{"different actor", func(t *testing.T, _, child string) {
			writeTranscriptFixture(t, child, actorFixture("a456fixture"))
		}, false, nil},
		{"oversized child", func(t *testing.T, _, child string) {
			writeTranscriptFixture(t, child, strings.Repeat("x", MaxBytes+1)+actorFixture(childFixtureID))
		}, false, nil},
		{"short invalid frame mixed with a wide child record", func(t *testing.T, _, child string) {
			writeTranscriptFixture(t, child, "null\n"+wideClaudeContextFixture()+actorFixture(childFixtureID))
		}, false, nil},
		{"canceled selection", func(t *testing.T, _, child string) {
			writeTranscriptFixture(t, child, actorFixture(childFixtureID))
		}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, parent := transcriptFixture(t)
			writeTranscriptFixture(t, parent, parentLaunchFixture("toolu_fixture_parent", childFixtureID))
			_, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
			children := proof.Children
			if err != nil || len(children.LaunchTimes()) != 1 {
				t.Fatal("wanted one verified parent link", err)
			}
			childPath := directChildFixturePath(t, parent, childFixtureID)
			tc.prepare(t, parent, childPath)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			if child, err := children.Read(ctx, 0); err != tc.wantErr || len(child.Events) != 0 {
				t.Fatalf("unsafe or canceled read returned %d records and %v, want no records and %v", len(child.Events), err, tc.wantErr)
			}
			if !children.attempted.Load() {
				t.Fatal("explicit selection did not consume its attempt")
			}
		})
	}
}

func TestDirectChildSelectionRechecksParentDuringRead(t *testing.T) {
	for _, tc := range []struct {
		name      string
		childOpen int
		readChild bool
	}{
		{"after opening child", 1, false},
		{"after reading child", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, parent := transcriptFixture(t)
			writeTranscriptFixture(t, parent, parentLaunchFixture("toolu_fixture_parent", childFixtureID))
			_, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
			if err != nil || len(proof.Children.LaunchTimes()) != 1 {
				t.Fatal("could not establish the original delegation", err)
			}
			childPath := directChildFixturePath(t, parent, childFixtureID)
			fixture := actorFixture(childFixtureID)
			writeTranscriptFixture(t, childPath, fixture)
			var witness *os.File
			var childOpens int
			open := func(path string, directory bool) (*os.File, ownedfile.Stamp, bool) {
				file, stamp, ok := ownedfile.Open(path, directory)
				if !ok || path != childPath {
					return file, stamp, ok
				}
				childOpens++
				if childOpens == 1 {
					// A duplicate descriptor shares the position even after Read closes its copy.
					fd, err := syscall.Dup(int(file.Fd()))
					if err != nil {
						file.Close()
						t.Fatal(err)
					}
					witness = os.NewFile(uintptr(fd), "child-offset")
					t.Cleanup(func() { witness.Close() })
				}
				if childOpens == tc.childOpen {
					writeTranscriptFixture(t, parent, parentLaunchFixture("toolu_fixture_other", "a456fixture"))
				}
				return file, stamp, ok
			}
			batch, err := proof.Children.read(t.Context(), 0, open)
			if err != ErrParentChanged || len(batch.Events) != 0 || witness == nil {
				t.Fatalf("parent change returned %d child records, error %v, observed open %v", len(batch.Events), err, witness != nil)
			}
			var wantOffset int64
			if tc.readChild {
				wantOffset = int64(len(fixture))
			}
			if got, err := witness.Seek(0, io.SeekCurrent); err != nil || got != wantOffset {
				t.Fatalf("child bytes read = %d, want %d: %v", got, wantOffset, err)
			}
		})
	}
}

func TestReadSelectedParentPilotWithholdsContradictoryClaim(t *testing.T) {
	for _, tc := range []struct {
		name, status string
	}{
		{"interrupted launch", `"status":"async_launched","interrupted":true`},
		{"interrupted launch with mistyped background task", `"status":"async_launched","interrupted":true,"backgroundTaskId":42`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, parent := transcriptFixture(t)
			usable := parentLaunchFixture("toolu_fixture_parent", childFixtureID)
			competing := parentLaunchFixture("toolu_fixture_other", childFixtureID)
			competing = strings.ReplaceAll(competing, `"status":"async_launched"`, tc.status)
			writeTranscriptFixture(t, parent, usable+competing)
			batch, proof, err := ReadSelectedParentPilot(t.Context(), selection, observedAt, nil)
			children := proof.Children
			if err != nil {
				t.Fatal(err)
			}
			if len(children.LaunchTimes()) != 0 {
				t.Fatalf("contradictory response for the same actor authorized %d child attempt(s)", len(children.LaunchTimes()))
			}
			ordinary, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
			if err != nil || !reflect.DeepEqual(batch, ordinary) {
				t.Fatal("child claim collection changed the ordinary parent projection", err)
			}
		})
	}
}
