package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFolderDialogStartsOnlyInAFolderThatAnswers(t *testing.T) {
	folder := t.TempDir()
	file := filepath.Join(folder, "notes.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	hung := func(path string) (os.FileInfo, error) {
		<-release
		return os.Stat(path)
	}
	for _, tc := range []struct {
		name, start, want string
		timeout           time.Duration
		stat              func(string) (os.FileInfo, error)
	}{
		{"a folder", folder, folder, time.Minute, os.Stat},
		{"no selection", "", "", time.Minute, os.Stat},
		{"a missing folder", filepath.Join(folder, "gone"), "", time.Minute, os.Stat},
		{"a file", file, "", time.Minute, os.Stat},
		{"a folder that does not answer", folder, "", time.Millisecond, hung},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := folderDialogStart(tc.start, tc.timeout, tc.stat); got != tc.want {
				t.Fatalf("start = %q, want %q", got, tc.want)
			}
		})
	}
}
