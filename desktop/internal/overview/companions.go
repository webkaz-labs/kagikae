package overview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// The Companions page shows, for every bound directory, the git identity and
// gh login that take effect there and where each comes from, as
// kae companion show --json reports them. It only reads: desktop/DESIGN.md
// § Companions in management.

// companionValue is one value and its source: "kae", "other" or "unset".
type companionValue struct {
	Value, Source, Variable, File, Bound string
}

// overriddenBound is what the binding sets when it is not the value in effect,
// else "".
func (v companionValue) overriddenBound() string {
	if v.Bound != v.Value {
		return v.Bound
	}
	return ""
}

type companionPerson struct{ Name, Email companionValue }

// shownAs reports whether p reads the same as q in the table: the same values,
// sources and overridden bound values. Where they come from may differ.
func (p companionPerson) shownAs(q companionPerson) bool {
	shown := func(v companionValue) [3]string { return [3]string{v.Value, v.Source, v.overriddenBound()} }
	return shown(p.Name) == shown(q.Name) && shown(p.Email) == shown(q.Email)
}

// companionDirectory is one bound directory's row.
type companionDirectory struct {
	Directory, Profile, Mise, GitState string
	Author, Committer                  companionPerson
	Login                              companionValue
}

// companionList is one reading of kae companion show --json.
type companionList struct {
	Directories []companionDirectory
	ObservedAt  time.Time
}

var (
	companionSources   = []string{"kae", "other", "unset"}
	companionMiseState = []string{"applied", "untrusted", "missing", "failed"}
	companionGitStates = []string{"read", "no_binary", "failed"}
)

// shownText is s when it is short and free of control characters, else "".
func shownText(s string) string {
	if len(s) > 512 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return s
}

// decodeCompanionList accepts a schema-1 report whose directories are absolute
// and whose tokens are the report's. A value with a control character is
// dropped rather than shown.
func decodeCompanionList(raw []byte) (companionList, bool) {
	type wireValue struct {
		Value    string `json:"value"`
		Source   string `json:"source"`
		Variable string `json:"variable"`
		File     string `json:"file"`
		Bound    string `json:"bound"`
	}
	type wirePerson struct {
		Name  wireValue `json:"name"`
		Email wireValue `json:"email"`
	}
	var wire struct {
		Version     int `json:"schema_version"`
		Directories []struct {
			Directory string `json:"directory"`
			Profile   string `json:"profile"`
			Mise      string `json:"mise"`
			Git       struct {
				State     string     `json:"state"`
				Author    wirePerson `json:"author"`
				Committer wirePerson `json:"committer"`
			} `json:"git"`
			GH struct {
				Login wireValue `json:"login"`
			} `json:"gh"`
		} `json:"bound_directories"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Version != 1 || wire.Directories == nil {
		return companionList{}, false
	}
	ok := true
	value := func(w wireValue) companionValue {
		if !slices.Contains(companionSources, w.Source) {
			ok = false
		}
		return companionValue{Value: shownText(w.Value), Source: w.Source, Variable: shownText(w.Variable), File: shownText(w.File), Bound: shownText(w.Bound)}
	}
	person := func(w wirePerson) companionPerson { return companionPerson{Name: value(w.Name), Email: value(w.Email)} }
	list := companionList{Directories: make([]companionDirectory, 0, len(wire.Directories))}
	for _, d := range wire.Directories {
		if !absolutePath(d.Directory) || shownText(d.Directory) == "" || !slices.Contains(companionMiseState, d.Mise) ||
			!slices.Contains(companionGitStates, d.Git.State) || d.Profile != "" && !validProfileName(d.Profile) {
			return companionList{}, false
		}
		list.Directories = append(list.Directories, companionDirectory{
			Directory: filepath.Clean(d.Directory), Profile: d.Profile, Mise: d.Mise, GitState: d.Git.State,
			Author: person(d.Git.Author), Committer: person(d.Git.Committer), Login: value(d.GH.Login),
		})
	}
	if !ok {
		return companionList{}, false
	}
	return list, true
}

// errCompanionsUnsupported is a CLI too old to have kae companion show.
var errCompanionsUnsupported = errors.New("kae companion show is not supported")

// companions reads kae companion show --json. It runs mise and git in every
// bound directory, so it gets more time than a listing.
func (r *Reader) companions(ctx context.Context) (companionList, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// kae runs mise and git in every bound directory, and mise may start programs
	// of its own: a cancelled read interrupts kae so it ends them first.
	result, err := r.readRequest(ctx, runner.ReadRequest{
		Binary: r.binary, Dir: r.dir, Args: []string{"companion", "show", "--json"}, InterruptOnCancel: true,
	})
	if err != nil {
		if ctx.Err() == nil && result.ExitCode == 64 {
			return companionList{}, errCompanionsUnsupported
		}
		return companionList{}, errRead
	}
	list, ok := decodeCompanionList(result.Stdout)
	if !ok {
		return companionList{}, errRead
	}
	return list, nil
}

// companionsReading is the page's latest reading and the read in flight.
type companionsReading struct {
	list        *companionList
	failed      bool
	unsupported bool
	cancel      context.CancelFunc
	// sourcesOpen opens the disclosure of where each value comes from.
	sourcesOpen bool
}

// readCompanions starts a read unless one is running.
func (a *App) readCompanions() {
	read := &a.companionsReading
	if read.cancel != nil || !a.canReadManagement() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	read.cancel = cancel
	reader, publish, clock := a.Reader, a.Publish, a.Now
	go func() {
		list, err := reader.companions(ctx)
		observedAt := clock()
		publish(func() {
			if read.cancel == nil || ctx.Err() != nil {
				return
			}
			cancel()
			read.cancel = nil
			if err != nil {
				read.failed, read.unsupported = true, errors.Is(err, errCompanionsUnsupported)
				return
			}
			list.ObservedAt = observedAt
			read.list, read.failed, read.unsupported = &list, false, false
		})
	}()
}

// cancelCompanionsRead drops a read in flight; its result is discarded.
func (a *App) cancelCompanionsRead() {
	if cancel := a.companionsReading.cancel; cancel != nil {
		cancel()
		a.companionsReading.cancel = nil
	}
}
