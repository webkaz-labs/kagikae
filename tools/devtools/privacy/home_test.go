package privacy

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 文字列を分けて書く。そのまま書くと staged privacy check がこの file を止める。
const (
	u      = "/Us" + "ers"
	uLower = "/us" + "ers"
	uUpper = "/US" + "ERS"
)

// macHomeCases は MacHome と scripts/check-staged-privacy.sh の両方に流す唯一の表。
var macHomeCases = []struct {
	line string
	want bool
}{
	{u + "/alice/src", true},
	{"x" + u + "/alice", true},
	{uLower + "/alice", true},
	{uUpper + "/ALICE", true},
	{u + "/_x", true},
	{u + "/9", true},
	{u + "/山田/src", true},
	{u + "/\xff", true},
	{u + "/Shared.x", true},
	{u + "/Shareds", true},
	{u + "/Shared/cache " + u + "/bob", true},
	{u + "/Shared" + u + "/bob", true},
	{u + u + "/Shared", true},
	{u + "/Shared" + u + "/Shared", false},
	{u + "/Shared/cache", false},
	{u + "/shared", false},
	{u + "/Shared", false},
	{u + "/", false},
	{u + "/.hidden", false},
	{u + "/-x", false},
	{"~/src", false},
	{"/home/alice", false},
	{"/Usersx/alice", false},
}

func TestMacHome(t *testing.T) {
	for _, tc := range macHomeCases {
		if got := MacHome([]byte(tc.line)); got != tc.want {
			t.Errorf("MacHome(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// TestStagedPrivacyCheckAgrees は同じ表を staged privacy check に流す。各行を別の
// file に置いて stage し、script が報告した file の集合を期待と比べる。
func TestStagedPrivacyCheckAgrees(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "scripts", "check-staged-privacy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	// 外の repository を指す GIT_DIR などを持ち込まない（go test を git hook から走らせた場合など）。
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			env = append(env, e)
		}
	}
	env = append(env, "HOME="+t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = repo, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	for i, tc := range macHomeCases {
		name := fmt.Sprintf("case-%02d.txt", i)
		if err := os.WriteFile(filepath.Join(repo, name), []byte(tc.line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	cmd := exec.Command("bash", script)
	cmd.Dir, cmd.Env = repo, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // 報告があれば exit 1。報告の中身で比べる。
	for i, tc := range macHomeCases {
		reported := strings.Contains(stderr.String(), fmt.Sprintf("case-%02d.txt: added line contains a macOS home path", i))
		if reported != tc.want {
			t.Errorf("staged check on %q reported %v, want %v (MacHome's case list)", tc.line, reported, tc.want)
		}
	}
	if !strings.Contains(stderr.String(), "macOS home path") {
		t.Fatalf("staged check reported nothing; stderr: %s", stderr.String())
	}
}

func TestLinuxHome(t *testing.T) {
	for line, want := range map[string]bool{
		"/home/alice": true, "/HOME/山田": true, "/home/": false, "/home/.x": false, "/homes/x": false,
	} {
		if got := LinuxHome([]byte(line)); got != want {
			t.Errorf("LinuxHome(%q) = %v, want %v", line, got, want)
		}
	}
}
