package runner

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	officialCodexQuotaTimeout    = 25 * time.Second
	officialCodexQuotaFrameLimit = QueryMaxOutput
	officialCodexQuotaTotalLimit = 2 * QueryMaxOutput
)

type officialCodexQuotaError struct{}

func (officialCodexQuotaError) Error() string { return "official Codex quota read failed" }

var errOfficialCodexQuota officialCodexQuotaError

// OfficialCodexQuota holds result objects from a single owned process.
type OfficialCodexQuota struct {
	Quota, After []byte
}

// ReadOfficialCodexQuota starts the absolute executable in the caller's
// private work directory with an explicit environment. It sends a quota
// request only when authorize accepts the first account result. Overridable
// in tests.
var ReadOfficialCodexQuota = readOfficialCodexQuota

func readOfficialCodexQuota(parent context.Context, binary, workdir string, env []string, authorize func([]byte) bool) (OfficialCodexQuota, error) {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(workdir) || env == nil || authorize == nil {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	ctx, cancel := context.WithTimeout(parent, officialCodexQuotaTimeout)
	defer cancel()
	toChild, input, err := os.Pipe()
	if err != nil {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	defer func() { _ = toChild.Close() }()
	defer func() { _ = input.Close() }()
	output, fromChild, err := os.Pipe()
	if err != nil {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	defer func() { _ = output.Close() }()
	defer func() { _ = fromChild.Close() }()
	cmd := exec.CommandContext(ctx, binary, "app-server", "--listen", "stdio://",
		"-c", `chatgpt_base_url="https://chatgpt.com/backend-api/"`, "-c", "analytics.enabled=false")
	cmd.Dir, cmd.Env = workdir, env
	cmd.Stdin, cmd.Stdout = toChild, fromChild
	if cmd.Start() != nil {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	_ = toChild.Close()
	_ = fromChild.Close()
	// Closing the parent's descriptors interrupts I/O even if a descendant
	// still holds the child's ends. Wait owns and reaps only the launched child.
	stop := context.AfterFunc(ctx, func() {
		_ = input.Close()
		_ = output.Close()
	})
	defer stop()
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	budget := &io.LimitedReader{R: output, N: officialCodexQuotaTotalLimit + 1}
	wire := officialQuotaWire{
		input:  input,
		output: bufio.NewReaderSize(budget, officialCodexQuotaFrameLimit+1),
		budget: budget,
	}
	result, err := wire.readQuota(ctx, authorize)
	_ = input.Close()
	if err == nil {
		// Drain to EOF after asking the server to exit. A second result, an
		// incomplete frame or a failed exit invalidates the whole exchange.
		_, err = wire.receive("")
	}
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); err != nil || waitErr != nil || ctx.Err() != nil {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	return result, nil
}

type officialQuotaWire struct {
	input  io.Writer
	output *bufio.Reader
	budget *io.LimitedReader
}

func (wire *officialQuotaWire) readQuota(ctx context.Context, authorize func([]byte) bool) (OfficialCodexQuota, error) {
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
		return OfficialCodexQuota{}, err
	}
	if err := send(`{"method":"initialized"}`); err != nil {
		return OfficialCodexQuota{}, err
	}
	before, err := call(2, `{"id":2,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil || ctx.Err() != nil || !authorize(before) {
		return OfficialCodexQuota{}, errOfficialCodexQuota
	}
	quota, err := call(3, `{"id":3,"method":"account/rateLimits/read"}`)
	if err != nil {
		return OfficialCodexQuota{}, err
	}
	after, err := call(4, `{"id":4,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil {
		return OfficialCodexQuota{}, err
	}
	return OfficialCodexQuota{Quota: quota, After: after}, nil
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
