package currentactivity

import (
	"strings"
	"testing"
)

func TestParseDesktopLink(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	const link = "codex://threads/" + id
	for _, tc := range []struct {
		link string
		want string
	}{
		{link, id},
		{" \t" + link + "\n", id},
		{"https://chatgpt.com/share/" + id, ""},
		{"codex://new", ""},
		{"codex://threads/main", ""},
		{link + "?source=desktop", ""},
		{link + "#detail", ""},
		{link + "/", ""},
		{link + "/other", ""},
		{link + "\n" + link, ""},
		{"codex://threads/%31" + id[1:], ""},
		{strings.Repeat(" ", 256) + link, ""},
	} {
		got, ok := ParseDesktopLink(tc.link)
		if got.id != tc.want || ok != (tc.want != "") {
			t.Errorf("ParseDesktopLink(%q) = %#v, %t", tc.link, got, ok)
		}
	}
}
