package codex

import (
	"bufio"
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// ArchivedItem is where Codex keeps the archived conversations of its home, beside
// HistoryItem.
const ArchivedItem = "archived_sessions"

// SessionIndexFile holds the names the user gave to conversations of one home, one
// JSON object per line; the last one for a conversation counts.
const SessionIndexFile = "session_index.jsonl"

// DatabasePattern matches the database that Codex lists the conversations of a home
// from.
const DatabasePattern = "state_*.sqlite"

const uuidPattern = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

// rolloutFile is a file of one conversation: its first form, or one of a
// conversation that was taken back to an earlier turn, compressed or not.
var rolloutFile = regexp.MustCompile("^rollout-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-(" + uuidPattern + ")(?:_" + uuidPattern + ")?\\.jsonl(?:\\.zst)?$")

// RolloutThread is the conversation that a file name below HistoryItem or
// ArchivedItem belongs to.
func RolloutThread(name string) (id string, ok bool) {
	match := rolloutFile.FindStringSubmatch(name)
	if match == nil {
		return "", false
	}
	return match[1], true
}

// ThreadNames reads a SessionIndexFile. It leaves out a line it cannot read, as
// Codex does.
func ThreadNames(index io.Reader) (map[string]string, error) {
	names := map[string]string{}
	lines := bufio.NewScanner(index)
	lines.Buffer(nil, runner.QueryMaxOutput)
	for lines.Scan() {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(lines.Bytes(), &entry) != nil {
			continue
		}
		if entry.Name == "" {
			delete(names, entry.ID)
		} else {
			names[entry.ID] = entry.Name
		}
	}
	return names, lines.Err()
}

// SQLiteHomeArgs makes a codex command keep its databases in dir. It outranks the
// sqlite_home of config.toml and CODEX_SQLITE_HOME, and unlike the variable does not
// reach a Codex that is started inside this one on another home.
func SQLiteHomeArgs(dir string) ([]string, error) {
	setting, err := toml.Marshal(map[string]string{"sqlite_home": dir})
	if err != nil {
		return nil, err
	}
	return []string{"-c", strings.TrimSpace(string(setting))}, nil
}

// conversationReplyLimit bounds one answer that kae skips because it is longer than a
// frame may be.
const conversationReplyLimit = 64 << 20

// invalidRequest is the code of an answer that asking again does not change, as for a
// conversation Codex has no file of. Any other may be about the moment.
const invalidRequest = -32600

// conversationSources is every kind of conversation the user can open, which is
// all but those of a subagent.
var conversationSources = []string{"cli", "vscode", "exec", "appServer", "unknown"}

// IndexedConversations is what ConversationIndexer.Index did.
type IndexedConversations struct {
	Done    []string // asking again for these changes nothing
	Unread  int      // of Done: Codex could not read them
	Unnamed int      // of Done: Codex did not take the name, as for an archived one
	Failed  []string // the failure may be about the moment
}

var errIndexConversations = l10n.Errorf("Codex did not answer")

type threadReadResult struct {
	Thread struct {
		Name string `json:"name"`
	} `json:"thread"`
}

type threadListResult struct {
	Data []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"data"`
	NextCursor string `json:"nextCursor"`
}

// ConversationIndexer runs Codex on a home without a login, which Env names, so
// nothing it does renews one.
type ConversationIndexer struct {
	Binary, Dir string
	Env         []string
}

// Index has Codex enter conversations, whose files are in the home, into its database
// in sqliteHome, in the order of ids. names has the name each had, or "". Codex enters one
// it is asked for by ID. Its listing of all of them does not do: it stops at 10,000 files and
// left out some below that (0.179.0, 2026-12-23).
func (x ConversationIndexer) Index(ctx context.Context, sqliteHome string, ids []string, names map[string]string) (IndexedConversations, error) {
	var result IndexedConversations
	err := x.run(ctx, sqliteHome, func(wire *conversationWire) error {
		return wire.index(ids, names, &result)
	})
	return result, err
}

// ListPosition is how far List came. The zero value is the start.
type ListPosition struct {
	Archived bool   `json:"archived,omitzero"`
	Cursor   string `json:"cursor,omitzero"`
}

// List adds the conversations in the database in sqliteHome from at on to threads, with
// their names, and moves at along, so that a call that fails has not read for nothing.
// Codex reads no conversation file for it.
func (x ConversationIndexer) List(ctx context.Context, sqliteHome string, at *ListPosition, threads map[string]string) error {
	return x.run(ctx, sqliteHome, func(wire *conversationWire) error {
		return wire.list(at, threads)
	})
}

// run starts Codex without its plugins, which it would otherwise fetch from
// github.com and chatgpt.com.
func (x ConversationIndexer) run(ctx context.Context, sqliteHome string, exchange func(*conversationWire) error) error {
	database, err := SQLiteHomeArgs(sqliteHome)
	if err != nil {
		return err
	}
	args := append([]string{
		"app-server", "--listen", "stdio://", "-c", "analytics.enabled=false", "-c", "features.plugins=false",
		"-c", `cli_auth_credentials_store="file"`, "-c", "features.secret_auth_storage=false",
	}, database...)
	err = runner.RunOwnedStdioGroup(ctx, x.Binary, x.Dir, x.Env, args, ownedCodexWireExchange(func(wire *officialQuotaWire) error {
		if _, err := wire.call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
			return err
		}
		if err := wire.send(`{"method":"initialized"}`); err != nil {
			return err
		}
		return exchange(&conversationWire{officialQuotaWire: wire, last: 1})
	}))
	if err != nil {
		return errIndexConversations
	}
	return nil
}

// conversationWire is a connection on which a request can fail or have too long an
// answer without the end of the exchange.
type conversationWire struct {
	*officialQuotaWire
	last int // the id of the last request
}

type conversationReply struct {
	result  []byte
	code    int  // of the error Codex answered with, or 0
	tooLong bool // Codex did what it was asked, and kae did not read the answer
}

// ask sends one request and waits for its answer. An error is a lost connection.
func (wire *conversationWire) ask(method string, params any) (conversationReply, error) {
	wire.last++
	request, err := json.Marshal(struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{wire.last, method, params}, json.Deterministic(true))
	if err != nil {
		return conversationReply{}, err
	}
	wire.outstanding = true
	if err := wire.send(string(request)); err != nil {
		return conversationReply{}, err
	}
	id := strconv.Itoa(wire.last)
	for {
		// The limit is for one frame, not for all of them.
		wire.budget.N = conversationReplyLimit
		frame, err := wire.output.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			ours := bytes.HasPrefix(frame, []byte(`{"id":`+id+`,`))
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = wire.output.ReadSlice('\n')
			}
			if err != nil {
				return conversationReply{}, errOfficialCodexQuota
			}
			if ours {
				wire.outstanding = false
				return conversationReply{tooLong: true}, nil
			}
			continue
		}
		if err != nil {
			return conversationReply{}, errOfficialCodexQuota
		}
		fields, notification, err := officialCodexFrame(frame)
		if err != nil {
			return conversationReply{}, err
		}
		if notification != "" {
			continue
		}
		if string(fields["id"]) != id {
			return conversationReply{}, errOfficialCodexQuota
		}
		wire.outstanding = false
		var failure struct {
			Code int `json:"code"`
		}
		if fields["error"] != nil {
			if json.Unmarshal(fields["error"], &failure) != nil || failure.Code == 0 {
				return conversationReply{}, errOfficialCodexQuota
			}
			return conversationReply{code: failure.Code}, nil
		}
		result, err := officialReplyResult(fields, id)
		return conversationReply{result: bytes.Clone(result)}, err
	}
}

func (wire *conversationWire) index(ids []string, names map[string]string, result *IndexedConversations) error {
	for _, id := range ids {
		reply, err := wire.ask("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			result.Failed = append(result.Failed, id)
			return err
		}
		var read threadReadResult
		switch name := names[id]; {
		case reply.code != 0 && reply.code != invalidRequest:
			result.Failed = append(result.Failed, id)
			continue
		case reply.tooLong:
			// The conversation may have a later name than this one.
			if name != "" {
				result.Unnamed++
			}
		case reply.code != 0 || json.Unmarshal(reply.result, &read) != nil:
			result.Unread++
		case name != "" && read.Thread.Name == "":
			reply, err := wire.ask("thread/name/set", map[string]any{"threadId": id, "name": name})
			if err != nil || reply.code != 0 && reply.code != invalidRequest {
				result.Failed = append(result.Failed, id)
				if err != nil {
					return err
				}
				continue
			}
			if reply.code != 0 {
				result.Unnamed++
			}
		}
		result.Done = append(result.Done, id)
	}
	return nil
}

// conversationPage is the most conversations Codex lists at once (0.179.0).
const conversationPage = 100

// listPage asks for one page, for fewer conversations where the answer is too long.
func (wire *conversationWire) listPage(params map[string]any) (conversationReply, error) {
	for limit := conversationPage; ; limit /= 10 {
		params["limit"] = limit
		reply, err := wire.ask("thread/list", params)
		if err != nil || !reply.tooLong || limit == 1 {
			return reply, err
		}
	}
}

func (wire *conversationWire) list(at *ListPosition, threads map[string]string) error {
	restarted := false
	for {
		params := map[string]any{
			"archived": at.Archived, "modelProviders": []string{}, "sourceKinds": conversationSources, "useStateDbOnly": true,
		}
		if at.Cursor != "" {
			params["cursor"] = at.Cursor
		}
		reply, err := wire.listPage(params)
		if err != nil {
			return err
		}
		if reply.code == invalidRequest && at.Cursor != "" && !restarted {
			*at, restarted = ListPosition{}, true // a cursor Codex does not know
			continue
		}
		var page threadListResult
		if reply.code != 0 || reply.tooLong || json.Unmarshal(reply.result, &page) != nil {
			return errIndexConversations
		}
		for _, thread := range page.Data {
			threads[thread.ID] = thread.Name
		}
		switch {
		case page.NextCursor != "" && page.NextCursor != at.Cursor:
			at.Cursor = page.NextCursor
		case at.Archived:
			return nil
		default:
			*at = ListPosition{Archived: true}
		}
	}
}
