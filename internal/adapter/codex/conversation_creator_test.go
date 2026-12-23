package codex

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

const creatorLine = `{"type":"session_meta","payload":{"creator_user_id":"user-1","creator_account_id":"workspace-1","instructions":"`

// rawZstd is content as a zstd file of blocks that are not compressed, 64 KiB each.
func rawZstd(content []byte) []byte {
	const block = 1 << 16
	out := []byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0x58} // no size, a window of 2 MiB
	for chunk := range slices.Chunk(content, block) {
		n := len(chunk) << 3
		out = append(out, byte(n), byte(n>>8), byte(n>>16))
		out = append(out, chunk...)
	}
	return append(out, 1, 0, 0) // the last block, empty
}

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
		{name: "compressed", file: name + ".zst", recorded: name + ".zst", content: rawZstd([]byte(long)), want: made},
		{name: "compressed since", file: name + ".zst", recorded: name, content: rawZstd([]byte(short)), want: made},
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

// What zstd itself writes, where it is there.
func TestReadConversationCreatorFromZstd(t *testing.T) {
	zstd, err := exec.LookPath("zstd")
	if err != nil {
		t.Skip("no zstd")
	}
	compress := exec.Command(zstd, "-c")
	compress.Stdin = strings.NewReader(creatorLine + strings.Repeat("some words ", 40_000) + "\"}}\n" + strings.Repeat("more\n", 100_000))
	var out bytes.Buffer
	compress.Stdout = &out
	if err := compress.Run(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rollout-2026-12-23T01-02-03-"+threadA+".jsonl.zst")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadConversationCreator(path, threadA); err != nil || got != (ConversationCreator{user: "user-1", workspace: "workspace-1"}) {
		t.Errorf("creator = %+v, %v", got, err)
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
	for name, reply := range map[string]string{
		"an error": failureLine("2", "-32603"), "another shape": unvalidatedLine(`{"id":2,"result":{"data":{}}}`), "nothing": "exit 1",
	} {
		x := conversationFixture(t, conversationScript(ask("", "100"), reply))
		if got, err := x.Conversations(t.Context(), x.Dir); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestReadLoginIdentity(t *testing.T) {
	both := ownerClaims{workspace: "w", user: "u"}
	for name, tc := range map[string]struct {
		payload []byte
		want    LoginIdentity
	}{
		"ChatGPT":           {ownerLogin("chatgpt", both, "w"), LoginIdentity{"u", "w"}},
		"no mode":           {ownerLogin("", both, "w"), LoginIdentity{"u", "w"}},
		"a copy of a login": {ownerLogin(authModeExternal, both, "w"), LoginIdentity{"u", "w"}},
		"an API key":        {ownerLogin("apikey", both, "w"), LoginIdentity{}},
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
