package lunacheck

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"sync"
)

const (
	planProvider = "openai_chatgpt_plan"
	appName      = "kagikae"
)

// stdioProbe exchanges one verification with a dedicated app-server process.
// The process owner supplies an isolated workspace and provider configuration.
// OpenEphemeralThread and StartTurn are called serially. The supplied pipes
// must support concurrent Close to interrupt blocked I/O.
type stdioProbe struct {
	in      io.Writer
	reader  *bufio.Reader
	close   func() error
	opened  bool
	started bool
	thread  string
}

func newStdioProbe(in io.WriteCloser, out io.ReadCloser) *stdioProbe {
	return &stdioProbe{
		in:     in,
		reader: bufio.NewReaderSize(io.LimitReader(out, maxTurnStreamBytes), maxTurnFrameBytes),
		close: sync.OnceValue(func() error {
			readErr := out.Close()
			writeErr := in.Close()
			if readErr != nil || writeErr != nil {
				return ErrUnverified
			}
			return nil
		}),
	}
}

func (p *stdioProbe) Close() error { return p.close() }

func (p *stdioProbe) OpenEphemeralThread(ctx context.Context, model string) (Thread, error) {
	if p.opened || ctx.Err() != nil || model == "" {
		return Thread{}, ErrUnverified
	}
	p.opened = true
	stop := context.AfterFunc(ctx, func() { _ = p.Close() })
	defer stop()

	var initialized struct {
		UserAgent string
	}
	if p.request(1, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": appName, "title": appName, "version": "1"},
	}, &initialized, nil) != nil || initialized.UserAgent == "" ||
		p.write("initialized", 0, nil) != nil {
		return Thread{}, ErrUnverified
	}

	var response struct {
		Model, ModelProvider, ApprovalPolicy string
		Sandbox                              struct {
			Type          string
			NetworkAccess bool
		}
		Thread struct {
			ID, ModelProvider string
			Ephemeral         bool
		}
	}
	err := p.request(2, "thread/start", map[string]any{
		"model":          model,
		"modelProvider":  planProvider,
		"ephemeral":      true,
		"approvalPolicy": "never",
		"sandbox":        "read-only",
		"config": map[string]any{
			"web_search": "disabled",
			"features": map[string]bool{
				"shell_tool":     false,
				"shell_snapshot": false,
				"view_image":     false,
			},
		},
	}, &response, nil)
	if err != nil || ctx.Err() != nil || response.Model != model ||
		response.ModelProvider != planProvider || response.Thread.ModelProvider != planProvider ||
		response.ApprovalPolicy != "never" || response.Sandbox.Type != "readOnly" || response.Sandbox.NetworkAccess ||
		response.Thread.ID == "" || !response.Thread.Ephemeral {
		return Thread{}, ErrUnverified
	}
	p.thread = response.Thread.ID
	return Thread{ID: p.thread, Model: response.Model, Ephemeral: response.Thread.Ephemeral}, nil
}

func (p *stdioProbe) StartTurn(ctx context.Context, threadID, text string) (Turn, error) {
	if p.started || ctx.Err() != nil || p.thread == "" || threadID != p.thread ||
		text == "" || len(text) > maxTurnFrameBytes {
		return Turn{}, ErrUnverified
	}
	p.started = true
	stream := &stdioNotifications{
		probe: p,
		stop:  context.AfterFunc(ctx, func() { _ = p.Close() }),
	}
	var response struct {
		Turn struct {
			ID     string
			Status string
			Error  json.RawMessage
		}
	}
	var pending bytes.Buffer
	err := p.request(3, "turn/start", map[string]any{
		"threadId": threadID,
		"input":    []map[string]string{{"type": "text", "text": text}},
	}, &response, &pending)
	if err != nil || ctx.Err() != nil || response.Turn.ID == "" ||
		response.Turn.Status != "inProgress" || response.Turn.Error != nil && string(response.Turn.Error) != "null" {
		_ = stream.Close()
		return Turn{}, ErrUnverified
	}
	stream.Reader = io.MultiReader(bytes.NewReader(pending.Bytes()), p.reader)
	return Turn{ID: response.Turn.ID, Notifications: stream}, nil
}

type stdioFrame struct {
	Method string
	ID     json.RawMessage
	Result json.RawMessage
	Error  json.RawMessage
	Params json.RawMessage
}

func (f stdioFrame) notification() bool {
	return f.Method != "" && f.ID == nil && f.Result == nil && f.Error == nil
}

func (p *stdioProbe) readFrame() ([]byte, stdioFrame, error) {
	line, err := p.reader.ReadSlice('\n')
	var frame stdioFrame
	if err == io.EOF && len(line) == 0 {
		return nil, frame, io.EOF
	}
	if err != nil || json.Unmarshal(line, &frame) != nil {
		return nil, frame, ErrUnverified
	}
	return line, frame, nil
}

func (p *stdioProbe) write(method string, id int, params any) error {
	payload, err := json.Marshal(struct {
		Method string `json:"method"`
		ID     int    `json:"id,omitempty"`
		Params any    `json:"params,omitempty"`
	}{Method: method, ID: id, Params: params})
	if err != nil || len(payload) >= maxTurnFrameBytes {
		return ErrUnverified
	}
	payload = append(payload, '\n')
	if n, err := p.in.Write(payload); err != nil || n != len(payload) {
		return ErrUnverified
	}
	return nil
}

func (p *stdioProbe) request(id int, method string, params, response any, pending *bytes.Buffer) error {
	if p.write(method, id, params) != nil {
		return ErrUnverified
	}
	wantID := strconv.Itoa(id)
	for {
		line, frame, err := p.readFrame()
		if err != nil {
			return ErrUnverified
		}
		if frame.notification() {
			if pending != nil {
				pending.Write(line)
			} else if frame.Method == "error" {
				return ErrUnverified
			}
			continue
		}
		if string(frame.ID) != wantID || frame.Method != "" || frame.Params != nil ||
			frame.Error != nil || json.Unmarshal(frame.Result, response) != nil {
			return ErrUnverified
		}
		return nil
	}
}

type stdioNotifications struct {
	io.Reader
	probe *stdioProbe
	stop  func() bool
}

func (s *stdioNotifications) Close() error {
	s.stop()
	return s.probe.Close()
}
