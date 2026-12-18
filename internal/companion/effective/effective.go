// Package effective reads which git identity and GitHub CLI login take effect
// in a directory, and where each comes from, for `kae companion show`. It is the
// one adapter over the three outside formats that judgment reads: `mise env
// --json-extended`, `git config --show-origin -z` and gh's hosts.yml. It only
// reads, makes no network call and keeps no token: the contract is
// docs/ADAPTERS-COMPANION.md § Effective identity (`kae companion show`).
package effective

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// deadline bounds one directory's mise reading, and separately its git
// reading. A variable so a test can shorten it.
var deadline = 10 * time.Second

// miseRuns bounds how many times one mise reading runs `mise env`: once, and
// once more for each config mise does not trust.
const miseRuns = 8

// MiseVar is one variable `mise env --json-extended` set: the config file that
// set it, and its value when it is one this package keeps (keepsValue).
type MiseVar struct {
	File  string
	Value string
}

// keepsValue reports whether the value of the variable name is kept as mise
// reports it. Only the non-secret variables that pick an identity are; every
// other value (a token among them) is dropped while the output is decoded.
func keepsValue(name string) bool {
	return strings.HasPrefix(name, "GIT_") || name == "EMAIL" || name == "GH_CONFIG_DIR" || name == "XDG_CONFIG_HOME"
}

// Inherited reports whether a variable of kae's own environment is kept for
// mise and git. The variables that pick an identity, and mise's activation
// state, are not: they describe kae's directory and not the judged one.
func Inherited(name string) bool {
	picksIdentity := strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "GH_") ||
		strings.HasPrefix(name, "__MISE_") || name == "GITHUB_TOKEN" || name == "EMAIL"
	return !picksIdentity
}

// ReadMise runs `mise env --json-extended` in dir offline, with kae's token
// helper withheld, and returns the variables mise sets there. env is the
// environment the caller already stripped (Inherited); fragment is the path of
// the directory's own kae fragment. An empty mise is a missing binary.
//
// A config mise does not trust fails `mise env` as a whole, while the mise of
// a shell (hook-env) skips that config and applies the rest. ReadMise does what
// the shell does: it reads the untrusted file from mise's error, leaves it out
// through MISE_IGNORED_CONFIG_PATHS and runs again. The state is untrusted only
// when the left-out file is the directory's own fragment, which is when kae's
// binding is not in effect there.
func ReadMise(ctx context.Context, mise, dir, fragment string, env []string) (map[string]MiseVar, constants.CompanionMiseState) {
	if mise == "" {
		return map[string]MiseVar{}, constants.CompanionMiseMissing
	}
	runCtx, cancel := context.WithTimeout(runner.WithProcessGroup(ctx), deadline)
	defer cancel()
	base := append(slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, ignoredConfigs+"=")
	}), "MISE_OFFLINE=1", "NO_COLOR=1", constants.EnvKaeCompanionTokenWithhold+"=1")
	ignored := []string{}
	if given := lookupEnv(env, ignoredConfigs); given != "" {
		ignored = append(ignored, given)
	}
	state := constants.CompanionMiseApplied
	for range miseRuns {
		runEnv := base
		if len(ignored) > 0 {
			runEnv = append(slices.Clone(base), ignoredConfigs+"="+strings.Join(ignored, string(filepath.ListSeparator)))
		}
		stdout, stderr, code := runner.Run(runCtx, runner.Request{Name: mise, Args: []string{"env", "--json-extended"}, Dir: dir, Env: runEnv})
		if runCtx.Err() != nil {
			break
		}
		if code == 0 {
			if vars, ok := decodeMiseEnv([]byte(stdout)); ok {
				return vars, state
			}
			break
		}
		path, ok := untrustedConfig(stderr, lookupEnv(env, "HOME"))
		if !ok || slices.Contains(ignored, path) {
			break
		}
		if sameFile(path, fragment) {
			state = constants.CompanionMiseUntrusted
		}
		ignored = append(ignored, path)
	}
	return map[string]MiseVar{}, constants.CompanionMiseFailed
}

// ignoredConfigs is mise's list of config files it leaves out.
const ignoredConfigs = "MISE_IGNORED_CONFIG_PATHS"

// untrustedMessage is mise's error for a config it does not trust; mise names
// one file per run, with the home spelled ~.
var untrustedMessage = regexp.MustCompile(`Config files in (.+) are not trusted\.`)

