package overview

import (
	"fmt"
	"testing"
	"time"
)

// Contract: docs/CLI.md § Watch stream lists the unavailable reasons the
// watch reports by default and the tool each applies to.
var unavailableReasonCases = []struct {
	reason, icon, en, ja string
	tools                []string // tools that may carry it
}{
	{"saved_access_token_expired", "", "", "", []string{"claude", "codex"}},
	{"saved_credential_unreadable", "", "", "", []string{"claude", "codex"}},
	{"saved_credential_missing", "info", "No saved quota credential", "利用枠取得用の保存済み認証情報がありません", []string{"claude", "codex"}},
	{"saved_credential_unusable", "info", "Saved quota credential formed no request", "保存済み認証情報から利用枠を取得できません", []string{"claude", "codex"}},
	{"capture_unverified", "info", "Could not confirm the saved login", "保存済みログインを確認できません", nil},
	{"usage_cache_unreadable", "info", "Usage cache unreadable; requests paused", "利用枠キャッシュを読めないため取得を停止中", nil},
	{"quota_source_unsupported", "info", "No quota source for this tool", "このツールの利用枠の取得元はありません", nil},
	{"no_quota_windows", "info", "Provider returned no quota windows", "提供元が利用枠を返しませんでした", []string{"claude"}},
	{"claude_store_disabled", "info", "Managed login source is off", "管理ログイン経由の取得は無効です", []string{"claude"}},
	{"claude_store_login_unavailable", "info", "No verified managed login", "確認済みの管理ログインがありません", []string{"claude"}},
	{"claude_store_read_busy", "refresh", "An earlier quota read is still running", "前回の利用枠取得がまだ実行中です", []string{"claude"}},
	{"claude_store_login_busy", "refresh", "Re-login or restore in progress", "再ログインまたは復元の実行中です", []string{"claude"}},
	{"claude_store_owner_mismatch", "info", "Managed login belongs to another account", "管理ログインが別のアカウントのものです", []string{"claude"}},
	{"claude_store_keychain_unverified", "info", "Could not verify the login Keychain item", "ログインのキーチェーン項目を確認できません", []string{"claude"}},
	{"claude_store_client_unavailable", "info", "Claude Code unavailable or unsupported", "Claude Code が無いか、未対応の版です", []string{"claude"}},
	{"claude_store_client_timeout", "info", "Claude Code did not answer in time", "Claude Code が時間内に応答しませんでした", []string{"claude"}},
	{"claude_store_deferred", "refresh", "Deferred to the next update", "次回の更新に回しました", []string{"claude"}},
	{"claude_store_not_started", "info", "Quota read could not start", "利用枠の取得を開始できませんでした", []string{"claude"}},
}

func reasonSnapshot(tool, state, reason string) []byte {
	extra := ""
	if reason == "saved_credential_unreadable" {
		extra = `"quota_generation":"2026-11-16T22:00:00Z",`
	}
	return []byte(fmt.Sprintf(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:00Z","selection_state":"unknown","accounts":[{"tool":%q,"account":"alt","state":%q,"unavailable_reason":%q,%s"forecasts":[]}]}`, tool, state, reason, extra))
}

func TestDecodeUnavailableReasonTable(t *testing.T) {
	for _, tc := range unavailableReasonCases {
		allowed := tc.tools
		if allowed == nil {
			allowed = []string{"claude", "codex", "cursor", "copilot"}
		}
		for _, tool := range allowed {
			if _, err := decodeQuota(reasonSnapshot(tool, "unavailable", tc.reason)); err != nil {
				t.Errorf("%s/%s rejected: %v", tool, tc.reason, err)
			}
		}
		if tc.tools != nil {
			if _, err := decodeQuota(reasonSnapshot("cursor", "unavailable", tc.reason)); err == nil {
				t.Errorf("%s accepted on cursor", tc.reason)
			}
		}
		if tc.reason != "saved_access_token_expired" && tc.reason != "saved_credential_unreadable" {
			if _, err := decodeQuota(reasonSnapshot("claude", "request_failed", tc.reason)); err == nil {
				t.Errorf("%s accepted on request_failed", tc.reason)
			}
		}
		if _, err := decodeQuota(reasonSnapshot("claude", "sampled", tc.reason)); err == nil {
			t.Errorf("%s accepted on sampled", tc.reason)
		}
	}
	if _, err := decodeQuota(reasonSnapshot("claude", "unavailable", "claude_store_unknown")); err == nil {
		t.Error("unknown reason accepted")
	}
}

func TestUnavailableReasonDisplay(t *testing.T) {
	for _, tc := range unavailableReasonCases {
		if tc.en == "" {
			continue
		}
		for _, japanese := range []bool{false, true} {
			tool := "claude"
			snapshot, err := decodeQuota(reasonSnapshot(tool, "unavailable", tc.reason))
			if err != nil {
				t.Fatal(tc.reason, err)
			}
			a := testApp()
			t.Cleanup(a.Close)
			a.Japanese = japanese
			a.Now = func() time.Time { return snapshot.ObservedAt }
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			want := tc.en
			if japanese {
				want = tc.ja
			}
			update := a.quotaRowUpdate(a.Accounts[0], a.Now())
			if update.icon != tc.icon || update.reason != want {
				t.Errorf("%s ja=%v: got %+v, want icon %q reason %q", tc.reason, japanese, update, tc.icon, want)
			}
		}
	}
}
