package codex

import (
	"context"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

const creatorLine = `{"type":"session_meta","payload":{"creator_user_id":"user-1","creator_account_id":"workspace-1","instructions":"`

// zstdConversation is a conversation of threadA from zstd 1.6.0 (zstd -c), like Codex a
// compressed frame: a first line of about 95 KB, which has the creator of creatorLine, and
// 320 KB more.
//
//go:embed testdata/conversation.jsonl.zst
var zstdConversation []byte

func TestReadConversationCreator(t *testing.T) {
	name := "rollout-2026-12-23T01-02-03-" + threadA + ".jsonl"
	made := ConversationCreator{user: "user-1", workspace: "workspace-1"}
	short := creatorLine + "\"}}\n{\"type\":\"other\"}\n"
	long := creatorLine + strings.Repeat("x", 500_000) + "\"}}\n" + strings.Repeat("y", 200_000)
	for _, tc := range []struct {
		name, file, recorded string
		content              []byte
		want                 ConversationCreator
		err                  error
	}{
		{name: "plain", file: name, content: []byte(short), want: made},
		{name: "long line", file: name, content: []byte(long), want: made},
		{name: "one line that is still open", file: name, content: []byte(creatorLine + "\"}}"), want: made},
		{name: "compressed", file: name + ".zst", recorded: name + ".zst", content: zstdConversation, want: made},
		{name: "compressed since", file: name + ".zst", recorded: name, content: zstdConversation, want: made},
		{name: "decompressed since", file: name, recorded: name + ".zst", content: []byte(short), want: made},
		{name: "no creator", file: name, content: []byte("{\"type\":\"session_meta\",\"payload\":{}}\n")},
		{name: "another first line", file: name, content: []byte("{\"type\":\"turn\",\"payload\":{\"creator_user_id\":\"user-1\"}}\n")},
		{name: "line over the limit", file: name, content: []byte(creatorLine + strings.Repeat("x", sessionHead) + "\"}}\n")},
		{name: "no file", err: fs.ErrNotExist, recorded: name},
		{name: "another conversation", file: strings.ReplaceAll(name, threadA, threadB), content: []byte(short), err: fs.ErrInvalid},
		{name: "another name", file: "auth.json", content: []byte(short), err: fs.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.file), tc.content, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			recorded := tc.recorded
			if recorded == "" {
				recorded = tc.file
			}
			got, err := ReadConversationCreator(filepath.Join(dir, recorded), threadA)
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("creator = %+v, %v; want %+v, %v", got, err, tc.want, tc.err)
			}
			if exists := ConversationExists(filepath.Join(dir, recorded)); exists != (tc.file != "") {
				t.Errorf("exists = %t", exists)
			}
		})
	}
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConversationCreator(filepath.Join(dir, name), threadA); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("a FIFO: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".zst"), []byte("not zstd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadConversationCreator(filepath.Join(dir, name+".zst"), threadA); err == nil {
		t.Errorf("a broken file: %+v", got)
	}
}

func TestConversationCreatorAndLogin(t *testing.T) {
	login := LoginIdentity{user: "u", workspace: "w"}
	for _, tc := range []struct {
		creator            ConversationCreator
		started, different bool
	}{
		{ConversationCreator{"u", "w"}, true, false},
		{ConversationCreator{"u", "x"}, false, true},
		{ConversationCreator{"x", "w"}, false, true},
		{ConversationCreator{"u", ""}, false, false},
		{ConversationCreator{"", "w"}, false, false},
		{ConversationCreator{"x", ""}, false, true},
		{ConversationCreator{"", "x"}, false, true},
		{ConversationCreator{}, false, false},
	} {
		if started, different := tc.creator.StartedBy(login), tc.creator.DiffersFrom(login); started != tc.started || different != tc.different {
			t.Errorf("%+v: started %t, different %t", tc.creator, started, different)
		}
	}
}

func TestChecksResumeAccount(t *testing.T) {
	saved := runner.RunWithEnv
	t.Cleanup(func() { runner.RunWithEnv = saved })
	for _, tc := range []struct {
		out  string
		code int
		want bool
	}{
		{"a  stable  true\ncli_resume_account_check   under development  true\nb  stable  false\n", 0, true},
		{"cli_resume_account_check  stable  true", 0, true},
		{"cli_resume_account_check  under development  false\n", 0, false},
		{"cli_resume_account_check  true\n", 0, false},
		{"cli_resume_account_check_2  stable  true\n", 0, false},
		{"cli_resume_account_check  under development  true\n", 1, false},
		{"", 0, false},
	} {
		runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
			if req.Name != "codex" || req.Dir != "/work" || !slices.Equal(req.Args, []string{"features", "list"}) || !slices.Contains(req.Env, "CODEX_HOME=/home") {
				t.Errorf("request = %+v", req)
			}
			return tc.out, "", tc.code
		}
		if got := ChecksResumeAccount(t.Context(), "codex", "/work", []string{"CODEX_HOME=/home"}); got != tc.want {
			t.Errorf("%q, exit %d = %t", tc.out, tc.code, got)
		}
	}
}

