package codex

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// Conversation is one that `codex resume` offers for some account.
type Conversation struct {
	ID string
	// Name is the one the user gave it, or "". Preview is the start of its first
	// message. Neither is safe to draw: both can have any character.
	Name, Preview string
	Folder        string
	// Path is where Codex recorded its file. A compressed one is there with ".zst".
	Path    string
	Updated time.Time
}

// resumableSources is the kinds of conversation in the list of `codex resume`
// (resume_source_kinds, 0.179.0): not those of codex exec, an app-server client or a
// subagent.
var resumableSources = []string{"cli", "vscode"}

var (
	errConversationList    = l10n.Errorf("Codex refused, or answered in a form that kae does not know")
	errConversationTimeout = l10n.Errorf("Codex did not answer in time")
)

type conversationListResult struct {
	Data []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Preview   string `json:"preview"`
		Folder    string `json:"cwd"`
		Path      string `json:"path"`
		UpdatedAt int64  `json:"updatedAt"`
	} `json:"data"`
	NextCursor string `json:"nextCursor"`
}

// Conversations lists what the database in sqliteHome has of the conversations that
// `codex resume` offers, those of every account and model provider, the latest first.
// Codex leaves out archived ones and those whose file is gone, and reads no
// conversation for it.
func (x ConversationIndexer) Conversations(ctx context.Context, sqliteHome string) ([]Conversation, error) {
	var found []Conversation
	unknown := false
	err := x.run(ctx, sqliteHome, func(wire *conversationWire) error {
		seen, cursor := map[string]bool{}, ""
		for {
			params := map[string]any{
				"archived": false, "modelProviders": []string{}, "sourceKinds": resumableSources, "sortKey": "updated_at", "useStateDbOnly": true,
			}
			if cursor != "" {
				params["cursor"] = cursor
			}
			reply, err := wire.listPage(params)
			if err != nil {
				return err
			}
			var page conversationListResult
			if reply.code != 0 || reply.tooLong || json.Unmarshal(reply.result, &page) != nil {
				unknown = true
				return errConversationList
			}
			for _, thread := range page.Data {
				// One that a Codex continues meanwhile moves to another page.
				if seen[thread.ID] || !runner.ValidCodexThreadID(thread.ID) {
					continue
				}
				seen[thread.ID] = true
				found = append(found, Conversation{
					ID: thread.ID, Name: thread.Name, Preview: thread.Preview, Folder: thread.Folder, Path: thread.Path,
					Updated: time.Unix(thread.UpdatedAt, 0),
				})
			}
			if page.NextCursor == "" || page.NextCursor == cursor {
				return nil
			}
			cursor = page.NextCursor
		}
	})
	switch {
	case err == nil:
		return found, nil
	case unknown:
		err = errConversationList
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = errConversationTimeout
	}
	return nil, err
}
