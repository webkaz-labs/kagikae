package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A display label picked from several aliases cannot authorize a transfer.
func (app *App) authorizeHeadless(ctx context.Context, tool, name, id string) error {
	path, err := app.sharedResumePath(tool, name, id)
	if err != nil {
		return err
	}
	var source string
	var targetKnown bool
	switch tool {
	case constants.ToolCodex:
		creator, err := codex.ReadConversationCreator(path, id)
		if err != nil {
			return switchHistoryError()
		}
		logins := app.codexLogins(ctx)
		_, targetKnown = logins[name]
		for label, login := range logins {
			if creator.StartedBy(login) {
				if source != "" {
					return switchHistoryError()
				}
				source = label
			}
		}
	case constants.ToolClaude:
		owner, ok := claudeTranscriptOwner(path)
		if !ok {
			return switchHistoryError()
		}
		parties, _, err := app.claudeAccountParties(ctx)
		if err != nil {
			return switchHistoryError()
		}
		for _, party := range parties {
			if party.name == name {
				targetKnown = true
			}
			if party.party == owner {
				if source != "" {
					return switchHistoryError()
				}
				source = party.name
			}
		}
	}
	if !targetKnown || !app.Config.Tools[tool].AllowsHeadless(source, name, id) {
		return switchHistoryError()
	}
	return nil
}
