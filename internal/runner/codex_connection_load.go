package runner

import (
	"context"
	"encoding/json"
	"io/fs"
	"time"

	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

type CodexThreadLoad uint8

const (
	CodexThreadUnknown CodexThreadLoad = iota
	CodexThreadUnloaded
	CodexThreadLoaded
)

func ReadCodexThreadLoad(ctx context.Context, socket, threadID string) CodexThreadLoad {
	if !ValidCodexThreadID(threadID) {
		return CodexThreadUnknown
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	load := CodexThreadUnknown
	err := withCodexTerminalRPC(ctx, socket, nil, func(rpc *wsrpc.Exchange) error {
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
				if id == threadID {
					load = CodexThreadLoaded
					return nil
				}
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
		return CodexThreadUnknown
	}
	return load
}
