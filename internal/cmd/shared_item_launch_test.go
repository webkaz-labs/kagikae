package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The launches carry out sharedItemReadTarget's answer; the resume preview
// reports the same answer, so these pin the launch side of the agreement.

func TestClaudeSharedLaunchDoesNotLinkAPrivateSource(t *testing.T) {
	app := testApp(t, nil)
	home := app.Paths.ClaudeSharedRunDir("side")
	private := filepath.Join(app.Paths.DataDir, "elsewhere", "projects")
	mkdirs(t, private)
	mustSymlink(t, private, filepath.Join(app.Env.Home, ".claude", "projects"))
	if _, err := app.prepareClaudeSharedSettings(t.Context(), home, "", prepareClaudeLinks); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "projects")); !os.IsNotExist(err) {
		t.Fatalf("the launch linked a private history source: %v", err)
	}
}

func TestCodexSharedLaunchRemovesADeniedHistoryLink(t *testing.T) {
	app := testApp(t, nil)
	app.Config.Tools[constants.ToolCodex] = config.Tool{SharedDenylistExtra: []string{"sessions"}}
	home := app.codexSharedRunHome("side")
	mkdirs(t, home, filepath.Join(app.Env.Home, ".codex", "sessions"))
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, filepath.Join(shared, "sessions"), filepath.Join(home, "sessions"))
	homeRoot, err := openCodexRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer homeRoot.Close()
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		t.Fatal(err)
	}
	defer sharedRoot.Close()
	if err := app.linkCodexSharedItems(t.Context(), homeRoot, home, sharedRoot, shared); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("the launch kept the link to a denied history: %v", err)
	}
}
