package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/webkaz-labs/kagikae/tools/devtools/privacy"
)

// finding は配布してはならない内容の 1 件。一致した文字列そのものは持たない
// （報告が秘密を写さないため）。
type finding struct {
	// Where は file を指す名前。component rule に合い走査に掛からない path か、
	// 歩いた順の位置（entryLabel）なので、そのまま書いてよい。
	Where string
	Line  int // 0 は file の path そのものの一致
	Kind  string
}

func (f finding) String() string {
	if f.Line == 0 {
		return fmt.Sprintf("%s: %s in its path", f.Where, f.Kind)
	}
	return fmt.Sprintf("%s:%d: %s", f.Where, f.Line, f.Kind)
}

type scanRule struct {
	kind  string
	match func(line []byte) bool
}

// isPlaceholderDomain は例示・試験用に予約された domain（RFC 2606・RFC 6761）か、
// その下位の domain かを返す。
func isPlaceholderDomain(domain string) bool {
	domain = strings.ToLower(domain)
	for _, d := range []string{"example.com", "example.net", "example.org"} {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	switch domain[strings.LastIndexByte(domain, '.')+1:] {
	case "example", "invalid", "test", "localhost":
		return true
	}
	return false
}

var email = regexp.MustCompile(`[A-Za-z0-9._%+-]+@((?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,})`)

func hasPrivateEmail(line []byte) bool {
	for _, m := range email.FindAllSubmatch(line, -1) {
		if !isPlaceholderDomain(string(m[1])) {
			return true
		}
	}
	return false
}

// scanRules は束ねた木の配布前の検査。secret の形は前に英数字や "_" が付いても拾う
// （環境変数名に続く値など）。macOS の home path は staged privacy check と同じ規則
// （privacy.MacHome）で、束は試験を含まないので /home も見る。
var scanRules = []scanRule{
	{kind: "private key block", match: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`).Match},
	{kind: "AWS access key id", match: regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`).Match},
	{kind: "GitHub token", match: regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}`).Match},
	{kind: "Slack token", match: regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}|xapp-[A-Za-z0-9-]{10,}`).Match},
	// 名前の付いた sk- の前置き（Anthropic の ant-、OpenAI の proj-・svcacct-・admin-）は区切りを
	// 含む 20 文字以上、前置きの無い sk- は区切りの無い 32 文字以上を見る（"disk-" などの語に
	// 続く kebab の文を拾わない）。OpenAI の鍵は前置きによらず "T3BlbkFJ"（base64 の
	// "OpenAI"）を含むので、それで残りの前置きを拾う。
	{
		kind:  "Anthropic or OpenAI API key",
		match: regexp.MustCompile(`sk-(?:ant-|proj-|svcacct-|admin-)[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9]{32,}|sk-[A-Za-z0-9_-]*T3BlbkFJ`).Match,
	},
	{kind: "Google API key", match: regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`).Match},
	{kind: "private home path", match: func(l []byte) bool { return privacy.MacHome(l) || privacy.LinuxHome(l) }},
	{kind: "email address outside the placeholder domains", match: hasPrivateEmail},
}

// matchingKinds は line に掛かる規則の種類を返す。
func matchingKinds(line []byte) []string {
	var kinds []string
	for _, r := range scanRules {
		if r.match(line) {
			kinds = append(kinds, r.kind)
		}
	}
	return kinds
}

// scanContent は data の各行に scanRules を当てる。where は file を指す名前。
func scanContent(where string, data []byte) []finding {
	var out []finding
	for i, line := range bytes.Split(data, []byte("\n")) {
		for _, kind := range matchingKinds(line) {
			out = append(out, finding{Where: where, Line: i + 1, Kind: kind})
		}
	}
	return out
}
