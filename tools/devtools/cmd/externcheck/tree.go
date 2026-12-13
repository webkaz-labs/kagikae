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

// diskFile は木の中の通常の file 1 つ。pos は歩いた順の位置で、誤りの文が
// path の文字列の代わりに使う。
type diskFile struct {
	pos    int
	digest digest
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
	var m *manifest
	data, err := readRegular(filepath.Join(root, manifestName))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		errs = append(errs, fmt.Errorf("%w: no %s at the root", errTree, manifestName))
	case err != nil:
		errs = append(errs, fmt.Errorf("%s: %w", manifestName, err))
	default:
		in.scanned++
		in.findings = append(in.findings, scanContent(manifestName, data)...)
		if parsed, err := parseManifest(data); err != nil {
			errs = append(errs, err)
		} else {
			m = &parsed
		}
	}

	onDisk := map[relPath]diskFile{}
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
		if !d.Type().IsRegular() {
			errs = append(errs, fmt.Errorf("%w: walk entry %d is %s", errNotRegular, pos, d.Type()))
			return nil
		}
		data, err := readRegular(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("walk entry %d: %w", pos, err))
			return nil
		}
		in.scanned++
		in.findings = append(in.findings, scanContent(rel, data)...)
		name, err := parseRelPath(rel)
		if err != nil {
			errs = append(errs, fmt.Errorf("%w: walk entry %d (its name: %v)", errUnlisted, pos, err))
			return nil
		}
		onDisk[name] = diskFile{pos: pos, digest: newDigest(data)}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("%w: %v", errTree, withoutPath(walkErr)))
	}

	if m != nil {
		listed := map[relPath]bool{}
		for i, f := range m.Files.entries {
			listed[f.Path] = true
			got, ok := onDisk[f.Path]
			switch {
			case !ok:
				errs = append(errs, fmt.Errorf("%w: files[%d]", errMissing, i))
			case got.digest != f.SHA256:
				errs = append(errs, fmt.Errorf("%w: files[%d]", errContent, i))
			}
		}
		var unlisted []int
		for name, f := range onDisk {
			if !listed[name] {
				unlisted = append(unlisted, f.pos)
			}
		}
		slices.Sort(unlisted)
		for _, pos := range unlisted {
			errs = append(errs, fmt.Errorf("%w: walk entry %d", errUnlisted, pos))
		}
		if got := treeHash(m.Files); got != m.TreeSHA256 {
			errs = append(errs, fmt.Errorf("%w: computed %s", errTreeHash, got))
		}
		in.manifest = *m
	}
	in.verifyErr = errors.Join(errs...)
	return in, nil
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
