package claude

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	pluginSettings      = "settings.json"
	pluginKnown         = "known_marketplaces.json"
	pluginInstalled     = "installed_plugins.json"
	pluginMetadataLimit = 2 << 20
	pluginPayloadLimit  = 32 << 20
	pluginEntryLimit    = 2048
)

var errPluginLayout = errors.New("unrecognized Claude plugin layout")

type pluginDirectorySource struct {
	Source string `json:"source"`
	Path   string `json:"path"`
}

type pluginMarketplaceRecord struct {
	Source          pluginDirectorySource `json:"source"`
	InstallLocation string                `json:"installLocation"`
	LastUpdated     string                `json:"lastUpdated,omitempty"`
}

type pluginInstallRecord struct {
	Scope        string `json:"scope"`
	InstallPath  string `json:"installPath"`
	Version      string `json:"version"`
	GitCommitSHA string `json:"gitCommitSha,omitempty"`
	InstalledAt  string `json:"installedAt,omitempty"`
	LastUpdated  string `json:"lastUpdated,omitempty"`
}

type pinPluginFile struct {
	path   string
	data   []byte
	mode   fs.FileMode
	exists bool
}

type pinPluginSource struct {
	plugin, name, marketplace string
	record                    pluginMarketplaceRecord
	install                   pluginInstallRecord
	files                     []pinPluginFile
}

// PinPluginSeed shares a read-only user installation snapshot across an audit.
type PinPluginSeed struct {
	plugin string
	load   func() (pinPluginSource, constants.PinPluginState, error)
}

// NewPinPluginSeed delays reading the user installation until an eligible pin needs it.
func NewPinPluginSeed(home, plugin string) PinPluginSeed {
	var src pinPluginSource
	var state constants.PinPluginState
	var err error
	read := sync.OnceFunc(func() { src, state, err = loadPinPluginSource(home, plugin) })
	return PinPluginSeed{plugin: plugin, load: func() (pinPluginSource, constants.PinPluginState, error) {
		read()
		return src, state, err
	}}
}

// Apply inspects or reconciles the selected user installation into a private pin.
func (seed PinPluginSeed) Apply(data, store string, apply bool) (constants.PinPluginState, error) {
	// Check the destination before consulting the source so an explicit disable
	// or a private store alias is visible even when the user install is missing.
	dst, err := openPluginStore(data, store)
	if err != nil {
		return pluginFailure(err)
	}
	defer dst.Close()
	settings, enabled, err := pluginSetting(dst, seed.plugin)
	if err != nil {
		return pluginFailure(err)
	}
	if enabled != nil && !*enabled {
		return constants.PinPluginDisabled, nil
	}
	src, state, err := seed.load()
	if err != nil || state != constants.PinPluginReady {
		return state, err
	}
	return src.reconcile(dst, settings, enabled != nil, apply)
}

func pluginFailure(err error) (constants.PinPluginState, error) {
	if errors.Is(err, fs.ErrNotExist) {
		return constants.PinPluginMissing, nil
	}
	return constants.PinPluginUnsafe, errPluginLayout
}

