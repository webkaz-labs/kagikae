package lunacheck

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

const (
	initializeAck = `{"id":1,"result":{"userAgent":"fictional"}}` + "\n"
	threadAck     = `{"id":2,"result":{"model":"gpt-6-luna","modelProvider":"openai_chatgpt_plan","approvalPolicy":"never","sandbox":{"type":"readOnly","networkAccess":false},"thread":{"id":"thread-a","modelProvider":"openai_chatgpt_plan","ephemeral":true}}}` + "\n"
	turnAck       = `{"id":3,"result":{"turn":{"id":"turn-a","status":"inProgress","error":null}}}` + "\n"
	startedNotice = `{"method":"turn/started","params":{"threadId":"thread-a","turn":{"id":"turn-a","status":"inProgress"}}}` + "\n"
	probeError    = `{"method":"error","params":{"threadId":"thread-a","turnId":"turn-a","message":"FICTIONAL_ERROR"}}` + "\n"
)

type captureStdin struct{ bytes.Buffer }

func (*captureStdin) Close() error { return nil }

func TestStdioProbeTranscript(t *testing.T) {
	for _, tc := range []struct {
		name      string
		beforeAck string
		afterAck  string
	}{
		{"completion in buffered tail", startedNotice, completedProbe},
		{"completion before acknowledgement", startedNotice + completedProbe, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := &captureStdin{}
			p := newStdioProbe(in, io.NopCloser(strings.NewReader(initializeAck+threadAck+tc.beforeAck+turnAck+tc.afterAck)))
			defer p.Close()

			thread, err := p.OpenEphemeralThread(t.Context(), model)
			if err != nil || thread != (Thread{ID: "thread-a", Model: model, Ephemeral: true}) {
				t.Fatalf("open thread = %+v, %v", thread, err)
			}
			turn, err := p.StartTurn(t.Context(), thread.ID, probe)
			if err != nil || turn.ID != "turn-a" {
				t.Fatalf("start turn = %q, %v", turn.ID, err)
			}
			defer turn.Notifications.Close()

			got, err := io.ReadAll(turn.Notifications)
			if err != nil || string(got) != startedNotice+completedProbe {
				t.Fatalf("notifications = %q, %v", got, err)
			}
			const sent = `{"method":"initialize","id":1,"params":{"clientInfo":{"name":"kagikae","title":"kagikae","version":"1"}}}
{"method":"initialized"}
{"method":"thread/start","id":2,"params":{"approvalPolicy":"never","config":{"features":{"shell_snapshot":false,"shell_tool":false,"view_image":false},"web_search":"disabled"},"ephemeral":true,"model":"gpt-6-luna","modelProvider":"openai_chatgpt_plan","sandbox":"read-only"}}
{"method":"turn/start","id":3,"params":{"input":[{"text":"This is a fictional connection check. Reply with READY.","type":"text"}],"threadId":"thread-a"}}
`
			if _, err := p.StartTurn(t.Context(), thread.ID, probe); !errors.Is(err, ErrUnverified) || in.String() != sent {
				t.Fatalf("second turn error = %v, sent = %s", err, in.String())
			}
		})
	}
}

func TestStdioProbeBlocksTurnOnProviderOrNetworkMismatch(t *testing.T) {
	for _, ack := range []string{
		strings.Replace(threadAck, `"modelProvider":"openai_chatgpt_plan"`, `"modelProvider":"openai"`, 1),
		strings.Replace(threadAck, `"id":"thread-a","modelProvider":"openai_chatgpt_plan"`, `"id":"thread-a","modelProvider":"openai"`, 1),
		strings.Replace(threadAck, `"networkAccess":false`, `"networkAccess":true`, 1),
	} {
		in := &captureStdin{}
		p := newStdioProbe(in, io.NopCloser(strings.NewReader(initializeAck+ack+turnAck+completedProbe)))
		err := runTranscript(t.Context(), p)
		p.Close()
		if !errors.Is(err, ErrUnverified) || strings.Contains(in.String(), `"method":"turn/start"`) {
			t.Fatal("unsafe thread acknowledgement reached a turn")
		}
	}
}

