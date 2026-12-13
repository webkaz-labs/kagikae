package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// manifestName は束ねた木の根に置く manifest の名前。根のこの file だけを
// files の集合から除き、下の directory にある同名の file は通常の file として数える。
const manifestName = "MANIFEST.json"

// knownFormat はこの照合が知っている唯一の manifest の版。
const knownFormat = 1

// 照合の失敗の種類。試験は errors.Is でこれらを見分ける。誤りの文が path を書くのは、
// component rule に合い走査の規則に掛からない path だけで（entryLabel）、他は files の
// index か歩いた順の位置で指す。
var (
	errTree       = errors.New("bundled tree cannot be read")
	errDecode     = errors.New("MANIFEST.json is not a strict format-1 JSON object")
	errFormat     = errors.New("unknown manifest format")
	errPath       = errors.New("files path breaks the component rule")
	errOrder      = errors.New("files paths are not in strictly ascending byte order")
	errDigest     = errors.New("digest is not 64 lowercase hexadecimal digits")
	errNotRegular = errors.New("tree entry is neither a regular file nor a directory")
	errUnlisted   = errors.New("tree file is not listed in files")
	errMissing    = errors.New("listed file is missing from the tree")
	errContent    = errors.New("file SHA-256 differs from its files entry")
	errTreeHash   = errors.New("tree_sha256 differs from the hash of the files lines")
)

// relPath は component rule を満たす、木の根からの "/" 区切りの相対 path。
// parseRelPath だけが作る。
type relPath string

// digest は SHA-256 の小文字 16 進 64 桁。parseDigest と newDigest だけが作る。
type digest string

type fileEntry struct {
	Path   relPath
	SHA256 digest
}

// sortedFiles は path の bytes の厳密な昇順に並んだ files。newSortedFiles だけが作る。
type sortedFiles struct{ entries []fileEntry }

// manifest は照合に使う値だけを型で持つ。module などの他の key は型だけを確かめる
// （README § Manifest の照合の段落が値を挙げないため）。
type manifest struct {
	Files      sortedFiles
	TreeSHA256 digest
}

// isNameByte は成分の先頭に置ける ASCII（英数字・"_"・"-"）。
func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// parseRelPath は README § Manifest の path の規則を検査する。各成分は
// 英数字・"_"・"-" で始まり、英数字・"."・"_"・"-" だけを含む。この規則が
// 空の成分・"."・".."・"." で始まる名前・空白・引用符・バックスラッシュと非 ASCII を退ける。
// 誤りは path の文字列を写さず、何番目の成分のどこかを書く。
func parseRelPath(s string) (relPath, error) {
	for n, comp := range strings.Split(s, "/") {
		if comp == "" {
			return "", fmt.Errorf("%w: component %d is empty", errPath, n+1)
		}
		if !isNameByte(comp[0]) {
			return "", fmt.Errorf("%w: component %d starts with a byte outside the rule", errPath, n+1)
		}
		for i := 1; i < len(comp); i++ {
			if c := comp[i]; !isNameByte(c) && c != '.' {
				return "", fmt.Errorf("%w: component %d has a byte outside the rule at offset %d", errPath, n+1, i)
			}
		}
	}
	return relPath(s), nil
}

func parseDigest(s string) (digest, error) {
	if len(s) != sha256.Size*2 {
		return "", fmt.Errorf("%w: length %d", errDigest, len(s))
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", fmt.Errorf("%w: byte %d", errDigest, i)
		}
	}
	return digest(s), nil
}

// newDigest は data の SHA-256 を digest にする。file の hash と木全体の hash の両方が使う。
func newDigest(data []byte) digest {
	sum := sha256.Sum256(data)
	return digest(hex.EncodeToString(sum[:]))
}

func newSortedFiles(entries []fileEntry) (sortedFiles, error) {
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Path >= entries[i].Path {
			return sortedFiles{}, fmt.Errorf("%w: files[%d] does not sort after files[%d]", errOrder, i, i-1)
		}
	}
	return sortedFiles{entries: entries}, nil
}

// treeHash は files の順に "<sha256>  <path>\n" を連ねた bytes の SHA-256
// （shasum -a 256 の出力と同じ行の形）。
func treeHash(files sortedFiles) digest {
	var b bytes.Buffer
	for _, f := range files.entries {
		b.WriteString(string(f.SHA256) + "  " + string(f.Path) + "\n")
	}
	return newDigest(b.Bytes())
}

// format 1 の key。大文字小文字だけが違う key も未知の key として拒む。
var (
	topKeys = map[string]bool{
		"format": true, "module": true, "import_prefix": true, "source_commit": true,
		"packages": true, "files": true, "tree_sha256": true, "generator": true,
	}
	fileKeys = map[string]bool{"path": true, "sha256": true}
)

