package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 検出させる値は実行時に組み立てる。そのまま書くと、この file 自体が他の秘密の
// 検査や staged privacy check に掛かる。
var (
	fakeGitHubToken = "gh" + "p_" + strings.Repeat("A1", 18)
	fakeAWSKey      = "AK" + "IA" + "ABCDEFGHIJKLMNOP"
	fakeSlackToken  = "xo" + "xb-" + "1234567890-abcdef"
	fakeAPIKey      = "sk" + "-ant-" + strings.Repeat("x", 24)
	fakeGoogleKey   = "AI" + "za" + strings.Repeat("Q", 35)
	fakeKeyBlock    = "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	macHome         = "/Us" + "ers/someone/src"
	linuxHome       = "/ho" + "me/someone/src"
	privateEmail    = "you" + "@" + "mail.zz"
)

func TestScanContent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string // 空は報告なし
	}{
		{"GitHub token", "token := \"" + fakeGitHubToken + "\"", "GitHub token"},
		{"fine-grained GitHub token", "github_pat_" + strings.Repeat("b", 30), "GitHub token"},
		{"AWS access key id", fakeAWSKey, "AWS access key id"},
		{"Slack token", fakeSlackToken, "Slack token"},
		{"Anthropic key", fakeAPIKey, "Anthropic or OpenAI API key"},
		{"Google API key", fakeGoogleKey, "Google API key"},
		{"private key block", fakeKeyBlock, "private key block"},
		{"macOS home", "// see " + macHome, "private home path"},
		{"macOS home in any case", strings.ToUpper(macHome), "private home path"},
		{"Linux home", "dir := \"" + linuxHome + "\"", "private home path"},
		{"private email", "// mail " + privateEmail, "email address outside the placeholder domains"},
		{"email in a placeholder subdomain is fine", "you@mail.example.com", ""},
		{"email on example.org is fine", "you@example.org", ""},
		{"email under .invalid is fine", "you@host.invalid", ""},
		{"a placeholder does not hide a second address", "you@example.com, " + privateEmail, "email address outside the placeholder domains"},
		{"shared macOS directory is fine", "/Us" + "ers/Shared/cache", ""},
		{"bare home prefix is fine", `strings.HasPrefix(p, "/Us` + `ers/")`, ""},
		{"module version is not an email", "golang.org/x/sys@v0.30.0", ""},
		{"ordinary code", "func Run(req Request) (Result, error) {", ""},
		{"word ending in sk is not a key", "task-" + strings.Repeat("x", 24), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scanContent("f", []byte("package p\n"+tc.line+"\n"))
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("scanContent = %v, want nothing", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != tc.want || got[0].Line != 2 {
				t.Fatalf("scanContent = %v, want one %q finding on line 2", got, tc.want)
			}
		})
	}
}

func TestScanTreeReadsEveryRegularFileIncludingTheManifest(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, manifestName, `{"generator":"`+privateEmail+`"}`)
	writeFile(t, root, "proc/deep/x.go", "package deep\n")
	writeFile(t, root, "LICENSE", "Copyright (c) 2026 main\n")
	files, found, err := scanTree(root)
	if err != nil {
		t.Fatal(err)
	}
	if files != 3 || len(found) != 1 || found[0].Path != `"MANIFEST.json"` {
		t.Fatalf("scanTree = %d files, %v; want 3 files and one finding in MANIFEST.json", files, found)
	}
}

func TestRun(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "extern")
	notDir := filepath.Join(t.TempDir(), "extern")
	writeFile(t, filepath.Dir(notDir), "extern", "x")
	// manifest と一致させたまま漏れを入れる。照合は通り、走査だけが落ちることを見る。
	leakFiles := map[string]string{"LICENSE": "MIT\n", "proc/proc.go": "// " + fakeGitHubToken + "\n"}
	leaking := t.TempDir()
	for p, c := range leakFiles {
		writeFile(t, leaking, p, c)
	}
	m := baseManifest()
	m["files"] = entries(leakFiles)
	rehash(m)
	writeManifest(t, leaking, m)

	cases := []struct {
		name       string
		args       []string
		code       int
		stdout     string
		stderr     string
		notInWrite string
	}{
		{name: "absent tree is a stated skip", args: []string{absent}, code: 0, stdout: "externcheck: SKIPPED: " + absent + " is absent; no manifest, file or scan check ran"},
		{name: "absent tree with -require fails", args: []string{"-require", absent}, code: 1, stderr: "-require was given"},
		{name: "a path that is not a directory fails", args: []string{notDir}, code: 1, stderr: "bundled tree is not a directory"},
		{name: "verified tree names what it checked", args: []string{"-require", bundle(t, nil, nil)}, code: 0, stdout: "format 1, 4 files, tree_sha256 " + baseManifest()["tree_sha256"].(string)},
		{name: "a mismatch fails", args: []string{bundle(t, func(m map[string]any) { m["format"] = 2 }, nil)}, code: 1, stderr: "unknown manifest format"},
		{
			name:       "a scan finding fails without echoing the secret",
			args:       []string{leaking},
			code:       1,
			stderr:     `"proc/proc.go":1: GitHub token`,
			notInWrite: fakeGitHubToken,
		},
		{name: "usage", args: nil, code: 2, stderr: "usage: externcheck"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)
			if code != tc.code {
				t.Fatalf("run = %d, want %d\nstdout: %s\nstderr: %s", code, tc.code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.stdout) || !strings.Contains(stderr.String(), tc.stderr) {
				t.Fatalf("stdout %q, stderr %q; want %q and %q", stdout.String(), stderr.String(), tc.stdout, tc.stderr)
			}
			if tc.code == 0 && strings.Contains(stdout.String(), "SKIPPED") != (tc.args[len(tc.args)-1] == absent) {
				t.Fatalf("stdout %q: only an absent tree may report SKIPPED", stdout.String())
			}
			if tc.notInWrite != "" && strings.Contains(stdout.String()+stderr.String(), tc.notInWrite) {
				t.Fatalf("output repeats the matched secret")
			}
		})
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Fatalf("run created %s", absent)
	}
}
