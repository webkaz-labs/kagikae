package codex

import (
	"bufio"
	"context"
	json "encoding/json/v2"
	"io"
	"maps"
	"regexp"
	"slices"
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

// IndexedConversations is what IndexConversations did.
type IndexedConversations struct {
	Done    []string // Codex answered for these, so asking again changes nothing
	Unread  int      // of Done: Codex could not read them
	Unnamed int      // of Done: Codex did not take the name, as for an archived one
}

var errIndexConversations = l10n.Errorf("Codex did not answer")

type threadReadResult struct {
	Thread struct {
		Name string `json:"name"`
	} `json:"thread"`
}

// IndexConversations has Codex enter conversations, whose files are in the home that
// env names, into its database in sqliteHome. threads maps each to the name it had,
// or to "". Codex enters one it is asked for by ID. Its listing of all of them does
// not do: it stops at 10,000 files and left out some below that (0.179.0,
// 2026-12-23). The home has no login, so nothing here renews one.
func IndexConversations(ctx context.Context, binary, workdir string, env []string, sqliteHome string, threads map[string]string) (IndexedConversations, error) {
	var result IndexedConversations
	database, err := SQLiteHomeArgs(sqliteHome)
	if err != nil {
		return result, err
	}
	args := append([]string{
		"app-server", "--listen", "stdio://", "-c", "analytics.enabled=false",
		"-c", `cli_auth_credentials_store="file"`, "-c", "features.secret_auth_storage=false",
	}, database...)
	err = runner.RunOwnedStdioGroup(ctx, binary, workdir, env, args, ownedCodexWireExchange(func(wire *officialQuotaWire) error {
		return indexConversations(wire, threads, &result)
	}))
	if err != nil {
		return result, errIndexConversations
	}
	return result, nil
}

func indexConversations(wire *officialQuotaWire, threads map[string]string, result *IndexedConversations) error {
	if _, err := wire.call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
		return err
	}
	if err := wire.send(`{"method":"initialized"}`); err != nil {
		return err
	}
	next := 1
	// call says whether Codex answered with a result. An error is a lost connection.
	call := func(method string, params any) (result []byte, ok bool, err error) {
		next++
		request, err := json.Marshal(struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params any    `json:"params"`
		}{next, method, params}, json.Deterministic(true))
		if err != nil {
			return nil, false, err
		}
		// The limit is for one answer, not for all of them.
		wire.budget.N = officialCodexQuotaTotalLimit + 1
		result, err = wire.call(next, string(request))
		if err != nil && !wire.outstanding {
			return nil, false, nil
		}
		return result, err == nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(threads)) {
		reply, ok, err := call("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return err
		}
		var read threadReadResult
		switch name := threads[id]; {
		case !ok || json.Unmarshal(reply, &read) != nil:
			result.Unread++
		case name != "" && read.Thread.Name == "":
			if _, ok, err = call("thread/name/set", map[string]any{"threadId": id, "name": name}); err != nil {
				return err
			} else if !ok {
				result.Unnamed++
			}
		}
		result.Done = append(result.Done, id)
	}
	return nil
}
