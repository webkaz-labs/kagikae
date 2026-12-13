package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// baseFiles は生成器が書く木の形の最小例。下の directory の MANIFEST.json は
// 通常の file として files に入る。
var baseFiles = map[string]string{
	"LICENSE":                          "MIT License\n",
	"proc/internal/capture/capture.go": "package capture\n",
	"proc/proc.go":                     "package proc\n",
	"proc/sub/MANIFEST.json":           "{}\n",
}

func sum(content string) string {
	s := sha256.Sum256([]byte(content))
	return hex.EncodeToString(s[:])
}

// entries は path の bytes 順の files の値を作る。
func entries(files map[string]string) []map[string]string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]map[string]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, map[string]string{"path": p, "sha256": sum(files[p])})
	}
	return out
}

// rehash は files の値から tree_sha256 を作り直す。実装の写しなので、行の形そのものは
// TestTreeHashKnownAnswer が shasum の出力で別に固定する。
func rehash(m map[string]any) {
	var b strings.Builder
	for _, e := range m["files"].([]map[string]string) {
		b.WriteString(e["sha256"] + "  " + e["path"] + "\n")
	}
	m["tree_sha256"] = sum(b.String())
}

func baseManifest() map[string]any {
	m := map[string]any{
		"format":        1,
		"module":        "github.com/webkaz-labs/extern",
		"import_prefix": "github.com/webkaz-labs/kagikae/internal/extern",
		"source_commit": strings.Repeat("0", 40),
		"packages":      []string{"proc", "proc/internal/capture"},
		"files":         entries(baseFiles),
		"generator":     "extern-bundle 1",
	}
	rehash(m)
	return m
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeManifest(t *testing.T, root string, m map[string]any) {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, manifestName, string(data))
}

// bundle は baseFiles の木を作り、edit を当てた manifest を書き、after を当てる。
func bundle(t *testing.T, edit func(map[string]any), after func(t *testing.T, root string)) string {
	t.Helper()
	root := t.TempDir()
	for p, c := range baseFiles {
		writeFile(t, root, p, c)
	}
	m := baseManifest()
	if edit != nil {
		edit(m)
	}
	writeManifest(t, root, m)
	if after != nil {
		after(t, root)
	}
	return root
}

func filesOf(m map[string]any) []map[string]string { return m["files"].([]map[string]string) }

func TestParseRelPath(t *testing.T) {
	accept := []string{"LICENSE", "proc/proc.go", "-x", "_x", "a-b/c_d/e.f.go", "9", "x.", "a..b"}
	refuse := []string{
		"", ".", "..", ".hidden", "a/.git/config", "a//b", "/abs", "a/", "a/./b", "a/../b",
		"a b", "a\nb", "a\tb", `a"b`, "a'b", `a\b`, "é.go", "a/~b", ".a/b",
	}
	for _, s := range accept {
		if _, err := parseRelPath(s); err != nil {
			t.Errorf("parseRelPath(%q) = %v, want accepted", s, err)
		}
	}
	for _, s := range refuse {
		if _, err := parseRelPath(s); !errors.Is(err, errPath) {
			t.Errorf("parseRelPath(%q) = %v, want %v", s, err, errPath)
		}
	}
}