func TestStdioProbeRejectsInvalidTranscript(t *testing.T) {
	oversize := strings.Repeat(" ", maxTurnFrameBytes)
	repeatNotice := `{"method":"thread/started","params":{"padding":"` + strings.Repeat("a", maxTurnFrameBytes/2) + `"}}` + "\n"
	acks := initializeAck + threadAck + turnAck
	noticeBudget := maxTurnStreamBytes - len(acks)
	fill := strings.Repeat(repeatNotice, noticeBudget/len(repeatNotice))
	const shortNotice = `{"method":"thread/started"}`
	nextNotice := shortNotice + strings.Repeat(" ", noticeBudget-len(fill)-len(shortNotice)-1) + "\n"
	for _, tc := range []struct {
		name       string
		transcript string
	}{
		{"out of order response", threadAck + initializeAck + turnAck + completedProbe},
		{"unsafe reported policy", initializeAck + strings.Replace(threadAck, "readOnly", "workspaceWrite", 1) + turnAck + completedProbe},
		{"server RPC error", initializeAck + threadAck + `{"id":3,"error":{"message":"FICTIONAL_ERROR"}}` + "\n" + completedProbe},
		{"failed turn acknowledgement", initializeAck + threadAck + strings.Replace(turnAck, "inProgress", "failed", 1) + completedProbe},
		{"pre-ack turn error before completion", initializeAck + threadAck + probeError + turnAck + completedProbe},
		{"post-ack server request", initializeAck + threadAck + turnAck + `{"id":9,"method":"item/commandExecution/requestApproval"}` + "\n" + completedProbe},
		{"malformed frame", initializeAck + threadAck + "garbage\n" + turnAck + completedProbe},
		{"oversize frame", initializeAck + threadAck + oversize + startedNotice + turnAck + completedProbe},
		{"completion beyond total handshake and turn budget", fill + nextNotice + acks + completedProbe},
		{"truncated completion", initializeAck + threadAck + turnAck + strings.TrimSuffix(completedProbe, "\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newStdioProbe(&captureStdin{}, io.NopCloser(strings.NewReader(tc.transcript)))
			defer p.Close()
			if runTranscript(t.Context(), p) == nil {
				t.Fatal("invalid transcript accepted")
			}
		})
	}
}

func runTranscript(ctx context.Context, p *stdioProbe) error {
	thread, err := p.OpenEphemeralThread(ctx, model)
	if err != nil {
		return err
	}
	turn, err := p.StartTurn(ctx, thread.ID, probe)
	if err != nil {
		return err
	}
	defer turn.Notifications.Close()
	return waitForCompletedTurn(ctx, turn.Notifications, thread.ID, turn.ID)
}

type observedStdin struct {
	io.WriteCloser
	onWrite func()
}

func (p observedStdin) Write(b []byte) (int, error) {
	p.onWrite()
	return p.WriteCloser.Write(b)
}

type observedStdout struct {
	io.ReadCloser
	onRead func()
}

func (p observedStdout) Read(b []byte) (int, error) {
	p.onRead()
	return p.ReadCloser.Read(b)
}

func TestStdioProbeCancellationUnblocksPipe(t *testing.T) {
	for _, stage := range []string{"write", "handshake read", "notification read"} {
		t.Run(stage, func(t *testing.T) {
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			defer inR.Close()
			defer outW.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			ready := make(chan struct{})
			var in io.WriteCloser = inW
			var out io.ReadCloser = outR
			switch stage {
			case "write":
				in = observedStdin{inW, func() { close(ready) }}
			case "handshake read":
				go io.Copy(io.Discard, inR)
				out = observedStdout{outR, func() { close(ready) }}
			case "notification read":
				go io.Copy(io.Discard, inR)
				go io.WriteString(outW, initializeAck+threadAck+turnAck)
				reads := 0
				out = observedStdout{outR, func() {
					reads++
					if reads == 2 {
						close(ready)
					}
				}}
			}
			p := newStdioProbe(in, out)
			defer p.Close()
			outcome := make(chan error, 1)
			go func() { outcome <- runTranscript(ctx, p) }()
			select {
			case <-ready:
			case <-time.After(3 * time.Second):
				t.Fatal("probe did not reach the cancellation stage")
			}
			cancel()
			select {
			case err := <-outcome:
				if err == nil {
					t.Fatal("cancelled probe succeeded")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancellation did not interrupt pipe I/O")
			}
		})
	}
}
