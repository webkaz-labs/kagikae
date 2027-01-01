package config

import (
	"bytes"
	"strconv"

	"github.com/creachadair/tomledit"
	"github.com/creachadair/tomledit/parser"
	"github.com/creachadair/tomledit/transform"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// Editor applies surgical, comment-preserving edits to a config.toml document.
//
// Load decodes config with BurntSushi/toml, which drops every comment on
// re-encode, so mutations that must keep the file's comments, field order, and
// unrelated keys intact — the profile edits driven by account rm/rename and the
// kae profile commands — go through this editor instead of a decode/encode
// round-trip. It edits the parsed TOML syntax tree directly. The caller holds
// the config lock and writes Bytes back atomically.
type Editor struct {
	doc *tomledit.Document
}

// NewEditor parses config.toml content for editing.
func NewEditor(data []byte) (*Editor, error) {
	doc, err := tomledit.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, l10n.Errorf("parse config for editing: %w", patch.RedactTOMLEditError(err, data))
	}
	return &Editor{doc: doc}, nil
}

// Bytes renders the edited document, preserving comments and ordering.
func (e *Editor) Bytes() ([]byte, error) {
	var buf bytes.Buffer
	if err := tomledit.Format(&buf, e.doc); err != nil {
		return nil, l10n.Errorf("format config: %w", err)
	}
	return buf.Bytes(), nil
}

// SetProfileAccount sets profiles.<profile>.accounts.<tool> = account, creating
// the accounts subtable if it does not exist yet. An existing value for the
// tool is replaced.
func (e *Editor) SetProfileAccount(profile, tool, account string) {
	val := parser.MustValue(strconv.Quote(account))
	// Replacing an existing mapping touches only the value datum so the
	// mapping's own trailing/block comments survive the edit.
	if cur := e.doc.First("profiles", profile, "accounts", tool); cur != nil && cur.IsMapping() {
		val.Trailer = cur.Value.Trailer
		cur.Value = val
		return
	}
	kv := &parser.KeyValue{Name: parser.Key{tool}, Value: val}
	if tab := transform.FindTable(e.doc, "profiles", profile, "accounts"); tab != nil {
		transform.InsertMapping(tab.Section, kv, false)
		return
	}
	e.doc.Sections = append(e.doc.Sections, &tomledit.Section{
		Heading: &parser.Heading{Name: parser.Key{"profiles", profile, "accounts"}},
		Items:   []parser.Item{kv},
	})
}

// RemoveProfileAccount removes profiles.<profile>.accounts.<tool>. It reports
// whether the mapping existed.
func (e *Editor) RemoveProfileAccount(profile, tool string) bool {
	return e.doc.First("profiles", profile, "accounts", tool).Remove()
}

// SetProfileCompanion sets profiles.<profile>.companions.<id>.<knob> = value,
// creating the companions.<id> subtable if it does not exist yet. An existing
// knob value is replaced. Mirrors SetProfileAccount for companion bindings.
func (e *Editor) SetProfileCompanion(profile, id, knob, value string) {
	val := parser.MustValue(strconv.Quote(value))
	if cur := e.doc.First("profiles", profile, "companions", id, knob); cur != nil && cur.IsMapping() {
		val.Trailer = cur.Value.Trailer
		cur.Value = val
		return
	}
	kv := &parser.KeyValue{Name: parser.Key{knob}, Value: val}
	if tab := transform.FindTable(e.doc, "profiles", profile, "companions", id); tab != nil {
		transform.InsertMapping(tab.Section, kv, false)
		return
	}
	e.doc.Sections = append(e.doc.Sections, &tomledit.Section{
		Heading: &parser.Heading{Name: parser.Key{"profiles", profile, "companions", id}},
		Items:   []parser.Item{kv},
	})
}

// RemoveProfileCompanionKnob removes profiles.<profile>.companions.<id>.<knob>.
// It reports whether the mapping existed.
func (e *Editor) RemoveProfileCompanionKnob(profile, id, knob string) bool {
	return e.doc.First("profiles", profile, "companions", id, knob).Remove()
}

// RemoveProfileCompanion removes the whole [profiles.<profile>.companions.<id>]
// subtable. It reports whether anything was removed.
func (e *Editor) RemoveProfileCompanion(profile, id string) bool {
	return e.removeSectionsByPrefix(parser.Key{"profiles", profile, "companions", id})
}

// ClearProfileAccounts removes the [profiles.<profile>.accounts] subtable
// while leaving the profile's other keys (e.g. label) intact. It reports
// whether the subtable existed. Used by profile save to overwrite the account
// set without dropping a hand-written label.
func (e *Editor) ClearProfileAccounts(profile string) bool {
	return e.removeSectionsByPrefix(parser.Key{"profiles", profile, "accounts"})
}

// RemoveProfile removes the whole [profiles.<profile>] section and every
// subtable under it (e.g. .accounts). It reports whether anything was removed.
func (e *Editor) RemoveProfile(profile string) bool {
	return e.removeSectionsByPrefix(parser.Key{"profiles", profile})
}

