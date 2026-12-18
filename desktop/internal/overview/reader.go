package overview

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// Reader projects only the read-only CLI fields this interface displays.
type Reader struct {
	binary string
	dir    string
	run    runner.ReadRun
}
type accountResult struct {
	accounts           []Account
	partial            bool
	sharedClaudeUsage  *Reading
	isolatedSelections map[string]string
	claudePlaintext    []string
	// claudeLoginMismatch is the listing's claude_login_mismatch, or nil.
	claudeLoginMismatch *claudeLoginMismatch
}
type (
	// managementScope is what a management read covers: the tool of the
	// places and the selected project. The CLI requests use no account.
	managementScope  struct{ Tool, Project string }
	managementResult struct {
		pinReadback                      string
		Scope                            managementScope
		ObservedAt                       time.Time
		InventoryDir                     string
		Pins                             []binding
		Places, Kae                      []place
		PinsState, PlacesState, KaeState string
		retainedPinsAt, retainedPlacesAt time.Time
		retainedKaeAt                    time.Time
		// folderTools is what applies in a project with no record, and
		// folderProblem the message key of why it could not be read.
		folderTools   []folderTool
		folderProblem string
	}
)

type binding struct {
	Directory string            `json:"directory"`
	Mode      string            `json:"mode"`
	Profile   string            `json:"profile"`
	Accounts  map[string]string `json:"accounts"`
	Stores    map[string]string `json:"stores"`
}
type place struct {
	Group    string   `json:"group"`
	Kind     string   `json:"kind"`
	Path     string   `json:"path"`
	Exists   bool     `json:"exists"`
	InEffect bool     `json:"in_effect"`
	Source   string   `json:"source"`
	Mode     string   `json:"mode"`
	Account  string   `json:"account"`
	Applies  []string `json:"applies"`
}

func NewReader(binary string, run runner.ReadRun) (*Reader, error) {
	if !absolutePath(binary) || run == nil {
		return nil, errRead
	}
	return &Reader{binary: binary, dir: filepath.Dir(binary), run: run}, nil
}

func absolutePath(path string) bool {
	return path != "" && len(path) <= 4096 && utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path && strings.IndexFunc(path, unicode.IsControl) < 0
}

func (r *Reader) read(ctx context.Context, dir string, args ...string) (runner.ReadResult, error) {
	return r.readRequest(ctx, runner.ReadRequest{Binary: r.binary, Dir: dir, Args: args})
}

// readRequest is read for a request that sets more than its argv.
func (r *Reader) readRequest(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
	if ctx.Err() != nil {
		return runner.ReadResult{}, errRead
	}
	result, err := r.run(ctx, request)
	if ctx.Err() != nil || err != nil || result.ExitCode != 0 || len(result.Stdout) > 1<<20 {
		return runner.ReadResult{ExitCode: result.ExitCode}, errRead
	}
	return result, nil
}

func (r *Reader) accounts(ctx context.Context) (accountResult, error) {
	return r.readAccounts(ctx, false)
}

func (r *Reader) cachedAccounts(ctx context.Context) (accountResult, error) {
	return r.readAccounts(ctx, true)
}

func (r *Reader) readAccounts(ctx context.Context, cached bool) (accountResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"ls", "account"}
	if cached {
		args = append(args, "--cached-only")
	}
	args = append(args, "--json")
	result, err := r.read(ctx, r.dir, args...)
	if err != nil {
		return accountResult{}, errRead
	}
	inventory, err := decodeAccountInventory(result.Stdout)
	if err != nil {
		return accountResult{}, errRead
	}
	inventory.partial = result.Warning
	return inventory, nil
}

func (r *Reader) management(ctx context.Context, scope managementScope) managementResult {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result := managementResult{Scope: scope, InventoryDir: r.dir, PinsState: "unavailable", KaeState: "unavailable", PlacesState: "notRead"}
	raw, err := r.read(ctx, r.dir, "ls", "pin", "--json")
	var pins struct {
		Schema int       `json:"schema_version"`
		Pins   []binding `json:"bound_directories"`
	}
	if err == nil && json.Unmarshal(raw.Stdout, &pins) == nil && pins.Schema == 1 && pins.Pins != nil && validBindings(pins.Pins) {
		result.Pins = pins.Pins
		result.PinsState = readState(raw.Warning)
	}
	raw, err = r.read(ctx, r.dir, "ls", "kae", "--json")
	if err == nil {
		if places, ok := decodePlaces(raw.Stdout, "kae"); ok {
			result.Kae = places
			result.KaeState = readState(raw.Warning)
		}
	}
	if !absolutePath(scope.Project) || scope.Tool != "claude" && scope.Tool != "codex" {
		return result
	}
	recorded := slices.ContainsFunc(result.Pins, func(pin binding) bool { return pin.Directory == scope.Project })
	if result.PinsState != "unavailable" && !recorded {
		for _, tool := range []string{"claude", "codex"} {
			places, state := r.places(ctx, scope.Project, tool)
			row, directory := resolveFolderTool(tool, scope.Project, places, state, result.Pins)
			if directory != "" {
				// The record's own path, so that this read and a later rebind
				// run where the binding was made.
				result.Scope.Project, result.folderTools = directory, nil
				result.Places, result.PlacesState = r.places(ctx, directory, scope.Tool)
				return result
			}
			result.folderTools = append(result.folderTools, row)
			if tool == scope.Tool {
				result.Places, result.PlacesState = places, state
			}
		}
	} else {
		result.Places, result.PlacesState = r.places(ctx, scope.Project, scope.Tool)
	}
	if result.PlacesState == "unavailable" && ctx.Err() == nil {
		result.folderProblem = folderProblem(scope.Project)
	}
	return result
}