// readObject は 1 つの JSON object の key を dec.Token で読み、値を生のまま返す。
// encoding/json の Unmarshal は key を大文字小文字を無視して照らし重複も許すので、
// key の照合には使わない。重複した key を拒み、known が nil でなければ未知の key も拒む。
func readObject(dec *json.Decoder, where string, known map[string]bool) (map[string]json.RawMessage, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", errDecode, where, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("%w: %s is not an object", errDecode, where)
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", errDecode, where, err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("%w: %s has a key that is not a string", errDecode, where)
		}
		if _, dup := fields[key]; dup {
			return nil, fmt.Errorf("%w: %s has key %q twice", errDecode, where, key)
		}
		if known != nil && !known[key] {
			return nil, fmt.Errorf("%w: %s has unknown key %q", errDecode, where, key)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", errDecode, where, err)
		}
		fields[key] = v
	}
	if _, err := dec.Token(); err != nil { // 閉じる '}'
		return nil, fmt.Errorf("%w: %s: %v", errDecode, where, err)
	}
	return fields, nil
}

// isNull は raw が JSON の null かを返す。Unmarshal は null を黙って零値にするので、
// 型の違いとして先に拒む。
func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// decodeValue は raw を v の型で読む。null は拒む。
func decodeValue(raw json.RawMessage, where string, v any) error {
	if isNull(raw) {
		return fmt.Errorf("%w: %s is null", errDecode, where)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%w: %s: %v", errDecode, where, err)
	}
	return nil
}

// parseManifest は manifest の bytes を検証済みの manifest にする唯一の入口。
// format を他の key より先に読むので、後の版は未知の key ではなく未知の版として失敗する。
func parseManifest(data []byte) (manifest, error) {
	if !utf8.Valid(data) {
		return manifest{}, fmt.Errorf("%w: not UTF-8", errDecode)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	top, err := readObject(dec, "manifest", nil)
	if err != nil {
		return manifest{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return manifest{}, fmt.Errorf("%w: data after the object", errDecode)
	}

	rawFormat, ok := top["format"]
	if !ok {
		return manifest{}, fmt.Errorf("%w: format is absent", errFormat)
	}
	var format int
	if err := decodeValue(rawFormat, "format", &format); err != nil {
		return manifest{}, err
	}
	if format != knownFormat {
		return manifest{}, fmt.Errorf("%w: %d", errFormat, format)
	}
	for key := range top {
		if !topKeys[key] {
			return manifest{}, fmt.Errorf("%w: unknown key %q", errDecode, key)
		}
	}

	// 値を照合しない key も型は確かめる。型の違いは生成器が壊れている印。
	for _, key := range []string{"module", "import_prefix", "source_commit", "generator"} {
		if raw, ok := top[key]; ok {
			var s string
			if err := decodeValue(raw, key, &s); err != nil {
				return manifest{}, err
			}
		}
	}
	if raw, ok := top["packages"]; ok {
		var pkgs []string
		if err := decodeValue(raw, "packages", &pkgs); err != nil {
			return manifest{}, err
		}
	}

	tree, err := requiredDigest(top, "tree_sha256")
	if err != nil {
		return manifest{}, err
	}
	rawFiles, ok := top["files"]
	if !ok {
		return manifest{}, fmt.Errorf("%w: files is absent", errDecode)
	}
	entries, err := parseFiles(rawFiles)
	if err != nil {
		return manifest{}, err
	}
	files, err := newSortedFiles(entries)
	if err != nil {
		return manifest{}, err
	}
	return manifest{Files: files, TreeSHA256: tree}, nil
}

// requiredString は label が指す値を、在って文字列であるものとして読む。label は誤りの文に
// 書く名前（"tree_sha256" や "files[3].path"）で、最後の "." の後が fields の key。
func requiredString(fields map[string]json.RawMessage, label string) (string, error) {
	raw, ok := fields[label[strings.LastIndexByte(label, '.')+1:]]
	if !ok {
		return "", fmt.Errorf("%w: %s is absent", errDecode, label)
	}
	var s string
	if err := decodeValue(raw, label, &s); err != nil {
		return "", err
	}
	return s, nil
}

func requiredDigest(fields map[string]json.RawMessage, label string) (digest, error) {
	s, err := requiredString(fields, label)
	if err != nil {
		return "", err
	}
	d, err := parseDigest(s)
	if err != nil {
		return "", fmt.Errorf("%w (%s)", err, label)
	}
	return d, nil
}

func parseFiles(raw json.RawMessage) ([]fileEntry, error) {
	if isNull(raw) {
		return nil, fmt.Errorf("%w: files is null", errDecode)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: files: %v", errDecode, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, fmt.Errorf("%w: files is not an array", errDecode)
	}
	var entries []fileEntry
	for i := 0; dec.More(); i++ {
		where := fmt.Sprintf("files[%d]", i)
		fields, err := readObject(dec, where, fileKeys)
		if err != nil {
			return nil, err
		}
		pathText, err := requiredString(fields, where+".path")
		if err != nil {
			return nil, err
		}
		p, err := parseRelPath(pathText)
		if err != nil {
			return nil, fmt.Errorf("%w (%s.path)", err, where)
		}
		d, err := requiredDigest(fields, where+".sha256")
		if err != nil {
			return nil, err
		}
		entries = append(entries, fileEntry{Path: p, SHA256: d})
	}
	return entries, nil
}