func TestConversations(t *testing.T) {
	const params = `"archived":false,`
	const filter = `"modelProviders":[],"sortKey":"updated_at","sourceKinds":["cli","vscode"],"useStateDbOnly":true`
	ask := func(cursor, limit string) string {
		return `"method":"thread/list","params":{` + params + cursor + `"limit":` + limit + "," + filter + "}"
	}
	thread := func(id, name string) string {
		return `{"id":"` + id + `","name":` + name + `,"preview":"p","cwd":"/work","path":"/r/` + id + `","updatedAt":1766000000}`
	}
	x := conversationFixture(t, conversationScript(
		ask("", "100"), longLine(`{"id":2,"result":{"data":[],"x":"`, `"}}`),
		ask("", "10"), replyLine(`"id":3`, "thread_list_result", `{"data":[`+thread(threadA, `"a"`)+`],"nextCursor":"next"}`),
		ask(`"cursor":"next",`, "100"), replyLine(`"id":4`, "thread_list_result", `{"data":[`+thread(threadA, `"a"`)+","+thread("not-an-id", "null")+","+thread(threadB, "null")+`],"nextCursor":null}`),
	))
	got, err := x.Conversations(t.Context(), x.Dir)
	want := []Conversation{
		{ID: threadA, Name: "a", Preview: "p", Folder: "/work", Path: "/r/" + threadA, Updated: time.Unix(1766000000, 0)},
		{ID: threadB, Preview: "p", Folder: "/work", Path: "/r/" + threadB, Updated: time.Unix(1766000000, 0)},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("conversations = %+v, %v", got, err)
	}
	for name, tc := range map[string]struct {
		reply string
		want  error
	}{
		"an error":      {failureLine("2", "-32603"), errConversationList},
		"another shape": {unvalidatedLine(`{"id":2,"result":{"data":{}}}`), errConversationList},
		"nothing":       {"exit 1", errIndexConversations},
		"no answer":     {"read -r request", errConversationTimeout},
	} {
		ctx, cancel := t.Context(), func() {}
		if name == "no answer" {
			ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
		}
		x := conversationFixture(t, conversationScript(ask("", "100"), tc.reply))
		if got, err := x.Conversations(ctx, x.Dir); got != nil || !errors.Is(err, tc.want) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
		cancel()
	}
}

func TestReadLoginIdentity(t *testing.T) {
	both := ownerClaims{workspace: "w", user: "u"}
	withLogin := func(name, value string) []byte {
		return []byte(strings.Replace(string(ownerLogin("", both, "w")), "{", `{"`+name+`":`+value+",", 1))
	}
	for name, tc := range map[string]struct {
		payload []byte
		want    LoginIdentity
	}{
		"ChatGPT":           {ownerLogin("chatgpt", both, "w"), LoginIdentity{"u", "w"}},
		"no mode":           {ownerLogin("", both, "w"), LoginIdentity{"u", "w"}},
		"a copy of a login": {ownerLogin(authModeExternal, both, "w"), LoginIdentity{"u", "w"}},
		"an API key":        {ownerLogin("apikey", both, "w"), LoginIdentity{}},
		"an API key beside": {withLogin("OPENAI_API_KEY", "\"sk-x\""), LoginIdentity{}},
		"no API key beside": {withLogin("OPENAI_API_KEY", "null"), LoginIdentity{"u", "w"}},
		"a personal token":  {withLogin("personal_access_token", "\"at-x\""), LoginIdentity{}},
		"a Bedrock key":     {withLogin("bedrock_api_key", "{}"), LoginIdentity{}},
		"Bedrock keys":      {withLogin("bedrock_access_keys", "{}"), LoginIdentity{}},
		"a mode of its own": {[]byte(strings.Replace(string(ownerLogin("chatgpt", both, "w")), "{", `{"OPENAI_API_KEY":"sk-x",`, 1)), LoginIdentity{"u", "w"}},
		"two accounts":      {ownerLogin("chatgpt", both, "x"), LoginIdentity{}},
		"no JSON":           {[]byte("no"), LoginIdentity{}},
		"nothing":           {nil, LoginIdentity{}},
	} {
		if got, ok := ReadLoginIdentity(tc.payload); ok != (tc.want != LoginIdentity{}) || ok && got != tc.want {
			t.Errorf("%s = %+v, %t", name, got, ok)
		}
	}
	if _, ok := ReadLoginIdentity(ownerLogin("chatgpt", ownerClaims{workspace: "w"}, "w")); ok {
		t.Error("a login without a user has an identity")
	}
}
