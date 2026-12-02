package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func readBundledKaeRoots(lookup func(string) (string, bool, error)) ([]string, error) {
	var roots []string
	for _, key := range []struct{ plist, env string }{
		{"KagikaeXDGConfigHome", "XDG_CONFIG_HOME"},
		{"KagikaeXDGDataHome", "XDG_DATA_HOME"},
		{"KagikaeXDGStateHome", "XDG_STATE_HOME"},
		{"KagikaeXDGRuntimeDir", "XDG_RUNTIME_DIR"},
		{"KagikaeMiseConfigDir", "MISE_CONFIG_DIR"},
	} {
		root, present, err := lookup(key.plist)
		if err != nil || present && (!filepath.IsAbs(root) || len(root) > 4096 || !utf8.ValidString(root) ||
			strings.IndexFunc(root, func(r rune) bool {
				return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
			}) >= 0) {
			return nil, errors.New("invalid bundle XDG root")
		}
		if present {
			root = filepath.Clean(root)
		}
		roots = append(roots, key.env+"="+root)
	}
	return roots, nil
}

func applyBundledKaeRoots(roots []string) error {
	for _, assignment := range roots {
		key, root, _ := strings.Cut(assignment, "=")
		var err error
		if root == "" {
			err = os.Unsetenv(key)
		} else {
			err = os.Setenv(key, root)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func configureKaeOverview(a *overview.App, binary string, check func(string) error, localOnly bool) error {
	handoff := a.QuotaHandoff()
	handoff.SetExecutableGuard(check)
	reader, err := overview.NewReader(binary, handoff.ReadCommand)
	if err != nil {
		return err
	}
	a.ConfigureOverview(reader)
	a.Switcher, _ = overview.NewSwitcher(binary, handoff.SwitchCommand)
	if !localOnly {
		a.ConfigureAutomaticRenewal(handoff.SwitchCommand)
	}
	return nil
}
