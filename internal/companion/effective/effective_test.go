package effective

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
	vars, ok := DecodeMiseEnv([]byte(raw))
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
	if _, ok := DecodeMiseEnv([]byte("mise ERROR")); ok {
		t.Error("non-JSON output must not decode")
	}
}

func TestShowsUntrusted(t *testing.T) {
	if !ShowsUntrusted("~/dev/o: trusted\n~/dev/o/repo: untrusted\n") {
		t.Error("an untrusted line must be found")
	}
	if ShowsUntrusted("~/dev/o: trusted\n") {
		t.Error("only trusted lines must not read as untrusted")
	}
}

func TestParseGitConfigLastWinsAndOrigins(t *testing.T) {
	out := "file:/h/.gitconfig\x00user.email\nmain@example.com\x00" +
		"file:.git/config\x00user.email\nyou@example.com\x00" +
		"command line:\x00user.name\nside\x00"
	got := ParseGitConfig(out, "/w")
	if got["user.email"] != (GitEntry{Value: "you@example.com", File: filepath.Join("/w", ".git/config")}) {
		t.Errorf("the last occurrence wins and a relative origin joins dir: %+v", got["user.email"])
	}
	if got["user.name"] != (GitEntry{Value: "side"}) {
		t.Errorf("a non-file origin has no file: %+v", got["user.name"])
	}
}

var owner = Owner{
	Fragment:  func(p string) bool { return strings.HasSuffix(p, "/.config/mise/conf.d/kagikae.toml") },
	GitConfig: func(p string) bool { return strings.HasPrefix(p, "/data/kagikae/companion/") },
}

func TestResolvePersonFollowsGitOrder(t *testing.T) {
	config := map[string]GitEntry{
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
	none := resolvePerson("AUTHOR", "author", map[string]GitEntry{}, map[string]MiseVar{}, owner)
	if none.Name.Source != constants.CompanionSourceUnset || none.Email.Source != constants.CompanionSourceUnset {
		t.Errorf("nothing set is unset: %+v", none)
	}
	email := resolvePerson("AUTHOR", "author", map[string]GitEntry{}, map[string]MiseVar{"EMAIL": {File: "/m.toml", Value: "you@example.com"}}, owner)
	if email.Email.Variable != "EMAIL" || email.Name.Source != constants.CompanionSourceUnset {
		t.Errorf("EMAIL is the email's last resort only: %+v", email)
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
			got := HostsUser(filepath.Join(dir, "hosts.yml"))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(got, secretToken) {
				t.Error("a token leaked")
			}
		})
	}
	if HostsUser(filepath.Join(t.TempDir(), "missing.yml")) != "" {
		t.Error("a missing file has no user")
	}
}

func TestReadGH(t *testing.T) {
	home := t.TempDir()
	writeHosts(t, filepath.Join(home, ".config", "gh"), "github.com:\n    user: main\n")
	writeHosts(t, filepath.Join(home, ".config", "gh-side"), "github.com:\n    user: side\n")
	places := GHPlaces{Home: home}
	kaeFragment := "/w/.config/mise/conf.d/kagikae.toml"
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
			if got := ReadGH(tc.vars, tc.place, owner, "main"); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// fakeRunner answers by program and first argument.
type fakeRunner struct {
	answers map[string]runner.Result
	envs    map[string][]string
}

func (f *fakeRunner) Run(_ context.Context, req runner.Request) runner.Result {
	key := filepath.Base(req.Name) + " " + req.Args[0]
	if f.envs != nil {
		f.envs[key] = req.Env
	}
	if r, ok := f.answers[key]; ok {
		return r
	}
	return runner.Result{Code: 1}
}

func TestReadMiseStates(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name    string
		mise    string
		answers map[string]runner.Result
		want    constants.CompanionMiseState
	}{
		{"missing", "", nil, constants.CompanionMiseMissing},
		{"applied", "/bin/mise", map[string]runner.Result{"mise env": {Stdout: `{"GIT_AUTHOR_NAME":{"source":"/m.toml","value":"side"}}`}}, constants.CompanionMiseApplied},
		{"untrusted", "/bin/mise", map[string]runner.Result{"mise env": {Code: 1}, "mise trust": {Stdout: "~/w: untrusted\n"}}, constants.CompanionMiseUntrusted},
		{"failed", "/bin/mise", map[string]runner.Result{"mise env": {Code: 1}, "mise trust": {Stdout: "~/w: trusted\n"}}, constants.CompanionMiseFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeRunner{answers: tc.answers, envs: map[string][]string{}}
			var state constants.CompanionMiseState
			runner.With(fake, func() { _, state = ReadMise(context.Background(), tc.mise, dir, []string{"HOME=" + dir}) })
			if state != tc.want {
				t.Errorf("state %s, want %s", state, tc.want)
			}
			if env, ran := fake.envs["mise env"]; ran {
				joined := strings.Join(env, "\n")
				if !strings.Contains(joined, "MISE_OFFLINE=1") || !strings.Contains(joined, constants.EnvKaeCompanionTokenWithhold+"=1") {
					t.Errorf("mise must run offline with the token helper withheld: %v", env)
				}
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
	untrusted := filepath.Join(home, "other")
	kaeConfig := filepath.Join(home, "data", "kagikae", "companion", "main", "git", "config")
	for path, content := range map[string]string{
		filepath.Join(home, ".gitconfig"): "[user]\n\tname = main\n\temail = main@example.com\n",
		kaeConfig:                         "[include]\n\tpath = " + filepath.Join(home, ".gitconfig") + "\n[user]\n\temail = you@example.com\n",
		filepath.Join(home, "dev", "o", "mise.toml"):                        "[env]\nGIT_AUTHOR_NAME = \"side\"\nOTHER = \"{{ exec(command='echo ` + secretToken + `') }}\"\n",
		filepath.Join(trusted, ".config", "mise", "conf.d", "kagikae.toml"): "[env]\nGIT_CONFIG_GLOBAL = \"" + kaeConfig + "\"\n",
		filepath.Join(untrusted, "mise.toml"):                               "[env]\nGIT_AUTHOR_NAME = \"alt\"\n",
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
		"GIT_CONFIG_NOSYSTEM=1", "MISE_TRUSTED_CONFIG_PATHS=" + filepath.Join(home, "dev"),
	}
	vars, state := ReadMise(context.Background(), mise, trusted, env)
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
	if _, state := ReadMise(context.Background(), mise, untrusted, env); state != constants.CompanionMiseUntrusted {
		t.Errorf("untrusted directory: %s", state)
	}
}
