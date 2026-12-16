package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindTranscript(t *testing.T) {
	const id, cwd = "session-1", "/code/side-project"
	own := ProjectDirName(cwd)
	for _, tc := range []struct {
		name, cwd string
		dirs      []string
		want      string // the project directory, "" for none
	}{
		{"the working directory's project", cwd, []string{own, "-elsewhere"}, own},
		{"a conversation that changed directory", cwd, []string{"-elsewhere"}, "-elsewhere"},
		{"no recorded directory", "", []string{"-elsewhere"}, "-elsewhere"},
		{"several other projects", cwd, []string{"-a", "-b"}, ""},
		{"no transcript", cwd, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for _, dir := range append([]string{"-empty"}, tc.dirs...) {
				path := filepath.Join(home, HistoryItem, dir)
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
				if dir == "-empty" {
					continue
				}
				if err := os.WriteFile(filepath.Join(path, id+".jsonl"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want := ""
			if tc.want != "" {
				want = filepath.Join(home, HistoryItem, tc.want, id+".jsonl")
			}
			if got, ok := FindTranscript(home, tc.cwd, id); got != want || ok != (want != "") {
				t.Errorf("FindTranscript = %q, %t; want %q", got, ok, want)
			}
		})
	}
}
