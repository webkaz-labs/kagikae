package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func candidateCount(n int) *int { return &n }

// The listing's account_choice says, per Claude candidate, how many open
// conversations a global switch may stop; only a count above zero warns with a
// line, and a recorded isolated selection, whose switch the CLI does not check,
// says nothing.
func TestSwitchCandidateNote(t *testing.T) {
	a := testApp()
	for _, tc := range []struct {
		name     string
		row      Account
		isolated bool
		want     string
		line     string
	}{
		{"none", Account{Tool: "claude", AccountChoice: &candidateChoice{Conversations: candidateCount(0)}}, false, "", ""},
		{"one", Account{Tool: "claude", AccountChoice: &candidateChoice{Conversations: candidateCount(1)}}, false, a.text("switchCandidateStop"), a.text("switchCandidateLine")},
		{"several", Account{Tool: "claude", AccountChoice: &candidateChoice{Conversations: candidateCount(3)}}, false, fmt.Sprintf(a.text("switchCandidateStops"), 3), fmt.Sprintf(a.text("switchCandidateLines"), 3)},
		{"more when some are unknown", Account{Tool: "claude", AccountChoice: &candidateChoice{Conversations: candidateCount(2), Unknown: 1}}, false, fmt.Sprintf(a.text("switchCandidateStopsOrMore"), 2), fmt.Sprintf(a.text("switchCandidateLineOrMore"), 2)},
		{"more when the registry is truncated", Account{Tool: "claude", AccountChoice: func() *candidateChoice {
			c := &candidateChoice{Conversations: candidateCount(1)}
			c.Registry.Truncated = true
			return c
		}()}, false, fmt.Sprintf(a.text("switchCandidateStopsOrMore"), 1), fmt.Sprintf(a.text("switchCandidateLineOrMore"), 1)},
		{"not known", Account{Tool: "claude", AccountChoice: &candidateChoice{Unknown: 2}}, false, a.text("switchCandidateUnknown"), ""},
		{"not checked", Account{Tool: "claude"}, false, "", ""},
		{"codex", Account{Tool: "codex", AccountChoice: &candidateChoice{Conversations: candidateCount(1)}}, false, "", ""},
		{"isolated selection", Account{Tool: "claude", AccountChoice: &candidateChoice{Conversations: candidateCount(2)}}, true, "", ""},
		{"isolated selection, not known", Account{Tool: "claude", AccountChoice: &candidateChoice{Unknown: 2}}, true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := switchShared
			if tc.isolated {
				mode = switchIsolated
			}
			setFixtureSwitchSelection(a.Accounts, "claude", "main", mode)
			if got, line := a.switchCandidateNote(tc.row); got != tc.want || line != tc.line {
				t.Fatalf("got %q %q, want %q %q", got, line, tc.want, tc.line)
			}
		})
	}
}

func TestAccountInventoryDecodesTheCandidateCount(t *testing.T) {
	raw := `{"schema_version":1,"accounts":[{"tool":"claude","account":"side","active":false,"credential":"ok","relogin_warning_store":"","account_choice":{"conversations":2,"unknown":1,"registry":{"state":"available","truncated":false},"pairs":[],"approve_command":["kae","approve","claude"]}}],"global_selection":[]}`
	inventory, err := decodeAccountInventory([]byte(raw))
	if err != nil || len(inventory.accounts) != 1 {
		t.Fatalf("decode: %v %+v", err, inventory)
	}
	choice := inventory.accounts[0].AccountChoice
	if choice == nil || choice.Conversations == nil || *choice.Conversations != 2 || choice.Unknown != 1 {
		t.Fatalf("account_choice = %+v", choice)
	}
}