func TestParseManifestRefusesMalformedJSON(t *testing.T) {
	digestA := sum("a")
	file := `{"path":"LICENSE","sha256":"` + digestA + `"}`
	cases := []struct {
		name string
		data string
		want error
	}{
		{"not an object", `[]`, errDecode},
		{"unknown top-level key", `{"format":1,"files":[` + file + `],"tree_sha256":"` + digestA + `","extra":1}`, errDecode},
		{"unknown files key", `{"format":1,"files":[{"path":"LICENSE","sha256":"` + digestA + `","mode":420}],"tree_sha256":"` + digestA + `"}`, errDecode},
		{"data after the object", `{"format":1,"files":[` + file + `],"tree_sha256":"` + digestA + `"} {}`, errDecode},
		{"not UTF-8", "{\"format\":1,\"generator\":\"\xff\",\"files\":[" + file + `],"tree_sha256":"` + digestA + `"}`, errDecode},
		{"files absent", `{"format":1,"tree_sha256":"` + digestA + `"}`, errDecode},
		{"files null", `{"format":1,"files":null,"tree_sha256":"` + digestA + `"}`, errDecode},
		{"tree_sha256 absent", `{"format":1,"files":[` + file + `]}`, errDecode},
		{"format absent", `{"files":[` + file + `],"tree_sha256":"` + digestA + `"}`, errFormat},
		{"format as a string", `{"format":"1","files":[` + file + `],"tree_sha256":"` + digestA + `"}`, errDecode},
		{"format not an integer", `{"format":1.5,"files":[` + file + `],"tree_sha256":"` + digestA + `"}`, errDecode},
		{"format 0", `{"format":0,"files":[` + file + `],"tree_sha256":"` + digestA + `"}`, errFormat},
		{"format 2", `{"format":2,"files":[` + file + `],"tree_sha256":"` + digestA + `"}`, errFormat},
		{"path absent", `{"format":1,"files":[{"sha256":"` + digestA + `"}],"tree_sha256":"` + digestA + `"}`, errPath},
		{"sha256 absent", `{"format":1,"files":[{"path":"LICENSE"}],"tree_sha256":"` + digestA + `"}`, errDigest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseManifest([]byte(tc.data)); !errors.Is(err, tc.want) {
				t.Fatalf("parseManifest = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyTree(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(map[string]any)
		after func(t *testing.T, root string)
		want  error // nil は受け入れ
	}{
		{name: "accepts the generated shape"},
		{
			name: "ignores empty directories and file modes",
			after: func(t *testing.T, root string) {
				if err := os.MkdirAll(filepath.Join(root, "proc", "empty", "deeper"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(root, "proc", "proc.go"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{name: "unknown format", edit: func(m map[string]any) { m["format"] = 2 }, want: errFormat},
		{
			name: "path breaks the component rule",
			edit: func(m map[string]any) {
				filesOf(m)[0]["path"] = ".LICENSE"
				rehash(m)
			},
			want: errPath,
		},
		{
			name: "paths out of order",
			edit: func(m map[string]any) {
				f := filesOf(m)
				f[1], f[2] = f[2], f[1]
				rehash(m)
			},
			want: errOrder,
		},
		{
			name: "duplicate path",
			edit: func(m map[string]any) {
				f := filesOf(m)
				m["files"] = append(f[:2:2], f[1:]...)
				rehash(m)
			},
			want: errOrder,
		},
		{
			name: "uppercase sha256",
			edit: func(m map[string]any) {
				f := filesOf(m)
				f[0]["sha256"] = strings.ToUpper(f[0]["sha256"])
			},
			want: errDigest,
		},
		{name: "short tree_sha256", edit: func(m map[string]any) { m["tree_sha256"] = "abc" }, want: errDigest},
		{
			name: "symlink to a file",
			after: func(t *testing.T, root string) {
				if err := os.Symlink("proc.go", filepath.Join(root, "proc", "link.go")); err != nil {
					t.Fatal(err)
				}
			},
			want: errNotRegular,
		},
		{
			name: "symlink to a directory",
			after: func(t *testing.T, root string) {
				if err := os.Symlink("internal", filepath.Join(root, "proc", "alias")); err != nil {
					t.Fatal(err)
				}
			},
			want: errNotRegular,
		},
		{
			name: "manifest is a symlink",
			after: func(t *testing.T, root string) {
				m := filepath.Join(root, manifestName)
				if err := os.Rename(m, filepath.Join(root, "proc", "real.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join("proc", "real.json"), m); err != nil {
					t.Fatal(err)
				}
			},
			want: errNoManifest,
		},
		{
			name: "manifest absent",
			after: func(t *testing.T, root string) {
				if err := os.Remove(filepath.Join(root, manifestName)); err != nil {
					t.Fatal(err)
				}
			},
			want: errNoManifest,
		},
		{
			name:  "unlisted file",
			after: func(t *testing.T, root string) { writeFile(t, root, "proc/extra.go", "package proc\n") },
			want:  errUnlisted,
		},
		{
			name:  "unlisted dot file",
			after: func(t *testing.T, root string) { writeFile(t, root, ".DS_Store", "x") },
			want:  errUnlisted,
		},
		{
			name: "nested MANIFEST.json left out of files",
			edit: func(m map[string]any) {
				f := filesOf(m)
				m["files"] = f[:len(f)-1]
				rehash(m)
			},
			want: errUnlisted,
		},
		{
			name: "listed file missing",
			after: func(t *testing.T, root string) {
				if err := os.Remove(filepath.Join(root, "proc", "proc.go")); err != nil {
					t.Fatal(err)
				}
			},
			want: errMissing,
		},
		{
			name: "root MANIFEST.json listed in files",
			edit: func(m map[string]any) {
				f := filesOf(m)
				self := map[string]string{"path": manifestName, "sha256": sum("{}")}
				m["files"] = append([]map[string]string{f[0], self}, f[1:]...)
				rehash(m)
			},
			want: errMissing,
		},
		{
			name:  "content changed",
			after: func(t *testing.T, root string) { writeFile(t, root, "proc/proc.go", "package proc // edited\n") },
			want:  errContent,
		},
		{name: "tree_sha256 differs", edit: func(m map[string]any) { m["tree_sha256"] = sum("other") }, want: errTreeHash},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := bundle(t, tc.edit, tc.after)
			m, err := verifyTree(root)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("verifyTree = %v, want success", err)
				}
				if len(m.Files) != len(baseFiles) {
					t.Fatalf("verified %d files, want %d", len(m.Files), len(baseFiles))
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("verifyTree = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyTreeRefusesARootThatIsNotADirectory(t *testing.T) {
	root := bundle(t, nil, nil)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "file")
	writeFile(t, filepath.Dir(file), "file", "x")
	for _, p := range []string{link, file} {
		if _, err := verifyTree(p); !errors.Is(err, errNoTree) {
			t.Errorf("verifyTree(%s) = %v, want %v", filepath.Base(p), err, errNoTree)
		}
	}
}

// TestTreeHashKnownAnswer は行の形を shasum -a 256 の出力で固定する。期待値は
// printf '<sha>  LICENSE\n<sha>  proc/run.go\n' | shasum -a 256 で求めた。
func TestTreeHashKnownAnswer(t *testing.T) {
	files := []fileEntry{
		{Path: "LICENSE", SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{Path: "proc/run.go", SHA256: "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"},
	}
	const want = "6c788821becc69522b640ce3eb69ebec8e87c115c0af832fedfe472faba3186c"
	if got := treeHash(files); got != want {
		t.Fatalf("treeHash = %s, want %s", got, want)
	}
	if got := treeHash(nil); got != digest(sum("")) {
		t.Fatalf("treeHash(nil) = %s, want the hash of no bytes", got)
	}
}
