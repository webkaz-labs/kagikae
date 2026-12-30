package cmd

import (
	"context"
	"os"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A display label picked from several aliases cannot authorize a transfer.
func (app *App) authorizeHeadless(ctx context.Context, tool, name, id, path string) error {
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
		owner, ok := claudeadapter.ReadSessionCreator(path, id)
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
	initial := app.Config.Tools[tool]
	if !targetKnown || !initial.AllowsHeadless(source, name, id) {
		return switchHistoryError()
	}
	// Load would treat a deleted config as default permission for the creator.
	data, err := os.ReadFile(app.ConfigPath)
	if err != nil {
		return switchHistoryError()
	}
	current, _, err := config.Decode(data)
	if err != nil || current.Security.SecretBackend != app.Config.Security.SecretBackend ||
		current.Tools[tool].Driver != initial.Driver || !current.ToolEnabled(tool) ||
		!current.Tools[tool].AllowsHeadless(source, name, id) {
		return switchHistoryError()
	}
	return nil
}
