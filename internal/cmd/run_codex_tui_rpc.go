package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

type codexTUILaunch struct {
	binary       string
	model        string
	effort       string
	clientOpts   []string
	prompt       []string
	terminal     bool
	required     bool // the terminal-local connection or nothing
	passEnv      []string
	autoReview   bool
	addDirs      []string
	resumeID     string
	fork         bool // a copy of resumeID instead of itself
	browserLogin codexBrowserVerification
	startupNote  func(message)
}

func parseCodexTUILaunch(child []string, terminalLocal bool) (codexTUILaunch, bool) {
	if len(child) == 0 || filepath.Base(child[0]) != "codex" {
		return codexTUILaunch{}, false
	}
	launch := codexTUILaunch{binary: child[0], terminal: terminalLocal}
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
		case "resume":
			if !launch.terminal || assigned || launch.resumeID != "" || len(args) == 0 || !runner.ValidCodexThreadID(args[0]) {
				return codexTUILaunch{}, false
			}
			launch.resumeID, args = strings.ToLower(args[0]), args[1:]
			continue
		case "--approve-for-me":
			if !launch.terminal || assigned {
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
		case "--model", "-m", "-c", "--config", "--add-dir":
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
		case "--add-dir":
			if !launch.terminal {
				return codexTUILaunch{}, false
			}
			launch.addDirs = append(launch.addDirs, value)
		case "--model", "-m":
			if launch.model != "" {
				return codexTUILaunch{}, false
			}
			launch.model = value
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
	return launch, true
}

type codexTUIStartResult struct {
	Thread struct {
		ID  string `json:"id"`
		Cwd string `json:"cwd"`
	} `json:"thread"`
}

func (launch codexTUILaunch) attach(ctx context.Context, socket, cwd string) ([]string, string, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, "", err
	}
	params := map[string]any{"cwd": cwd}
	if launch.model != "" {
		params["model"] = launch.model
	}
	if launch.effort != "" {
		params["config"] = map[string]string{"model_reasoning_effort": launch.effort}
	}

	var started codexTUIStartResult
	var generation string
	err = wsrpc.Sequential(ctx, runner.CaptureCodexAppServerPeer(nil, &generation), socket, 1<<20, 4<<20, func(exchange *wsrpc.Exchange) error {
		info := map[string]any{"clientInfo": map[string]string{"name": "kagikae", "version": "1"}}
		if err := codexTUICall(exchange, 1, "initialize", info, nil); err != nil {
			return err
		}
		if err := codexTUICall(exchange, 2, "thread/start", params, &started, []byte(`{"method":"initialized"}`)); err != nil {
			return err
		}
		if !runner.ValidCodexThreadID(started.Thread.ID) {
			return l10n.Errorf("Codex returned an invalid thread ID")
		}
		if started.Thread.Cwd != cwd {
			return l10n.Errorf("Codex did not apply the requested working directory")
		}
		// Naming the thread materializes its session before the TUI resumes it.
		return codexTUICall(exchange, 3, "thread/name/set", map[string]string{"threadId": started.Thread.ID, "name": filepath.Base(cwd)}, nil)
	})
	if err != nil {
		return nil, "", l10n.Errorf("could not prepare the shared Codex thread: %w", err)
	}

	argv := append([]string{launch.binary, "--remote", "unix://" + socket}, launch.clientOpts...)
	argv = append(argv, "resume", started.Thread.ID)
	return append(argv, launch.prompt...), generation, nil
}

func codexTUICall(exchange *wsrpc.Exchange, id int, method string, params, result any, preceding ...[]byte) error {
	request, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return l10n.Errorf("could not encode Codex %s", method)
	}
	response, err := exchange.Call(append(preceding, request), id)
	if err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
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
