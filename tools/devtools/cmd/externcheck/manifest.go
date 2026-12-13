package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// manifestName は束ねた木の根に置く manifest の名前。根のこの file だけを
// files の集合から除き、下の directory にある同名の file は通常の file として数える。
const manifestName = "MANIFEST.json"

// knownFormat はこの照合が知っている唯一の manifest の版。
const knownFormat = 1

// 照合の失敗の種類。試験は errors.Is でこれらを見分ける。
var (
	errNoTree      = errors.New("bundled tree is not a directory")
	errNoManifest  = errors.New("tree has no MANIFEST.json regular file at its root")
	errDecode      = errors.New("MANIFEST.json is not a strict format-1 JSON object")
	errFormat      = errors.New("unknown manifest format")
	errPath        = errors.New("files path breaks the component rule")
	errOrder       = errors.New("files paths are not in strictly ascending byte order")
	errDigest      = errors.New("digest is not 64 lowercase hexadecimal digits")
	errNotRegular  = errors.New("tree entry is neither a regular file nor a directory")
	errUnlisted    = errors.New("tree file is not listed in files")
	errMissing     = errors.New("listed file is missing from the tree")
	errContent     = errors.New("file SHA-256 differs from its files entry")
	errTreeHash    = errors.New("tree_sha256 differs from the hash of the files lines")
	errUnreadTree  = errors.New("tree cannot be read")
	errUnreadEntry = errors.New("tree file cannot be read")
)

// relPath は component rule を満たす、木の根からの "/" 区切りの相対 path。
// parseRelPath だけが作る。
type relPath string

// digest は SHA-256 の小文字 16 進 64 桁。parseDigest だけが作る。
type digest string

type fileEntry struct {
	Path   relPath
	SHA256 digest
}

// manifest は照合に使う値だけを型で持つ。module などの他の key は値を照合しない
// （README § Manifest の照合の段落が挙げないため）。
type manifest struct {
	Files      []fileEntry
	TreeSHA256 digest
}

// rawManifest は format 1 の key の集合そのもの。DisallowUnknownFields で
// これに無い key を拒む。
type rawManifest struct {
	Format       *int      `json:"format"`
	Module       string    `json:"module"`
	ImportPrefix string    `json:"import_prefix"`
	SourceCommit string    `json:"source_commit"`
	Packages     []string  `json:"packages"`
	Files        []rawFile `json:"files"`
	TreeSHA256   *string   `json:"tree_sha256"`
	Generator    string    `json:"generator"`
}

type rawFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// isLeadByte は成分の先頭に置ける ASCII（英数字・"_"・"-"）。
func isLeadByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// parseRelPath は README § Manifest の path の規則を検査する。各成分は
// 英数字・"_"・"-" で始まり、英数字・"."・"_"・"-" だけを含む。この規則が
// 空の成分・"."・".."・"." で始まる名前・空白・引用符・バックスラッシュと非 ASCII を退ける。
func parseRelPath(s string) (relPath, error) {
	for _, comp := range strings.Split(s, "/") {
		if comp == "" || !isLeadByte(comp[0]) {
			return "", fmt.Errorf("%w: %q", errPath, s)
		}
		for i := 1; i < len(comp); i++ {
			if c := comp[i]; !isLeadByte(c) && c != '.' {
				return "", fmt.Errorf("%w: %q", errPath, s)
			}
		}
	}
	return relPath(s), nil
}

func parseDigest(field, s string) (digest, error) {
	if len(s) != sha256.Size*2 {
		return "", fmt.Errorf("%w: %s", errDigest, field)
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", fmt.Errorf("%w: %s", errDigest, field)
		}
	}
	return digest(s), nil
}

