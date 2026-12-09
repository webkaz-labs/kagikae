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

func TestReceiptValidation(t *testing.T) {
	for _, scenario := range []string{"valid", "schema", "path", "source", "digest", "platform", "status", "mode", "duplicate", "symlink", "hardlink", "directory_mode"} {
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

func TestInstallationLockProtocol(t *testing.T) {
	_, r := testReceipt(t)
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
			_, err := recordReplacement(root, r, []byte("replacement binary"), func(root string, next Receipt) error {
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

// Contract: a stable placement may replace only an empty destination or a file
// whose digest a receipt for the same destination and parent directory owns.
func TestStablePlacementOwnership(t *testing.T) {
	digestOf := func(path string) (string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), nil
	}
	installed := []byte("installed kae fixture\n")
	sum := sha256.Sum256(installed)
	installedDigest := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		name     string
		file     bool
		receipt  func(r *Receipt)
		history  func(r *Receipt)
		mode     os.FileMode
		wantOwns bool
	}{
		{name: "empty destination", wantOwns: true},
		{name: "file without receipt", file: true},
		{name: "receipt without file", receipt: func(r *Receipt) {}, wantOwns: true},
		{name: "active receipt matches", file: true, receipt: func(r *Receipt) {}, wantOwns: true},
		{name: "pending receipt matches replaced file", file: true, receipt: func(r *Receipt) { r.Status = constants.InstallPending }, wantOwns: true},
		{name: "active receipt for other bytes", file: true, receipt: func(r *Receipt) { r.SHA256 = strings.Repeat("b", 64) }},
		{name: "active receipt for another parent", file: true, receipt: func(r *Receipt) { r.ParentInode++ }},
		{name: "removed receipt", file: true, receipt: func(r *Receipt) { r.Status = constants.InstallRemoved }},
		{name: "removing receipt", file: true, receipt: func(r *Receipt) { r.Status = constants.InstallRemoving }},
		{name: "group-writable file", file: true, mode: 0o775, receipt: func(r *Receipt) {}},
		// Interrupted after the pending receipt was stored and before the write.
		{name: "pending receipt with active history for the file", file: true,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending; r.SHA256 = strings.Repeat("c", 64) },
			history: func(r *Receipt) {}, wantOwns: true},
		{name: "pending receipt with history for other bytes", file: true,
			receipt: func(r *Receipt) { r.Status = constants.InstallPending; r.SHA256 = strings.Repeat("c", 64) },
			history: func(r *Receipt) { r.SHA256 = strings.Repeat("d", 64) }},
		{name: "active receipt ignores history", file: true,
			receipt: func(r *Receipt) { r.SHA256 = strings.Repeat("c", 64) },
			history: func(r *Receipt) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, r := testReceipt(t)
			r.SHA256 = installedDigest
			if tc.file {
				mode := tc.mode
				if mode == 0 {
					mode = 0o755
				}
				if err := os.WriteFile(r.Destination, installed, mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(r.Destination, mode); err != nil {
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
			err := verifyOwnedDestination(root, r.Destination, r.ParentDevice, r.ParentInode, digestOf)
			if tc.wantOwns != (err == nil) {
				t.Fatalf("ownership = %v; want owned %v", err, tc.wantOwns)
			}
			if err != nil && !errors.Is(err, ErrDestinationNotOwned) {
				t.Fatalf("refusal is not an ownership refusal: %v", err)
			}
		})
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
