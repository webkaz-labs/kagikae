package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	officialQuotaOrigin          = "https://chatgpt.com"
	officialQuotaBackend         = `chatgpt_base_url="` + officialQuotaOrigin + `/backend-api/"`
	officialCodexQuotaFrameLimit = runner.QueryMaxOutput
	officialCodexQuotaTotalLimit = 2 * runner.QueryMaxOutput
)

type officialCodexQuotaError struct{}

func (officialCodexQuotaError) Error() string { return "official Codex quota read failed" }

var errOfficialCodexQuota officialCodexQuotaError

type officialQuotaReplies struct {
	Quota, After []byte
}

// ReadOfficialCodexQuota starts the absolute executable in the caller's
// private work directory with an explicit environment. It sends a quota
// request only when authorize accepts the first account result.
func ReadOfficialCodexQuota(ctx context.Context, binary, workdir string, env []string, authorize func(OfficialQuotaPrincipal) bool) ([]usagelimit.Window, error) {
	if authorize == nil {
		return nil, errOfficialCodexQuota
	}
	ad := Codex{}
	args := []string{"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false"}
	var windows []usagelimit.Window
	err := runner.RunOwnedStdio(ctx, binary, workdir, env, args, func(input io.WriteCloser, output io.Reader) error {
		budget := &io.LimitedReader{R: output, N: officialCodexQuotaTotalLimit + 1}
		wire := officialQuotaWire{
			input: input, output: bufio.NewReaderSize(budget, officialCodexQuotaFrameLimit+1), budget: budget,
		}
		var principal OfficialQuotaPrincipal
		observed, err := wire.readQuota(ctx, func(before []byte) bool {
			var ok bool
			principal, ok = ad.ParseOfficialQuotaPrincipal(before)
			return ok && authorize(principal)
		})
		if err != nil {
			return err
		}
		_ = input.Close()
		// The server must finish without another reply or an incomplete frame.
		if _, err := wire.receive(""); err != nil {
			return err
		}
		after, ok := ad.ParseOfficialQuotaPrincipal(observed.After)
		if !ok || !principal.Same(after) {
			return errOfficialCodexQuota
		}
		windows, ok = ad.ParseOfficialQuota(observed.Quota, principal.Workspace)
		if !ok {
			return errOfficialCodexQuota
		}
		return nil
	})
	if err != nil {
		return nil, errOfficialCodexQuota
	}
	return windows, nil
}

type officialQuotaWire struct {
	input  io.Writer
	output *bufio.Reader
	budget *io.LimitedReader
}

func (wire *officialQuotaWire) readQuota(ctx context.Context, authorize func([]byte) bool) (officialQuotaReplies, error) {
	send := func(request string) error {
		if ctx.Err() != nil {
			return errOfficialCodexQuota
		}
		if _, err := io.WriteString(wire.input, request+"\n"); err != nil {
			return errOfficialCodexQuota
		}
		return nil
	}
	call := func(id int, request string) (jsontext.Value, error) {
		if err := send(request); err != nil {
			return nil, err
		}
		return wire.receive(strconv.Itoa(id))
	}

	if _, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}`); err != nil {
		return officialQuotaReplies{}, err
	}
	if err := send(`{"method":"initialized"}`); err != nil {
		return officialQuotaReplies{}, err
	}
	before, err := call(2, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil || ctx.Err() != nil || !authorize(before) {
		return officialQuotaReplies{}, errOfficialCodexQuota
	}
	quota, err := call(3, `{"id":3,"method":"account/rateLimits/read"}`)
	if err != nil {
		return officialQuotaReplies{}, err
	}
	after, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil {
		return officialQuotaReplies{}, err
	}
	return officialQuotaReplies{Quota: quota, After: after}, nil
}

// An empty want means the peer must finish with EOF and no more replies.
func (wire *officialQuotaWire) receive(want string) (jsontext.Value, error) {
	for {
		frame, err := wire.output.ReadSlice('\n')
		if wire.budget.N == 0 {
			return nil, errOfficialCodexQuota
		}
		if err == io.EOF && len(frame) == 0 && want == "" {
			return nil, nil
		}
		if err != nil {
			return nil, errOfficialCodexQuota
		}
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(frame, &fields); err != nil {
			return nil, errOfficialCodexQuota
		}
		method := fields["method"]
		core := []string{"jsonrpc", "id", "method", "params", "result", "error"}
		for key := range fields {
			if slices.Contains(core, key) {
				continue
			}
			if method == nil || slices.ContainsFunc(core, func(name string) bool { return strings.EqualFold(key, name) }) {
				return nil, errOfficialCodexQuota
			}
		}
		if version := fields["jsonrpc"]; version != nil && string(version) != `"2.0"` {
			return nil, errOfficialCodexQuota
		}
		if method != nil {
			var name string
			if fields["id"] != nil || fields["result"] != nil || fields["error"] != nil ||
				json.Unmarshal(method, &name) != nil || name == "" {
				return nil, errOfficialCodexQuota
			}
			continue
		}
		result := fields["result"]
		if want == "" || string(fields["id"]) != want || fields["error"] != nil ||
			fields["params"] != nil || result.Kind() != '{' {
			return nil, errOfficialCodexQuota
		}
		return result, nil
	}
}
