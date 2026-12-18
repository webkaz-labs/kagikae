package effective

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/companion"
	_ "github.com/webkaz-labs/kagikae/internal/companion/gh"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const secretToken = "gho_secretvalue0123456789"

func TestDecodeMiseEnvKeepsOnlyIdentityValues(t *testing.T) {
	raw := `{
  "GH_TOKEN": {"source": "/w/.config/mise/conf.d/kagikae.toml", "value": "` + secretToken + `"},
  "GIT_AUTHOR_EMAIL": {"source": "/w/mise.toml", "value": "you@example.com"},
  "GH_CONFIG_DIR": {"source": "/w/mise.toml", "value": "/h/.config/gh-side"},
  "OTHER_SECRET": {"source": "/w/mise.toml", "value": "` + secretToken + `"},
  "PATH": {"value": "/usr/bin"}
}`
	vars, ok := decodeMiseEnv([]byte(raw))
	if !ok {
		t.Fatal("decode failed")
	}
	if _, ok := vars["PATH"]; ok {
		t.Error("a variable without a source must be left out")
	}
	if vars["GH_TOKEN"].Value != "" || vars["OTHER_SECRET"].Value != "" {
		t.Errorf("a value outside the identity set must not be kept: %+v", vars)
	}
	if vars["GH_TOKEN"].File != "/w/.config/mise/conf.d/kagikae.toml" {
		t.Errorf("the file of a dropped value must be kept: %+v", vars["GH_TOKEN"])
	}
	if vars["GIT_AUTHOR_EMAIL"].Value != "you@example.com" || vars["GH_CONFIG_DIR"].Value != "/h/.config/gh-side" {
		t.Errorf("identity values must be kept: %+v", vars)
	}
	if _, ok := decodeMiseEnv([]byte("mise ERROR")); ok {
		t.Error("non-JSON output must not decode")
	}
}

