package lunacheck

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
)

const (
	maxTurnFrameBytes  = 256 << 10
	maxTurnStreamBytes = 2 << 20
)

var errTurnUnverified = errors.New("Luna turn completion unverified")

// The caller owns the transport and closes it or stops its process on context
// cancellation, so a blocked read can return.
func waitForCompletedTurn(ctx context.Context, stream io.Reader, threadID, turnID string) error {
	if threadID == "" || turnID == "" {
		return errTurnUnverified
	}
	reader := bufio.NewReaderSize(io.LimitReader(stream, maxTurnStreamBytes), maxTurnFrameBytes)
	for ctx.Err() == nil {
		line, err := reader.ReadSlice('\n')
		if err != nil || ctx.Err() != nil {
			return errTurnUnverified
		}
		var notification struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &notification) != nil || notification.Method == "" ||
			notification.ID != nil || notification.Result != nil || notification.Error != nil {
			return errTurnUnverified
		}
		switch notification.Method {
		case "turn/completed":
			var params struct {
				ThreadID string `json:"threadId"`
				Turn     struct {
					ID     string          `json:"id"`
					Status string          `json:"status"`
					Error  json.RawMessage `json:"error"`
				} `json:"turn"`
			}
			if json.Unmarshal(notification.Params, &params) != nil || params.ThreadID == "" || params.Turn.ID == "" {
				return errTurnUnverified
			}
			if params.ThreadID != threadID || params.Turn.ID != turnID {
				continue
			}
			if params.Turn.Status == "completed" && (params.Turn.Error == nil || string(params.Turn.Error) == "null") {
				return nil
			}
			return errTurnUnverified
		case "error":
			var params struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
			}
			if json.Unmarshal(notification.Params, &params) != nil || params.ThreadID == "" || params.TurnID == "" {
				return errTurnUnverified
			}
			if params.ThreadID == threadID && params.TurnID == turnID {
				return errTurnUnverified
			}
		}
	}
	return errTurnUnverified
}
