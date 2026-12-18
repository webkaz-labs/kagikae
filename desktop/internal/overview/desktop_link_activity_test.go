package overview

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
)

func TestDesktopLinkManagementJourney(t *testing.T) {
	const first = "codex://threads/11111111-1111-4111-8111-111111111111"
	const second = "codex://threads/22222222-2222-4222-8222-222222222222"
	firstThread, _ := currentactivity.ParseDesktopLink(first)
	secondThread, _ := currentactivity.ParseDesktopLink(second)
	for _, connected := range []bool{false, true} {
		name := "standalone"
		if connected {
			name = "CLI-connected"
		}
		t.Run(name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.cliIntent = connected
			a.setSessionTool("codex")
			a.setManagementSection(managementSessions)
			queue := make(chan func(), 2)
			var selections []currentactivity.DesktopThread
			closed := 0
			a.ConfigureDesktopLinkActivity(func(thread currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func()) {
				selections = append(selections, thread)
				return func(context.Context) currentactivity.Result {
					if thread == firstThread {
						result := currentFixture()
						result.WorkingDirectory = "/code/side-project"
						return result
					}
					return currentactivity.Result{Batch: activity.Batch{Availability: activity.Unavailable}, Reason: "session_identity_mismatch"}
				}, func() { closed++ }
			}, func(fn func()) { queue <- fn })
			if connected {
				// No connection is used by the link action.
				a.Reader = &Reader{}
			}
			tt := ui.NewTester(a.ManagementView, 560, 650)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			field := a.text("desktopLinkField")
			paste := func(link string) {
				t.Helper()
				click(field)
				tt.Type(link)
			}
			if !tt.HasText(a.text("desktopLinkHelp")) || len(selections) != 0 {
				t.Fatal("link view lacked shortcut help or opened a source automatically")
			}
			paste("https://chatgpt.com/share/11111111-1111-4111-8111-111111111111")
			click(a.text("desktopLinkOpen"))
			tt.Frame()
			if !tt.HasText(a.text("desktopLinkInvalid")) || a.desktopLink.link != "" || len(selections) != 0 {
				t.Fatal("invalid link activated a source or was retained")
			}
			paste(first)
			if len(selections) != 0 {
				t.Fatal("typing activated a source")
			}
			tt.Key(0, ui.KeyEnter)
			receiveUpdate(t, queue)()
			tt.Frame()
			if !tt.HasText("Saved Codex activity") || !tt.HasText("Saved records for the selected Codex chat") || !tt.HasText("side-project") ||
				!tt.Focused("Back to sessions") || a.desktopLink.link != "" || a.sessionActivity.AcceptsCurrentWorkName() {
				t.Fatal("selected source was not presented with its own copy and Back focus", tt.Texts())
			}
			for _, forbidden := range []string{first, "launching Codex", "Generate AI", a.text("managementDemo"), a.text("managementDemoAccounts")} {
				if strings.Contains(strings.Join(tt.Texts(), " "), forbidden) {
					t.Fatalf("unexpected text in selected source view: %q", forbidden)
				}
			}
			click("Back to sessions")
			tt.Frame()
			if closed != 1 || !tt.Focused(field) || tt.HasText("side-project") || a.sessionActivity != nil {
				t.Fatal("Back did not dispose of the selected source and restore field focus", tt.Texts())
			}
			paste(second)
			click(a.text("desktopLinkOpen"))
			receiveUpdate(t, queue)()
			tt.Frame()
			if !tt.HasText("Saved records could not be verified for this link. Return to sessions to try again.") || tt.HasText("side-project") ||
				tt.HasText("Observation unavailable") ||
				!reflect.DeepEqual(selections, []currentactivity.DesktopThread{firstThread, secondThread}) {
				t.Fatal("unverified link selected another source or retained previous records", tt.Texts())
			}
			a.HideManagement()
			tt.Frame()
			if closed != 2 || a.sessionActivity != nil {
				t.Fatal("hiding Management retained the selected source")
			}
			paste(first)
			tt.Key(0, ui.KeyBackspace)
			a.HideManagement()
			if a.desktopLink.link != "" || len(selections) != 2 {
				t.Fatal("hiding Management retained or opened an unsubmitted link")
			}
			tt.Frame()
			click(field)
			tt.Key(ui.Cmd, ui.KeyZ)
			if a.desktopLink.link != "" {
				t.Fatal("undo recovered a cleared link")
			}
		})
	}
}

func TestDesktopLinkStandaloneEntryNotices(t *testing.T) {
	for _, tc := range []struct {
		locale                  string
		accounts, listing, open string
		oldAccounts, oldListing string
	}{
		{
			"en", "Account data is fictional.", "Listing sessions on the CLI-managed server requires a CLI connection.", "Open saved records",
			"Synthetic preview. No account or filesystem changes.", "Connect to the CLI to read existing Codex sessions.",
		},
		{
			"ja", "アカウントのデータは架空です。", "CLI 管理サーバーのセッション一覧を取得するには CLI 接続が必要です。", "保存記録を開く",
			"架空データの試作です。アカウントやファイルは変更しません。", "起動済みの Codex セッションを取得するには CLI 接続が必要です。",
		},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			a := desktopLinkEntryApp(t, tc.locale == "ja")
			tt := ui.NewTester(a.ManagementView, 560, 650)
			tt.SetLocale(tc.locale)
			if !tt.HasText(tc.accounts) || !tt.HasText(tc.listing) || !tt.HasText(tc.open) ||
				tt.HasText(tc.oldAccounts) || tt.HasText(tc.oldListing) {
				t.Fatal("standalone notices obscure the independent link entry", tt.Texts())
			}
		})
	}
}

// desktopLinkEntryApp is the demo app on the Codex sessions page with the
// Codex chat link entry configured; rendering it must not open a source.
func desktopLinkEntryApp(t *testing.T, japanese bool) *App {
	t.Helper()
	a := New(japanese)
	t.Cleanup(a.Close)
	a.setSessionTool("codex")
	a.setManagementSection(managementSessions)
	a.ConfigureDesktopLinkActivity(func(currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func()) {
		t.Fatal("rendering the link control opened a source")
		return nil, nil
	}, func(func()) {})
	return a
}
