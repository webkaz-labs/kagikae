package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/overview"
)

// The offline settings render draws synthetic data only: it refuses a CLI
// binary and needs an output file, like the management render.
func TestOfflineSettingsRender(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, filepath.Join(root, key))
	}
	image := filepath.Join(root, "settings.png")
	if code := runDesktop("ja", []string{"--render", image, "--render-view", "settings", "--width", "820", "--height", "650"}, nil, nil); code != 0 {
		t.Fatalf("settings render exited %d", code)
	}
	file, err := os.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	config, err := png.DecodeConfig(file)
	if err != nil || config.Width != 820 || config.Height != 650 {
		t.Fatalf("settings render is not an 820x650 PNG: %+v %v", config, err)
	}
	// The render draws the Settings page: its tab is current and the page ends
	// with the version line of a demo that has no CLI.
	a := overview.New(true)
	defer a.Close()
	tt := renderTester(offlineRenderView(a, "settings"), 820, 650, false, "ja")
	tab, ok := tt.AccessByRole(ui.RoleTab, "設定")
	versionLine := false
	for _, text := range tt.Texts() {
		versionLine = versionLine || strings.HasPrefix(text, "kagikae ") && strings.HasSuffix(text, "kae 未接続")
	}
	if !ok || !tab.Selected || !versionLine {
		t.Fatalf("the settings render did not draw Settings: tab=%+v %v", tab, tt.Texts())
	}
	for _, args := range [][]string{
		{"--render-view", "settings"},
		{"--render", filepath.Join(root, "refused.png"), "--render-view", "settings", "--kae-binary", "/fixture/kae"},
		{"--render", filepath.Join(root, "refused.png"), "--render-view", "preferences"},
	} {
		if code := runDesktop("en", args, nil, nil); code != 2 {
			t.Fatalf("%v exited %d, want a usage error", args, code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "refused.png")); !os.IsNotExist(err) {
		t.Fatalf("a refused render wrote an image: %v", err)
	}
}
