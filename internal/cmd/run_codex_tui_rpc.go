package cmd

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

var codexTUIToolEnv = []string{"ORCH_PARENT", "ORCH_CHILD", "ORCH_REPORT_ROOT", "ORCH_STATE_ROOT"}

type codexTUILaunch struct {
	binary     string
	model      string
	effort     string
	autoReview bool
	addDirs    []string
	clientOpts []string
	prompt     []string
	toolEnv    map[string]string
}

func parseCodexTUILaunch(child []string, getenv func(string) string) (codexTUILaunch, bool) {
	if len(child) == 0 || filepath.Base(child[0]) != "codex" {
		return codexTUILaunch{}, false
	}
	launch := codexTUILaunch{binary: child[0]}
	args := child[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			if len(args) != 1 {
				return codexTUILaunch{}, false
			}
			launch.prompt = []string{"--", args[0]}
			break
		}
		opt, value, assigned := strings.Cut(arg, "=")
		switch opt {
		case "--approve-for-me":
			if assigned || launch.autoReview {
				return codexTUILaunch{}, false
			}
			launch.autoReview = true
			continue
		case "--no-alt-screen":
			if assigned {
				return codexTUILaunch{}, false
			}
			launch.clientOpts = append(launch.clientOpts, arg)
			continue
		case "--model", "-m", "--add-dir", "-c", "--config":
			if !assigned {
				if len(args) == 0 || strings.HasPrefix(args[0], "-") {
					return codexTUILaunch{}, false
				}
				value, args = args[0], args[1:]
			}
			if value == "" {
				return codexTUILaunch{}, false
			}
		default:
			return codexTUILaunch{}, false
		}
		switch opt {
		case "--model", "-m":
			if launch.model != "" {
				return codexTUILaunch{}, false
			}
			launch.model = value
		case "--add-dir":
			launch.addDirs = append(launch.addDirs, value)
		case "-c", "--config":
			key, setting, _ := strings.Cut(value, "=")
			switch strings.TrimSpace(key) {
			case "check_for_update_on_startup", "notice.hide_rate_limit_model_nudge":
				launch.clientOpts = append(launch.clientOpts, "-c", value)
			case "model_reasoning_effort":
				var cfg struct{ Effort string }
				if _, err := toml.Decode("Effort = "+setting, &cfg); err != nil {
					cfg.Effort = strings.TrimSpace(setting)
				}
				switch cfg.Effort {
				case "none", "minimal", "low", "medium", "high", "xhigh":
					launch.effort = cfg.Effort
				default:
					return codexTUILaunch{}, false
				}
			default:
				return codexTUILaunch{}, false
			}
		}
	}
	if len(launch.addDirs) > 0 && !launch.autoReview {
		return codexTUILaunch{}, false
	}
	launch.toolEnv = make(map[string]string)
	for _, key := range codexTUIToolEnv {
		if value := getenv(key); value != "" {
			launch.toolEnv[key] = value
		}
	}
	return launch, true
}

type codexTUIStartResult struct {
	Thread struct {
		ID  string `json:"id"`
		Cwd string `json:"cwd"`
	} `json:"thread"`
	ApprovalPolicy    string `json:"approvalPolicy"`
	ApprovalsReviewer string `json:"approvalsReviewer"`
	Sandbox           struct {
		Type                string   `json:"type"`
		WritableRoots       []string `json:"writableRoots"`
		ExcludeTmpdirEnvVar bool     `json:"excludeTmpdirEnvVar"`
		ExcludeSlashTmp     bool     `json:"excludeSlashTmp"`
		NetworkAccess       bool     `json:"networkAccess"`
	} `json:"sandbox"`
}

func (launch codexTUILaunch) attach(ctx context.Context, socket, cwd string) ([]string, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0, len(launch.addDirs))
	for _, dir := range launch.addDirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, l10n.Errorf("could not resolve a Codex additional writable directory")
		}
		roots = append(roots, root)
	}

	params := map[string]any{"cwd": cwd}
	if launch.model != "" {
		params["model"] = launch.model
	}
	if launch.autoReview {
		params["approvalPolicy"] = "on-request"
		params["approvalsReviewer"] = "auto_review"
	}
	config := make(map[string]any)
	if launch.effort != "" {
		config["model_reasoning_effort"] = launch.effort
	}
	if len(roots) > 0 {
		params["sandbox"] = "workspace-write"
		config["sandbox_workspace_write"] = map[string]any{
			"writable_roots":         roots,
			"exclude_tmpdir_env_var": true,
			"exclude_slash_tmp":      true,
			"network_access":         false,
		}
	}
	if len(launch.toolEnv) > 0 {
		config["shell_environment_policy"] = map[string]any{"set": launch.toolEnv}
	}
	if len(config) > 0 {
		params["config"] = config
	}

	var started codexTUIStartResult
	err = wsrpc.Sequential(ctx, (&net.Dialer{}).DialContext, socket, 1<<20, 4<<20, func(exchange *wsrpc.Exchange) error {
		info := map[string]any{"clientInfo": map[string]string{"name": "kagikae", "version": "1"}}
		if err := codexTUICall(exchange, 1, "initialize", info, nil); err != nil {
			return err
		}
		if err := codexTUICall(exchange, 2, "thread/start", params, &started, []byte(`{"method":"initialized"}`)); err != nil {
			return err
		}
		if !validCodexTUIThreadID(started.Thread.ID) {
			return l10n.Errorf("Codex returned an invalid thread ID")
		}
		if started.Thread.Cwd != cwd {
			return l10n.Errorf("Codex did not apply the requested working directory")
		}
		if launch.autoReview && (started.ApprovalPolicy != "on-request" || started.ApprovalsReviewer != "auto_review") {
			return l10n.Errorf("Codex did not apply the requested approval policy")
		}
		if len(roots) > 0 {
			if started.Sandbox.Type != "workspaceWrite" || started.Sandbox.NetworkAccess ||
				!started.Sandbox.ExcludeTmpdirEnvVar || !started.Sandbox.ExcludeSlashTmp ||
				len(started.Sandbox.WritableRoots) != len(roots) {
				return l10n.Errorf("Codex did not apply the requested workspace sandbox")
			}
			for _, root := range roots {
				if !slices.Contains(started.Sandbox.WritableRoots, root) {
					return l10n.Errorf("Codex did not apply a requested writable directory")
				}
			}
		}
		// Naming the thread materializes its session before the TUI resumes it.
		return codexTUICall(exchange, 3, "thread/name/set", map[string]string{"threadId": started.Thread.ID, "name": filepath.Base(cwd)}, nil)
	})
	if err != nil {
		return nil, l10n.Errorf("could not prepare the shared Codex thread: %w", err)
	}

	argv := append([]string{launch.binary, "--remote", "unix://" + socket}, launch.clientOpts...)
	argv = append(argv, "resume", started.Thread.ID)
	return append(argv, launch.prompt...), nil
}

func codexTUICall(exchange *wsrpc.Exchange, id int, method string, params, result any, preceding ...[]byte) error {
	request, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return l10n.Errorf("could not encode Codex %s", method)
	}
	response, err := exchange.Call(append(preceding, request), id)
	if err != nil {
		return l10n.Errorf("could not complete Codex %s", method)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(response, &envelope) != nil || len(envelope.Error) > 0 || len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return l10n.Errorf("Codex rejected %s", method)
	}
	if result != nil && json.Unmarshal(envelope.Result, result) != nil {
		return l10n.Errorf("Codex returned an invalid result for %s", method)
	}
	return nil
}

func validCodexTUIThreadID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}