func TestUntrustedConfig(t *testing.T) {
	for _, tc := range []struct {
		name, stderr, want string
		ok                 bool
	}{
		{"home", "mise ERROR error parsing config file: ~/code/mise.toml\nmise ERROR Config files in ~/code/mise.toml are not trusted.\nTrust them with `mise trust`.", "/h/code/mise.toml", true},
		{"absolute", "mise ERROR Config files in /w/a b/mise.toml are not trusted.", "/w/a b/mise.toml", true},
		{"other error", "mise ERROR error parsing config file: ~/code/mise.toml\nTOML parse error", "", false},
		{"relative", "mise ERROR Config files in code/mise.toml are not trusted.", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := untrustedConfig(tc.stderr, "/h")
			if got != tc.want || ok != tc.ok {
				t.Errorf("got %q %v, want %q %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestParseGitConfigLastWinsAndOrigins(t *testing.T) {
	out := "file:/h/.gitconfig\x00user.email\nmain@example.com\x00" +
		"file:.git/config\x00user.email\nyou@example.com\x00" +
		"command line:\x00user.name\nside\x00"
	got := parseGitConfig(out)
	if got["user.email"] != (gitEntry{Value: "you@example.com", File: ".git/config"}) {
		t.Errorf("the last occurrence wins, its origin as git spells it: %+v", got["user.email"])
	}
	if got["user.name"] != (gitEntry{Value: "side"}) {
		t.Errorf("a non-file origin has no file: %+v", got["user.name"])
	}
}

var owner = Owner{
	Fragment:  func(p string) bool { return strings.HasSuffix(p, "/.config/mise/conf.d/kagikae.toml") },
	GitConfig: func(p string) bool { return strings.HasPrefix(p, "/data/kagikae/companion/") },
}

func TestResolvePersonFollowsGitOrder(t *testing.T) {
	config := map[string]gitEntry{
		"user.name":      {Value: "main", File: "/data/kagikae/companion/main/git/config"},
		"user.email":     {Value: "main@example.com", File: "/h/.gitconfig"},
		"committer.name": {Value: "alt", File: "/h/.gitconfig"},
	}
	vars := map[string]MiseVar{"GIT_AUTHOR_EMAIL": {File: "/h/dev/o/mise.toml", Value: "you@example.com"}}
	author := resolvePerson("AUTHOR", "author", config, vars, owner)
	if author.Name != (Value{Value: "main", Source: constants.CompanionSourceKae, File: "/data/kagikae/companion/main/git/config"}) {
		t.Errorf("author name from kae's git config: %+v", author.Name)
	}
	if author.Email != (Value{Value: "you@example.com", Source: constants.CompanionSourceOther, Variable: "GIT_AUTHOR_EMAIL", File: "/h/dev/o/mise.toml"}) {
		t.Errorf("a variable overrides the config: %+v", author.Email)
	}
	committer := resolvePerson("COMMITTER", "committer", config, vars, owner)
	if committer.Name.Value != "alt" || committer.Email.Value != "main@example.com" || committer.Email.Source != constants.CompanionSourceOther {
		t.Errorf("committer.* then user.*: %+v", committer)
	}
	none := resolvePerson("AUTHOR", "author", map[string]gitEntry{}, map[string]MiseVar{}, owner)
	if none.Name.Source != constants.CompanionSourceUnset || none.Email.Source != constants.CompanionSourceUnset {
		t.Errorf("nothing set is unset: %+v", none)
	}
	email := resolvePerson("AUTHOR", "author", map[string]gitEntry{}, map[string]MiseVar{"EMAIL": {File: "/m.toml", Value: "you@example.com"}}, owner)
	if email.Email.Variable != "EMAIL" || email.Name.Source != constants.CompanionSourceUnset {
		t.Errorf("EMAIL is the email's last resort only: %+v", email)
	}
	configured := resolvePerson("AUTHOR", "author", map[string]gitEntry{"user.email": {Value: "main@example.com", File: "/h/.gitconfig"}},
		map[string]MiseVar{"EMAIL": {File: "/m.toml", Value: "you@example.com"}}, owner)
	if configured.Email.Value != "main@example.com" || configured.Email.Variable != "" {
		t.Errorf("user.email comes before EMAIL: %+v", configured.Email)
	}
}

func writeHosts(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostsUserReadsOnlyTheActiveUser(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"multi-account", "github.com:\n    users:\n        main:\n            oauth_token: " + secretToken + "\n        side:\n    git_protocol: https\n    user: side\n", "side"},
		{"quoted", "\"github.com\":\n  oauth_token: " + secretToken + "\n  user: \"main\"\n", "main"},
		{"other host only", "ghe.example.com:\n    user: main\n", ""},
		{"no user", "github.com:\n    oauth_token: " + secretToken + "\n", ""},
		{"user under users only", "github.com:\n    users:\n        user:\n", ""},
		{"nested user before the active one", "github.com:\n    users:\n        main:\n            user: main\n    user: side\n", "side"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeHosts(t, dir, tc.content)
			got := hostsUserFile(filepath.Join(dir, "hosts.yml"))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(got, secretToken) {
				t.Error("a token leaked")
			}
		})
	}
	if hostsUserFile(filepath.Join(t.TempDir(), "missing.yml")) != "" {
		t.Error("a missing file has no user")
	}
}

func TestReadGH(t *testing.T) {
	home := t.TempDir()
	writeHosts(t, filepath.Join(home, ".config", "gh"), "github.com:\n    user: main\n")
	writeHosts(t, filepath.Join(home, ".config", "gh-side"), "github.com:\n    user: side\n")
	writeHosts(t, filepath.Join(home, "xdg", "gh"), "github.com:\n    user: alt\n")
	places := GHPlaces{Home: home}
	kaeFragment := "/w/.config/mise/conf.d/kagikae.toml"
	outerFragment := "/w/outer/.config/mise/conf.d/kagikae.toml"
	// Each binding's recorded login, by the fragment that sets the token.
	loginOf := func(fragment string) string {
		return map[string]string{kaeFragment: "main", outerFragment: "side"}[fragment]
	}
	for _, tc := range []struct {
		name  string
		vars  map[string]MiseVar
		place GHPlaces
		want  Value
	}{
		{
			"kae token",
			map[string]MiseVar{"GH_TOKEN": {File: kaeFragment}},
			places,
			Value{Value: "main", Source: constants.CompanionSourceKae, Variable: "GH_TOKEN", File: kaeFragment},
		},
		{
			// A nested directory whose own profile binds no gh: the token, and
			// so the login, is the outer binding's.
			"token of the binding above",
			map[string]MiseVar{"GH_TOKEN": {File: outerFragment}},
			places,
			Value{Value: "side", Source: constants.CompanionSourceKae, Variable: "GH_TOKEN", File: outerFragment},
		},
		{
			"GH_TOKEN before GITHUB_TOKEN",
			map[string]MiseVar{"GITHUB_TOKEN": {File: "/h/dev/mise.toml"}, "GH_TOKEN": {File: kaeFragment}},
			places,
			Value{Value: "main", Source: constants.CompanionSourceKae, Variable: "GH_TOKEN", File: kaeFragment},
		},
		{
			"XDG_CONFIG_HOME from mise before kae's",
			map[string]MiseVar{"XDG_CONFIG_HOME": {File: "/h/dev/mise.toml", Value: filepath.Join(home, "xdg")}},
			GHPlaces{Home: home, XDGConfigHome: filepath.Join(home, ".config")},
			Value{Value: "alt", Source: constants.CompanionSourceOther, Variable: "XDG_CONFIG_HOME", File: filepath.Join(home, "xdg", "gh", "hosts.yml")},
		},
		{
			"XDG_CONFIG_HOME of the environment",
			map[string]MiseVar{},
			GHPlaces{Home: t.TempDir(), XDGConfigHome: filepath.Join(home, ".config")},
			Value{Value: "main", Source: constants.CompanionSourceOther, Variable: "XDG_CONFIG_HOME", File: filepath.Join(home, ".config", "gh", "hosts.yml")},
		},
		{
			"other token",
			map[string]MiseVar{"GITHUB_TOKEN": {File: "/h/dev/mise.toml"}},
			places,
			Value{Source: constants.CompanionSourceOther, Variable: "GITHUB_TOKEN", File: "/h/dev/mise.toml"},
		},
		{
			"config dir from mise",
			map[string]MiseVar{"GH_CONFIG_DIR": {File: "/h/dev/mise.toml", Value: filepath.Join(home, ".config", "gh-side")}},
			places,
			Value{Value: "side", Source: constants.CompanionSourceOther, Variable: "GH_CONFIG_DIR", File: filepath.Join(home, ".config", "gh-side", "hosts.yml")},
		},
		{
			"default dir",
			map[string]MiseVar{},
			places,
			Value{Value: "main", Source: constants.CompanionSourceOther, File: filepath.Join(home, ".config", "gh", "hosts.yml")},
		},
		{
			"no gh config",
			map[string]MiseVar{},
			GHPlaces{Home: t.TempDir()},
			Value{Source: constants.CompanionSourceUnset},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReadGH(tc.vars, tc.place, owner, loginOf); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestGHTokenVarIsTheCompanions ties gh's token order to the variable kae's gh
// companion sets, so a kae token is the one gh reads first.
func TestGHTokenVarIsTheCompanions(t *testing.T) {
	spec, ok := companion.For(constants.CompanionGH)
	if !ok || spec.TokenEnvVar() != ghTokenVars[0] {
		t.Errorf("gh companion sets %q, gh reads %v first", spec.TokenEnvVar(), ghTokenVars)
	}
}

// fakeRunner answers each run through answer and records the runs.
type fakeRunner struct {
	answer func(ctx context.Context, req runner.Request) runner.Result
	runs   []runner.Request
}

func (f *fakeRunner) Run(ctx context.Context, req runner.Request) runner.Result {
	f.runs = append(f.runs, req)
	return f.answer(ctx, req)
}

// untrustedRun is mise's failure for one config it does not trust.
func untrustedRun(path string) runner.Result {
	return runner.Result{Code: 1, Stderr: "mise ERROR error parsing config file: " + path + "\nmise ERROR Config files in " + path + " are not trusted.\n"}
}

func TestReadMiseStates(t *testing.T) {
	dir := t.TempDir()
	fragment := filepath.Join(dir, ".config", "mise", "conf.d", "kagikae.toml")
	if err := os.MkdirAll(filepath.Dir(fragment), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fragment, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ancestor := filepath.Join(filepath.Dir(dir), "mise.toml")
	applied := runner.Result{Stdout: `{"GIT_AUTHOR_NAME":{"source":"/m.toml","value":"side"}}`}
	// mise refuses every config in untrusted until MISE_IGNORED_CONFIG_PATHS
	// leaves it out, one per run as mise does.
	refusing := func(untrusted ...string) func(context.Context, runner.Request) runner.Result {
		return func(_ context.Context, req runner.Request) runner.Result {
			ignored := strings.Split(lookupEnv(req.Env, ignoredConfigs), string(filepath.ListSeparator))
			for _, path := range untrusted {
				if !slices.Contains(ignored, path) {
					return untrustedRun(strings.Replace(path, dir, "~", 1))
				}
			}
			return applied
		}
	}
	for _, tc := range []struct {
		name        string
		mise        string
		answer      func(context.Context, runner.Request) runner.Result
		env         []string
		want        constants.CompanionMiseState
		wantIgnored string
	}{
		{"missing", "", nil, nil, constants.CompanionMiseMissing, ""},
		{"applied", "/bin/mise", refusing(), nil, constants.CompanionMiseApplied, ""},
		{"untrusted config above is left out", "/bin/mise", refusing(ancestor), nil, constants.CompanionMiseApplied, ancestor},
		{"own fragment untrusted", "/bin/mise", refusing(ancestor, fragment), nil, constants.CompanionMiseUntrusted, ancestor + string(filepath.ListSeparator) + fragment},
		{"the user's ignored configs are kept", "/bin/mise", refusing(ancestor), []string{ignoredConfigs + "=/x/mise.toml"}, constants.CompanionMiseApplied, "/x/mise.toml" + string(filepath.ListSeparator) + ancestor},
		{"other failure", "/bin/mise", func(context.Context, runner.Request) runner.Result {
			return runner.Result{Code: 1, Stderr: "mise ERROR TOML parse error"}
		}, nil, constants.CompanionMiseFailed, ""},
		{"the same file refused again", "/bin/mise", func(context.Context, runner.Request) runner.Result { return untrustedRun(ancestor) }, nil, constants.CompanionMiseFailed, ""},
		{"unreadable output", "/bin/mise", func(context.Context, runner.Request) runner.Result { return runner.Result{Stdout: "not json"} }, nil, constants.CompanionMiseFailed, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeRunner{answer: tc.answer}
			var state constants.CompanionMiseState
			var vars map[string]MiseVar
			env := append([]string{"HOME=" + dir}, tc.env...)
			runner.With(fake, func() { vars, state = ReadMise(context.Background(), tc.mise, dir, fragment, env) })
			if state != tc.want {
				t.Errorf("state %s, want %s", state, tc.want)
			}
			if state == constants.CompanionMiseApplied || state == constants.CompanionMiseUntrusted {
				if vars["GIT_AUTHOR_NAME"].Value != "side" {
					t.Errorf("the configs mise trusts must apply: %+v", vars)
				}
			}
			for _, req := range fake.runs {
				joined := strings.Join(req.Env, "\n")
				if !strings.Contains(joined, "MISE_OFFLINE=1") || !strings.Contains(joined, constants.EnvKaeCompanionTokenWithhold+"=1") {
					t.Errorf("mise must run offline with the token helper withheld: %v", req.Env)
				}
			}
			if tc.wantIgnored != "" {
				last := fake.runs[len(fake.runs)-1]
				if got := lookupEnv(last.Env, ignoredConfigs); got != tc.wantIgnored {
					t.Errorf("ignored %q, want %q", got, tc.wantIgnored)
				}
			}
		})
	}
}

func TestReadMiseDeadline(t *testing.T) {
	defer func(d time.Duration) { deadline = d }(deadline)
	deadline = 50 * time.Millisecond
	// A mise that waits for a secret reader until it is stopped.
	fake := &fakeRunner{answer: func(ctx context.Context, _ runner.Request) runner.Result {
		select {
		case <-ctx.Done():
			return runner.Result{Code: -1}
		case <-time.After(5 * time.Second):
			return runner.Result{Stdout: "{}"}
		}
	}}
	start := time.Now()
	var state constants.CompanionMiseState
	runner.With(fake, func() { _, state = ReadMise(context.Background(), "/bin/mise", t.TempDir(), "/none", nil) })
	if state != constants.CompanionMiseFailed || time.Since(start) > 2*time.Second {
		t.Errorf("a mise past the deadline is failed and stopped: %s after %v", state, time.Since(start))
	}
}

func TestReadGitStates(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name   string
		answer func(context.Context, runner.Request) runner.Result
		want   constants.CompanionGitState
		file   string
	}{
		{"no identity configured", func(context.Context, runner.Request) runner.Result { return runner.Result{Code: 1} }, constants.CompanionGitRead, ""},
		{"git fails", func(context.Context, runner.Request) runner.Result { return runner.Result{Code: 128} }, constants.CompanionGitFailed, ""},
		{"repository config from a subdirectory", func(_ context.Context, req runner.Request) runner.Result {
			if req.Args[0] == "rev-parse" {
				return runner.Result{Stdout: "/w/repo\n"}
			}
			return runner.Result{Stdout: "file:.git/config\x00user.name\nside\x00"}
		}, constants.CompanionGitRead, filepath.Join("/w/repo", ".git", "config")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got Git
			runner.With(&fakeRunner{answer: tc.answer}, func() { got = ReadGit(context.Background(), "/bin/git", dir, nil, nil, owner) })
			if got.State != tc.want {
				t.Errorf("state %s, want %s", got.State, tc.want)
			}
			if got.Author.Name.File != tc.file {
				t.Errorf("file %q, want %q", got.Author.Name.File, tc.file)
			}
			if tc.file == "" && got.Author.Name.Source != constants.CompanionSourceUnset {
				t.Errorf("nothing configured is unset: %+v", got.Author)
			}
		})
	}
}

func TestInheritedDropsIdentityVariables(t *testing.T) {
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_CONFIG_GLOBAL", "GH_TOKEN", "GH_CONFIG_DIR", "GITHUB_TOKEN", "EMAIL", "__MISE_DIFF"} {
		if Inherited(name) {
			t.Errorf("%s must not be inherited", name)
		}
	}
	for _, name := range []string{"HOME", "PATH", "XDG_CONFIG_HOME", "MISE_DATA_DIR"} {
		if !Inherited(name) {
			t.Errorf("%s must be inherited", name)
		}
	}
}

// TestRealToolsContract runs the real mise and git, when installed, against a
// temporary home: the output formats this package decodes, untrusted configs,
// and a kae-style git config reached through GIT_CONFIG_GLOBAL.
func TestRealToolsContract(t *testing.T) {
	mise, err := exec.LookPath("mise")
	if err != nil {
		t.Skip("mise is not installed")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	trusted := filepath.Join(home, "dev", "o", "repo")
	// spawn has a config whose template starts a program that outlives mise.
	spawn := filepath.Join(home, "dev", "spawn")
	pidFile := filepath.Join(home, "spawned.pid")
	// below is trusted under an untrusted config; loose has kae's fragment untrusted.
	below := filepath.Join(home, "other", "repo")
	loose := filepath.Join(home, "loose")
	kaeConfig := filepath.Join(home, "data", "kagikae", "companion", "main", "git", "config")
	for path, content := range map[string]string{
		filepath.Join(home, ".gitconfig"): "[user]\n\tname = main\n\temail = main@example.com\n",
		kaeConfig:                         "[include]\n\tpath = " + filepath.Join(home, ".gitconfig") + "\n[user]\n\temail = you@example.com\n",
		filepath.Join(home, "dev", "o", "mise.toml"):                        "[env]\nGIT_AUTHOR_NAME = \"side\"\nOTHER = \"{{ exec(command='echo ` + secretToken + `') }}\"\n",
		filepath.Join(trusted, ".config", "mise", "conf.d", "kagikae.toml"): "[env]\nGIT_CONFIG_GLOBAL = \"" + kaeConfig + "\"\n",
		filepath.Join(spawn, "mise.toml"):                                   "[env]\nSPAWNED = \"{{ exec(command='sleep 30 >/dev/null 2>&1 & echo $! > " + pidFile + "; wait') }}\"\n",
		filepath.Join(home, "other", "mise.toml"):                           "[env]\nGIT_AUTHOR_NAME = \"alt\"\n",
		filepath.Join(below, ".config", "mise", "conf.d", "kagikae.toml"):   "[env]\nGIT_CONFIG_GLOBAL = \"" + kaeConfig + "\"\n",
		filepath.Join(loose, ".config", "mise", "conf.d", "kagikae.toml"):   "[env]\nGIT_CONFIG_GLOBAL = \"" + kaeConfig + "\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"GIT_CONFIG_NOSYSTEM=1", "MISE_TRUSTED_CONFIG_PATHS=" + filepath.Join(home, "dev") + string(filepath.ListSeparator) + below,
	}
	fragmentOf := func(dir string) string { return filepath.Join(dir, ".config", "mise", "conf.d", "kagikae.toml") }
	vars, state := ReadMise(context.Background(), mise, trusted, fragmentOf(trusted), env)
	if state != constants.CompanionMiseApplied {
		t.Fatalf("trusted directory: %s", state)
	}
	if vars["OTHER"].Value != "" {
		t.Error("a non-identity value must be dropped")
	}
	kaeOwner := Owner{
		Fragment:  func(p string) bool { return strings.HasSuffix(p, "/.config/mise/conf.d/kagikae.toml") },
		GitConfig: func(p string) bool { return strings.Contains(p, "/kagikae/companion/") },
	}
	identity := ReadGit(context.Background(), git, trusted, env, vars, kaeOwner)
	if identity.State != constants.CompanionGitRead {
		t.Fatalf("git state %s", identity.State)
	}
	if identity.Author.Name.Value != "side" || identity.Author.Name.Source != constants.CompanionSourceOther || identity.Author.Name.Variable != "GIT_AUTHOR_NAME" {
		t.Errorf("author name from another mise config: %+v", identity.Author.Name)
	}
	if identity.Author.Email.Value != "you@example.com" || identity.Author.Email.Source != constants.CompanionSourceKae {
		t.Errorf("author email from kae's git config: %+v", identity.Author.Email)
	}
	if identity.Committer.Name.Value != "main" || identity.Committer.Name.Source != constants.CompanionSourceOther {
		t.Errorf("committer name through kae's include of ~/.gitconfig is not kae's: %+v", identity.Committer.Name)
	}
	// As a shell's mise does, the untrusted config above is skipped and kae's
	// trusted fragment applies.
	vars, state = ReadMise(context.Background(), mise, below, fragmentOf(below), env)
	if state != constants.CompanionMiseApplied || vars["GIT_CONFIG_GLOBAL"].Value != kaeConfig {
		t.Errorf("trusted directory under an untrusted config: %s %+v", state, vars)
	}
	if _, ok := vars["GIT_AUTHOR_NAME"]; ok {
		t.Errorf("the untrusted config must not apply: %+v", vars)
	}
	vars, state = ReadMise(context.Background(), mise, loose, fragmentOf(loose), env)
	if _, ok := vars["GIT_CONFIG_GLOBAL"]; state != constants.CompanionMiseUntrusted || ok {
		t.Errorf("kae's own fragment untrusted: %s %+v", state, vars)
	}
	// Ending the reading stops mise and the program its template started: the
	// reading is cancelled once that program has written its pid.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			if raw, err := os.ReadFile(pidFile); err == nil && strings.TrimSpace(string(raw)) != "" {
				return
			}
		}
	}()
	start := time.Now()
	if _, state := ReadMise(ctx, mise, spawn, fragmentOf(spawn), env); state != constants.CompanionMiseFailed {
		t.Errorf("a cancelled mise: %s", state)
	}
	if elapsed := time.Since(start); elapsed > 25*time.Second {
		t.Errorf("the reading waited for the program mise started: %v", elapsed)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the template did not start its program: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(until) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the program mise's template started (pid %d) outlived the reading", pid)
		}
	}
}
