package cmd

import (
	"context"
	"os"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func headlessUsage() *cmdError {
	return errf(constants.ExitUsage, "run --headless requires non-terminal standard input and either --resume or --exec with a matching Claude or Codex resume command").withReason(constants.RunReasonUnsupportedOption)
}

// managedHeadlessChild binds both the account authorization and upstream argv
// to the same conversation, with exactly one new prompt after the separator.
func managedHeadlessChild(target, account string, child []string) (string, []string, error) {
	tool, err := resolveToolArg(target)
	args, prompt := splitAtDashDash(child)
	if err != nil || !config.ValidFileName(account) || len(args) < 4 || len(prompt) != 1 ||
		strings.TrimSpace(prompt[0]) == "" || args[0] != tool {
		return "", nil, headlessUsage()
	}
	switch tool {
	case constants.ToolCodex:
		if !slices.Equal(args[1:3], []string{"exec", "resume"}) || prompt[0] == "-" {
			return "", nil, headlessUsage()
		}
	case constants.ToolClaude:
		if (args[1] != "-p" && args[1] != "--print") || args[2] != "--resume" {
			return "", nil, headlessUsage()
		}
	default:
		return "", nil, headlessUsage()
	}
	id := args[3]
	if !runner.ValidCodexThreadID(id) {
		return "", nil, errf(constants.ExitUsage, "run --resume requires a conversation UUID").withReason(constants.RunReasonInvalidResumeID)
	}
	if !managedHeadlessOptions(tool, args[4:]) {
		return "", nil, headlessUsage()
	}
	if tool == constants.ToolCodex {
		id = strings.ToLower(id)
		child = slices.Clone(child)
		child[3] = id
	}
	return id, child, nil
}

func managedHeadlessOptions(tool string, args []string) bool {
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		if tool == constants.ToolCodex && flag == "--json" {
			continue
		}
		if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
			return false
		}
		value := args[0]
		args = args[1:]
		if tool == constants.ToolCodex {
			switch flag {
			case "-m":
			case "-c":
				key, _, _ := strings.Cut(value, "=")
				switch strings.TrimSpace(key) {
				case "approval_policy", "approvals_reviewer", "sandbox_mode",
					"sandbox_workspace_write.writable_roots", "model_reasoning_effort":
				default:
					return false
				}
			default:
				return false
			}
			continue
		}
		switch flag {
		case "--model", "--effort", "--permission-mode", "--add-dir":
		case "--settings":
			if !strings.HasPrefix(strings.TrimSpace(value), "{") {
				return false
			}
		case "--output-format":
			if value != "json" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func runHeadless(ctx context.Context, opts commonOpts, app *App, name string, child []string) int {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return finish(opts, headlessUsage())
	}
	tool, id := child[0], opts.RunResume
	path, err := app.switchHistory(ctx, tool, name, id)
	if err != nil {
		return finish(opts, err)
	}
	if err := app.authorizeHeadless(ctx, tool, name, id, path); err != nil {
		return finish(opts, err)
	}
	opts.switchRecord, opts.headless = path, true
	opts.RunNoPrompt = tool == constants.ToolClaude
	if !opts.RunExec {
		child = []string{tool, "--no-daemon", "exec", "resume", id, "-"}
		if tool == constants.ToolClaude {
			child = []string{tool, "--print", "--resume", id}
		}
	}
	return runRun(ctx, app, opts, runModeSharedConfig, tool, name, child)
}
