package installation

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

var (
	ErrReceiptInvalid    = l10n.Errorf("installation receipt is invalid or unsupported")
	ErrReceiptIncomplete = l10n.Errorf("installation receipt is incomplete")
	ErrImageMismatch     = l10n.Errorf("installed image no longer matches its receipt")
	// ErrDestinationNotOwned refuses a stable placement over a file no receipt owns.
	ErrDestinationNotOwned = l10n.Errorf("destination is not an empty path or a receipt-owned installation")
	// ErrExpectedDigest refuses staged bytes that differ from the caller's digest.
	ErrExpectedDigest = l10n.Errorf("staged binary differs from the expected SHA-256")
)

// Receipt is local bookkeeping, not cryptographic provenance or deletion consent.
type Receipt struct {
	SchemaVersion int    `json:"schema_version"`
	Source        string `json:"source"`
	Destination   string `json:"destination"`
	Version       string `json:"version"`
	SHA256        string `json:"sha256"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Status        string `json:"status"`
	ParentDevice  uint64 `json:"parent_device"`
	ParentInode   uint64 `json:"parent_inode"`
	// ReplacedSHA256 is set only while installing: the digest of the owned kae
	// binary being replaced, so an interrupted replacement stays recoverable.
	ReplacedSHA256 string `json:"replaced_sha256,omitempty"`
}

// ReceiptPath binds the record filename to the exact canonical destination.
func ReceiptPath(root, destination string) string {
	return filepath.Join(root, receiptKey(destination)+".json")
}

func receiptKey(destination string) string {
	sum := sha256.Sum256([]byte(destination))
	return fmt.Sprintf("%x", sum)
}

// Protection boundaries:
//   - Held destination directory: a stable placement (--expected-sha256)
//     opens the destination directory once and creates and releases the
//     installation lock, checks the destination and publishes the executable
//     through that handle. It needs read and search access and refuses
//     otherwise. Plain install and Acquire use the same handle when the
//     directory is readable.
//   - Path fallback: when the directory grants only write and search (0300),
//     plain install and Acquire use its path and compare the directory's
//     identity before creating the lock, after recording it and before
//     removing it, refusing on any change. A swap between a comparison and the
//     next path operation is not excluded.
//   - Removal locks through either form, but it re-inspects and unlinks the
//     executable by its path.
//   - Held state directory: receipt locking, Load, receipt writes and history
//     use the state directory opened once (receiptDir), never its path again.

// destinationParent reaches the destination directory through an open handle,
// or through its path when root is nil.
type destinationParent struct {
	root *os.Root
	dir  string
	// dev and ino identify the directory a path fallback first reached.
	dev, ino uint64
}

// openDestinationParent requires the open handle when strict is set; otherwise
// it falls back to the path only for a directory it may not read.
func openDestinationParent(dir string, strict bool) (destinationParent, error) {
	root, err := os.OpenRoot(dir)
	if err == nil {
		return destinationParent{root: root, dir: dir}, nil
	}
	if strict || !errors.Is(err, fs.ErrPermission) {
		return destinationParent{}, err
	}
	return pathDestinationParent(dir)
}

// pathDestinationParent records the identity of the directory reached by path.
func pathDestinationParent(dir string) (destinationParent, error) {
	p := destinationParent{dir: dir}
	dev, ino, err := p.identity()
	if err != nil {
		return destinationParent{}, err
	}
	p.dev, p.ino = dev, ino
	return p, nil
}

// unchanged refuses a path fallback whose path now names another directory.
func (p destinationParent) unchanged() error {
	if p.root != nil {
		return nil
	}
	dev, ino, err := p.identity()
	if err != nil {
		return err
	}
	if dev != p.dev || ino != p.ino {
		return ErrUnsafe
	}
	return nil
}

func (p destinationParent) close() error {
	if p.root == nil {
		return nil
	}
	return p.root.Close()
}

func (p destinationParent) lstat(leaf string) (os.FileInfo, error) {
	if p.root == nil {
		return os.Lstat(filepath.Join(p.dir, leaf))
	}
	return p.root.Lstat(leaf)
}

func (p destinationParent) open(leaf string) (*os.File, error) {
	if p.root == nil {
		return os.Open(filepath.Join(p.dir, leaf))
	}
	return p.root.Open(leaf)
}

func (p destinationParent) identity() (uint64, uint64, error) {
	var info os.FileInfo
	var err error
	if p.root == nil {
		info, err = os.Stat(p.dir)
	} else {
		info, err = p.root.Stat(".")
	}
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, ErrUnsafe
	}
	return uint64(st.Dev), st.Ino, nil
}

// write publishes data at leaf; newOnly refuses to replace an existing file.
func (p destinationParent) write(leaf string, data []byte, newOnly bool) error {
	switch {
	case p.root != nil && newOnly:
		return patch.WriteFileAtomicNewRoot(p.root, leaf, data, 0o755)
	case p.root != nil:
		return patch.WriteFileAtomicRoot(p.root, leaf, data, 0o755)
	case newOnly:
		return patch.WriteFileAtomicNew(filepath.Join(p.dir, leaf), data, 0o755)
	default:
		return patch.WriteFileAtomic(filepath.Join(p.dir, leaf), data, 0o755)
	}
}

// Acquire uses atomic mkdir, also available in the legacy POSIX-shell installer.
// A killed writer leaves the directory for explicit recovery; never steal it
// merely because a saved PID is absent or has been reused.
func Acquire(destination string) (func() error, error) {
	parent, err := openDestinationParent(filepath.Dir(destination), false)
	if err != nil {
		return nil, err
	}
	release, err := acquireInParent(parent, filepath.Base(destination))
	if err != nil {
		parent.close()
		return nil, err
	}
	return func() error { return errors.Join(release(), parent.close()) }, nil
}

// afterPathLockCreated runs between creating and recording a path-fallback
// lock. Only tests replace it, to swap the directory at that point.
var afterPathLockCreated = func() {}

// acquireInParent creates the lock directory in parent. Release removes it from
// the same directory: through the open handle, or by path only while the path
// still names the directory first reached and the lock directory this call
// created. A path lock whose directory changed during creation is neither
// returned nor removed; it is left for explicit recovery.
func acquireInParent(parent destinationParent, leaf string) (func() error, error) {
	name := "." + leaf + ".kae-install-lock"
	var err error
	if parent.root == nil {
		if err := parent.unchanged(); err != nil {
			return nil, err
		}
		err = os.Mkdir(filepath.Join(parent.dir, name), 0o700)
	} else {
		err = parent.root.Mkdir(name, 0o700)
	}
	if err != nil {
		if os.IsExist(err) {
			return nil, lock.ErrBusy
		}
		return nil, err
	}
	if parent.root != nil {
		return func() error { return parent.root.Remove(name) }, nil
	}
	afterPathLockCreated()
	path := filepath.Join(parent.dir, name)
	created, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if err := parent.unchanged(); err != nil {
		return nil, err
	}
	return func() error {
		if err := parent.unchanged(); err != nil {
			return err
		}
		current, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(created, current) {
			return ErrUnsafe
		}
		return os.Remove(path)
	}, nil
}

func ownedFile(path string) (os.FileInfo, error) {
	return ownedFileAt(path, os.Lstat)
}

func ownedFileAt(path string, lstat func(string) (os.FileInfo, error)) (os.FileInfo, error) {
	info, err := lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o022 != 0 {
		return nil, ErrUnsafe
	}
	return info, nil
}

func parentIdentity(destination string) (uint64, uint64, error) {
	if !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return 0, 0, ErrUnsafe
	}
	name := filepath.Base(destination)
	if name != "kae" && name != "kagikae" {
		return 0, 0, ErrUnsafe
	}
	dir := filepath.Dir(destination)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return 0, 0, err
	}
	if resolved != dir {
		return 0, 0, ErrUnsafe
	}
	for _, component := range strings.Split(dir, string(filepath.Separator)) {
		switch component {
		case "mise", "installs", "shims", "Cellar", "Caskroom", "Homebrew", "homebrew", ".asdf":
			return 0, 0, ErrUnsafe
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o022 != 0 {
		return 0, 0, ErrUnsafe
	}
	return uint64(st.Dev), st.Ino, nil
}

func binaryDigest(path string) (string, os.FileInfo, error) {
	return binaryDigestAt(path, os.Lstat, os.Open)
}

func binaryDigestAt(path string, lstat func(string) (os.FileInfo, error), open func(string) (*os.File, error)) (string, os.FileInfo, error) {
	info, err := ownedFileAt(path, lstat)
	if err != nil {
		return "", nil, err
	}
	f, err := open(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", nil, ErrUnsafe
	}
	bi, err := buildinfo.Read(f)
	if err != nil || bi.Main.Path != "github.com/webkaz-labs/kagikae" || bi.Path != "github.com/webkaz-labs/kagikae" {
		return "", nil, ErrUnsafe
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", nil, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), opened, nil
}

// receiptDir is the private state directory, opened once so the receipt lock,
// reads and writes stay in that directory even if its path is replaced.
type receiptDir struct {
	root *os.Root
}

// openReceiptDir opens the state directory, creating it when create is set. A
// created or reused directory must be the current user's private directory.
func openReceiptDir(path string, create bool) (receiptDir, error) {
	if create {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return receiptDir{}, err
		}
	}
	before, err := os.Lstat(path)
	if err != nil {
		return receiptDir{}, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return receiptDir{}, err
	}
	d := receiptDir{root: root}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before, opened) || create && d.private() != nil {
		root.Close()
		return receiptDir{}, ErrUnsafe
	}
	return d, nil
}

func (d receiptDir) close() { d.root.Close() }

func (d receiptDir) private() error {
	info, err := d.root.Stat(".")
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ErrUnsafe
	}
	return nil
}

// lock takes the receipt lock in this directory; its file name matches
// lock.Acquire(root, key) so other kae builds exclude each other. The file is
// owner-only regardless of umask: the creator sets 0600 on the descriptor it
// created exclusively, and an opener normalizes an owned file's mode on its own
// descriptor. An existing file it may not open, such as one another creator has
// not yet given its mode, is reported busy so the caller retries.
func (d receiptDir) lock(destination string) (*lock.Lock, error) {
	name := filepath.Base(lock.Path(".", receiptKey(destination)))
	f, err := d.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if os.IsExist(err) {
		f, err = d.root.OpenFile(name, os.O_RDWR, 0)
		if errors.Is(err, fs.ErrPermission) {
			return nil, lock.ErrBusy
		}
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, ErrUnsafe
	}
	if info.Mode().Perm() != 0o600 {
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			return nil, err
		}
	}
	return lock.AcquireFile(f)
}

// Load validates the record's schema, permissions, path binding and platform.
// It never creates directories, locks or missing records.
func Load(root, destination string) (Receipt, error) {
	d, err := openReceiptDir(root, false)
	if err != nil {
		return Receipt{}, err
	}
	defer d.close()
	return d.load(destination)
}

func (d receiptDir) load(destination string) (Receipt, error) {
	var r Receipt
	name := receiptKey(destination) + ".json"
	info, err := ownedFileAt(name, d.root.Lstat)
	if err != nil {
		return r, err
	}
	if info.Mode().Perm() != 0o600 || info.Size() > 16384 {
		return r, ErrUnsafe
	}
	if err := d.private(); err != nil {
		return r, err
	}
	f, err := d.root.Open(name)
	if err != nil {
		return r, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return r, ErrUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return r, err
	}
	if len(data) > 16384 {
		return r, ErrUnsafe
	}
	if _, _, err := patch.GetPointer(data, "/schema_version"); err != nil {
		return r, ErrUnsafe
	}
	// The decoder matches field names case-insensitively, so the ownership
	// field must appear only under its exact name, as a non-empty string.
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return r, ErrUnsafe
	}
	for key, value := range fields {
		if !strings.EqualFold(key, "replaced_sha256") {
			continue
		}
		var digest string
		if key != "replaced_sha256" || json.Unmarshal(value, &digest) != nil || digest == "" {
			return r, ErrUnsafe
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, ErrUnsafe
	}
	var extra any
	if dec.Decode(&extra) != io.EOF || r.SchemaVersion != 1 || r.Destination != destination || r.OS != runtime.GOOS || r.Arch != runtime.GOARCH || (r.Source != constants.InstallSourceRelease && r.Source != constants.InstallSourceLocal) {
		return r, ErrUnsafe
	}
	if digest, err := hex.DecodeString(r.SHA256); err != nil || len(digest) != sha256.Size {
		return r, ErrUnsafe
	}
	switch r.Status {
	case constants.InstallPending, constants.InstallActive, constants.InstallRemoving, constants.InstallRemoved:
	default:
		return r, ErrUnsafe
	}
	if r.ReplacedSHA256 != "" && (r.Status != constants.InstallPending || !validDigest(r.ReplacedSHA256)) {
		return r, ErrUnsafe
	}
	return r, nil
}

// publishedMode reports whether leaf still has the mode publication gives it;
// an owned file that lost it is published again.
func publishedMode(parent destinationParent, leaf string) bool {
	info, err := parent.lstat(leaf)
	return err == nil && info.Mode().Perm() == 0o755
}

func (d receiptDir) save(r Receipt) error {
	if err := d.private(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return patch.WriteFileAtomicRoot(d.root, receiptKey(r.Destination)+".json", append(data, '\n'), 0o600)
}

func (d receiptDir) retainHistory(r Receipt) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dir := filepath.Join("history", receiptKey(r.Destination))
	if err := d.root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := d.root.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ErrUnsafe
	}
	history, err := d.root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer history.Close()
	digest := sha256.Sum256(data)
	return patch.WriteFileAtomicRoot(history, fmt.Sprintf("%x.json", digest), append(data, '\n'), 0o600)
}

// save, retainHistory and acquireReceiptLock open the state directory for one
// step; transactions hold a receiptDir instead.
func save(root string, r Receipt) error {
	d, err := openReceiptDir(root, true)
	if err != nil {
		return err
	}
	defer d.close()
	return d.save(r)
}

func retainHistory(root string, r Receipt) error {
	d, err := openReceiptDir(root, true)
	if err != nil {
		return err
	}
	defer d.close()
	return d.retainHistory(r)
}

func acquireReceiptLock(root, destination string) (*lock.Lock, error) {
	d, err := openReceiptDir(root, true)
	if err != nil {
		return nil, err
	}
	defer d.close()
	return d.lock(destination)
}

// Install replaces a direct binary and records the matching receipt. A pending
// receipt survives interruption or finalization failure and disables removal.
// The caller creates and canonicalizes the destination directory before calling.
func Install(root, source, destination, version, kind string) (Receipt, error) {
	return install(root, source, destination, version, kind, "")
}

// InstallExpected is Install for a stable placement: under the same lock it
// also requires the destination to be empty or owned by the current receipt
// (see ownedDestination) and the staged SHA-256 to equal expected. It does not
// verify signatures; the caller supplies a digest it has already authenticated.
// A retry of an installed digest, version and source leaves the executable,
// receipt and history unchanged; it can create control lock files.
func InstallExpected(root, source, destination, version, kind, expected string) (Receipt, error) {
	if !validDigest(expected) {
		return Receipt{}, ErrUnsafe
	}
	return install(root, source, destination, version, kind, expected)
}

func install(root, source, destination, version, kind, expected string) (Receipt, error) {
	var r Receipt
	dev, ino, err := parentIdentity(destination)
	if err != nil {
		return r, err
	}
	if kind != constants.InstallSourceRelease && kind != constants.InstallSourceLocal {
		return r, ErrUnsafe
	}
	strict := expected != ""
	parent, err := openDestinationParent(filepath.Dir(destination), strict)
	if err != nil {
		return r, err
	}
	defer parent.close()
	if gotDev, gotIno, err := parent.identity(); err != nil || gotDev != dev || gotIno != ino {
		return r, ErrUnsafe
	}
	leaf := filepath.Base(destination)
	release, err := acquireInParent(parent, leaf)
	if err != nil {
		return r, err
	}
	defer release()
	receipts, err := openReceiptDir(root, true)
	if err != nil {
		return r, err
	}
	defer receipts.close()
	receiptLock, err := receipts.lock(destination)
	if err != nil {
		return r, err
	}
	defer receiptLock.Release()
	if !matchesInstallParent(destination, dev, ino) {
		return r, ErrUnsafe
	}
	previous, previousErr := receipts.load(destination)
	if previousErr != nil && !os.IsNotExist(previousErr) {
		return r, previousErr
	}
	// replaced is the digest of the owned kae binary this install replaces.
	replaced := ""
	digestDestination := func(leaf string) (string, error) {
		digest, _, err := binaryDigestAt(leaf, parent.lstat, parent.open)
		return digest, err
	}
	if strict {
		replaced, err = ownedDestination(previous, previousErr == nil, destination, dev, ino, parent.lstat, digestDestination)
		if err != nil {
			return r, err
		}
	} else if _, err := ownedFileAt(leaf, parent.lstat); err != nil && !os.IsNotExist(err) {
		return r, err
	}
	digest, image, err := binaryDigest(source)
	if err != nil {
		return r, err
	}
	if err := VerifyRunningImage(image); err != nil {
		return r, err
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return r, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest {
		return r, ErrUnsafe
	}
	if strict {
		if digest != expected {
			return r, ErrExpectedDigest
		}
		current, err := ownedDestination(previous, previousErr == nil, destination, dev, ino, parent.lstat, digestDestination)
		if err != nil {
			return r, err
		}
		if current != replaced {
			return r, ErrDestinationNotOwned
		}
	}
	if !matchesInstallParent(destination, dev, ino) {
		return r, ErrUnsafe
	}
	if strict && previous.Status == constants.InstallActive && previous.SHA256 == digest &&
		replaced == digest && previous.Version == version && previous.Source == kind &&
		publishedMode(parent, leaf) {
		return previous, nil
	}
	if previousErr == nil {
		if err := receipts.retainHistory(previous); err != nil {
			return r, err
		}
	}
	r = Receipt{
		SchemaVersion: 1, Source: kind, Destination: destination, Version: version,
		SHA256: digest, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Status: constants.InstallPending, ParentDevice: dev, ParentInode: ino,
		ReplacedSHA256: replaced,
	}
	return recordReplacement(root, parent, r, data, strict && replaced == "", func(_ string, next Receipt) error {
		return receipts.save(next)
	})
}

func matchesInstallParent(destination string, dev, ino uint64) bool {
	gotDev, gotIno, err := parentIdentity(destination)
	return err == nil && dev == gotDev && ino == gotIno
}

func validDigest(s string) bool {
	digest, err := hex.DecodeString(s)
	return err == nil && len(digest) == sha256.Size && hex.EncodeToString(digest) == s
}

// ownedDestination returns "" for an absent destination, or the digest of the
// kae binary there when the current receipt owns it: same destination and
// parent directory identity, and either an active receipt for that digest, or
// a pending one whose replaced digest still matches. A pending record cannot
// prove that the new file was published. digestOf checks the owned regular
// file and its build information.
func ownedDestination(current Receipt, present bool, destination string, dev, ino uint64, lstat func(string) (os.FileInfo, error), digestOf func(string) (string, error)) (string, error) {
	leaf := filepath.Base(destination)
	if _, err := lstat(leaf); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if !present || current.Destination != destination || current.ParentDevice != dev || current.ParentInode != ino ||
		current.Status != constants.InstallActive && current.Status != constants.InstallPending {
		return "", ErrDestinationNotOwned
	}
	digest, err := digestOf(leaf)
	if err != nil {
		return "", ErrDestinationNotOwned
	}
	switch {
	case current.Status == constants.InstallActive && current.SHA256 == digest,
		current.Status == constants.InstallPending && current.ReplacedSHA256 == digest:
		return digest, nil
	}
	return "", ErrDestinationNotOwned
}

// recordReplacement keeps the transition testable with failed receipt storage.
// Install has validated source identity and holds the installation lock.
func recordReplacement(root string, parent destinationParent, r Receipt, data []byte, newOnly bool, record func(string, Receipt) error) (Receipt, error) {
	if !matchesInstallParent(r.Destination, r.ParentDevice, r.ParentInode) {
		return r, ErrUnsafe
	}
	if err := record(root, r); err != nil {
		return r, err
	}
	if !matchesInstallParent(r.Destination, r.ParentDevice, r.ParentInode) {
		return r, ErrUnsafe
	}
	if err := parent.write(filepath.Base(r.Destination), data, newOnly); err != nil {
		if newOnly && errors.Is(err, os.ErrExist) {
			return r, ErrDestinationNotOwned
		}
		return r, err
	}
	if !matchesInstallParent(r.Destination, r.ParentDevice, r.ParentInode) {
		return r, ErrUnsafe
	}
	r.Status = constants.InstallActive
	r.ReplacedSHA256 = ""
	if err := record(root, r); err != nil {
		return r, l10n.Errorf("binary installed; receipt finalization failed; reinstall to repair: %w", err)
	}
	return r, nil
}

func historyDir(root, destination string) string {
	key := strings.TrimSuffix(filepath.Base(ReceiptPath(root, destination)), ".json")
	return filepath.Join(root, "history", key)
}

// InspectRemoval is read-only. The selected destination must be the running image.
func InspectRemoval(root, destination string) (Receipt, error) {
	receipts, err := openReceiptDir(root, false)
	if err != nil {
		if !os.IsNotExist(err) {
			return Receipt{}, errors.Join(ErrUnsafe, ErrReceiptInvalid, err)
		}
		return Receipt{}, err
	}
	defer receipts.close()
	return receipts.inspectRemoval(destination)
}

func (d receiptDir) inspectRemoval(destination string) (Receipt, error) {
	r, err := d.load(destination)
	if err != nil {
		if !os.IsNotExist(err) {
			return r, errors.Join(ErrUnsafe, ErrReceiptInvalid, err)
		}
		return r, err
	}
	if r.Status != constants.InstallActive && r.Status != constants.InstallRemoving {
		return r, errors.Join(ErrUnsafe, ErrReceiptIncomplete)
	}
	dev, ino, err := parentIdentity(destination)
	if err != nil || dev != r.ParentDevice || ino != r.ParentInode {
		return r, errors.Join(ErrUnsafe, ErrImageMismatch)
	}
	digest, image, err := binaryDigest(destination)
	if err != nil {
		return r, errors.Join(ErrUnsafe, ErrImageMismatch, err)
	}
	if digest != r.SHA256 {
		return r, errors.Join(ErrUnsafe, ErrImageMismatch)
	}
	if err := VerifyRunningImage(image); err != nil {
		return r, errors.Join(ErrUnsafe, ErrImageMismatch, err)
	}
	return r, nil
}

// Remove runs checkIntegrations and rechecks the receipt under the installation
// lock before modifying the receipt and unlinking the selected executable.
// checkIntegrations must only inspect and must not acquire locks.
func Remove(root string, confirmed Receipt, checkIntegrations func() error) (removed bool, err error) {
	release, err := Acquire(confirmed.Destination)
	if err != nil {
		return false, err
	}
	defer release()
	receipts, err := openReceiptDir(root, true)
	if err != nil {
		return false, err
	}
	defer receipts.close()
	receiptLock, err := receipts.lock(confirmed.Destination)
	if err != nil {
		return false, err
	}
	defer receiptLock.Release()
	if err := checkIntegrations(); err != nil {
		return false, err
	}
	current, err := receipts.inspectRemoval(confirmed.Destination)
	if err != nil {
		return false, err
	}
	if current != confirmed {
		return false, ErrUnsafe
	}
	current.Status = constants.InstallRemoving
	if err := receipts.save(current); err != nil {
		return false, err
	}
	if _, err := receipts.inspectRemoval(current.Destination); err != nil {
		return false, err
	}
	if err := os.Remove(current.Destination); err != nil {
		return false, err
	}
	current.Status = constants.InstallRemoved
	if err := receipts.save(current); err != nil {
		return true, errors.Join(l10n.Errorf("binary removed; receipt history could not be finalized"), err)
	}
	return true, nil
}
