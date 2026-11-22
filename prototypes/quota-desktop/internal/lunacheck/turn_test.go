package lunacheck

import (
	"context"
	"strings"
	"testing"
)

func TestWaitForCompletedTurn(t *testing.T) {
	const completed = `{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed","error":null,"items":[{"text":"fictional reply"}]}}}` + "\n"
	const progress = `{"method":"item/agentMessage/delta","params":{"delta":"fictional reply"}}` + "\n"
	const otherThread = `{"method":"turn/completed","params":{"threadId":"thread-2","turn":{"id":"turn-1","status":"completed"}}}` + "\n"
	const otherTurn = `{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-2","status":"completed"}}}` + "\n"
	tests := []struct {
		name   string
		stream string
		want   error
	}{
		{"matched terminal after unrelated events", progress + otherThread + otherTurn + completed, nil},
		{"wrong thread alone", otherThread, errTurnUnverified},
		{"wrong turn alone", otherTurn, errTurnUnverified},
		{"progress alone", progress, errTurnUnverified},
		{"EOF without frame delimiter", strings.TrimSuffix(completed, "\n"), errTurnUnverified},
		{"malformed frame before completion", "{\n" + completed, errTurnUnverified},
		{"malformed terminal", `{"method":"turn/completed","params":{}}` + "\n" + completed, errTurnUnverified},
		{"response cannot be a notification", strings.Replace(completed, `{"method"`, `{"id":3,"method"`, 1), errTurnUnverified},
		{"interrupted", strings.Replace(completed, `"status":"completed"`, `"status":"interrupted"`, 1), errTurnUnverified},
		{"failed", strings.Replace(completed, `"status":"completed"`, `"status":"failed"`, 1), errTurnUnverified},
		{"incomplete", strings.Replace(completed, `"status":"completed"`, `"status":"inProgress"`, 1), errTurnUnverified},
		{"completed with error", strings.Replace(completed, `"error":null`, `"error":{"message":"fictional secret"}`, 1), errTurnUnverified},
		{"matched error before completion", `{"method":"error","params":{"threadId":"thread-1","turnId":"turn-1","error":{"message":"fictional secret"},"willRetry":false}}` + "\n" + completed, errTurnUnverified},
		{"unrelated error before completion", `{"method":"error","params":{"threadId":"thread-2","turnId":"turn-1","error":{"message":"fictional secret"},"willRetry":false}}` + "\n" + completed, nil},
		{"RPC error", `{"id":3,"error":{"message":"fictional secret"}}` + "\n" + completed, errTurnUnverified},
		{"oversize frame", strings.Repeat(" ", maxTurnFrameBytes) + completed, errTurnUnverified},
		{"oversize stream", strings.Repeat(progress, maxTurnStreamBytes/len(progress)+1) + completed, errTurnUnverified},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := waitForCompletedTurn(t.Context(), strings.NewReader(tt.stream), "thread-1", "turn-1")
			if got != tt.want {
				t.Fatalf("waitForCompletedTurn() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWaitForCompletedTurnCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	const completed = `{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}` + "\n"
	if got := waitForCompletedTurn(ctx, strings.NewReader(completed), "thread-1", "turn-1"); got != errTurnUnverified {
		t.Fatalf("waitForCompletedTurn() = %v, want %v", got, errTurnUnverified)
	}
}
