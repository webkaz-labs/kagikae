# Changelog

## Unreleased

- Codex terminal-local selection defaults to terminal and Codex support checks.
  Set `[tools.codex].terminal_local` to `auto`, `always` or `never`.
- Added `[tools.codex].terminal_local_env` for additional executor-only environment names.

- Added versioned Codex connection status with PID, account, route, thread load
  and terminal-local control ownership. Use `kae run --connection-status --json codex <account>`.
- Added repeatable `kae run --pass-env NAME` for caller context in terminal-local
  Codex executors. Callers supply their variable names explicitly.
- Added machine-readable `reason` values for terminal-local launch refusals.
  Existing exit-code classes and the process-replacement meaning of `--exec`
  are preserved. See [Codex connection status](docs/CLI.md#codex-connection-status).
