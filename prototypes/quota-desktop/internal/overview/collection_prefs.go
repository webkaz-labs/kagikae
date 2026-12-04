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
	path, err := desktopPreferencePath("collection.json")
	return CollectionPreferences{Path: path}, err
}

func (p CollectionPreferences) Load() (bool, error) {
	data, err := readDesktopPreference(p.Path)
	if err != nil || data == nil {
		return err == nil, err
	}
	var preference struct {
		Enabled *bool `json:"enabled"`
	}
	if decodeDesktopPreference(data, &preference) != nil || preference.Enabled == nil {
		return false, errRead
	}
	return *preference.Enabled, nil
}

func (p CollectionPreferences) Save(enabled bool) error {
	return writeDesktopPreference(p.Path, struct {
		Enabled bool `json:"enabled"`
	}{Enabled: enabled})
}

func desktopPreferencePath(name string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errRead
	}
	return filepath.Join(dir, "kagikae-quota-desktop", name), nil
}

func readDesktopPreference(path string) ([]byte, error) {
	return readBoundedDesktopPreference(path, 128)
}

func readBoundedDesktopPreference(path string, limit int64) ([]byte, error) {
	if !absolutePath(path) {
		return nil, errRead
	}
	if info, err := os.Lstat(filepath.Dir(path)); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errRead
		}
	} else if !os.IsNotExist(err) {
		return nil, errRead
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errRead
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errRead
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errRead
	}
	return data, nil
}

func decodeDesktopPreference(data []byte, dst any) error {
	return json.Unmarshal(data, dst, json.RejectUnknownMembers(true),
		json.MatchCaseInsensitiveNames(true), jsonv1.MatchCaseSensitiveDelimiter(true))
}

func writeDesktopPreference(path string, preference any) error {
	if !absolutePath(path) {
		return errRead
	}
	data, err := json.Marshal(preference)
	if err != nil {
		return errRead
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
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
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errRead
		}
	} else if !os.IsNotExist(err) {
		return errRead
	}
	f, err := os.CreateTemp(dir, ".preference-*")
	if err != nil {
		return errRead
	}
	defer os.Remove(f.Name())
	writeErr := f.Chmod(0o600)
	if writeErr == nil {
		_, writeErr = f.Write(data)
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil || os.Rename(f.Name(), path) != nil {
		return errRead
	}
	return nil
}
