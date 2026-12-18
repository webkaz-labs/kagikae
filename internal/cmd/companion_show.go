package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/companion/effective"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// companionValue is one identity value of `kae companion show --json` and where
// it comes from (docs/CLI.md § `kae companion show --json`).
type companionValue struct {
	Value    string                    `json:"value,omitempty"`
	Source   constants.CompanionSource `json:"source"`
	Variable string                    `json:"variable,omitempty"`
	File     string                    `json:"file,omitempty"`
	// Bound is the value the directory's profile binds, when it binds one.
	Bound string `json:"bound,omitempty"`
}

type companionPerson struct {
	Name  companionValue `json:"name"`
	Email companionValue `json:"email"`
}

// shownAs reports whether p prints the same as q: the same values, sources and
// overridden bound values. Where they come from may differ.
func (p companionPerson) shownAs(q companionPerson) bool {
	shown := func(v companionValue) [3]string { return [3]string{v.Value, string(v.Source), overriddenBound(v)} }
	return shown(p.Name) == shown(q.Name) && shown(p.Email) == shown(q.Email)
}

type companionShowGit struct {
	State     constants.CompanionGitState `json:"state"`
	Author    companionPerson             `json:"author"`
	Committer companionPerson             `json:"committer"`
}

type companionShowGH struct {
	Login companionValue `json:"login"`
}

// companionShowDir is one bound directory's effective identity.
type companionShowDir struct {
	Directory string                       `json:"directory"`
	Profile   string                       `json:"profile"`
	Mise      constants.CompanionMiseState `json:"mise"`
	Git       companionShowGit             `json:"git"`
	GH        companionShowGH              `json:"gh"`
}

// companionShowReport is the JSON contract of `kae companion show`.
type companionShowReport struct {
	SchemaVersion    int                                 `json:"schema_version"`
	BoundDirectories reportschema.List[companionShowDir] `json:"bound_directories"`
}

// companionShowWorkers bounds how many directories are judged at once. A
// variable so a test can order the directories.
var companionShowWorkers = 4

// companionShowDeadline bounds the whole judgment; a directory not finished by
// then is reported failed, so a caller that waits a minute still gets the rest.
const companionShowDeadline = 45 * time.Second

// companionShowWithDeadline bounds ctx by companionShowDeadline. A variable so
// a test can choose when the deadline fires.
var companionShowWithDeadline = func(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, companionShowDeadline)
}

func runCompanionShow(ctx context.Context, app *App, opts commonOpts) int {
	// An interrupt ends the mise and git runs, and the programs they started.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, err := buildCompanionShow(ctx, app)
	if ctx.Err() != nil {
		return constants.ExitCancelled
	}
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printCompanionShow(app, report)
	return constants.ExitOK
}

// buildCompanionShow judges every directory `kae ls --pins` lists. It reads the
// config only for what profiles bind; a missing config binds nothing.
func buildCompanionShow(ctx context.Context, app *App) (*companionShowReport, error) {
	pins, err := buildLsPins(app, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := companionShowWithDeadline(ctx)
	defer cancel()
	mise, _ := app.Env.LookPath("mise")
	git, _ := app.Env.LookPath("git")
	env := companionShowEnv()
	bindings := app.companionBindings(pins.BoundDirectories)
	owner := effective.Owner{
		Fragment: func(path string) bool {
			return strings.HasSuffix(filepath.Clean(path), string(filepath.Separator)+fragmentRelPath)
		},
		GitConfig: app.isCompanionGitConfig,
	}
	places := effective.GHPlaces{
		Home: app.Env.Home, XDGConfigHome: app.Env.Getenv("XDG_CONFIG_HOME"),
		AppData: app.Env.Getenv("AppData"), Windows: runtime.GOOS == "windows",
	}
	dirs := make([]companionShowDir, len(pins.BoundDirectories))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range companionShowWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				pin := pins.BoundDirectories[i]
				dirs[i] = judgeCompanionDir(ctx, bindings, pin.Directory, pin.Profile, mise, git, env, owner, places)
			}
		}()
	}
	for i := range dirs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return &companionShowReport{SchemaVersion: constants.SchemaVersion, BoundDirectories: dirs}, nil
}

