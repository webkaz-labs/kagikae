package installation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

func testReceipt(t *testing.T) (root string, r Receipt) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(dir, "kae")
	dev, ino, err := parentIdentity(destination)
	if err != nil {
		t.Fatal(err)
	}
	r = Receipt{
		SchemaVersion: 1, Source: constants.InstallSourceLocal, Destination: destination,
		Version: "v0.21.0", SHA256: strings.Repeat("a", 64), OS: runtime.GOOS,
		Arch: runtime.GOARCH, Status: constants.InstallActive,
		ParentDevice: dev, ParentInode: ino,
	}
	return filepath.Join(dir, "installations"), r
}

func testInstallParent(t *testing.T, destination string) destinationParent {
	t.Helper()
	parent, err := openDestinationParent(filepath.Dir(destination), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { parent.close() })
	return parent
}

func TestReceiptValidation(t *testing.T) {
	for _, scenario := range []string{"valid", "schema", "path", "source", "digest", "platform", "status", "mode", "duplicate", "symlink", "hardlink", "directory_mode", "replaced_alias", "replaced_empty", "replaced_null", "status_alias"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := testReceipt(t)
			destination := r.Destination
			switch scenario {
			case "schema":
				r.SchemaVersion = 2
			case "path":
				r.Destination += ".other"
			case "source":
				r.Source = "mise"
			case "digest":
				r.SHA256 = "invalid"
			case "platform":
				r.OS = "unknown"
			case "status":
				r.Status = "unknown"
			case "replaced_alias", "replaced_empty", "replaced_null", "status_alias":
				r.Status = constants.InstallPending
			}
			if err := save(root, r); err != nil {
				t.Fatal(err)
			}
			path := ReceiptPath(root, destination)
			var err error
			switch scenario {
			case "path":
				err = os.Rename(ReceiptPath(root, r.Destination), path)
			case "mode":
				err = os.Chmod(path, 0o644)
			case "directory_mode":
				err = os.Chmod(root, 0o755)
			case "duplicate":
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				err = os.WriteFile(path, []byte(strings.Replace(string(data), "{", "{\"schema_version\": 1,", 1)), 0o600)
			case "replaced_alias", "replaced_empty", "replaced_null":
				member := map[string]string{
					"replaced_alias": `"REPLACED_SHA256": "` + strings.Repeat("b", 64) + `",`,
					"replaced_empty": `"replaced_sha256": "",`,
					"replaced_null":  `"replaced_sha256": null,`,
				}[scenario]
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				err = os.WriteFile(path, []byte(strings.Replace(string(data), "{", "{"+member, 1)), 0o600)
			case "status_alias":
				// A later alias would turn the pending record active under
				// case-insensitive matching.
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				at := strings.LastIndex(string(data), "\n}")
				err = os.WriteFile(path, []byte(string(data[:at])+",\n  \"STATUS\": \"active\""+string(data[at:])), 0o600)
			case "symlink":
				if err := os.Rename(path, path+".target"); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(path+".target", path)
			case "hardlink":
				err = os.Link(path, path+".alias")
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := Load(root, destination)
			if scenario == "valid" {
				if err != nil || got != r {
					t.Fatalf("round trip: %v %v", got, err)
				}
			} else if !errors.Is(err, ErrUnsafe) {
				t.Fatalf("unsafe receipt accepted: %v", err)
			}
		})
	}
}

// Contract: plain installs and removal lock a destination directory that
// grants write and search but not read (0300), as before stable placement.
func TestInstallationLockProtocol(t *testing.T) {
	for _, mode := range []os.FileMode{0o700, 0o300} {
		t.Run(mode.String(), func(t *testing.T) {
			_, r := testReceipt(t)
			chmodParent(t, r.Destination, mode)
			testInstallationLockProtocol(t, r)
		})
	}
}

// chmodParent sets the destination directory's mode and restores it for cleanup.
func chmodParent(t *testing.T, destination string, mode os.FileMode) {
	t.Helper()
	dir := filepath.Dir(destination)
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
}

