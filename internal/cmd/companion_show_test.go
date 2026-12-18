package cmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

const showSecret = "gho_showsecret0123456789"

// showFake answers mise and git per directory.
type showFake struct {
	answers map[string]runner.Result // "<dir> <program> <first arg>"
	envs    map[string][]string
	// untrusted is, per directory, a config mise refuses until it is ignored.
	untrusted map[string]string
	// mu guards envs: directories are judged concurrently.
	mu sync.Mutex
}

func (f *showFake) Run(_ context.Context, req runner.Request) runner.Result {
	key := req.Dir + " " + filepath.Base(req.Name) + " " + req.Args[0]
	f.mu.Lock()
	f.envs[key] = req.Env
	f.mu.Unlock()
	if path, ok := f.untrusted[req.Dir]; ok && key == req.Dir+" mise env" && !slices.ContainsFunc(req.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "MISE_IGNORED_CONFIG_PATHS=") && strings.Contains(entry, path)
	}) {
		return runner.Result{Code: 1, Stderr: "mise ERROR Config files in " + path + " are not trusted.\n"}
	}
	if r, ok := f.answers[key]; ok {
		return r
	}
	return runner.Result{Code: 1}
}

// showApp binds main-app to profile main and side-project to profile side.
// main binds git and gh; side binds git only.
func showApp(t *testing.T) (*App, string, string) {
	t.Helper()
	app := companionCLIApp(t)
	app.Config.Profiles["main"] = config.Profile{
		Accounts: map[string]string{constants.ToolClaude: "main"},
		Companions: map[string]config.CompanionData{
			constants.CompanionGit: {"name": "main", "email": "you@example.com"},
			constants.CompanionGH:  {"GH_TOKEN": "", constants.CompanionKnobExpectedLogin: "main"},
		},
	}
	app.Config.Profiles["side"] = config.Profile{
		Accounts:   map[string]string{constants.ToolClaude: "side"},
		Companions: map[string]config.CompanionData{constants.CompanionGit: {"name": "side", "email": "you@example.com"}},
	}
	app.Env.LookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	root := t.TempDir()
	mainDir, sideDir := filepath.Join(root, "main-app"), filepath.Join(root, "side-project")
	for dir, profile := range map[string]string{mainDir: "main", sideDir: "side"} {
		writeFile(t, filepath.Join(dir, fragmentRelPath), "# kae:profile="+profile+"\n")
		if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
			t.Fatal(err)
		}
	}
	return app, mainDir, sideDir
}