func loadPinPluginSource(home, plugin string) (pinPluginSource, constants.PinPluginState, error) {
	src := pinPluginSource{plugin: plugin}
	src.name, src.marketplace, _ = strings.Cut(plugin, "@")
	fail := func(err error) (pinPluginSource, constants.PinPluginState, error) {
		state, reportErr := pluginFailure(err)
		return src, state, reportErr
	}
	if !pluginSegment(src.name) || !pluginSegment(src.marketplace) {
		return fail(errPluginLayout)
	}
	user, err := os.OpenRoot(home)
	if err != nil {
		return fail(err)
	}
	defer user.Close()
	claude, err := openPluginDir(user, ".claude")
	if err != nil {
		return fail(err)
	}
	defer claude.Close()
	settings, enabled, err := pluginSetting(claude, plugin)
	if err != nil {
		return fail(err)
	}
	if enabled == nil {
		return src, constants.PinPluginMissing, nil
	}
	if !*enabled {
		return src, constants.PinPluginDisabled, nil
	}

	reg, err := openPluginDir(claude, "plugins")
	if err != nil {
		return fail(err)
	}
	defer reg.Close()
	known, err := readPluginFile(reg, pluginKnown, pluginMetadataLimit)
	if err != nil {
		return fail(err)
	}
	_, err = pluginMember(known.data, "/"+src.marketplace, &src.record)
	if err != nil {
		return fail(err)
	}
	installed, err := readPluginFile(reg, pluginInstalled, pluginMetadataLimit)
	if err != nil {
		return fail(err)
	}
	if !json.Valid(installed.data) || !json.Valid(known.data) {
		return fail(errPluginLayout)
	}
	var version int
	if _, err := pluginMember(installed.data, "/version", &version); err != nil || version != 2 {
		return fail(errPluginLayout)
	}
	var installs []pluginInstallRecord
	_, err = pluginMember(installed.data, "/plugins/"+plugin, &installs)
	if err != nil {
		return fail(err)
	}
	if len(installs) != 1 || !validPluginInstall(installs[0]) || !pluginDate(src.record.LastUpdated) {
		return fail(errPluginLayout)
	}
	src.install = installs[0]
	if src.install.InstallPath != filepath.Join(reg.Name(), src.cachePath()) {
		return fail(errPluginLayout)
	}
	if err := src.validateMarketplace(user, settings.data); err != nil {
		return fail(err)
	}
	src.files, err = src.readCache(reg)
	if err != nil {
		return fail(err)
	}
	return src, constants.PinPluginReady, nil
}

func validPluginInstall(record pluginInstallRecord) bool {
	checksum, err := hex.DecodeString(record.GitCommitSHA)
	validChecksum := record.GitCommitSHA == "" || err == nil && (len(checksum) == 20 || len(checksum) == 32)
	return record.Scope == "user" && pluginSegment(record.Version) && validChecksum &&
		pluginDate(record.InstalledAt) && pluginDate(record.LastUpdated)
}

func pluginDate(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return value == "" || err == nil
}

var pluginSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func pluginSegment(s string) bool {
	return s != "." && s != ".." && pluginSegmentPattern.MatchString(s)
}

func (p pinPluginSource) cachePath() string {
	return filepath.Join("cache", p.marketplace, p.name, p.install.Version)
}