// untrustedConfig is the config file mise's error says it does not trust.
func untrustedConfig(stderr, home string) (string, bool) {
	m := untrustedMessage.FindStringSubmatch(stderr)
	if m == nil {
		return "", false
	}
	path := m[1]
	if rest, ok := strings.CutPrefix(path, "~/"); ok && home != "" {
		path = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	return filepath.Clean(path), true
}

// sameFile reports whether a and b name one existing file.
func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// lookupEnv is the value of name in env, the last entry winning as in exec.
func lookupEnv(env []string, name string) string {
	value := ""
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, name+"="); ok {
			value = v
		}
	}
	return value
}

// decodeMiseEnv decodes `mise env --json-extended`: an object from a variable
// name to its value and the file that set it. A variable without a source (the
// PATH mise rebuilds) is left out. Values other than keepsValue's are never
// decoded.
func decodeMiseEnv(raw []byte) (map[string]MiseVar, bool) {
	var wire map[string]struct {
		Source string          `json:"source"`
		Value  json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire == nil {
		return nil, false
	}
	vars := make(map[string]MiseVar, len(wire))
	for name, entry := range wire {
		if entry.Source == "" {
			continue
		}
		v := MiseVar{File: entry.Source}
		if keepsValue(name) {
			if json.Unmarshal(entry.Value, &v.Value) != nil {
				return nil, false
			}
		}
		vars[name] = v
	}
	return vars, true
}

// Value is one identity value and where it comes from. Variable names the
// environment variable that supplies it, File the file that sets that variable
// or holds the value.
type Value struct {
	Value    string
	Source   constants.CompanionSource
	Variable string
	File     string
}

// Person is a git author or committer.
type Person struct{ Name, Email Value }

// Git is a directory's git identity.
type Git struct {
	State             constants.CompanionGitState
	Author, Committer Person
}

// Owner says which files are kae's: Fragment a kae mise fragment, GitConfig a
// file kae generated for the git companion.
type Owner struct {
	Fragment  func(path string) bool
	GitConfig func(path string) bool
}

func (o Owner) source(fragment bool, path string) constants.CompanionSource {
	if fragment && o.Fragment != nil && o.Fragment(path) || !fragment && o.GitConfig != nil && o.GitConfig(path) {
		return constants.CompanionSourceKae
	}
	return constants.CompanionSourceOther
}

// gitIdentityKeys selects the configuration git builds an identity from.
const gitIdentityKeys = `^(user|author|committer)\.(name|email)$`

// ReadGit reads the git identity of dir: git (empty when it is not on PATH)
// runs with env plus the variables mise set there.
func ReadGit(ctx context.Context, git, dir string, env []string, vars map[string]MiseVar, owner Owner) Git {
	unset := Person{Name: Value{Source: constants.CompanionSourceUnset}, Email: Value{Source: constants.CompanionSourceUnset}}
	if git == "" {
		return Git{State: constants.CompanionGitNoBinary, Author: unset, Committer: unset}
	}
	env = slices.Clone(env)
	for name, v := range vars {
		if keepsValue(name) {
			env = append(env, name+"="+v.Value)
		}
	}
	runCtx, cancel := context.WithTimeout(runner.WithProcessGroup(ctx), deadline)
	defer cancel()
	stdout, _, code := runner.Run(runCtx, runner.Request{
		Name: git, Args: []string{"config", "--show-origin", "-z", "--get-regexp", gitIdentityKeys}, Dir: dir, Env: env,
	})
	// Exit 1 is git's answer for no matching key, not a failure.
	if runCtx.Err() != nil || code != 0 && code != 1 {
		return Git{State: constants.CompanionGitFailed, Author: unset, Committer: unset}
	}
	config := parseGitConfig(stdout)
	// git names a repository's own config relative to the top of its worktree.
	top := ""
	for key, entry := range config {
		if entry.File == "" || filepath.IsAbs(entry.File) {
			continue
		}
		if top == "" {
			top = dir
			if out, _, code := runner.Run(runCtx, runner.Request{Name: git, Args: []string{"rev-parse", "--show-toplevel"}, Dir: dir, Env: env}); code == 0 {
				if line := strings.TrimSpace(out); filepath.IsAbs(line) {
					top = line
				}
			}
		}
		entry.File = filepath.Join(top, entry.File)
		config[key] = entry
	}
	return Git{
		State:     constants.CompanionGitRead,
		Author:    resolvePerson("AUTHOR", "author", config, vars, owner),
		Committer: resolvePerson("COMMITTER", "committer", config, vars, owner),
	}
}

// gitEntry is the last value git config reports for a key and the file it
// comes from ("" for one that is not a file, such as the command line).
type gitEntry struct{ Value, File string }

// parseGitConfig reads `git config --show-origin -z --get-regexp`: records of
// "origin NUL key LF value NUL". The last record for a key wins, as in git. A
// file origin is kept as git spells it.
func parseGitConfig(out string) map[string]gitEntry {
	entries := map[string]gitEntry{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		origin, record := fields[i], fields[i+1]
		key, value, _ := strings.Cut(record, "\n")
		file := ""
		if path, ok := strings.CutPrefix(origin, "file:"); ok {
			file = path
		}
		entries[strings.ToLower(key)] = gitEntry{Value: value, File: file}
	}
	return entries
}

// resolvePerson follows git's order for one role: its variable, its own
// section, user.*, then EMAIL for the email.
func resolvePerson(role, section string, config map[string]gitEntry, vars map[string]MiseVar, owner Owner) Person {
	field := func(field string) Value {
		variable := "GIT_" + role + "_" + strings.ToUpper(field)
		if v, ok := vars[variable]; ok {
			return Value{Value: v.Value, Source: owner.source(true, v.File), Variable: variable, File: v.File}
		}
		for _, key := range []string{section + "." + field, "user." + field} {
			if entry, ok := config[key]; ok {
				return Value{Value: entry.Value, Source: owner.source(false, entry.File), File: entry.File}
			}
		}
		if v, ok := vars["EMAIL"]; ok && field == "email" {
			return Value{Value: v.Value, Source: owner.source(true, v.File), Variable: "EMAIL", File: v.File}
		}
		return Value{Source: constants.CompanionSourceUnset}
	}
	return Person{Name: field("name"), Email: field("email")}
}

// GHPlaces is where gh looks for its configuration when mise does not say.
type GHPlaces struct {
	Home, XDGConfigHome, AppData string
	Windows                      bool
}

// ghTokenVars are the variables gh takes a github.com token from, in gh's
// order. The first is the one kae's gh companion sets.
var ghTokenVars = []string{"GH_TOKEN", "GITHUB_TOKEN"}

// ReadGH says which github.com login gh uses in a directory. A token variable
// wins; one a kae fragment sets has the login loginOf gives for that fragment
// (the login its binding recorded, possibly empty), any other an unknown login.
// Otherwise the active user of the hosts.yml in gh's config directory.
func ReadGH(vars map[string]MiseVar, places GHPlaces, owner Owner, loginOf func(fragment string) string) Value {
	for _, name := range ghTokenVars {
		if v, ok := vars[name]; ok {
			value := Value{Source: owner.source(true, v.File), Variable: name, File: v.File}
			if value.Source == constants.CompanionSourceKae && loginOf != nil {
				value.Value = loginOf(v.File)
			}
			return value
		}
	}
	variable, dir := "", ""
	xdg := places.XDGConfigHome
	if v, ok := vars["XDG_CONFIG_HOME"]; ok && v.Value != "" {
		xdg = v.Value
	}
	switch v, ok := vars["GH_CONFIG_DIR"]; {
	case ok && v.Value != "":
		variable, dir = "GH_CONFIG_DIR", v.Value
	case xdg != "":
		variable, dir = "XDG_CONFIG_HOME", filepath.Join(xdg, "gh")
	case places.Windows && places.AppData != "":
		dir = filepath.Join(places.AppData, "GitHub CLI")
	case places.Home != "":
		dir = filepath.Join(places.Home, ".config", "gh")
	default:
		return Value{Source: constants.CompanionSourceUnset}
	}
	hosts := filepath.Join(dir, "hosts.yml")
	login := hostsUserFile(hosts)
	if login == "" {
		return Value{Source: constants.CompanionSourceUnset}
	}
	return Value{Value: login, Source: constants.CompanionSourceOther, Variable: variable, File: hosts}
}

// hostsLimit bounds how much of hosts.yml is read.
const hostsLimit = 1 << 20

// hostsUserFile returns the active user of github.com in gh's hosts.yml, or "" when
// the file, the host or the user is missing. Only that one field is kept; the
// rest of the file (a token, when gh stores one there) is skipped line by line.
func hostsUserFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	return hostsUser(io.LimitReader(f, hostsLimit))
}

func hostsUser(r io.Reader) string {
	scanner := bufio.NewScanner(r)
	inHost, childIndent := false, -1
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimLeft(line, " ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(trimmed)
		if indent == 0 {
			key, _, _ := strings.Cut(trimmed, ":")
			inHost, childIndent = unquote(key) == "github.com", -1
			continue
		}
		if !inHost {
			continue
		}
		if childIndent < 0 {
			childIndent = indent
		}
		if indent != childIndent {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if ok && unquote(key) == "user" {
			value, _, _ = strings.Cut(value, " #")
			return unquote(value)
		}
	}
	return ""
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}
