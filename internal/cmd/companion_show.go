package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/companion/effective"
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

// companionShowWorkers bounds how many directories are judged at once.
const companionShowWorkers = 4

func runCompanionShow(ctx context.Context, app *App, opts commonOpts) int {
	report, err := buildCompanionShow(ctx, app)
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
	mise, _ := app.Env.LookPath("mise")
	git, _ := app.Env.LookPath("git")
	env := companionShowEnv()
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
				dirs[i] = app.judgeCompanionDir(ctx, pin.Directory, pin.Profile, mise, git, env, owner, places)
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
	root := filepath.Join(app.Paths.DataDir, "companion") + string(filepath.Separator)
	return path != "" && strings.HasPrefix(filepath.Clean(path), root)
}

func (app *App) judgeCompanionDir(ctx context.Context, dir, profile, mise, git string, env []string,
	owner effective.Owner, places effective.GHPlaces,
) companionShowDir {
	vars, miseState := effective.ReadMise(ctx, mise, dir, env)
	identity := effective.ReadGit(ctx, git, dir, env, vars, owner)
	// What the directory's profile binds; a missing config or profile binds nothing.
	var gitBound map[string]string
	boundLogin := ""
	if app.Config != nil {
		if p, ok := app.Config.Profiles[profile]; ok {
			gitBound = p.Companions[constants.CompanionGit]
			boundLogin = p.Companions[constants.CompanionGH][constants.CompanionKnobExpectedLogin]
		}
	}
	person := func(p effective.Person) companionPerson {
		return companionPerson{
			Name:  reportedCompanionValue(p.Name, gitBound["name"]),
			Email: reportedCompanionValue(p.Email, gitBound["email"]),
		}
	}
	login := effective.ReadGH(vars, places, owner, boundLogin)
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
			reportf("  mise does not trust a config here, so a kae binding is not in effect")
		case constants.CompanionMiseMissing:
			reportf("  mise is not on PATH, so a kae binding is not in effect")
		case constants.CompanionMiseFailed:
			reportf("  mise env failed here, so this is judged without mise")
		}
		reportf("  git  %s", companionGitLine(dir.Git.State, dir.Git.Author))
		if dir.Git.Committer != dir.Git.Author {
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
	// One source word for both when they agree and kae binds nothing else.
	overridden := func(v companionValue) bool { return v.Bound != "" && v.Bound != v.Value }
	if p.Name.Source == p.Email.Source && !overridden(p.Name) && !overridden(p.Email) {
		if p.Name.Source == constants.CompanionSourceUnset {
			return "[" + companionSourceWord(p.Name.Source) + "]"
		}
		return p.Name.Value + " <" + p.Email.Value + ">  [" + companionSourceWord(p.Name.Source) + "]"
	}
	return companionValueLine(p.Name, "") + ", " + companionValueLine(p.Email, "")
}

// companionValueLine is a value with its source word, and what kae binds when
// another source overrides it.
func companionValueLine(v companionValue, unknown string) string {
	value := v.Value
	if value == "" && v.Source != constants.CompanionSourceUnset {
		value = unknown
	}
	line := "[" + companionSourceWord(v.Source) + "]"
	if value != "" {
		line = value + "  " + line
	}
	if v.Bound != "" && v.Bound != v.Value {
		line += "  " + l10n.Sprintf("(kae sets: %s)", v.Bound)
	}
	return line
}
