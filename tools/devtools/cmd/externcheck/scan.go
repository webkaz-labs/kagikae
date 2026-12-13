package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// finding は配布してはならない内容の 1 件。一致した文字列そのものは持たない
// （報告が秘密を写さないため）。
type finding struct {
	Path string
	Line int
	Kind string
}

func (f finding) String() string { return fmt.Sprintf("%s:%d: %s", f.Path, f.Line, f.Kind) }

type scanRule struct {
	kind string
	re   *regexp.Regexp
	// allowed が true を返す一致は報告しない。nil なら一致はすべて報告する。
	allowed func(match []byte) bool
}

// placeholderDomains は例示用に予約された domain（RFC 2606・RFC 6761）。
// 一致した domain がこれか、その下位の domain なら例示とみなす。
var placeholderDomains = []string{"example.com", "example.net", "example.org"}

// placeholderTLDs は例示・試験用に予約された最上位の domain。
var placeholderTLDs = []string{"example", "invalid", "test", "localhost"}

func isPlaceholderEmail(match []byte) bool {
	at := bytes.LastIndexByte(match, '@')
	domain := strings.ToLower(string(match[at+1:]))
	for _, d := range placeholderDomains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	tld := domain[strings.LastIndexByte(domain, '.')+1:]
	for _, t := range placeholderTLDs {
		if tld == t {
			return true
		}
	}
	return false
}

// isSharedHome は macOS の共有 directory `/Users/Shared` を除く。
// scripts/check-staged-privacy.sh と同じ例外。
func isSharedHome(match []byte) bool {
	return strings.EqualFold(string(match), "/users/shared")
}

// scanRules は束ねた木の配布前の検査。秘密は公開された形の token と鍵の block、
// 非公開の path は利用者の home、個人情報は例示用でない domain の email を見る。
var scanRules = []scanRule{
	{kind: "private key block", re: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{kind: "AWS access key id", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{kind: "GitHub token", re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`)},
	{kind: "Slack token", re: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`)},
	{kind: "Anthropic or OpenAI API key", re: regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}`)},
	{kind: "Google API key", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{
		kind:    "private home path",
		re:      regexp.MustCompile(`(?i)/(?:users|home)/[a-z0-9_][a-z0-9_.-]*`),
		allowed: isSharedHome,
	},
	{
		kind:    "email address outside the placeholder domains",
		re:      regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}`),
		allowed: isPlaceholderEmail,
	},
}

// scanContent は data の各行に scanRules を当てる。
func scanContent(path string, data []byte) []finding {
	var out []finding
	for i, line := range bytes.Split(data, []byte("\n")) {
		for _, r := range scanRules {
			for _, m := range r.re.FindAll(line, -1) {
				if r.allowed != nil && r.allowed(m) {
					continue
				}
				out = append(out, finding{Path: path, Line: i + 1, Kind: r.kind})
				break
			}
		}
	}
	return out
}

// scanTree は root の下の通常の file をすべて（根の MANIFEST.json を含む）読む。
// 通常でない entry は verifyTree が誤りにするので、ここでは読まない。
func scanTree(root string) (files int, found []finding, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files++
		found = append(found, scanContent(fmt.Sprintf("%q", filepath.ToSlash(rel)), data)...)
		return nil
	})
	return files, found, err
}
