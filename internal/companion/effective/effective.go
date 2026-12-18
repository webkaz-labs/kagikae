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
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// Deadline bounds each subprocess of one directory's judgment.
const Deadline = 10 * time.Second

// MiseVar is one variable `mise env --json-extended` set: the config file that
// set it, and its value when it is one this package keeps (KeepsValue).
type MiseVar struct {
	File  string
	Value string
}

// KeepsValue reports whether the value of the variable name is kept as mise
// reports it. Only the non-secret variables that pick an identity are; every
// other value (a token among them) is dropped while the output is decoded.
func KeepsValue(name string) bool {
	return strings.HasPrefix(name, "GIT_") || name == "EMAIL" || name == "GH_CONFIG_DIR" || name == "XDG_CONFIG_HOME"
}

// Inherited reports whether a variable of kae's own environment is removed from
// what mise and git inherit: the variables that pick an identity, and mise's
// activation state, which describe kae's directory and not the judged one.
func Inherited(name string) bool {
	picksIdentity := strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "GH_") ||
		strings.HasPrefix(name, "__MISE_") || name == "GITHUB_TOKEN" || name == "EMAIL"
	return !picksIdentity
}

// ReadMise runs `mise env --json-extended` in dir offline, with kae's token
// helper withheld, and returns the variables mise sets there. env is the
// environment the caller already stripped (Inherited). An empty mise is a
// missing binary. A failed run asks `mise trust --show` whether a config there
// is untrusted.
func ReadMise(ctx context.Context, mise, dir string, env []string) (map[string]MiseVar, constants.CompanionMiseState) {
	if mise == "" {
		return map[string]MiseVar{}, constants.CompanionMiseMissing
	}
	env = append(append([]string{}, env...), "MISE_OFFLINE=1", constants.EnvKaeCompanionTokenWithhold+"=1")
	runCtx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	stdout, _, code := runner.Run(runCtx, runner.Request{Name: mise, Args: []string{"env", "--json-extended"}, Dir: dir, Env: env})
	if code == 0 && runCtx.Err() == nil {
		if vars, ok := DecodeMiseEnv([]byte(stdout)); ok {
			return vars, constants.CompanionMiseApplied
		}
		return map[string]MiseVar{}, constants.CompanionMiseFailed
	}
	if runCtx.Err() != nil {
		return map[string]MiseVar{}, constants.CompanionMiseFailed
	}
	trustCtx, cancelTrust := context.WithTimeout(ctx, Deadline)
	defer cancelTrust()
	shown, _, code := runner.Run(trustCtx, runner.Request{Name: mise, Args: []string{"trust", "--show"}, Dir: dir, Env: env})
	if code == 0 && ShowsUntrusted(shown) {
		return map[string]MiseVar{}, constants.CompanionMiseUntrusted
	}
	return map[string]MiseVar{}, constants.CompanionMiseFailed
}

// DecodeMiseEnv decodes `mise env --json-extended`: an object from a variable
// name to its value and the file that set it. A variable without a source (the
// PATH mise rebuilds) is left out. Values other than KeepsValue's are never
// decoded.
func DecodeMiseEnv(raw []byte) (map[string]MiseVar, bool) {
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
		if KeepsValue(name) {
			if json.Unmarshal(entry.Value, &v.Value) != nil {
				return nil, false
			}
		}
		vars[name] = v
	}
	return vars, true
}

// ShowsUntrusted reads `mise trust --show`: one "<path>: trusted|untrusted" line
// per config directory.
func ShowsUntrusted(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), ": untrusted") {
			return true
		}
	}
	return false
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
	env = append([]string{}, env...)
	for name, v := range vars {
		if KeepsValue(name) {
			env = append(env, name+"="+v.Value)
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	stdout, _, code := runner.Run(runCtx, runner.Request{
		Name: git, Args: []string{"config", "--show-origin", "-z", "--get-regexp", gitIdentityKeys}, Dir: dir, Env: env,
	})
	// Exit 1 is git's answer for no matching key, not a failure.
	if runCtx.Err() != nil || code != 0 && code != 1 {
		return Git{State: constants.CompanionGitFailed, Author: unset, Committer: unset}
	}
	config := ParseGitConfig(stdout, dir)
	return Git{
		State:     constants.CompanionGitRead,
		Author:    resolvePerson("AUTHOR", "author", config, vars, owner),
		Committer: resolvePerson("COMMITTER", "committer", config, vars, owner),
	}
}

// GitEntry is the last value git config reports for a key and the file it
// comes from ("" for one that is not a file, such as the command line).
type GitEntry struct{ Value, File string }

// ParseGitConfig reads `git config --show-origin -z --get-regexp`: records of
// "origin NUL key LF value NUL". The last record for a key wins, as in git. A
// relative file origin is relative to dir.
func ParseGitConfig(out, dir string) map[string]GitEntry {
	entries := map[string]GitEntry{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		origin, record := fields[i], fields[i+1]
		key, value, _ := strings.Cut(record, "\n")
		file := ""
		if path, ok := strings.CutPrefix(origin, "file:"); ok {
			file = path
			if !filepath.IsAbs(file) {
				file = filepath.Join(dir, file)
			}
		}
		entries[strings.ToLower(key)] = GitEntry{Value: value, File: file}
	}
	return entries
}

// resolvePerson follows git's order for one role: its variable, its own
// section, user.*, then EMAIL for the email.
func resolvePerson(role, section string, config map[string]GitEntry, vars map[string]MiseVar, owner Owner) Person {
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

// ReadGH says which github.com login gh uses in a directory. A token variable
// wins; one a kae fragment sets has the login kae recorded (boundLogin, possibly
// empty), any other an unknown login. Otherwise the active user of the
// hosts.yml in gh's config directory.
func ReadGH(vars map[string]MiseVar, places GHPlaces, owner Owner, boundLogin string) Value {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v, ok := vars[name]; ok {
			value := Value{Source: owner.source(true, v.File), Variable: name, File: v.File}
			if value.Source == constants.CompanionSourceKae {
				value.Value = boundLogin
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
		dir = filepath.Join(xdg, "gh")
	case places.Windows && places.AppData != "":
		dir = filepath.Join(places.AppData, "GitHub CLI")
	case places.Home != "":
		dir = filepath.Join(places.Home, ".config", "gh")
	default:
		return Value{Source: constants.CompanionSourceUnset}
	}
	hosts := filepath.Join(dir, "hosts.yml")
	login := HostsUser(hosts)
	if login == "" {
		return Value{Source: constants.CompanionSourceUnset}
	}
	return Value{Value: login, Source: constants.CompanionSourceOther, Variable: variable, File: hosts}
}

// hostsLimit bounds how much of hosts.yml is read.
const hostsLimit = 1 << 20

// HostsUser returns the active user of github.com in gh's hosts.yml, or "" when
// the file, the host or the user is missing. Only that one field is kept; the
// rest of the file (a token, when gh stores one there) is skipped line by line.
func HostsUser(path string) string {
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
