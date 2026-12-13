package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// inspection は木を 1 回歩いた結果。照合と走査は同じ bytes を見る。
type inspection struct {
	manifest manifest
	// verifyErr は照合の失敗をすべて errors.Join したもの。nil なら照合が通った。
	verifyErr error
	scanned   int
	findings  []finding
}

// diskFile は名前が component rule に合う、木の中の通常の file 1 つ。
type diskFile struct {
	digest digest
	label  string // entryLabel
}

// inspect は README § Manifest の照合の段落を root の木に当て、同じ walk で走査もする。
// 返す error は root が symlink でない directory でないときだけで、他の失敗は inspection に入る。
func inspect(root string) (inspection, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return inspection{}, fmt.Errorf("%w: %v", errTree, withoutPath(err))
	}
	if !info.IsDir() {
		return inspection{}, fmt.Errorf("%w: the root is not a directory", errTree)
	}
	var in inspection
	var errs []error
	m, err := readManifest(root, &in)
	if err != nil {
		errs = append(errs, err)
	}
	onDisk, walkErrs := walk(root, &in)
	errs = append(errs, walkErrs...)
	if m != nil {
		errs = append(errs, compare(*m, onDisk)...)
		in.manifest = *m
	}
	in.verifyErr = errors.Join(errs...)
	return in, nil
}

// readManifest は根の MANIFEST.json を読み、走査し、解析する。
func readManifest(root string, in *inspection) (*manifest, error) {
	data, err := readRegular(filepath.Join(root, manifestName))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("%w: no %s at the root", errTree, manifestName)
	case err != nil:
		return nil, fmt.Errorf("%w (%s)", err, manifestName)
	}
	in.scanned++
	in.findings = append(in.findings, scanContent(manifestName, data)...)
	m, err := parseManifest(data)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// entryLabel は誤りの文と走査の報告で entry を指す名前。path が component rule に合い
// （ASCII の英数字と "." "_" "-" だけ）走査の規則に掛からないときは path、それ以外は fallback。
func entryLabel(path string, nameOK bool, fallback string) string {
	if nameOK && len(pathKinds(path)) == 0 {
		return path
	}
	return fallback
}

// pathKinds は木の根からの path に掛かる規則の種類を返す。根を "/" として前に付け、
// 根の直下の home/<名前>/ も絶対 path と同じ規則で拾う。
func pathKinds(path string) []string {
	return matchingKinds([]byte("/" + path))
}

// walk は根の下を 1 回歩き、通常の file を読んで走査し、名前が規則に合うものの hash を返す。
// 各 entry の path も走査し、掛かったものは歩いた順の位置で報告する。
func walk(root string, in *inspection) (map[relPath]diskFile, []error) {
	onDisk := map[relPath]diskFile{}
	var errs []error
	pos := 0
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, fmt.Errorf("%w: after walk entry %d: %v", errTree, pos, withoutPath(err)))
			return nil
		}
		if p == root || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == manifestName {
			return nil
		}
		pos++
		byPos := fmt.Sprintf("walk entry %d", pos)
		for _, kind := range pathKinds(rel) {
			in.findings = append(in.findings, finding{Where: byPos, Kind: kind})
		}
		name, nameErr := parseRelPath(rel)
		label := entryLabel(rel, nameErr == nil, byPos)
		if !d.Type().IsRegular() {
			errs = append(errs, fmt.Errorf("%w: %s is %s", errNotRegular, label, d.Type()))
			return nil
		}
		data, err := readRegular(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%w (%s)", err, label))
			return nil
		}
		in.scanned++
		in.findings = append(in.findings, scanContent(label, data)...)
		if nameErr != nil {
			errs = append(errs, fmt.Errorf("%w: %s (its name: %v)", errUnlisted, label, nameErr))
			return nil
		}
		onDisk[name] = diskFile{digest: newDigest(data), label: label}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("%w: %v", errTree, withoutPath(walkErr)))
	}
	return onDisk, errs
}

// compare は files と disk の file の集合・各 hash・木全体の hash を照らす。
func compare(m manifest, onDisk map[relPath]diskFile) []error {
	var errs []error
	listed := map[relPath]bool{}
	for i, f := range m.Files.entries {
		listed[f.Path] = true
		// files の path は parseManifest が規則に合うものだけを通している。
		label := fmt.Sprintf("files[%d]", i)
		if entryLabel(string(f.Path), true, "") != "" {
			label += " " + string(f.Path)
		}
		got, ok := onDisk[f.Path]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%w: %s", errMissing, label))
		case got.digest != f.SHA256:
			errs = append(errs, fmt.Errorf("%w: %s", errContent, label))
		}
	}
	var unlisted []relPath
	for name := range onDisk {
		if !listed[name] {
			unlisted = append(unlisted, name)
		}
	}
	slices.Sort(unlisted)
	for _, name := range unlisted {
		errs = append(errs, fmt.Errorf("%w: %s", errUnlisted, onDisk[name].label))
	}
	if got := treeHash(m.Files); got != m.TreeSHA256 {
		errs = append(errs, fmt.Errorf("%w: computed %s", errTreeHash, got))
	}
	return errs
}

// withoutPath は *fs.PathError から path を外し、操作の誤りだけを残す。誤りの文が
// disk の path の文字列を写さないため。
func withoutPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: %w", pe.Op, pe.Err)
	}
	return err
}
