package main

import (
	"bytes"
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
	fakeSlackApp    = "xa" + "pp-" + "1-A0123456789-abcdef"
	fakeAPIKey      = "sk" + "-ant-" + strings.Repeat("x", 24)
	fakeGoogleKey   = "AI" + "za" + strings.Repeat("Q", 35)
	fakeKeyBlock    = "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	fakePGPBlock    = "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----"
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
		{"GitHub token after a name", "GH_TOKEN_" + fakeGitHubToken, "GitHub token"},
		{"fine-grained GitHub token", "github_pat_" + strings.Repeat("b", 30), "GitHub token"},
		{"AWS access key id after letters", "key" + fakeAWSKey, "AWS access key id"},
		{"Slack token", fakeSlackToken, "Slack token"},
		{"Slack app token", fakeSlackApp, "Slack token"},
		{"Anthropic key after a name", "API_KEY_" + fakeAPIKey, "Anthropic or OpenAI API key"},
		{"OpenAI project key", "sk" + "-proj-" + strings.Repeat("y", 24), "Anthropic or OpenAI API key"},
		{"OpenAI service account key", "sk" + "-svcacct-" + strings.Repeat("y", 24), "Anthropic or OpenAI API key"},
		{"OpenAI admin key", "sk" + "-admin-" + strings.Repeat("y", 24), "Anthropic or OpenAI API key"},
		{"OpenAI key under any prefix", "sk" + "-None-" + "abc" + "T3Blbk" + "FJ" + "xyz", "Anthropic or OpenAI API key"},
		{"unprefixed sk key", "sk" + "-" + strings.Repeat("Z9", 20), "Anthropic or OpenAI API key"},
		{"Google API key", fakeGoogleKey, "Google API key"},
		{"private key block", fakeKeyBlock, "private key block"},
		{"PGP private key block", fakePGPBlock, "private key block"},
		{"macOS home", "// see " + macHome, "private home path"},
		{"macOS home with a non-ASCII name", "/Us" + "ers/山田", "private home path"},
		{"Linux home", "dir := \"" + linuxHome + "\"", "private home path"},
		{"private email", "// mail " + privateEmail, "email address outside the placeholder domains"},
		{"a placeholder does not hide a second address", "you@example.com, " + privateEmail, "email address outside the placeholder domains"},
		{"email in a placeholder subdomain is fine", "you@mail.example.com", ""},
		{"email under .invalid is fine", "you@host.invalid", ""},
		{"shared macOS directory is fine", "/Us" + "ers/Shared/cache", ""},
		{"module version is not an email", "golang.org/x/sys@v0.30.0", ""},
		{"kebab text after a word ending in sk is not a key", "disk-" + strings.Repeat("ab-", 12), ""},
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

func TestRun(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "extern")
	notDir := t.TempDir()
	writeFile(t, notDir, "extern", "x")
	notDir = filepath.Join(notDir, "extern")
	// manifest と一致させたまま漏れを入れる。照合は通り、走査だけが落ちる。MANIFEST.json も走査する。
	leakFiles := map[string]string{"LICENSE": "MIT\n", "proc/proc.go": "// " + fakeGitHubToken + "\n"}
	leaking := t.TempDir()
	for p, c := range leakFiles {
		writeFile(t, leaking, p, c)
	}
	m := baseManifest()
	m["files"] = entries(leakFiles)
	m["generator"] = privateEmail
	rehash(m)
	writeManifest(t, leaking, m)

	cases := []struct {
		name    string
		args    []string
		code    int
		skipped bool
		stdout  string
		stderr  string
	}{
		{name: "absent tree fails by default", args: []string{absent}, code: 1, stderr: "is absent"},
		{name: "-allow-absent skips on stderr", args: []string{"-allow-absent", absent}, code: 0, skipped: true},
		{name: "a path that is not a directory fails", args: []string{"-allow-absent", notDir}, code: 1, stderr: "not a directory"},
		{
			name: "verified tree names what it checked", args: []string{bundle(t, nil, nil)}, code: 0,
			stdout: "format 1, 4 files, tree_sha256 " + baseManifest()["tree_sha256"].(string),
		},
		{
			name: "scan findings fail without echoing the match", args: []string{leaking}, code: 1,
			stdout: "matches MANIFEST.json", stderr: "proc/proc.go:1: GitHub token",
		},
		{name: "usage", code: 2, stderr: "usage: externcheck"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)
			out, errOut := stdout.String(), stderr.String()
			if code != tc.code || !strings.Contains(out, tc.stdout) || !strings.Contains(errOut, tc.stderr) {
				t.Fatalf("run = %d, stdout %q, stderr %q; want %d, %q, %q", code, out, errOut, tc.code, tc.stdout, tc.stderr)
			}
			if got := strings.HasPrefix(errOut, "externcheck: SKIPPED: "); got != tc.skipped || strings.Contains(out, "SKIPPED") {
				t.Fatalf("stderr %q, stdout %q: SKIPPED on stderr = %v, want %v", errOut, out, got, tc.skipped)
			}
			if strings.Contains(out+errOut, fakeGitHubToken) || strings.Contains(out+errOut, privateEmail) {
				t.Fatal("output repeats a matched value")
			}
		})
	}
}

func TestInspectScansPaths(t *testing.T) {
	root := bundle(t, nil, func(t *testing.T, root string) {
		writeFile(t, root, "proc/home/someone/x.go", "// "+fakeGitHubToken+"\n")
	})
	in, err := inspect(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range in.findings {
		got = append(got, f.String())
	}
	want := []string{"walk entry 2: private home path in its path", "walk entry 2:1: GitHub token"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}