func miseJSON(t *testing.T, vars map[string][2]string) string {
	t.Helper()
	wire := map[string]map[string]string{}
	for name, v := range vars {
		wire[name] = map[string]string{"source": v[0], "value": v[1]}
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func gitZ(records ...[3]string) string {
	var b strings.Builder
	for _, r := range records {
		b.WriteString("file:" + r[0] + "\x00" + r[1] + "\n" + r[2] + "\x00")
	}
	return b.String()
}

func runShow(t *testing.T, app *App, fake *showFake, format string) (int, string) {
	t.Helper()
	var code int
	var out string
	runner.With(fake, func() {
		code, out = captureStdout(t, func() int { return runCompanionShow(context.Background(), app, commonOpts{Format: format}) })
	})
	return code, out
}

func TestCompanionShowSourcesAndOverride(t *testing.T) {
	app, mainDir, sideDir := showApp(t)
	kaeGit := app.Paths.CompanionConfigFile("main", constants.CompanionGit)
	mainFragment := filepath.Join(mainDir, fragmentRelPath)
	dotfiles := filepath.Join(filepath.Dir(sideDir), "mise.toml")
	fake := &showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		// main-app: kae's git config and kae's gh token; another config's secret too.
		mainDir + " mise env": {Stdout: miseJSON(t, map[string][2]string{
			"GIT_CONFIG_GLOBAL": {mainFragment, kaeGit},
			"GH_TOKEN":          {mainFragment, showSecret},
			"OTHER_TOKEN":       {dotfiles, showSecret},
		})},
		mainDir + " git config": {Stdout: gitZ([3]string{kaeGit, "user.name", "main"}, [3]string{kaeGit, "user.email", "you@example.com"})},
		// side-project: dotfiles override the author and point gh elsewhere; nothing for gh there.
		sideDir + " mise env": {Stdout: miseJSON(t, map[string][2]string{
			"GIT_AUTHOR_EMAIL": {dotfiles, "side@example.com"},
			"GH_CONFIG_DIR":    {dotfiles, filepath.Join(app.Env.Home, ".config", "gh-none")},
		})},
		sideDir + " git config": {Stdout: gitZ([3]string{filepath.Join(app.Env.Home, ".gitconfig"), "user.name", "side"}, [3]string{filepath.Join(app.Env.Home, ".gitconfig"), "user.email", "you@example.com"})},
	}}
	code, out := runShow(t, app, fake, formatJSON)
	mustExit(t, constants.ExitOK, code, out)
	if strings.Contains(out, showSecret) {
		t.Fatalf("a token reached the report:\n%s", out)
	}
	report := decodeReport[companionShowReport](t, out, "companion_show_report")
	if len(report.BoundDirectories) != 2 {
		t.Fatalf("two bound directories expected: %s", out)
	}
	main, side := report.BoundDirectories[0], report.BoundDirectories[1]
	if main.Directory != mainDir || main.Mise != constants.CompanionMiseApplied {
		t.Fatalf("main row: %+v", main)
	}
	if main.Git.Author.Email.Source != constants.CompanionSourceKae || main.Git.Author.Email.Value != "you@example.com" {
		t.Errorf("kae's git config is kae: %+v", main.Git.Author.Email)
	}
	if main.GH.Login != (companionValue{Value: "main", Source: constants.CompanionSourceKae, Variable: "GH_TOKEN", File: mainFragment, Bound: "main"}) {
		t.Errorf("kae's gh token: %+v", main.GH.Login)
	}
	email := side.Git.Author.Email
	if email.Value != "side@example.com" || email.Source != constants.CompanionSourceOther || email.Variable != "GIT_AUTHOR_EMAIL" || email.Bound != "you@example.com" {
		t.Errorf("a dotfiles variable overriding the binding: %+v", email)
	}
	if side.Git.Committer.Email.Value != "you@example.com" || side.Git.Committer.Email.Source != constants.CompanionSourceOther {
		t.Errorf("the committer keeps git config: %+v", side.Git.Committer.Email)
	}
	if side.GH.Login.Source != constants.CompanionSourceUnset {
		t.Errorf("no gh config is unset: %+v", side.GH.Login)
	}
	// kae's own environment must not reach mise or git.
	t.Setenv("GIT_AUTHOR_EMAIL", "leak@example.com")
	t.Setenv("GH_TOKEN", showSecret)
	runShow(t, app, fake, formatJSON)
	for key, env := range fake.envs {
		for _, entry := range env {
			if strings.HasPrefix(entry, "GH_TOKEN=") || entry == "GIT_AUTHOR_EMAIL=leak@example.com" {
				t.Errorf("%s inherited %s", key, entry)
			}
		}
	}

	_, text := runShow(t, app, fake, formatText)
	for _, want := range []string{"(profile main)", "main <you@example.com>  [kae companion]", "side <side@example.com>  [not kae]  (bound: <you@example.com>)", "gh   [not set]"} {
		if !strings.Contains(text, want) {
			t.Errorf("text report lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, showSecret) {
		t.Fatalf("a token reached the text report:\n%s", text)
	}
}

// Values read from files kae does not own are sanitized before any output.
func TestCompanionShowSanitizesForeignValues(t *testing.T) {
	app, mainDir, sideDir := showApp(t)
	hostile := "side\x1b[31m"
	fake := &showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		mainDir + " mise env":   {Stdout: "{}"},
		sideDir + " mise env":   {Stdout: "{}"},
		mainDir + " git config": {Stdout: gitZ([3]string{"/h/.gitconfig", "user.name", hostile})},
		sideDir + " git config": {Stdout: gitZ([3]string{"/h/.gitconfig", "user.name", hostile})},
	}}
	for _, format := range []string{formatJSON, formatText} {
		_, out := runShow(t, app, fake, format)
		if strings.Contains(out, "\x1b") || strings.Contains(out, "u001b") {
			t.Fatalf("%s output carries a terminal escape:\n%q", format, out)
		}
	}
}