func (p pinPluginSource) validateMarketplace(user *os.Root, settings []byte) error {
	if p.record.Source.Source != "directory" || p.record.InstallLocation != p.record.Source.Path {
		return errPluginLayout
	}
	var extra struct {
		Source pluginDirectorySource `json:"source"`
	}
	if _, err := pluginMember(settings, "/extraKnownMarketplaces/"+p.marketplace, &extra); err == nil {
		if extra.Source != p.record.Source {
			return errPluginLayout
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	marketplace, err := openHomePluginDir(user, p.record.Source.Path)
	if err != nil {
		return err
	}
	defer marketplace.Close()
	manifest, err := readPluginFile(marketplace, ".claude-plugin/marketplace.json", pluginMetadataLimit)
	if err != nil {
		return err
	}
	var doc struct {
		Name    string
		Plugins []struct {
			Name   string
			Source json.RawMessage
		}
	}
	if _, _, err := patch.GetPointer(manifest.data, "/name"); err != nil {
		return errPluginLayout
	}
	if err := json.Unmarshal(manifest.data, &doc); err != nil || doc.Name != p.marketplace {
		return errPluginLayout
	}
	var source json.RawMessage
	for _, entry := range doc.Plugins {
		if entry.Name == p.name {
			if source != nil {
				return errPluginLayout
			}
			source = entry.Source
		}
	}
	return validateGitSubdirSource(user, source)
}

func validateGitSubdirSource(user *os.Root, source json.RawMessage) error {
	var git struct{ Source, URL, Path string }
	if err := json.Unmarshal(source, &git); err != nil || git.Source != "git-subdir" ||
		!filepath.IsLocal(git.Path) || git.Path == "." || filepath.Clean(git.Path) != git.Path {
		return errPluginLayout
	}
	address, err := url.Parse(git.URL)
	if err != nil || address.Scheme != "file" || address.Host != "" || address.User != nil ||
		address.RawQuery != "" || address.Fragment != "" || address.Opaque != "" {
		return errPluginLayout
	}
	local, err := openHomePluginDir(user, address.Path)
	if err != nil {
		return err
	}
	return local.Close()
}

// Claude owns this process marker. Never traverse or copy its contents.
func skipPluginUseMarker(entry fs.DirEntry) error {
	info, err := entry.Info()
	if err != nil || !trustedPluginNode(info, entry.IsDir()) {
		return errPluginLayout
	}
	if entry.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func (p pinPluginSource) readCache(reg *os.Root) ([]pinPluginFile, error) {
	root, err := openPluginDirs(reg, p.cachePath())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []pinPluginFile
	var size int64
	count := 0
	manifest, hooks := false, false
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		count++
		if count > pluginEntryLimit {
			return errPluginLayout
		}
		if path == ".in_use" {
			return skipPluginUseMarker(entry)
		}
		if !validPluginPayload(path, entry.IsDir()) {
			return errPluginLayout
		}
		if entry.IsDir() {
			info, err := root.Lstat(path)
			if err != nil || !trustedPluginNode(info, true) {
				return errPluginLayout
			}
			return nil
		}
		file, err := readPluginFile(root, path, pluginPayloadLimit-size)
		if err != nil {
			return err
		}
		if path == ".claude-plugin/plugin.json" {
			var name string
			if _, err := pluginMember(file.data, "/name", &name); err != nil || name != p.name {
				return errPluginLayout
			}
			manifest = true
		}
		if path == "hooks/hooks.json" {
			if !json.Valid(file.data) {
				return errPluginLayout
			}
			hooks = true
		}
		size += int64(len(file.data))
		files = append(files, file)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !manifest || !hooks {
		return nil, errPluginLayout
	}
	return files, nil
}

func validPluginPayload(path string, dir bool) bool {
	if dir {
		return path == "." || path == ".claude-plugin" || path == "hooks" || path == "scripts"
	}
	if path == ".claude-plugin/plugin.json" || path == "hooks/hooks.json" {
		return true
	}
	parent, file := filepath.Split(path)
	ext := filepath.Ext(file)
	return parent == "scripts/" && pluginSegment(file) && !strings.HasPrefix(file, ".") &&
		(ext == ".sh" || ext == ".py")
}

func pluginSetting(root *os.Root, plugin string) (pinPluginFile, *bool, error) {
	settings, err := readOptionalPluginFile(root, pluginSettings, "{}\n")
	if err != nil {
		return settings, nil, err
	}
	var disableHooks *bool
	if _, err := pluginMember(settings.data, "/disableAllHooks", &disableHooks); err == nil {
		if disableHooks == nil {
			return settings, nil, errPluginLayout
		}
		if *disableHooks {
			return settings, new(bool), nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return settings, nil, err
	}
	var enabled map[string]*bool
	if _, err := pluginMember(settings.data, "/enabledPlugins", &enabled); errors.Is(err, fs.ErrNotExist) {
		return settings, nil, nil
	} else if err != nil || enabled == nil {
		return settings, nil, errPluginLayout
	}
	name, _, _ := strings.Cut(plugin, "@")
	for id, active := range enabled {
		other, _, _ := strings.Cut(id, "@")
		if id != plugin && strings.EqualFold(other, name) && active != nil && *active {
			return settings, nil, errPluginLayout
		}
	}
	value, exists := enabled[plugin]
	if exists && value == nil {
		return settings, nil, errPluginLayout
	}
	return settings, value, nil
}

func pluginMember(data []byte, pointer string, out any) (json.RawMessage, error) {
	raw, present, err := patch.GetPointerJSONC(data, pointer)
	if err != nil {
		return nil, errPluginLayout
	}
	if !present {
		return nil, fs.ErrNotExist
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, errPluginLayout
	}
	return raw, nil
}

// reconcile validates all selected records before publishing additions. Files
// and registration come before enabling. A retry can resume from known files.
// Unrecognized cache entries, including leftover temporary files, cause refusal.
func (p pinPluginSource) reconcile(dst *os.Root, settings pinPluginFile, enabled, apply bool) (constants.PinPluginState, error) {
	reg, err := openPluginDir(dst, "plugins")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return pluginFailure(err)
	}
	if reg != nil {
		defer reg.Close()
	}
	state, metadata, err := p.planRegistry(dst, reg, settings, enabled)
	if err != nil {
		return pluginFailure(err)
	}
	missing, err := p.cacheAdditions(reg)
	if err != nil {
		return pluginFailure(err)
	}
	if len(missing) != 0 && state == constants.PinPluginReady {
		state = constants.PinPluginStale
	}
	if !apply || state == constants.PinPluginReady {
		return state, nil
	}
	if reg == nil {
		reg, err = mkdirPluginDirs(dst, "plugins")
		if err != nil {
			return pluginFailure(err)
		}
		defer reg.Close()
	}
	if len(missing) != 0 {
		cache, err := mkdirPluginDirs(reg, p.cachePath())
		if err != nil {
			return pluginFailure(err)
		}
		defer cache.Close()
		for _, file := range missing {
			if err := writePluginPayload(cache, file); err != nil {
				return pluginFailure(err)
			}
		}
	}
	for _, entry := range metadata {
		root := reg
		if entry.original.path == pluginSettings {
			root = dst
		}
		if err := publishPluginEdit(root, entry); err != nil {
			return pluginFailure(err)
		}
	}
	return constants.PinPluginReady, nil
}

func (p pinPluginSource) planRegistry(dst, reg *os.Root, settings pinPluginFile, enabled bool) (constants.PinPluginState, []pinPluginEdit, error) {
	state := constants.PinPluginReady
	if !enabled {
		state = constants.PinPluginMissing
	}
	known := pinPluginFile{path: pluginKnown, mode: 0o600, data: []byte("{}\n")}
	installed := pinPluginFile{path: pluginInstalled, mode: 0o600, data: []byte("{\"version\":2,\"plugins\":{}}\n")}
	if reg != nil {
		var err error
		known, err = readOptionalPluginFile(reg, known.path, string(known.data))
		if err != nil {
			return state, nil, err
		}
		installed, err = readOptionalPluginFile(reg, installed.path, string(installed.data))
		if err != nil {
			return state, nil, err
		}
	}
	var version int
	if !json.Valid(installed.data) || !json.Valid(known.data) {
		return state, nil, errPluginLayout
	}
	if _, err := pluginMember(installed.data, "/version", &version); err != nil || version != 2 {
		return state, nil, errPluginLayout
	}
	var updates []pinPluginEdit
	add := func(record pinPluginFile, pointer string, value json.RawMessage) error {
		out, err := patch.SetPointerJSONC(record.data, pointer, value)
		if err != nil {
			return err
		}
		if !bytes.Equal(out, record.data) {
			updates = append(updates, pinPluginEdit{original: record, data: out})
			if state == constants.PinPluginReady {
				state = constants.PinPluginStale
			}
		}
		return nil
	}

	var market pluginMarketplaceRecord
	if _, err := pluginMember(known.data, "/"+p.marketplace, &market); err == nil {
		if market.Source != p.record.Source || market.InstallLocation != p.record.InstallLocation {
			return state, nil, errPluginLayout
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return state, nil, err
	} else {
		value, err := json.Marshal(p.record)
		if err != nil {
			return state, nil, err
		}
		if err := add(known, "/"+p.marketplace, value); err != nil {
			return state, nil, err
		}
	}
	var extra struct {
		Source pluginDirectorySource `json:"source"`
	}
	if _, err := pluginMember(settings.data, "/extraKnownMarketplaces/"+p.marketplace, &extra); err == nil {
		if extra.Source != p.record.Source {
			return state, nil, errPluginLayout
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return state, nil, err
	}

	var selected []pluginInstallRecord
	pointer := "/plugins/" + p.plugin
	current, err := pluginMember(installed.data, pointer, &selected)
	if err == nil {
		if len(selected) != 1 || selected[0].Scope != "user" || !pluginSegment(selected[0].Version) ||
			selected[0].InstallPath != filepath.Join(dst.Name(), "plugins", "cache", p.marketplace, p.name, selected[0].Version) {
			return state, nil, errPluginLayout
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return state, nil, err
	}
	wantPath := filepath.Join(dst.Name(), "plugins", p.cachePath())
	if len(selected) == 0 || selected[0].InstallPath != wantPath || selected[0].GitCommitSHA != p.install.GitCommitSHA {
		record := p.install
		record.InstallPath = wantPath
		want, err := pluginInstallUpdate(current, record)
		if err != nil {
			return state, nil, err
		}
		if err := add(installed, pointer, want); err != nil {
			return state, nil, err
		}
	}
	if !enabled {
		pointer, value := "/enabledPlugins/"+p.plugin, json.RawMessage("true")
		if _, present, err := patch.GetPointerJSONC(settings.data, "/enabledPlugins"); err != nil {
			return state, nil, err
		} else if !present {
			pointer, value = "/enabledPlugins", json.RawMessage(fmt.Sprintf("{%q:true}", p.plugin))
		}
		if err := add(settings, pointer, value); err != nil {
			return state, nil, err
		}
	}
	return state, updates, nil
}

// pluginInstallUpdate updates the recognized fields in a verified user-scope
// record and carries forward fields that a newer Claude may have written.
func pluginInstallUpdate(current json.RawMessage, record pluginInstallRecord) (json.RawMessage, error) {
	if current == nil {
		return json.Marshal([]pluginInstallRecord{record})
	}
	data, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	var chosen []map[string]json.RawMessage
	if err := json.Unmarshal(current, &chosen); err != nil {
		return nil, err
	}
	var managed map[string]json.RawMessage
	if err := json.Unmarshal(data, &managed); err != nil {
		return nil, err
	}
	// A version without a recorded commit must not retain the previous SHA.
	if record.GitCommitSHA == "" && chosen[0]["gitCommitSha"] != nil {
		managed["gitCommitSha"] = json.RawMessage(`""`)
	}
	maps.Copy(chosen[0], managed)
	return json.Marshal(chosen)
}

func (p pinPluginSource) cacheAdditions(reg *os.Root) ([]pinPluginFile, error) {
	if reg == nil {
		return p.files, nil
	}
	cache, err := openPluginDirs(reg, p.cachePath())
	if errors.Is(err, fs.ErrNotExist) {
		return p.files, nil
	}
	if err != nil {
		return nil, err
	}
	defer cache.Close()
	var missing []pinPluginFile
	have := make(map[string]pinPluginFile, len(p.files))
	for _, file := range p.files {
		have[file.path] = file
	}
	err = fs.WalkDir(cache.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == ".in_use" {
			return skipPluginUseMarker(entry)
		}
		if !validPluginPayload(path, entry.IsDir()) {
			return errPluginLayout
		}
		if entry.IsDir() {
			info, err := cache.Lstat(path)
			if err != nil || !trustedPluginNode(info, true) {
				return errPluginLayout
			}
			return nil
		}
		want, ok := have[path]
		if !ok {
			return errPluginLayout
		}
		current, err := readPluginFile(cache, path, int64(len(want.data)))
		if err != nil || !bytes.Equal(want.data, current.data) || current.mode&0o100 != want.mode&0o100 {
			return errPluginLayout
		}
		delete(have, path)
		return nil
	})
	for _, file := range p.files {
		if _, ok := have[file.path]; ok {
			missing = append(missing, file)
		}
	}
	return missing, err
}
