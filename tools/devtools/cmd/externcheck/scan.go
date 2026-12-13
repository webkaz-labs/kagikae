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
	Path string // 木の根からの "/" 区切りの相対 path（disk の名前のまま）
	Line int
	Kind string
}

// String は path を引用して書く。disk の名前は規則に外れる bytes を含みうる。
func (f finding) String() string { return fmt.Sprintf("%q:%d: %s", f.Path, f.Line, f.Kind) }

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

// secret の形は前に英数字や "_" が付いても拾う（環境変数名に続く値など）。
var secretShapes = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"private key block", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)},
	{"AWS access key id", regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`)},
	{"GitHub token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}`)},
	{"Slack token", regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}|xapp-[A-Za-z0-9-]{10,}`)},
	// 汎用の sk- は区切りの無い 32 文字以上だけを見る（"disk-" などの語に続く kebab の文を拾わない）。
	{"Anthropic or OpenAI API key", regexp.MustCompile(`sk-(?:ant-[A-Za-z0-9_-]{20,}|proj-[A-Za-z0-9_-]{20,}|[A-Za-z0-9]{32,})`)},
	{"Google API key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
}

// scanRules は束ねた木の配布前の検査。macOS の home path は staged privacy check と
// 同じ規則（privacy.MacHome）で、束は試験を含まないので /home も見る。
var scanRules = func() []scanRule {
	var rules []scanRule
	for _, s := range secretShapes {
		rules = append(rules, scanRule{kind: s.kind, match: s.re.Match})
	}
	return append(rules,
		scanRule{kind: "private home path", match: func(l []byte) bool { return privacy.MacHome(l) || privacy.LinuxHome(l) }},
		scanRule{kind: "email address outside the placeholder domains", match: hasPrivateEmail},
	)
}()

// scanContent は data の各行に scanRules を当てる。
func scanContent(path string, data []byte) []finding {
	var out []finding
	for i, line := range bytes.Split(data, []byte("\n")) {
		for _, r := range scanRules {
			if r.match(line) {
				out = append(out, finding{Path: path, Line: i + 1, Kind: r.kind})
			}
		}
	}
	return out
}