// parseManifest は manifest の bytes を検証済みの manifest にする唯一の入口。
// 版・path の規則・厳密な昇順・digest の形をここで確かめ、木との照合は verifyTree が行う。
func parseManifest(data []byte) (manifest, error) {
	if !utf8.Valid(data) {
		return manifest{}, fmt.Errorf("%w: not UTF-8", errDecode)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw rawManifest
	if err := dec.Decode(&raw); err != nil {
		return manifest{}, fmt.Errorf("%w: %v", errDecode, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return manifest{}, fmt.Errorf("%w: data after the object", errDecode)
	}
	if raw.Format == nil {
		return manifest{}, fmt.Errorf("%w: format is absent", errFormat)
	}
	if *raw.Format != knownFormat {
		return manifest{}, fmt.Errorf("%w: %d", errFormat, *raw.Format)
	}
	if raw.Files == nil {
		return manifest{}, fmt.Errorf("%w: files is absent or null", errDecode)
	}
	if raw.TreeSHA256 == nil {
		return manifest{}, fmt.Errorf("%w: tree_sha256 is absent", errDecode)
	}
	tree, err := parseDigest("tree_sha256", *raw.TreeSHA256)
	if err != nil {
		return manifest{}, err
	}
	m := manifest{Files: make([]fileEntry, 0, len(raw.Files)), TreeSHA256: tree}
	for i, f := range raw.Files {
		p, err := parseRelPath(f.Path)
		if err != nil {
			return manifest{}, err
		}
		d, err := parseDigest(fmt.Sprintf("files[%d].sha256", i), f.SHA256)
		if err != nil {
			return manifest{}, err
		}
		if i > 0 && m.Files[i-1].Path >= p {
			return manifest{}, fmt.Errorf("%w: %q then %q", errOrder, m.Files[i-1].Path, p)
		}
		m.Files = append(m.Files, fileEntry{Path: p, SHA256: d})
	}
	return m, nil
}

// treeHash は files の順に "<sha256>  <path>\n" を連ねた bytes の SHA-256
// （shasum -a 256 の出力と同じ行の形）。
func treeHash(files []fileEntry) digest {
	h := sha256.New()
	for _, f := range files {
		_, _ = io.WriteString(h, string(f.SHA256)+"  "+string(f.Path)+"\n")
	}
	return digest(hex.EncodeToString(h.Sum(nil)))
}

// checkRoot は根が symlink でない directory であることを確かめる。
func checkRoot(root string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("%w: %v", errNoTree, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is %s", errNoTree, root, info.Mode().Type())
	}
	return nil
}

// treeFiles は根の下を symlink を辿らずに歩き、根の MANIFEST.json を除く通常の
// file の "/" 区切りの相対 path を返す。通常の file と directory 以外はすべて誤り。
func treeFiles(root string) (map[string]bool, []error) {
	files := map[string]bool{}
	var errs []error
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, fmt.Errorf("%w: %v", errUnreadTree, err))
			return nil
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir():
		case d.Type().IsRegular():
			if rel != manifestName {
				files[rel] = true
			}
		default:
			errs = append(errs, fmt.Errorf("%w: %q is %s", errNotRegular, rel, d.Type()))
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("%w: %v", errUnreadTree, walkErr))
	}
	return files, errs
}

func fileDigest(path string) (digest, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return digest(hex.EncodeToString(h.Sum(nil))), nil
}

// verifyTree は README § Manifest の照合の段落を root の木に当てる。
// 成功時は検証した manifest を返し、失敗はすべてを errors.Join で返す。
func verifyTree(root string) (manifest, error) {
	if err := checkRoot(root); err != nil {
		return manifest{}, err
	}
	mpath := filepath.Join(root, manifestName)
	info, err := os.Lstat(mpath)
	if err != nil {
		return manifest{}, fmt.Errorf("%w: %v", errNoManifest, err)
	}
	if !info.Mode().IsRegular() {
		return manifest{}, fmt.Errorf("%w: %s is %s", errNoManifest, manifestName, info.Mode().Type())
	}
	data, err := os.ReadFile(mpath)
	if err != nil {
		return manifest{}, fmt.Errorf("%w: %v", errNoManifest, err)
	}
	m, err := parseManifest(data)
	if err != nil {
		return manifest{}, err
	}

	onDisk, errs := treeFiles(root)
	listed := make(map[string]bool, len(m.Files))
	for _, f := range m.Files {
		p := string(f.Path)
		listed[p] = true
		if !onDisk[p] {
			errs = append(errs, fmt.Errorf("%w: %q", errMissing, p))
			continue
		}
		got, err := fileDigest(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%w: %q: %v", errUnreadEntry, p, err))
			continue
		}
		if got != f.SHA256 {
			errs = append(errs, fmt.Errorf("%w: %q", errContent, p))
		}
	}
	for _, p := range slices.Sorted(maps.Keys(onDisk)) {
		if !listed[p] {
			errs = append(errs, fmt.Errorf("%w: %q", errUnlisted, p))
		}
	}
	if got := treeHash(m.Files); got != m.TreeSHA256 {
		errs = append(errs, fmt.Errorf("%w: computed %s", errTreeHash, got))
	}
	if len(errs) > 0 {
		return manifest{}, errors.Join(errs...)
	}
	return m, nil
}
