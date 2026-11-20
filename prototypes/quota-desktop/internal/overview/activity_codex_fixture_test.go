package overview

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func TestCodexMetadataFixtureStatesAndHierarchy(t *testing.T) {
	threads := []struct {
		id, parent  string
		name, state [2]string
	}{
		{"main-thread", "", [2]string{"main-app / Input validation", "main-app / 入力検証"}, [2]string{"Waiting for user input", "ユーザーの入力待ち"}},
		{"implementation-thread", "main-thread", [2]string{"Implementation", "実装"}, [2]string{"Active", "活動中"}},
		{"review-thread", "main-thread", [2]string{"Review", "レビュー"}, [2]string{"Idle", "待機中"}},
		{"tests-thread", "implementation-thread", [2]string{"Tests", "テスト"}, [2]string{"System error", "システムエラー"}},
	}
	for language, name := range []string{"english", "japanese"} {
		t.Run(name, func(t *testing.T) {
			batches := codexMetadataFixtureBatches(language == 1)
			if len(batches) != len(threads) {
				t.Fatalf("got %d batches, want %d", len(batches), len(threads))
			}
			for i, want := range threads {
				batch := batches[i]
				ref := activity.SessionRef{Source: "fictional", Kind: "thread", ID: want.id}
				session := activity.Session{Ref: ref, Tool: "codex", Name: want.name[language]}
				if want.parent != "" {
					parent := ref
					parent.ID = want.parent
					session.Parent = &parent
				}
				if !reflect.DeepEqual(batch.Session, session) || batch.Availability != activity.Available || batch.ObservedAt.IsZero() {
					t.Fatalf("%s batch has unexpected metadata: %+v", want.id, batch)
				}
				if !slices.Equal(batch.Events, []activity.Event{{ID: "state", Kind: activity.SessionState, ObservedAt: batch.ObservedAt, Label: want.state[language]}}) {
					t.Fatalf("%s events = %+v, want only the state observation", want.id, batch.Events)
				}
			}
			groups, ok := groupActivitySessions(projectCodexMetadataFixtureBatches(t, batches))
			if !ok || len(groups) != 1 || len(groups[0].children) != 2 || len(groups[0].children[0].children) != 1 || len(groups[0].children[1].children) != 0 {
				t.Fatalf("want a root, two children and one grandchild, got %+v", groups)
			}
			trail := activitySessionTrail(groups, batches[3].Session.Ref, nil)
			if len(trail) != 3 || trail[0].Ref.ID != "main-thread" || trail[1].Ref.ID != "implementation-thread" || trail[2].Ref.ID != "tests-thread" || groups[0].children[1].projection.Session.Ref.ID != "review-thread" {
				t.Fatalf("unexpected grandchild trail %+v or sibling %+v", trail, groups[0].children[1])
			}
		})
	}
}

func TestCodexMetadataFixtureDoesNotProjectConversation(t *testing.T) {
	raw := strings.Replace(codexMetadataFixtureJSON, `"turns":[]`, `"turns":[{"id":"fixture-turn-canary","items":[{"type":"agentMessage","text":"fixture-message-canary"}]}]`, 1)
	baseline := codexMetadataFixtureBatches(false)
	if got := projectCodexMetadataFixture(raw, false); len(baseline) == 0 || !reflect.DeepEqual(got, baseline) {
		t.Fatalf("unexpected projection with message data: %+v", got)
	}
}

func TestCodexMetadataFixtureParentIdentity(t *testing.T) {
	const parent = `"parentThreadId":"main-thread",`
	for _, tt := range []struct {
		name, replacement string
	}{
		{"omitted", ""},
		{"unknown exact ID", `"parentThreadId":"main",`},
		{"self link", `"parentThreadId":"implementation-thread",`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := strings.Replace(codexMetadataFixtureJSON, parent, tt.replacement, 1)
			groups, ok := groupActivitySessions(projectCodexMetadataFixtureBatches(t, projectCodexMetadataFixture(raw, false)))
			if !ok || len(groups) < 2 || groups[0].projection.Session.Ref.ID != "main-thread" || len(groups[0].children) != 1 || groups[0].children[0].projection.Session.Ref.ID != "review-thread" {
				t.Fatalf("invalid link affected the existing parent: %+v", groups)
			}
			if !slices.ContainsFunc(groups, func(g activitySessionGroup) bool { return g.projection.Session.Ref.ID == "implementation-thread" }) {
				t.Fatalf("unlinked implementation should be a root: %+v", groups)
			}
		})
	}
	t.Run("invalid parent type", func(t *testing.T) {
		raw := strings.Replace(codexMetadataFixtureJSON, parent, `"parentThreadId":42,`, 1)
		if got := projectCodexMetadataFixture(raw, false); len(got) != 0 {
			t.Fatalf("malformed parent link yielded batches: %+v", got)
		}
	})
	t.Run("duplicate thread ID", func(t *testing.T) {
		raw := strings.Replace(codexMetadataFixtureJSON, `"id":"review-thread"`, `"id":"implementation-thread"`, 1)
		batches := projectCodexMetadataFixture(raw, false)
		if groups, ok := groupActivitySessions(projectCodexMetadataFixtureBatches(t, batches)); ok || len(groups) != 0 {
			t.Fatalf("duplicate thread ID yielded groups: %+v", groups)
		}
	})
}

func projectCodexMetadataFixtureBatches(t *testing.T, batches []activity.Batch) []activity.Projection {
	t.Helper()
	projections := make([]activity.Projection, 0, len(batches))
	for _, batch := range batches {
		projection, err := activity.Project(batch.Session.Ref, batch)
		if err != nil {
			t.Fatal(err)
		}
		projections = append(projections, projection)
	}
	return projections
}
