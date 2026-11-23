package overview

import (
	jsonv1 "encoding/json"
	json "encoding/json/v2"
	"io"
	"os"
	"path/filepath"
)

// CollectionPreferences stores only the resident collection choice, independently
// of CLI state. The SDK's store example uses app-specific JSON, not a bool store.
type CollectionPreferences struct{ Path string }

func DefaultCollectionPreferences() (CollectionPreferences, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return CollectionPreferences{}, errRead
	}
	return CollectionPreferences{Path: filepath.Join(dir, "kagikae-quota-desktop", "collection.json")}, nil
}

func (p CollectionPreferences) Load() (bool, error) {
	if !absolutePath(p.Path) {
		return false, errRead
	}
	if info, err := os.Lstat(filepath.Dir(p.Path)); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false, errRead
		}
	} else if !os.IsNotExist(err) {
		return false, errRead
	}
	info, err := os.Lstat(p.Path)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return false, errRead
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return false, errRead
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil || len(data) > 128 {
		return false, errRead
	}
	var v struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(data, &v, json.RejectUnknownMembers(true),
		json.MatchCaseInsensitiveNames(true), jsonv1.MatchCaseSensitiveDelimiter(true)) != nil || v.Enabled == nil {
		return false, errRead
	}
	return *v.Enabled, nil
}

func (p CollectionPreferences) Save(enabled bool) error {
	if !absolutePath(p.Path) {
		return errRead
	}
	dir := filepath.Dir(p.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errRead
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errRead
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return errRead
	}
	if info, err := os.Lstat(p.Path); err == nil {
		if !info.Mode().IsRegular() {
			return errRead
		}
	} else if !os.IsNotExist(err) {
		return errRead
	}
	f, err := os.CreateTemp(dir, ".collection-*")
	if err != nil {
		return errRead
	}
	defer os.Remove(f.Name())
	data := []byte("{\"enabled\":false}\n")
	if enabled {
		data = []byte("{\"enabled\":true}\n")
	}
	writeErr := f.Chmod(0o600)
	if writeErr == nil {
		_, writeErr = f.Write(data)
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil || os.Rename(f.Name(), p.Path) != nil {
		return errRead
	}
	return nil
}
