package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// Every Codex turn refusal names its next step in both languages: retry, or
// the same command with --no-restart and what that leaves on the daemon.
func TestCodexTurnRefusalsNameTheNoRestartSwitch(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	for _, tc := range []struct {
		err    error
		reason string
		retry  bool
	}{
		{codexTurnUnavailable(), constants.CodexTurnStatusUnavailable, true},
		{codexTurnStartedError(), constants.CodexTurnStarted, true},
		{codexTurnWaitError(expired), constants.CodexTurnWaitTimeout, true},
		{codexTurnWaitError(canceled), constants.CodexTurnWaitCanceled, false},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			var ce *cmdError
			if !errors.As(tc.err, &ce) || ce.reason != tc.reason || ce.exit != constants.ExitUnsafeRefused {
				t.Fatalf("unexpected refusal %v", tc.err)
			}
			english := l10n.Render(tc.err)
			if !strings.HasSuffix(english, "To switch now, run the same command with --no-restart; the managed daemon and the ChatGPT app keep running, and their sessions keep the previous account until they restart.") ||
				strings.Contains(english, "Retry") != tc.retry {
				t.Fatalf("English refusal lost its next step: %s", english)
			}
			l10n.Set(l10n.Japanese)
			defer l10n.Set(l10n.English)
			japanese := l10n.Render(tc.err)
			if !strings.HasSuffix(japanese, "今すぐ切り替えるには、同じコマンドに --no-restart を付けて実行してください。管理デーモンと ChatGPT アプリはそのまま動き、そのセッションは再起動するまで元のアカウントのままです。") ||
				strings.Contains(japanese, "再試行") != tc.retry {
				t.Fatalf("Japanese refusal lost its next step: %s", japanese)
			}
		})
	}
}