func testInstallationLockProtocol(t *testing.T, r Receipt) {
	lockPath := filepath.Join(filepath.Dir(r.Destination), ".kae.kae-install-lock")
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if release, err := Acquire(r.Destination); !errors.Is(err, lock.ErrBusy) || release != nil {
		t.Fatalf("shell-style lock did not exclude Go: %v", err)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	release, err := Acquire(r.Destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lockPath, 0o700); !os.IsExist(err) {
		t.Fatalf("Go lock did not exclude shell-style writer: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestInstallLockReleaseUsesOriginalParent(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "bin")
	moved := filepath.Join(base, "moved")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(bin, "kae")
	release, err := Acquire(dest)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(base, "installations")
	receiptLock, err := acquireReceiptLock(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer receiptLock.Release()
	if entries, err := os.ReadDir(stateDir); err != nil || len(entries) != 0 {
		t.Fatalf("the receipt lock added state: %v, %v", entries, err)
	}
	if err := os.Rename(bin, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	releaseNew, err := Acquire(dest)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := acquireReceiptLock(stateDir); !errors.Is(err, lock.ErrBusy) || other != nil {
		t.Fatalf("the successor did not share the receipt lock: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(moved, ".kae.kae-install-lock")); !os.IsNotExist(err) {
		t.Fatalf("old lock still exists: %v", err)
	}
	if release, err := Acquire(dest); !errors.Is(err, lock.ErrBusy) || release != nil {
		t.Fatalf("old cleanup released the new lock: %v", err)
	}
	if err := releaseNew(); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(stateDir, filepath.Join(base, "unused-source"), dest, "v0.25.0", constants.InstallSourceLocal); !errors.Is(err, lock.ErrBusy) {
		t.Fatalf("install ignored the receipt lock: %v", err)
	}
	if removed, err := Remove(stateDir, Receipt{Destination: dest}, func() error {
		t.Fatal("removal reached its checks without the receipt lock")
		return nil
	}); removed || !errors.Is(err, lock.ErrBusy) {
		t.Fatalf("remove ignored the receipt lock: %v", err)
	}
}

func TestRemoveChecksIntegrationsUnderInstallationLock(t *testing.T) {
	root, receipt := testReceipt(t)
	if err := save(root, receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(receipt.Destination, []byte("kae fixture\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	unresolved := errors.New("unresolved integration")
	removed, err := Remove(root, receipt, func() error {
		release, err := Acquire(receipt.Destination)
		if err == nil {
			defer release()
		}
		if !errors.Is(err, lock.ErrBusy) {
			t.Fatalf("installation lock did not cover the final integration check: %v", err)
		}
		return unresolved
	})
	if removed || !errors.Is(err, unresolved) {
		t.Fatalf("removal proceeded with an unresolved integration: %v, %v", removed, err)
	}
	if saved, err := Load(root, receipt.Destination); err != nil || saved != receipt {
		t.Fatalf("refused removal changed the receipt: %+v, %v", saved, err)
	}
	if _, err := os.Stat(receipt.Destination); err != nil {
		t.Fatalf("refused removal changed the executable: %v", err)
	}
}

func TestReinstallRetainsRemovedReceiptHistory(t *testing.T) {
	root, r := testReceipt(t)
	r.Status = constants.InstallRemoved
	if err := save(root, r); err != nil {
		t.Fatal(err)
	}
	if err := retainHistory(root, r); err != nil {
		t.Fatal(err)
	}
	r.Status = constants.InstallPending
	if err := save(root, r); err != nil {
		t.Fatal(err)
	}
	dir := historyDir(root, r.Destination)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("removed receipt history lost: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil || !strings.Contains(string(data), `"status":"removed"`) {
		t.Fatalf("removed state missing from history: %v", err)
	}
}

func TestReplacementReceiptFailure(t *testing.T) {
	for _, failAt := range []string{"pending", "active"} {
		t.Run(failAt, func(t *testing.T) {
			root, r := testReceipt(t)
			if err := os.WriteFile(r.Destination, []byte("previous binary"), 0o755); err != nil {
				t.Fatal(err)
			}
			r.Status = constants.InstallPending
			failure := errors.New("receipt storage failed")
			_, err := recordReplacement(root, testInstallParent(t, r.Destination), r, []byte("replacement binary"), false, func(root string, next Receipt) error {
				if (failAt == "pending" && next.Status == constants.InstallPending) ||
					(failAt == "active" && next.Status == constants.InstallActive) {
					return failure
				}
				return save(root, next)
			})
			if !errors.Is(err, failure) {
				t.Fatalf("storage failure hidden: %v", err)
			}
			data, err := os.ReadFile(r.Destination)
			if err != nil {
				t.Fatal(err)
			}
			if failAt == "pending" {
				if string(data) != "previous binary" {
					t.Fatal("binary replaced before pending receipt was stored")
				}
			} else {
				if string(data) != "replacement binary" {
					t.Fatal("replacement lost after finalization failure")
				}
				pending, err := Load(root, r.Destination)
				if err != nil || pending.Status != constants.InstallPending {
					t.Fatalf("repair evidence lost: %v %v", pending, err)
				}
				if _, err := InspectRemoval(root, r.Destination); !errors.Is(err, ErrUnsafe) {
					t.Fatalf("incomplete installation allowed removal: %v", err)
				}
			}
		})
	}
}

func TestStablePlacementKeepsAFileCreatedAfterItsCheck(t *testing.T) {
	root, r := testReceipt(t)
	r.Status = constants.InstallPending
	data := []byte("other installed data")
	got, err := recordReplacement(root, testInstallParent(t, r.Destination), r, []byte("expected"), true, func(root string, next Receipt) error {
		if err := save(root, next); err != nil {
			return err
		}
		return os.WriteFile(r.Destination, data, 0o755)
	})
	if !errors.Is(err, ErrDestinationNotOwned) || got.Status != constants.InstallPending {
		t.Fatalf("replacement returned %+v, %v", got, err)
	}
	contents, err := os.ReadFile(r.Destination)
	if err != nil || string(contents) != string(data) {
		t.Fatalf("an intervening file was overwritten: %q, %v", contents, err)
	}
}

// Contract: a stable placement may replace only an empty destination or a file
// the current receipt owns for the same destination and parent directory. A
// pending receipt can still own the prior file. Its new digest, unrelated
// history, manual copies and other parents do not prove ownership.
func TestStablePlacementOwnership(t *testing.T) {
	digestOf := func(path string) (string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(string(data), "not kae") {
			return "", ErrUnsafe
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), nil
	}
	installed := []byte("installed kae fixture\n")
	sum := sha256.Sum256(installed)
	fileDigest := hex.EncodeToString(sum[:])
	other := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name    string
		content []byte
		receipt func(r *Receipt)
		history func(r *Receipt)
		want    string
	}{
		{name: "empty destination", want: "owned"},
		{name: "manual copy without receipt", content: installed},
		{name: "receipt without file", receipt: func(r *Receipt) {}, want: "owned"},
		{name: "active receipt for the file", content: installed, receipt: func(r *Receipt) {}, want: "owned"},
		{name: "active receipt for other bytes", content: installed, receipt: func(r *Receipt) { r.SHA256 = other }},
		{name: "active receipt for another parent", content: installed, receipt: func(r *Receipt) { r.ParentInode++ }},
		{name: "removed receipt", content: installed, receipt: func(r *Receipt) { r.Status = constants.InstallRemoved }},
		{name: "removing receipt", content: installed, receipt: func(r *Receipt) { r.Status = constants.InstallRemoving }},
		{name: "file that is not a kae binary", content: []byte("not kae\n"), receipt: func(r *Receipt) {}},
		{
			name: "file matching the pending digest but without proven publication", content: installed,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending },
		},
		{
			name: "pending interrupted before replacement", content: installed,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending; r.SHA256 = other; r.ReplacedSHA256 = fileDigest }, want: "owned",
		},
		{
			name: "pending into an empty destination, file appeared", content: installed,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending; r.SHA256 = other },
		},
		{
			name: "pending replacing other bytes", content: installed,
			receipt: func(r *Receipt) {
				r.Status = constants.InstallPending
				r.SHA256 = other
				r.ReplacedSHA256 = strings.Repeat("c", 64)
			},
		},
		{
			name: "unrelated old active history", content: installed,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending; r.SHA256 = other },
			history: func(r *Receipt) {},
		},
		{
			name: "history from another parent", content: installed,
			receipt: func(r *Receipt) { r.SHA256 = other },
			history: func(r *Receipt) { r.ParentInode++ },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, r := testReceipt(t)
			r.SHA256 = fileDigest
			if tc.content != nil {
				if err := os.WriteFile(r.Destination, tc.content, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.history != nil {
				h := r
				tc.history(&h)
				if err := retainHistory(root, h); err != nil {
					t.Fatal(err)
				}
			}
			if tc.receipt != nil {
				current := r
				tc.receipt(&current)
				if err := save(root, current); err != nil {
					t.Fatal(err)
				}
			}
			current, err := Load(root, r.Destination)
			present := err == nil
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			parent := testInstallParent(t, r.Destination)
			digestOfLeaf := func(leaf string) (string, error) {
				return digestOf(filepath.Join(filepath.Dir(r.Destination), leaf))
			}
			replaced, err := ownedDestination(current, present, r.Destination, r.ParentDevice, r.ParentInode, parent.lstat, digestOfLeaf)
			if (tc.want == "owned") != (err == nil) {
				t.Fatalf("ownership = %v; want %s", err, tc.want)
			}
			if err != nil && !errors.Is(err, ErrDestinationNotOwned) {
				t.Fatalf("refusal is not an ownership refusal: %v", err)
			}
			if err == nil && tc.content != nil && replaced != fileDigest {
				t.Fatalf("replaced digest %q; want the owned file's", replaced)
			}
		})
	}
}

// Contract: replaced_sha256 is accepted only on a pending receipt and is
// cleared when the replacement is finalized.
func TestReplacedDigestLifecycle(t *testing.T) {
	root, r := testReceipt(t)
	for _, tc := range []struct {
		name, status, replaced string
		ok                     bool
	}{
		{name: "pending", status: constants.InstallPending, replaced: strings.Repeat("a", 64), ok: true},
		{name: "active", status: constants.InstallActive, replaced: strings.Repeat("a", 64)},
		{name: "malformed", status: constants.InstallPending, replaced: "A"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := r
			next.Status, next.ReplacedSHA256 = tc.status, tc.replaced
			if err := save(root, next); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(root, r.Destination); (err == nil) != tc.ok {
				t.Fatalf("load = %v; want ok %v", err, tc.ok)
			}
		})
	}
	pending := r
	pending.Status, pending.ReplacedSHA256 = constants.InstallPending, strings.Repeat("a", 64)
	var stored []Receipt
	got, err := recordReplacement(root, testInstallParent(t, pending.Destination), pending, []byte("replacement binary"), false, func(root string, next Receipt) error {
		stored = append(stored, next)
		return save(root, next)
	})
	if err != nil || got.ReplacedSHA256 != "" || got.Status != constants.InstallActive {
		t.Fatalf("finalized receipt %+v, %v", got, err)
	}
	if len(stored) != 2 || stored[0].ReplacedSHA256 != pending.ReplacedSHA256 || stored[1].ReplacedSHA256 != "" {
		t.Fatalf("stored transitions %+v", stored)
	}
}

// Contract: a refused stable placement leaves the destination, its receipt and
// its history unchanged, and an invalid expected digest is refused first.
func TestStablePlacementRefusalWritesNothing(t *testing.T) {
	root, r := testReceipt(t)
	if err := os.WriteFile(r.Destination, []byte("unowned kae\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := r
	other.SHA256 = strings.Repeat("e", 64)
	if err := save(root, other); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(ReceiptPath(root, r.Destination))
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, expected string
		want           error
	}{
		{name: "unowned destination", expected: strings.Repeat("f", 64), want: ErrDestinationNotOwned},
		{name: "uppercase digest", expected: strings.Repeat("F", 64), want: ErrUnsafe},
		{name: "short digest", expected: "abc", want: ErrUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := InstallExpected(root, source, r.Destination, "v0.25.0", constants.InstallSourceRelease, tc.expected)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v; want %v", err, tc.want)
			}
			if data, err := os.ReadFile(r.Destination); err != nil || string(data) != "unowned kae\n" {
				t.Fatalf("destination changed: %q, %v", data, err)
			}
			if data, err := os.ReadFile(ReceiptPath(root, r.Destination)); err != nil || string(data) != string(before) {
				t.Fatalf("receipt changed: %v", err)
			}
			if _, err := os.Stat(historyDir(root, r.Destination)); !os.IsNotExist(err) {
				t.Fatalf("history written by a refused placement: %v", err)
			}
			lock := filepath.Join(filepath.Dir(r.Destination), ".kae.kae-install-lock")
			if _, err := os.Stat(lock); !os.IsNotExist(err) {
				t.Fatalf("installation lock left behind: %v", err)
			}
		})
	}
}

// Contract: a path-fallback lock refuses to be taken or released once its
// path names another directory, whether the directory is swapped before the
// lock is created, between creating and recording it, or before release, so a
// successor's lock in the replacement directory is never removed.
func TestPathModeLockRefusesAReplacedDirectory(t *testing.T) {
	for _, swapAt := range []string{"before_create", "after_create", "before_release"} {
		t.Run(swapAt, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(base, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			moved := filepath.Join(base, "moved")
			lockName := ".kae.kae-install-lock"
			// swap replaces bin with a directory holding a successor's lock.
			swap := func() {
				if err := os.Rename(bin, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(bin, lockName), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			parent, err := pathDestinationParent(bin)
			if err != nil {
				t.Fatal(err)
			}
			switch swapAt {
			case "before_create":
				swap()
			case "after_create":
				afterPathLockCreated = swap
				t.Cleanup(func() { afterPathLockCreated = func() {} })
			}
			release, err := acquireInParent(parent, "kae")
			if swapAt == "before_release" {
				if err != nil {
					t.Fatal(err)
				}
				swap()
				err = release()
			} else if release != nil {
				t.Fatal("a lock in a replaced directory was returned")
			}
			if !errors.Is(err, ErrUnsafe) {
				t.Fatalf("got %v; want a refusal", err)
			}
			if _, err := os.Lstat(filepath.Join(bin, lockName)); err != nil {
				t.Fatalf("the successor's lock was removed: %v", err)
			}
		})
	}
}

// Contract: release leaves a lock directory someone else removed and made again
// at the same path. On ext4 the new directory takes the freed inode number, so
// only holding the created directory open keeps its identity distinct; other
// file systems pass without that.
func TestPathModeLockReleaseKeepsARecreatedLock(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	parent, err := pathDestinationParent(bin)
	if err != nil {
		t.Fatal(err)
	}
	release, err := acquireInParent(parent, "kae")
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(bin, ".kae.kae-install-lock")
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := release(); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("release = %v; want a refusal", err)
	}
	if _, err := os.Lstat(lockPath); err != nil {
		t.Fatalf("the recreated lock was removed: %v", err)
	}
}

// Contract: plain install reaches its source checks in a 0300 destination
// directory, while a stable placement, which holds the directory open,
// refuses it before writing anything.
func TestWriteOnlyDestinationDirectory(t *testing.T) {
	root, r := testReceipt(t)
	chmodParent(t, r.Destination, 0o300)
	if held, err := os.OpenRoot(filepath.Dir(r.Destination)); err == nil {
		held.Close()
		t.Skip("this user can read a 0300 directory, so the path fallback is not reached")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing-source")
	if _, err := Install(root, missing, r.Destination, "v0.25.0", constants.InstallSourceLocal); !os.IsNotExist(err) {
		t.Fatalf("plain install did not reach the source check: %v", err)
	}
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallExpected(root, source, r.Destination, "v0.25.0", constants.InstallSourceLocal, strings.Repeat("f", 64)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("stable placement into a 0300 directory = %v; want permission refusal", err)
	}
	// Control lock files may exist; no receipt or history does.
	if _, err := os.Lstat(ReceiptPath(root, r.Destination)); !os.IsNotExist(err) {
		t.Fatalf("refused placements wrote a receipt: %v", err)
	}
	if _, err := os.Lstat(historyDir(root, r.Destination)); !os.IsNotExist(err) {
		t.Fatalf("refused placements wrote history: %v", err)
	}
	if _, err := os.Lstat(r.Destination); !os.IsNotExist(err) {
		t.Fatalf("refused placements wrote the destination: %v", err)
	}
	if err := save(root, r); err != nil {
		t.Fatal(err)
	}
	reached := errors.New("reached integration checks")
	if removed, err := Remove(root, r, func() error { return reached }); removed || !errors.Is(err, reached) {
		t.Fatalf("removal in a 0300 directory = %v, %v", removed, err)
	}
}

// Contract: a transaction's receipt lock, reads and writes stay in the state
// directory it opened, even when that path is replaced mid-transaction.
func TestReceiptDirectoryStaysBoundWhenItsPathIsReplaced(t *testing.T) {
	root, r := testReceipt(t)
	receipts, err := openReceiptDir(root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer receipts.close()
	held, err := receipts.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	moved := root + ".moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := receipts.save(r); err != nil {
		t.Fatal(err)
	}
	if err := receipts.retainHistory(r); err != nil {
		t.Fatal(err)
	}
	if got, err := receipts.load(r.Destination); err != nil || got != r {
		t.Fatalf("bound load = %+v, %v", got, err)
	}
	if got, err := Load(moved, r.Destination); err != nil || got != r {
		t.Fatalf("the write did not land in the locked directory: %+v, %v", got, err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("the replacement path received state: %v, %v", entries, err)
	}
	if other, err := acquireReceiptLock(moved); !errors.Is(err, lock.ErrBusy) || other != nil {
		t.Fatalf("the held lock is not in the directory written: %v", err)
	}
}