// places reads tool's places in directory.
func (r *Reader) places(ctx context.Context, directory, tool string) ([]place, string) {
	raw, err := r.read(ctx, directory, "ls", tool, "--places-only", "--json")
	if err != nil {
		return nil, "unavailable"
	}
	places, ok := decodePlaces(raw.Stdout, tool)
	if !ok {
		return nil, "unavailable"
	}
	return places, readState(raw.Warning)
}

func (result *managementResult) retainUnavailable(inventory, scoped *managementResult) {
	if inventory != nil && inventory.InventoryDir == result.InventoryDir {
		if result.PinsState == "unavailable" && inventory.Pins != nil {
			result.Pins = inventory.Pins
			result.retainedPinsAt = retainedManagementTime(inventory.retainedPinsAt, inventory.ObservedAt)
		}
		if result.KaeState == "unavailable" && inventory.Kae != nil {
			result.Kae = inventory.Kae
			result.retainedKaeAt = retainedManagementTime(inventory.retainedKaeAt, inventory.ObservedAt)
		}
	}
	if result.PlacesState == "unavailable" && scoped != nil && scoped.InventoryDir == result.InventoryDir &&
		scoped.Scope == result.Scope && scoped.Places != nil {
		result.Places = scoped.Places
		result.retainedPlacesAt = retainedManagementTime(scoped.retainedPlacesAt, scoped.ObservedAt)
	}
}

func retainedManagementTime(retained, observed time.Time) time.Time {
	if retained.IsZero() {
		return observed
	}
	return retained
}

func readState(partial bool) string {
	if partial {
		return "partial"
	}
	return "available"
}

func validBindings(rows []binding) bool {
	for _, row := range rows {
		if row.Accounts == nil || !absolutePath(row.Directory) || (row.Mode != "shared" && row.Mode != "isolated" && row.Mode != "tree") || (row.Profile != "" && !safeName.MatchString(row.Profile)) {
			return false
		}
		for tool, name := range row.Accounts {
			if !safeName.MatchString(tool) || !safeName.MatchString(name) {
				return false
			}
		}
		for tool, path := range row.Stores {
			if !safeName.MatchString(tool) || !absolutePath(path) {
				return false
			}
		}
	}
	return true
}

func decodePlaces(raw []byte, group string) ([]place, bool) {
	var report struct {
		Schema int     `json:"schema_version"`
		Tool   string  `json:"tool"`
		Group  string  `json:"group"`
		Places []place `json:"places"`
	}
	if json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Places == nil {
		return nil, false
	}
	if group == "kae" {
		if report.Group != group {
			return nil, false
		}
	} else if report.Tool != group {
		return nil, false
	}
	for _, row := range report.Places {
		kinds := []string{"user", "session", "project", "below", "home"}
		if group == "kae" {
			kinds = []string{"config", "data", "state"}
		}
		if row.Group != group || !slices.Contains(kinds, row.Kind) || !absolutePath(row.Path) {
			return nil, false
		}
		if row.Source != "" && !slices.Contains([]string{"pin", "global", "explicit"}, row.Source) || row.Mode != "" && !slices.Contains([]string{"shared", "isolated", "tree", "sync", "auth"}, row.Mode) || row.Account != "" && !safeName.MatchString(row.Account) {
			return nil, false
		}
		for _, applies := range row.Applies {
			if !slices.Contains([]string{"settings", "local-settings", "skills-agents", "instructions"}, applies) {
				return nil, false
			}
		}
	}
	return report.Places, true
}

func (p *place) UnmarshalJSON(raw []byte) error {
	type row place
	var wire struct {
		row
		Exists   *bool `json:"exists"`
		InEffect *bool `json:"in_effect"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Exists == nil || wire.InEffect == nil {
		return errRead
	}
	*p = place(wire.row)
	p.Exists = *wire.Exists
	p.InEffect = *wire.InEffect
	return nil
}
