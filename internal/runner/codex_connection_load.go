package runner

import (
	"context"
	"encoding/json/v2"
	"io/fs"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

type CodexThreadLoad uint8

const (
	CodexThreadUnknown CodexThreadLoad = iota
	CodexThreadUnloaded
	CodexThreadLoaded
)

// ObserveCodexThread uses a dialer that verifies the peer before returning the connection.
func ObserveCodexThread(ctx context.Context, socket, threadID string, dial wsrpc.Dialer) (CodexThreadLoad, string) {
	if dial == nil || !ValidCodexThreadID(threadID) {
		return CodexThreadUnknown, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	load := CodexThreadUnknown
	var turnState string
	err := withCodexTerminalRPC(ctx, socket, dial, func(rpc *wsrpc.Exchange) error {
		const pageSize = 32
		params := struct {
			Limit  int    `json:"limit"`
			Cursor string `json:"cursor,omitempty"`
		}{Limit: pageSize}
		before := [][]byte{[]byte(`{"method":"initialized"}`)}
		seen := make(map[string]bool)
		for pageIndex := range 8 {
			raw, err := codexTerminalRPC(rpc, pageIndex+2, "thread/loaded/list", params, before...)
			if err != nil {
				return err
			}
			before = nil
			var page struct {
				Data   []string `json:"data"`
				Cursor string   `json:"nextCursor"`
			}
			if err := json.Unmarshal(raw, &page); err != nil || page.Data == nil || len(page.Data) > pageSize {
				return fs.ErrInvalid
			}
			for _, id := range page.Data {
				if !ValidCodexThreadID(id) {
					return fs.ErrInvalid
				}
			}
			if slices.Contains(page.Data, threadID) {
				load = CodexThreadLoaded
				status, err := readCodexThreadStatus(rpc, pageIndex+3, threadID)
				if err != nil {
					return err
				}
				turnState = status.turnState()
				return nil
			}
			if page.Cursor == "" {
				load = CodexThreadUnloaded
				return nil
			}
			if len(page.Cursor) > 1024 || seen[page.Cursor] {
				return fs.ErrInvalid
			}
			seen[page.Cursor] = true
			params.Cursor = page.Cursor
		}
		return nil
	})
	if err != nil {
		return load, ""
	}
	return load, turnState
}

func (status codexThreadStatus) turnState() string {
	switch status.Type {
	case constants.SessionIdle:
		if status.ActiveFlags == nil {
			return constants.SessionIdle
		}
	case constants.SessionActive:
		var flags []string
		if err := json.Unmarshal(status.ActiveFlags, &flags); err != nil || flags == nil {
			return ""
		}
		for _, flag := range flags {
			if flag != "waitingOnApproval" && flag != "waitingOnUserInput" {
				return ""
			}
		}
		return constants.SessionActive
	}
	return ""
}