func TestCompanionShowWithoutMise(t *testing.T) {
	app, mainDir, sideDir := showApp(t)
	for _, tc := range []struct {
		name    string
		look    func(string) (string, error)
		answers map[string]runner.Result
		want    constants.CompanionMiseState
		text    string
	}{
		{"missing", func(name string) (string, error) {
			if name == "mise" {
				return "", exec.ErrNotFound
			}
			return "/usr/bin/" + name, nil
		}, map[string]runner.Result{}, constants.CompanionMiseMissing, "mise is not on PATH"},
		{"untrusted", app.Env.LookPath, map[string]runner.Result{
			mainDir + " mise env": {Stdout: "{}"},
			sideDir + " mise env": {Stdout: "{}"},
		}, constants.CompanionMiseUntrusted, "mise does not trust kae's config here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app.Env.LookPath = tc.look
			fake := &showFake{envs: map[string][]string{}, answers: tc.answers, untrusted: map[string]string{
				mainDir: filepath.Join(mainDir, fragmentRelPath), sideDir: filepath.Join(sideDir, fragmentRelPath),
			}}
			code, out := runShow(t, app, fake, formatJSON)
			mustExit(t, constants.ExitOK, code, out)
			report := decodeReport[companionShowReport](t, out, "companion_show_report")
			for _, dir := range report.BoundDirectories {
				if dir.Mise != tc.want {
					t.Errorf("%s: mise %s, want %s", dir.Directory, dir.Mise, tc.want)
				}
				if dir.Git.Author.Email.Source != constants.CompanionSourceUnset || dir.Git.Author.Email.Bound != "you@example.com" {
					t.Errorf("judged without mise, the binding is not in effect: %+v", dir.Git.Author.Email)
				}
			}
			_, text := runShow(t, app, fake, formatText)
			if !strings.Contains(text, tc.text) {
				t.Errorf("text lacks %q:\n%s", tc.text, text)
			}
		})
	}
}

// A directory bound inside another takes, for a companion its own profile does
// not bind, the binding above: the login of the token that binding sets, and
// what it binds.
func TestCompanionShowNestedBinding(t *testing.T) {
	app, mainDir, _ := showApp(t)
	inner := filepath.Join(mainDir, "inner")
	writeFile(t, filepath.Join(inner, fragmentRelPath), "# kae:profile=side\n")
	if err := app.recordPinnedDir(paths.PinID(inner), inner); err != nil {
		t.Fatal(err)
	}
	mainFragment := filepath.Join(mainDir, fragmentRelPath)
	sideGit := app.Paths.CompanionConfigFile("side", constants.CompanionGit)
	fake := &showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		inner + " mise env": {Stdout: miseJSON(t, map[string][2]string{
			"GIT_CONFIG_GLOBAL": {filepath.Join(inner, fragmentRelPath), sideGit},
			"GH_TOKEN":          {mainFragment, showSecret},
		})},
		inner + " git config": {Stdout: gitZ([3]string{sideGit, "user.name", "side"}, [3]string{sideGit, "user.email", "you@example.com"})},
	}}
	code, out := runShow(t, app, fake, formatJSON)
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[companionShowReport](t, out, "companion_show_report")
	var row companionShowDir
	for _, dir := range report.BoundDirectories {
		if dir.Directory == inner {
			row = dir
		}
	}
	if row.Profile != "side" {
		t.Fatalf("inner row: %s", out)
	}
	if row.GH.Login != (companionValue{Value: "main", Source: constants.CompanionSourceKae, Variable: "GH_TOKEN", File: mainFragment, Bound: "main"}) {
		t.Errorf("the gh login is the outer binding's: %+v", row.GH.Login)
	}
	if row.Git.Author.Name != (companionValue{Value: "side", Source: constants.CompanionSourceKae, File: sideGit, Bound: "side"}) {
		t.Errorf("git is the inner binding's: %+v", row.Git.Author.Name)
	}
}