// companionShowEnv is kae's environment without the variables that pick an
// identity: they describe kae's own directory, not the judged one.
func companionShowEnv() []string {
	removed := []string{}
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); !effective.Inherited(name) {
			removed = append(removed, name)
		}
	}
	return runner.Environ(removed...)
}

// isCompanionGitConfig reports whether path is under kae's generated companion
// configuration.
func (app *App) isCompanionGitConfig(path string) bool {
	root := app.Paths.CompanionsRoot() + string(filepath.Separator)
	return path != "" && strings.HasPrefix(filepath.Clean(path), root)
}

// companionBindings says which binding sets a companion in a directory. Bound
// directories nest: a profile that does not bind a companion leaves the one a
// binding above it sets in effect, as mise applies the nearest config that sets
// a variable.
type companionBindings struct {
	profiles map[string]string // a bound directory, also with links resolved → its profile
	config   *config.Config
}

func (app *App) companionBindings(pins []boundDir) companionBindings {
	b := companionBindings{profiles: map[string]string{}, config: app.Config}
	for _, pin := range pins {
		if pin.Profile == "" {
			continue
		}
		b.profiles[filepath.Clean(pin.Directory)] = pin.Profile
		if real, err := filepath.EvalSymlinks(pin.Directory); err == nil {
			b.profiles[real] = pin.Profile
		}
	}
	return b
}

// knobs is what the profile bound at dir binds for companion id, if it binds it.
func (b companionBindings) knobs(dir, id string) (map[string]string, bool) {
	profile, ok := b.profiles[filepath.Clean(dir)]
	if !ok || b.config == nil {
		return nil, false
	}
	data, ok := b.config.Profiles[profile].Companions[id]
	return data, ok
}

// nearest is what the nearest binding at or above dir that binds companion id
// binds; nil when none does.
func (b companionBindings) nearest(dir, id string) map[string]string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if data, ok := b.knobs(d, id); ok {
			return data
		}
		if filepath.Dir(d) == d {
			return nil
		}
	}
}

// ghLogin is the login the binding whose fragment is at fragment recorded for
// its gh token; "" when kae does not know it.
func (b companionBindings) ghLogin(fragment string) string {
	dir, ok := strings.CutSuffix(filepath.Clean(fragment), string(filepath.Separator)+fragmentRelPath)
	if !ok {
		return ""
	}
	data, _ := b.knobs(dir, constants.CompanionGH)
	return data[constants.CompanionKnobExpectedLogin]
}

func judgeCompanionDir(ctx context.Context, bindings companionBindings, dir, profile, mise, git string, env []string,
	owner effective.Owner, places effective.GHPlaces,
) companionShowDir {
	vars, miseState := effective.ReadMise(ctx, mise, dir, filepath.Join(dir, fragmentRelPath), env)
	identity := effective.ReadGit(ctx, git, dir, env, vars, owner)
	gitBound := bindings.nearest(dir, constants.CompanionGit)
	person := func(p effective.Person) companionPerson {
		return companionPerson{
			Name:  reportedCompanionValue(p.Name, gitBound[constants.CompanionGitKnobName]),
			Email: reportedCompanionValue(p.Email, gitBound[constants.CompanionGitKnobEmail]),
		}
	}
	login := effective.ReadGH(vars, places, owner, bindings.ghLogin)
	boundLogin := bindings.nearest(dir, constants.CompanionGH)[constants.CompanionKnobExpectedLogin]
	return companionShowDir{
		Directory: dir, Profile: profile, Mise: miseState,
		Git: companionShowGit{State: identity.State, Author: person(identity.Author), Committer: person(identity.Committer)},
		GH:  companionShowGH{Login: reportedCompanionValue(login, boundLogin)},
	}
}

