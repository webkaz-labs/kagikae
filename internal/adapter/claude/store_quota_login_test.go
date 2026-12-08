package claude

import (
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"testing"
)

// No test reaches the real login Keychain: every read in this package's test
// binary, including the worker processes it starts, sees a present item.
func init() {
	storeQuotaLoginHome = func(string, []string) bool { return true }
	storeLoginItemPresent = func(string, string, string) (bool, error) { return true, nil }
}

func stubStoreLoginHome(t *testing.T, ok bool) {
	t.Helper()
	previous := storeQuotaLoginHome
	t.Cleanup(func() { storeQuotaLoginHome = previous })
	storeQuotaLoginHome = func(string, []string) bool { return ok }
}

func TestLoginHomeMatchesTheLoginUser(t *testing.T) {
	login := &user.User{Uid: "501", Username: "main", HomeDir: "/Users/main"}
	for _, tc := range []struct {
		name, uid, home string
		session         []string
		want            bool
	}{
		{name: "own home", uid: "501", home: "/Users/main", session: []string{"USER=main", "LOGNAME=main"}, want: true},
		{name: "no session names", uid: "501", home: "/Users/main", want: true},
		{name: "other home", uid: "501", home: "/Users/side"},
		{name: "unclean home", uid: "501", home: "/Users/main/"},
		{name: "other user record", uid: "502", home: "/Users/main"},
		{name: "session names another user", uid: "501", home: "/Users/main", session: []string{"USER=side"}},
		{name: "login name names another user", uid: "501", home: "/Users/main", session: []string{"LOGNAME=side"}},
	} {
		if got := loginHomeMatches(login, tc.uid, tc.home, tc.session); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	if loginHomeMatches(&user.User{Uid: "501", Username: "main", HomeDir: "/"}, "501", "/", nil) || loginHomeMatches(nil, "501", "/Users/main", nil) {
		t.Fatal("accepted the root home or a missing record")
	}
}

// stubStoreLoginItem records the exact addresses the worker verifies.
func stubStoreLoginItem(t *testing.T, present func(call int) bool) *[]string {
	t.Helper()
	previous := storeLoginItemPresent
	t.Cleanup(func() { storeLoginItemPresent = previous })
	var seen []string
	storeLoginItemPresent = func(path, service, account string) (bool, error) {
		seen = append(seen, path+"|"+service+"|"+account)
		return present(len(seen)), nil
	}
	return &seen
}

func TestStoreQuotaHomeLinksOnlyTheLoginKeychain(t *testing.T) {
	work := t.TempDir()
	login := filepath.Join(t.TempDir(), "Library", "Keychains", "login.keychain-db")
	home, err := prepareStoreQuotaHome(work, login)
	if err != nil || home != filepath.Join(work, "home") || !storeQuotaHomeIntact(home, login) {
		t.Fatalf("home %q, %v", home, err)
	}
	if storeQuotaHomeIntact(home, login+"x") {
		t.Fatal("a different login path counted as the link's target")
	}
	assertStoreQuotaHomeEntries(t, home, login)
	empty, err := prepareStoreQuotaHome(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	assertStoreQuotaHomeEntries(t, empty, "")
}

// assertStoreQuotaHomeEntries checks that home holds only the login link to
// login, or nothing when login is empty.
func assertStoreQuotaHomeEntries(t *testing.T, home, login string) {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, path)
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			rel += " -> " + target
		}
		entries = append(entries, rel)
		return nil
	})
	want := []string{"."}
	if login != "" {
		want = append(want, "Library", filepath.Join("Library", "Keychains"), filepath.Join("Library", "Keychains", "login.keychain-db")+" -> "+login)
	}
	if err != nil || !slices.Equal(entries, want) {
		t.Fatalf("client HOME entries = %q, %v; want %q", entries, err, want)
	}
}