// stallingRunner answers through answers, except that every run in stall
// waits until its context ends.
type stallingRunner struct {
	showFake
	stall   string
	started chan struct{}
	once    sync.Once
}

func (f *stallingRunner) Run(ctx context.Context, req runner.Request) runner.Result {
	if req.Dir != f.stall {
		return f.showFake.Run(ctx, req)
	}
	f.once.Do(func() { close(f.started) })
	<-ctx.Done()
	return runner.Result{Code: -1}
}

// A directory past the command's deadline is failed; the finished ones stay
// and the command still succeeds. One worker judges main-app before
// side-project, and the deadline fires once side-project's mise has started.
func TestCompanionShowDeadlineKeepsFinishedRows(t *testing.T) {
	defer func(n int) { companionShowWorkers = n }(companionShowWorkers)
	companionShowWorkers = 1
	var fire context.CancelFunc
	defer func(f func(context.Context) (context.Context, context.CancelFunc)) { companionShowWithDeadline = f }(companionShowWithDeadline)
	companionShowWithDeadline = func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, fire = context.WithCancel(ctx)
		return ctx, fire
	}
	app, mainDir, sideDir := showApp(t)
	kaeGit := app.Paths.CompanionConfigFile("main", constants.CompanionGit)
	fake := &stallingRunner{stall: sideDir, started: make(chan struct{}), showFake: showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		mainDir + " mise env":   {Stdout: "{}"},
		mainDir + " git config": {Stdout: gitZ([3]string{kaeGit, "user.name", "main"})},
	}}}
	go func() {
		<-fake.started
		if fire == nil {
			t.Error("the command deadline is not applied")
			return
		}
		fire()
	}()
	var code int
	var out string
	runner.With(fake, func() {
		code, out = captureStdout(t, func() int { return runCompanionShow(context.Background(), app, commonOpts{Format: formatJSON}) })
	})
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[companionShowReport](t, out, "companion_show_report")
	main, side := report.BoundDirectories[0], report.BoundDirectories[1]
	if main.Mise != constants.CompanionMiseApplied || main.Git.State != constants.CompanionGitRead || main.Git.Author.Name.Value != "main" {
		t.Errorf("the finished directory must stay: %+v", main)
	}
	if side.Mise != constants.CompanionMiseFailed || side.Git.State != constants.CompanionGitFailed {
		t.Errorf("the directory past the deadline is failed: %+v", side)
	}
}

// The command's deadline is 45 seconds from its start.
func TestCompanionShowDeadlineIsWired(t *testing.T) {
	ctx, cancel := companionShowWithDeadline(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if left := time.Until(deadline); !ok || left > companionShowDeadline || left < companionShowDeadline-time.Second || companionShowDeadline != 45*time.Second {
		t.Errorf("deadline %v away (set %v), want %v", left, ok, companionShowDeadline)
	}
}

// An interrupt ends the judgment, and the runs in flight, with ExitCancelled.
func TestCompanionShowInterrupted(t *testing.T) {
	// Kept from killing the test binary should the command not catch it.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, os.Interrupt)
	defer signal.Stop(caught)
	app, mainDir, sideDir := showApp(t)
	fake := &stallingRunner{stall: sideDir, started: make(chan struct{}), showFake: showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		mainDir + " mise env": {Stdout: "{}"},
	}}}
	done := make(chan int, 1)
	runner.With(fake, func() {
		go func() {
			<-fake.started
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		}()
		start := time.Now()
		code, _ := captureStdout(t, func() int { return runCompanionShow(context.Background(), app, commonOpts{Format: formatJSON}) })
		if time.Since(start) > 10*time.Second {
			t.Errorf("the interrupt did not end the runs: %v", time.Since(start))
		}
		done <- code
	})
	if code := <-done; code != constants.ExitCancelled {
		t.Errorf("exit %d, want %d", code, constants.ExitCancelled)
	}
}