// A Claude row that offers a global switch shows its count as a short warning
// line, and the full sentence in its description and in its switch action; the
// row of the account in effect offers no switch and says nothing.
func TestOverviewCandidateRowsShowTheStopCount(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, view := range []struct {
			name  string
			width int
			prefs ui.Preferences
		}{
			{"default", 450, ui.Preferences{}},
			{"narrow-high-contrast", 360, ui.Preferences{TextScale: 1.5, HighContrast: true}},
		} {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("rendering ran the CLI")
				return runner.ReadResult{}, errRead
			})
			a.Japanese = japanese
			setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
			for i := range a.Accounts {
				if a.Accounts[i].key() == "claude/main" {
					a.Accounts[i].Active, a.Accounts[i].GlobalMode = true, "shared"
				}
				if a.Accounts[i].Tool == "claude" {
					a.Accounts[i].AccountChoice = &candidateChoice{Conversations: candidateCount(2)}
				}
			}
			tt := ui.NewTesterWith(a.View, view.width, 900, ui.TesterOptions{Preferences: view.prefs})
			writeTestPNG(t, os.Getenv("KAE_CLAUDE_STOPS_RENDER_DIR"), fmt.Sprintf("overview-candidates-%s-%s", map[bool]string{false: "en", true: "ja"}[japanese], view.name), tt.Image())
			note := fmt.Sprintf(a.text("switchCandidateStops"), 2)
			line := fmt.Sprintf(a.text("switchCandidateLines"), 2)
			texts := strings.Join(tt.Texts(), "\n")
			if got := strings.Count(texts, line); got != 1 || strings.Contains(texts, note) {
				t.Fatalf("%s japanese=%t: the short line appears %d times, want once (side only), and the full sentence not as text: %q", view.name, japanese, got, tt.Texts())
			}
			described := 0
			for _, node := range tt.AccessAll() {
				if strings.Contains(node.Description, note) {
					described++
				}
			}
			if described != 2 {
				t.Fatalf("%s japanese=%t: %d accessible descriptions carry the full sentence, want 2 (the row and its switch)", view.name, japanese, described)
			}
			side, _ := a.switchAccountTarget("claude/side", false)
			node, ok := tt.AccessByRole(ui.RoleButton, a.quickSwitchActionLabel(side))
			if !ok || !strings.Contains(node.Description, note) {
				t.Fatalf("%s japanese=%t: the switch action does not carry the count: %+v", view.name, japanese, node)
			}
		}
	}
}

// The account table's switch action carries the same count.
func TestAccountTableSwitchActionCarriesTheStopCount(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(func()) {}
	for i := range a.Accounts {
		if a.Accounts[i].key() == "claude/side" {
			a.Accounts[i].AccountChoice = &candidateChoice{Conversations: candidateCount(1), Unknown: 1}
		}
	}
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 1400)
	side, _ := a.switchAccountTarget("claude/side", false)
	node, ok := tt.AccessByRole(ui.RoleButton, a.quickSwitchActionLabel(side))
	if want := fmt.Sprintf(a.text("switchCandidateStopsOrMore"), 1); !ok || !strings.Contains(node.Description, want) {
		t.Fatalf("the account table's switch does not carry %q: %+v", want, node)
	}
}

// In the switch details a waiting conversation that may be stopped at Claude's
// account choice keeps "Waiting for the next request" and adds the reason.
func TestSwitchDetailShowsTheAccountChoiceReason(t *testing.T) {
	rows := `{"session_id":"claude-held","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"pending","reason":"account_choice"}},` +
		`{"session_id":"claude-waiting","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"pending"}}`
	for _, japanese := range []bool{false, true} {
		for _, view := range []struct {
			name  string
			width int
			prefs ui.Preferences
		}{
			{"default", 450, ui.Preferences{}},
			{"narrow-high-contrast", 360, ui.Preferences{TextScale: 1.5, HighContrast: true}},
		} {
			updates := make(chan func(), 4)
			a := testApp()
			a.live = true
			a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON("side", rows))}, nil
			})
			a.Japanese = japanese
			a.Publish = func(fn func()) { updates <- fn }
			a.switchResult = adoptionResult("claude", "pending")
			a.showQuickSwitchOperation()
			receiveUpdate(t, updates)()
			tt := ui.NewTesterWith(func(c *ui.Context) { a.switchOperation(c, false, nil) }, view.width, 1200, ui.TesterOptions{Preferences: view.prefs})
			writeTestPNG(t, os.Getenv("KAE_CLAUDE_STOPS_RENDER_DIR"), fmt.Sprintf("switch-detail-reason-%s-%s", map[bool]string{false: "en", true: "ja"}[japanese], view.name), tt.Image())
			texts := strings.Join(tt.Texts(), "\n")
			if got := strings.Count(texts, a.text("adoptionRow:pending")); got != 2 {
				t.Fatalf("%s japanese=%t: %d waiting rows, want 2: %q", view.name, japanese, got, tt.Texts())
			}
			if got := strings.Count(texts, a.text("adoptionReason:account_choice")); got != 1 {
				t.Fatalf("%s japanese=%t: the reason appears %d times, want once: %q", view.name, japanese, got, tt.Texts())
			}
		}
	}
}