// reportedCompanionValue sanitizes a value read from files kae does not own, so
// a hostile config cannot put terminal escapes in the report.
func reportedCompanionValue(v effective.Value, bound string) companionValue {
	return companionValue{
		Value: sanitizeIdentity(v.Value), Source: v.Source, Variable: v.Variable,
		File: sanitizeIdentity(v.File), Bound: sanitizeIdentity(bound),
	}
}

// companionSourceWord is a source as the human report and Desktop name it.
func companionSourceWord(source constants.CompanionSource) string {
	switch source {
	case constants.CompanionSourceKae:
		return l10n.Sprintf("kae companion")
	case constants.CompanionSourceOther:
		return l10n.Sprintf("not kae")
	default:
		return l10n.Sprintf("not set")
	}
}

func printCompanionShow(app *App, report *companionShowReport) {
	if len(report.BoundDirectories) == 0 {
		reportf("Bound directories: (none); run: kae pin <profile>")
		return
	}
	for _, dir := range report.BoundDirectories {
		if dir.Profile != "" {
			reportf("%s (profile %s)", app.displayPath(dir.Directory), dir.Profile)
		} else {
			reportf("%s (no profile)", app.displayPath(dir.Directory))
		}
		switch dir.Mise {
		case constants.CompanionMiseUntrusted:
			reportf("  mise does not trust kae's config here, so the kae binding is not in effect")
		case constants.CompanionMiseMissing:
			reportf("  mise is not on PATH, so a kae binding is not in effect")
		case constants.CompanionMiseFailed:
			reportf("  mise env failed here, so this is judged without mise")
		}
		reportf("  git  %s", companionGitLine(dir.Git.State, dir.Git.Author))
		if !dir.Git.Committer.shownAs(dir.Git.Author) {
			reportf("       committer: %s", companionGitLine(dir.Git.State, dir.Git.Committer))
		}
		reportf("  gh   %s", companionValueLine(dir.GH.Login, l10n.Sprintf("login unknown")))
	}
}

func companionGitLine(state constants.CompanionGitState, p companionPerson) string {
	switch state {
	case constants.CompanionGitNoBinary:
		return l10n.Sprintf("git is not on PATH")
	case constants.CompanionGitFailed:
		return l10n.Sprintf("git config could not be read")
	}
	// Name and email share one source word when they share a source.
	if p.Name.Source == p.Email.Source {
		return withSourceWord(joinNameEmail(p.Name.Value, p.Email.Value), p.Name.Source,
			joinNameEmail(overriddenBound(p.Name), overriddenBound(p.Email)))
	}
	return withSourceWord(p.Name.Value, p.Name.Source, overriddenBound(p.Name)) + ", " +
		withSourceWord(joinNameEmail("", p.Email.Value), p.Email.Source, joinNameEmail("", overriddenBound(p.Email)))
}

// joinNameEmail spells a git identity as git does, "name <email>", with either
// part left out when it is empty.
func joinNameEmail(name, email string) string {
	switch {
	case email == "":
		return name
	case name == "":
		return "<" + email + ">"
	}
	return name + " <" + email + ">"
}

// overriddenBound is what the binding sets when it differs from the value in
// effect, else "".
func overriddenBound(v companionValue) string {
	if v.Bound != v.Value {
		return v.Bound
	}
	return ""
}

// companionValueLine is a value with its source word, and what the binding
// sets when another source overrides it.
func companionValueLine(v companionValue, unknown string) string {
	value := v.Value
	if value == "" && v.Source != constants.CompanionSourceUnset {
		value = unknown
	}
	return withSourceWord(value, v.Source, overriddenBound(v))
}

// withSourceWord is value followed by its source word, and the bound value when
// it is not the one in effect.
func withSourceWord(value string, source constants.CompanionSource, bound string) string {
	line := "[" + companionSourceWord(source) + "]"
	if value != "" {
		line = value + "  " + line
	}
	if bound != "" {
		line += "  " + l10n.Sprintf("(bound: %s)", bound)
	}
	return line
}