// removeSectionsByPrefix drops every section whose table name is prefixed by
// key (the section itself and any subtables), reporting whether any matched.
func (e *Editor) removeSectionsByPrefix(key parser.Key) bool {
	kept := e.doc.Sections[:0]
	removed := false
	for _, s := range e.doc.Sections {
		if key.IsPrefixOf(s.TableName()) {
			removed = true
			continue
		}
		kept = append(kept, s)
	}
	e.doc.Sections = kept
	return removed
}

// SetDefaultProfile sets the top-level default_profile key; an empty name
// clears it. It reports whether the document changed.
func (e *Editor) SetDefaultProfile(name string) bool {
	cur := e.doc.First("default_profile")
	if name == "" {
		return cur.Remove()
	}
	val := parser.MustValue(strconv.Quote(name))
	if cur != nil && !cur.IsSection() {
		cur.Value = val
		return true
	}
	kv := &parser.KeyValue{Name: parser.Key{"default_profile"}, Value: val}
	if e.doc.Global == nil {
		e.doc.Global = &tomledit.Section{}
	}
	e.doc.Global.Items = append(e.doc.Global.Items, kv)
	return true
}

// SetAutomaticLoginMaintenance records the user's background renewal choice.
func (e *Editor) SetAutomaticLoginMaintenance(enabled bool) {
	e.setAutomaticLoginMaintenance("automatic_login_maintenance", enabled)
}

// SetClaudeAutomaticLoginMaintenance records the independent Claude choice.
// Nil clears the choice.
func (e *Editor) SetClaudeAutomaticLoginMaintenance(choice *bool) {
	const key = "claude_automatic_login_maintenance"
	if choice == nil {
		e.doc.First(key).Remove()
		return
	}
	e.setAutomaticLoginMaintenance(key, *choice)
}

// SetClaudeOrdinaryLoginObservation scopes consent to observing the default login.
func (e *Editor) SetClaudeOrdinaryLoginObservation(enabled bool) {
	const key = "claude_ordinary_login_observation"
	if enabled {
		e.setAutomaticLoginMaintenance(key, true)
	} else {
		e.doc.First(key).Remove()
	}
}

// SetPinPlugins records the Claude plugin opt-in for private directory pins.
func (e *Editor) SetPinPlugins(mode constants.PinPluginMode, plugin string, revision int64) {
	e.setGlobalConfigValue("pin_plugins_revision", parser.MustValue(strconv.FormatInt(revision, 10)))
	e.setGlobalConfigValue("pin_plugins_mode", parser.MustValue(strconv.Quote(string(mode))))
	if plugin == "" {
		e.doc.First("pin_plugin").Remove()
		return
	}
	e.setGlobalConfigValue("pin_plugin", parser.MustValue(strconv.Quote(plugin)))
}

func (e *Editor) setAutomaticLoginMaintenance(key string, enabled bool) {
	e.setGlobalConfigValue(key, parser.MustValue(strconv.FormatBool(enabled)))
}

func (e *Editor) setGlobalConfigValue(key string, val parser.Value) {
	if cur := e.doc.First(key); cur != nil && cur.IsMapping() {
		val.Trailer = cur.Value.Trailer
		cur.Value = val
		return
	}
	if e.doc.Global == nil {
		e.doc.Global = &tomledit.Section{}
	}
	e.doc.Global.Items = append(e.doc.Global.Items, &parser.KeyValue{Name: parser.Key{key}, Value: val})
}

// SetChromeMapping changes one account's mapping. An empty alias selects its
// dedicated profile and retains any configured shared aliases.
func (e *Editor) SetChromeMapping(tool, account, alias, directory string) {
	if alias == "" {
		e.doc.First("browser", "accounts", tool, account).Remove()
		return
	}
	if e.doc.First("browser", "profiles", alias, "directory") == nil {
		e.setChromeMappingValue([]string{"browser", "profiles", alias}, "directory", directory)
	}
	e.setChromeMappingValue([]string{"browser", "accounts", tool}, account, alias)
}

func (e *Editor) setChromeMappingValue(section []string, key, value string) {
	val := parser.MustValue(strconv.Quote(value))
	if cur := e.doc.First(append(section, key)...); cur != nil && cur.IsMapping() {
		val.Trailer = cur.Value.Trailer
		cur.Value = val
		return
	}
	for depth := len(section); depth > 0; depth-- {
		parent := e.doc.First(section[:depth]...)
		if parent == nil {
			continue
		}
		relative := append(append(parser.Key{}, section[depth:]...), key)
		kv := &parser.KeyValue{Name: relative, Value: val}
		if parent.IsSection() {
			transform.InsertMapping(parent.Section, kv, false)
		} else if inline, ok := parent.Value.X.(parser.Inline); ok {
			parent.Value.X = append(inline, kv)
		}
		return
	}
	if e.doc.Global == nil {
		e.doc.Global = &tomledit.Section{}
	}
	e.doc.Global.Items = append(e.doc.Global.Items, &parser.KeyValue{Name: parser.Key(append(section, key)), Value: val})
}
