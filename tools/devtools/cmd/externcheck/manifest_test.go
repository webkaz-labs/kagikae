package main

import (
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

func sum(content string) string { return string(newDigest([]byte(content))) }

func mustRelPath(t *testing.T, s string) relPath {
	t.Helper()
	p, err := parseRelPath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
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
	cases := map[string]bool{
		"LICENSE": true, "proc/proc.go": true, "-x": true, "_x": true, "a-b/c_d/e.f.go": true,
		"9": true, "x.": true, "a..b": true,
		"": false, ".": false, "..": false, ".hidden": false, "a/.git/config": false, "a//b": false,
		"/abs": false, "a/": false, "a/./b": false, "a/../b": false, "a b": false, "a\nb": false,
		"a\tb": false, `a"b`: false, "a'b": false, `a\b`: false, "é.go": false, "a/~b": false,
	}
	for s, ok := range cases {
		_, err := parseRelPath(s)
		if ok != (err == nil) || (!ok && !errors.Is(err, errPath)) {
			t.Errorf("parseRelPath(%q) = %v, want accepted %v", s, err, ok)
		}
	}
	const named = "personal-name/.hidden"
	if _, err := parseRelPath(named); err == nil || strings.Contains(err.Error(), "personal-name") {
		t.Errorf("parseRelPath(%q) = %v, want an error that does not repeat the path", named, err)
	}
}

func TestParseDigest(t *testing.T) {
	good := sum("a")
	cases := map[string]bool{
		good: true, strings.Repeat("0", 64): true,
		strings.ToUpper(good): false, good[:63]: false, good + "0": false, "": false,
		good[:63] + "g": false, good[:63] + " ": false,
	}
	for s, ok := range cases {
		if _, err := parseDigest(s); ok != (err == nil) || (!ok && !errors.Is(err, errDigest)) {
			t.Errorf("parseDigest(%q) = %v, want accepted %v", s, err, ok)
		}
	}
}

func TestParseManifest(t *testing.T) {
	d := sum("a")
	e := sum("b")
	file := func(path string) string { return `{"path":"` + path + `","sha256":"` + d + `"}` }
	// doc は format 1 の最小の manifest に top を足す。top は先頭に置く。
	doc := func(top, files string) string {
		return `{` + top + `"files":[` + files + `],"tree_sha256":"` + d + `"}`
	}
	cases := []struct {
		name string
		data string
		want error // nil は受け入れ
	}{
		{"minimal", doc(`"format":1,`, file("LICENSE")), nil},
		{"every format-1 key", doc(`"format":1,"module":"m","import_prefix":"p","source_commit":"c","packages":["proc"],"generator":"g",`, file("LICENSE")), nil},
		{"empty files", doc(`"format":1,`, ""), nil},
		{"not an object", `[]`, errDecode},
		{"data after the object", doc(`"format":1,`, file("LICENSE")) + ` {}`, errDecode},
		{"not UTF-8", doc("\"format\":1,\"generator\":\"\xff\",", file("LICENSE")), errDecode},
		{"unknown top-level key", doc(`"format":1,"extra":1,`, file("LICENSE")), errDecode},
		{"top-level key in another case", doc(`"FORMAT":1,"format":1,`, file("LICENSE")), errDecode},
		{"files key in another case", `{"format":1,"Files":[],"files":[],"tree_sha256":"` + d + `"}`, errDecode},
		{"duplicate top-level key", doc(`"format":1,"format":1,`, file("LICENSE")), errDecode},
		{"duplicate files key", doc(`"format":1,"files":[],`, file("LICENSE")), errDecode},
		{"unknown files element key", doc(`"format":1,`, `{"path":"LICENSE","sha256":"`+d+`","mode":420}`), errDecode},
		{"files element key in another case", doc(`"format":1,`, `{"PATH":"x","path":"LICENSE","sha256":"`+d+`"}`), errDecode},
		{"duplicate files element key", doc(`"format":1,`, `{"path":"LICENSE","path":"NOTICE","sha256":"`+d+`"}`), errDecode},
		{"files absent", `{"format":1,"tree_sha256":"` + d + `"}`, errDecode},
		{"files null", `{"format":1,"files":null,"tree_sha256":"` + d + `"}`, errDecode},
		{"files not an array", `{"format":1,"files":{},"tree_sha256":"` + d + `"}`, errDecode},
		{"tree_sha256 absent", `{"format":1,"files":[]}`, errDecode},
		{"path absent", doc(`"format":1,`, `{"sha256":"`+d+`"}`), errDecode},
		{"sha256 absent", doc(`"format":1,`, `{"path":"LICENSE"}`), errDecode},
		{"module is a number", doc(`"format":1,"module":1,`, file("LICENSE")), errDecode},
		{"generator is null", doc(`"format":1,"generator":null,`, file("LICENSE")), errDecode},
		{"packages is a string", doc(`"format":1,"packages":"proc",`, file("LICENSE")), errDecode},
		{"format absent", doc("", file("LICENSE")), errFormat},
		{"format 0", doc(`"format":0,`, file("LICENSE")), errFormat},
		{"format 2", doc(`"format":2,`, file("LICENSE")), errFormat},
		{"a later format with a new key is an unknown format", doc(`"format":2,"signature":"s",`, file("LICENSE")), errFormat},
		{"format as a string", doc(`"format":"1",`, file("LICENSE")), errDecode},
		{"format not an integer", doc(`"format":1.5,`, file("LICENSE")), errDecode},
		{"path breaks the component rule", doc(`"format":1,`, file(".LICENSE")), errPath},
		{"paths out of order", doc(`"format":1,`, file("proc/proc.go")+","+file("LICENSE")), errOrder},
		{"duplicate path", doc(`"format":1,`, file("LICENSE")+","+file("LICENSE")), errOrder},
		{"uppercase sha256", doc(`"format":1,`, `{"path":"LICENSE","sha256":"`+strings.ToUpper(e)+`"}`), errDigest},
		{"short tree_sha256", `{"format":1,"files":[],"tree_sha256":"abc"}`, errDigest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseManifest([]byte(tc.data))
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("parseManifest = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestInspectVerifiesTheTree(t *testing.T) {
	// secretName は規則に外れる disk の名前に置く語。誤りの文に写らないことを確かめる。
	const secretName = "personal-name"
	cases := []struct {
		name  string
		edit  func(map[string]any)
		after func(t *testing.T, root string)
		want  error  // nil は受け入れ
		names string // 誤りの文が書く、規則に合う path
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
		{
			name: "symlink to a file",
			after: func(t *testing.T, root string) {
				if err := os.Symlink("proc.go", filepath.Join(root, "proc", "link.go")); err != nil {
					t.Fatal(err)
				}
			},
			want:  errNotRegular,
			names: "proc/link.go",
		},
		{
			name: "symlink to a directory",
			after: func(t *testing.T, root string) {
				if err := os.Symlink("internal", filepath.Join(root, "proc", "."+secretName)); err != nil {
					t.Fatal(err)
				}
			},
			want: errNotRegular,
		},
		{
			name: "manifest is a symlink",
			after: func(t *testing.T, root string) {
				m := filepath.Join(root, manifestName)
				if err := os.Rename(m, filepath.Join(root, "real.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("real.json", m); err != nil {
					t.Fatal(err)
				}
			},
			want: errNotRegular,
		},
		{
			name: "manifest absent",
			after: func(t *testing.T, root string) {
				if err := os.Remove(filepath.Join(root, manifestName)); err != nil {
					t.Fatal(err)
				}
			},
			want: errTree,
		},
		{
			name:  "unlisted file",
			after: func(t *testing.T, root string) { writeFile(t, root, "proc/extra.go", "package proc\n") },
			want:  errUnlisted,
			names: "proc/extra.go",
		},
		{
			name:  "unlisted name outside the component rule",
			after: func(t *testing.T, root string) { writeFile(t, root, "."+secretName, "x") },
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
			want:  errMissing,
			names: "files[2] proc/proc.go",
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
		{
			name:  "unlisted path that the scan matches is named by position",
			after: func(t *testing.T, root string) { writeFile(t, root, "proc/home/"+secretName+"/x.go", "package x\n") },
			want:  errUnlisted,
			names: "walk entry",
		},
		{
			name: "unreadable file",
			after: func(t *testing.T, root string) {
				if os.Geteuid() == 0 {
					t.Skip("root は mode 0 の file も読める")
				}
				if err := os.Chmod(filepath.Join(root, "proc", "proc.go"), 0); err != nil {
					t.Fatal(err)
				}
			},
			want:  errTree,
			names: "proc/proc.go",
		},
		{name: "tree_sha256 differs", edit: func(m map[string]any) { m["tree_sha256"] = sum("other") }, want: errTreeHash},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, err := inspect(bundle(t, tc.edit, tc.after))
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if in.verifyErr != nil || len(in.manifest.Files.entries) != len(baseFiles) {
					t.Fatalf("inspect = %v with %d files, want success with %d", in.verifyErr, len(in.manifest.Files.entries), len(baseFiles))
				}
				return
			}
			if !errors.Is(in.verifyErr, tc.want) {
				t.Fatalf("inspect = %v, want %v", in.verifyErr, tc.want)
			}
			msg := in.verifyErr.Error()
			if strings.Contains(msg, secretName) || tc.names != "" && !strings.Contains(msg, tc.names) {
				t.Fatalf("error %q: want it to name %q and never a name outside the rule", msg, tc.names)
			}
		})
	}
}

func TestInspectRefusesARootThatIsNotADirectory(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(bundle(t, nil, nil), link); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, dir, "file", "x")
	for _, p := range []string{link, filepath.Join(dir, "file")} {
		if _, err := inspect(p); !errors.Is(err, errTree) {
			t.Errorf("inspect(%s) = %v, want %v", filepath.Base(p), err, errTree)
		}
	}
}

// TestTreeHashKnownAnswer は行の形を shasum -a 256 の出力で固定する。期待値は
// printf '<sha>  LICENSE\n<sha>  proc/run.go\n' | shasum -a 256 で求めた。
func TestTreeHashKnownAnswer(t *testing.T) {
	files, err := newSortedFiles([]fileEntry{
		{Path: mustRelPath(t, "LICENSE"), SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{Path: mustRelPath(t, "proc/run.go"), SHA256: "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "6c788821becc69522b640ce3eb69ebec8e87c115c0af832fedfe472faba3186c"
	if got := treeHash(files); got != want {
		t.Fatalf("treeHash = %s, want %s", got, want)
	}
	if got := treeHash(sortedFiles{}); got != digest(sum("")) {
		t.Fatalf("treeHash of no files = %s, want the hash of no bytes", got)
	}
}