// The committer gets its own line only when it reads differently from the
// author; a value from another file alone does not count.
func TestCompanionShowCommitterLineOnlyWhenShownDifferently(t *testing.T) {
	app, mainDir, sideDir := showApp(t)
	fake := &showFake{envs: map[string][]string{}, answers: map[string]runner.Result{
		mainDir + " mise env":   {Stdout: "{}"},
		sideDir + " mise env":   {Stdout: "{}"},
		mainDir + " git config": {Stdout: gitZ([3]string{"/h/.gitconfig", "user.name", "main"}, [3]string{"/h/work.gitconfig", "author.name", "main"})},
		sideDir + " git config": {Stdout: gitZ([3]string{"/h/.gitconfig", "user.name", "main"}, [3]string{"/h/work.gitconfig", "author.name", "alt"})},
	}}
	_, text := runShow(t, app, fake, formatText)
	if strings.Count(text, "committer:") != 1 || !strings.Contains(text, "committer: main") {
		t.Errorf("only the differing committer gets a line:\n%s", text)
	}
	// A bound value equal to the value in effect is not shown, so it alone
	// does not make the committer differ.
	same := companionValue{Value: "you@example.com", Source: constants.CompanionSourceOther}
	boundSame := same
	boundSame.Bound = same.Value
	name := companionValue{Value: "main", Source: constants.CompanionSourceOther}
	report := &companionShowReport{BoundDirectories: []companionShowDir{{
		Directory: mainDir, Profile: "main", Mise: constants.CompanionMiseApplied,
		Git: companionShowGit{
			State:     constants.CompanionGitRead,
			Author:    companionPerson{Name: name, Email: boundSame},
			Committer: companionPerson{Name: name, Email: same},
		},
		GH: companionShowGH{Login: companionValue{Source: constants.CompanionSourceUnset}},
	}}}
	_, printed := captureStdout(t, func() int { printCompanionShow(app, report); return 0 })
	if strings.Contains(printed, "committer:") {
		t.Errorf("a committer that prints the same got a line:\n%s", printed)
	}
}

func TestCompanionShowJapaneseSourceWords(t *testing.T) {
	l10ntest.UseJapanese(t)
	for source, want := range map[constants.CompanionSource]string{
		constants.CompanionSourceKae: "kae の周辺ツール", constants.CompanionSourceOther: "kae 以外", constants.CompanionSourceUnset: "未設定",
	} {
		if got := companionSourceWord(source); got != want {
			t.Errorf("%s: %q, want %q", source, got, want)
		}
	}
}

// The token helper prints nothing and opens no backend while mise is evaluated
// for kae companion show.
func TestCompanionTokenWithheld(t *testing.T) {
	app := companionCLIApp(t)
	app.Env.Getenv = func(key string) string {
		if key == constants.EnvKaeCompanionTokenWithhold {
			return "1"
		}
		return ""
	}
	// A backend that cannot open would fail the helper; withheld, it is never asked.
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"bogus\"\n")
	code, out, errOut := captureBoth(t, func() int { return companionToken(context.Background(), app, []string{"main", "gh", "GH_TOKEN"}) })
	if code != constants.ExitOK || out != "" {
		t.Fatalf("withheld helper: exit %d, output %q", code, out)
	}
	// One line says why, so a shell that sets the variable by mistake learns it.
	if strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, constants.EnvKaeCompanionTokenWithhold) {
		t.Errorf("withheld helper stderr: %q", errOut)
	}
}
