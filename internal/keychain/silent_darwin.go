package keychain

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

type silentStatus int32

const (
	silentOK               silentStatus = 0
	silentItemNotFound     silentStatus = -25300
	silentUnlocked                      = 1
	silentReadable                      = 2
	silentMaxPath                       = 1024
	silentMaxPayload                    = 1 << 20
	silentUserDomain                    = 0
	silentPartitionVersion              = 0x200

	silentGenericPassword = 0x67656e70 // 'genp'
	silentServiceAttr     = 0x73766365 // 'svce'
	silentAccountAttr     = 0x61636374 // 'acct'
	silentModifiedAttr    = 0x6d646174 // 'mdat'
	silentSystemKeychain  = "/Library/Keychains/System.keychain"
)

type silentAttribute struct {
	tag, length uint32
	data        *byte
}

type silentAttributes struct {
	count uint32
	attr  *silentAttribute
}

type silentAPI struct {
	getInteraction func(*uint8) silentStatus
	setInteraction func(uint8) silentStatus
	open           func(string, *unsafe.Pointer) silentStatus
	getPath        func(unsafe.Pointer, *uint32, *byte) silentStatus
	getStatus      func(unsafe.Pointer, *uint32) silentStatus
	getVersion     func(unsafe.Pointer, *uint32) silentStatus
	getDomain      func(*int32) silentStatus
	copyLogin      func(*unsafe.Pointer) silentStatus
	copyDefault    func(*unsafe.Pointer) silentStatus
	copyUserSearch func(int32, *unsafe.Pointer) silentStatus
	copySearchList func(*unsafe.Pointer) silentStatus
	arrayCount     func(unsafe.Pointer) int
	arrayValue     func(unsafe.Pointer, int) unsafe.Pointer
	createSearch   func(unsafe.Pointer, uint32, *silentAttributes, *unsafe.Pointer) silentStatus
	next           func(unsafe.Pointer, *unsafe.Pointer) silentStatus
	copyContent    func(unsafe.Pointer, *uint32, *silentAttributes, *uint32, *unsafe.Pointer) silentStatus
	freeContent    func(*silentAttributes, unsafe.Pointer) silentStatus
	persistentRef  func(unsafe.Pointer, *unsafe.Pointer) silentStatus
	dataLength     func(unsafe.Pointer) int
	dataBytes      func(unsafe.Pointer) *byte
	release        func(unsafe.Pointer)
}

type silentReader struct {
	api silentAPI
	mu  sync.Mutex
	// A failed restoration leaves the interaction state unknown for this process.
	interactionStateUnknown bool
}

var loadSilentReader = sync.OnceValues(bindSilentReader)

// ReadLoginSilently reads a unique generic password from the explicit path
// after verifying it is the effective user default and the only user store
// in the search list. The caller supplies the path and address.
// A search that cannot verify a unique match returns an error.
func ReadLoginSilently(path, service, account string) ([]byte, bool, error) {
	reader, err := loadSilentReader()
	if err != nil {
		return nil, false, err
	}
	return reader.read(path, service, account)
}

// HasLoginItemSilently checks an exact item's metadata without reading its password.
// Callers requiring proof of absence must corroborate an empty legacy search.
func HasLoginItemSilently(path, service, account string) (bool, error) {
	reader, err := loadSilentReader()
	if err != nil {
		return false, err
	}
	return reader.hasItem(path, service, account)
}

// ObserveLoginItemRevision reads an item's identity and modification time
// without requesting its password or accessing a different Keychain.
func ObserveLoginItemRevision(path, service, account string) (LoginItemRevision, error) {
	revision, found, err := observeLoginItem(path, service, account)
	if err == nil && !found {
		err = errLoginItemRevision
	}
	return revision, err
}

// observeLoginItem is ObserveLoginItemRevision that reports an empty search
// as not found rather than as an error.
func observeLoginItem(path, service, account string) (LoginItemRevision, bool, error) {
	reader, err := loadSilentReader()
	if err != nil {
		return LoginItemRevision{}, false, err
	}
	raw, found, err := reader.lookup(path, service, account, silentRevision)
	if err != nil || !found {
		return LoginItemRevision{}, false, err
	}
	revision, err := decodeLoginItemRevision(raw)
	return revision, err == nil, err
}

type silentReadMode uint8

const (
	silentPresence silentReadMode = iota
	silentPassword
	silentRevision
)

func (r *silentReader) hasItem(path, service, account string) (bool, error) {
	_, found, err := r.lookup(path, service, account, silentPresence)
	return found, err
}

func (r *silentReader) read(path, service, account string) ([]byte, bool, error) {
	return r.lookup(path, service, account, silentPassword)
}

func (r *silentReader) lookup(path, service, account string, mode silentReadMode) (payload []byte, found bool, err error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) >= silentMaxPath ||
		filepath.Base(path) != "login.keychain-db" || strings.IndexByte(path, 0) >= 0 ||
		!validSilentAttribute(service) || !validSilentAttribute(account) {
		return nil, false, l10n.Errorf("invalid exact Keychain address")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.interactionStateUnknown {
		return nil, false, l10n.Errorf("Keychain interaction state is unknown")
	}
	file, parent, err := silentPathIdentity(path)
	if err != nil {
		return nil, false, err
	}

	// This is the only in-process owner of the legacy Keychain interaction
	// switch. Existing interactive Keychain operations run in subprocesses.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var previous uint8
	if err := r.api.interaction(&previous); err != nil {
		return nil, false, err
	}
	if previous != 0 {
		defer func() {
			if restoreErr := r.api.setAndCheckInteraction(previous); restoreErr != nil {
				r.interactionStateUnknown = true
				clear(payload)
				payload, found = nil, false
				err = l10n.Errorf("could not restore Keychain interaction state: %w", restoreErr)
			}
		}()
		if err := r.api.setAndCheckInteraction(0); err != nil {
			return nil, false, err
		}
	}
	return r.api.lookup(path, file, parent, service, account, mode)
}

func validSilentAttribute(value string) bool {
	// Account and service are non-empty exact byte sequences with explicit lengths.
	return value != "" && uint64(len(value)) <= uint64(^uint32(0)) && strings.IndexByte(value, 0) < 0
}

func silentPathIdentity(path string) (file, parent os.FileInfo, err error) {
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil || realPath != path {
		return nil, nil, l10n.Errorf("exact Keychain path is unavailable or resolves through an alias")
	}
	file, err = os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() || !silentOwnedPath(file) {
		return nil, nil, l10n.Errorf("exact Keychain path is not a private regular file")
	}
	stat, ok := file.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return nil, nil, l10n.Errorf("exact Keychain path does not have a single link")
	}
	parent, err = os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || !silentOwnedPath(parent) {
		return nil, nil, l10n.Errorf("exact Keychain parent directory is not private")
	}
	return file, parent, nil
}

func silentOwnedPath(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0o022 == 0
}

func (api silentAPI) interaction(value *uint8) error {
	*value = 2
	if status := api.getInteraction(value); status != silentOK {
		return silentStatusError("SecKeychainGetUserInteractionAllowed", status)
	}
	if *value > 1 {
		return l10n.Errorf("invalid Keychain interaction policy")
	}
	return nil
}

func (api silentAPI) setAndCheckInteraction(want uint8) error {
	if status := api.setInteraction(want); status != silentOK {
		return silentStatusError("SecKeychainSetUserInteractionAllowed", status)
	}
	var actual uint8
	if err := api.interaction(&actual); err != nil {
		return err
	}
	if actual != want {
		return l10n.Errorf("Keychain interaction policy did not take effect")
	}
	return nil
}

func (api silentAPI) lookup(path string, file, parent os.FileInfo, service, account string, mode silentReadMode) ([]byte, bool, error) {
	if err := api.verifyLoginScope(path); err != nil {
		return nil, false, err
	}
	var store unsafe.Pointer
	status := api.open(path, &store)
	if store != nil {
		defer api.release(store)
	}
	if status != silentOK {
		return nil, false, silentStatusError("SecKeychainOpen", status)
	}
	if store == nil {
		return nil, false, l10n.Errorf("missing selected Keychain reference")
	}
	if err := api.verifyStore(store, path, file, parent); err != nil {
		return nil, false, err
	}
	payload, found, err := api.find(store, service, account, mode)
	if err != nil {
		return nil, false, err
	}
	// Recheck even after empty search: a changed or locked store is an error.
	if err := api.verifyStore(store, path, file, parent); err != nil {
		clear(payload)
		return nil, false, err
	}
	if err := api.verifyLoginScope(path); err != nil {
		clear(payload)
		return nil, false, err
	}
	// The legacy cursor can report item-not-found if database activation
	// failed, so an empty first result is insufficient evidence of absence.
	if !found && mode != silentPresence {
		return nil, false, l10n.Errorf("could not verify an exact Keychain match")
	}
	return payload, found, nil
}

func (api silentAPI) verifyLoginScope(path string) error {
	refused := l10n.Errorf("ordinary login Keychain route is unverified")
	domain := int32(-1)
	if api.getDomain(&domain) != silentOK || domain != silentUserDomain {
		return refused
	}
	if !api.keychainRefMatches(api.copyLogin, path) || !api.keychainRefMatches(api.copyDefault, path) {
		return refused
	}
	var userList, effectiveList unsafe.Pointer
	status := api.copyUserSearch(silentUserDomain, &userList)
	if userList != nil {
		defer api.release(userList)
	}
	if status != silentOK || userList == nil || api.arrayCount(userList) != 1 ||
		!api.searchEntryMatches(userList, 0, path) {
		return refused
	}
	status = api.copySearchList(&effectiveList)
	if effectiveList != nil {
		defer api.release(effectiveList)
	}
	if status != silentOK || effectiveList == nil {
		return refused
	}
	count := api.arrayCount(effectiveList)
	// The ordinary effective list can include the common System Keychain.
	// It is checked as route metadata and is never searched for passwords.
	if (count != 1 && count != 2) || !api.searchEntryMatches(effectiveList, 0, path) ||
		(count == 2 && !api.searchEntryMatches(effectiveList, 1, silentSystemKeychain)) {
		return refused
	}
	return nil
}

func (api silentAPI) keychainRefMatches(copyRef func(*unsafe.Pointer) silentStatus, path string) bool {
	var store unsafe.Pointer
	status := copyRef(&store)
	if store != nil {
		defer api.release(store)
	}
	return status == silentOK && store != nil && api.verifyPath(store, path) == nil
}

func (api silentAPI) searchEntryMatches(list unsafe.Pointer, index int, path string) bool {
	entry := api.arrayValue(list, index)
	return entry != nil && api.verifyPath(entry, path) == nil
}

func (api silentAPI) verifyPath(store unsafe.Pointer, path string) error {
	var pathBuffer [silentMaxPath]byte
	length := uint32(len(pathBuffer))
	if status := api.getPath(store, &length, &pathBuffer[0]); status != silentOK {
		return silentStatusError("SecKeychainGetPath", status)
	}
	if length != uint32(len(path)) || string(pathBuffer[:length]) != path {
		return l10n.Errorf("Keychain reference points to a different path")
	}
	return nil
}

func (api silentAPI) verifyStore(store unsafe.Pointer, path string, file, parent os.FileInfo) error {
	if err := api.verifyPath(store, path); err != nil {
		return err
	}
	current, currentParent, err := silentPathIdentity(path)
	if err != nil {
		return err
	}
	if !os.SameFile(file, current) || !os.SameFile(parent, currentParent) {
		return l10n.Errorf("selected Keychain path changed")
	}

	var flags uint32
	if status := api.getStatus(store, &flags); status != silentOK {
		return silentStatusError("SecKeychainGetStatus", status)
	}
	if flags&silentUnlocked == 0 {
		return l10n.Errorf("selected Keychain is locked")
	}
	if flags&silentReadable == 0 {
		return l10n.Errorf("selected Keychain is unreadable")
	}
	// Apple's legacy cursor can migrate old stores on lookup. Require the
	// known partition format at the modern filename before using a cursor.
	var version uint32
	if api.getVersion(store, &version) != silentOK || version != silentPartitionVersion {
		return l10n.Errorf("selected Keychain format is unverified")
	}
	return nil
}

func (api silentAPI) find(store unsafe.Pointer, service, account string, mode silentReadMode) ([]byte, bool, error) {
	serviceBytes, accountBytes := []byte(service), []byte(account)
	attrs := [...]silentAttribute{
		{silentServiceAttr, uint32(len(serviceBytes)), &serviceBytes[0]},
		{silentAccountAttr, uint32(len(accountBytes)), &accountBytes[0]},
	}
	query := silentAttributes{count: uint32(len(attrs)), attr: &attrs[0]}
	var search unsafe.Pointer
	status := api.createSearch(store, silentGenericPassword, &query, &search)
	if search != nil {
		defer api.release(search)
	}
	if status != silentOK {
		return nil, false, silentStatusError("SecKeychainSearchCreateFromAttributes", status)
	}
	if search == nil {
		return nil, false, l10n.Errorf("missing Keychain search reference")
	}

	var item, second unsafe.Pointer
	status = api.next(search, &item)
	if item != nil {
		defer api.release(item)
	}
	if err := checkSilentMatch(status, item); err != nil || item == nil {
		return nil, false, err
	}
	status = api.next(search, &second)
	if second != nil {
		defer api.release(second)
	}
	if err := checkSilentMatch(status, second); err != nil {
		return nil, false, err
	}
	if second != nil {
		return nil, false, l10n.Errorf("ambiguous exact Keychain item")
	}

	switch mode {
	case silentRevision:
		revision, err := api.copyRevision(item)
		return revision, err == nil, err
	case silentPassword:
		payload, err := api.copyPassword(item)
		return payload, err == nil, err
	default:
		return nil, true, nil
	}
}

func checkSilentMatch(status silentStatus, item unsafe.Pointer) error {
	switch {
	case status == silentOK && item != nil, status == silentItemNotFound && item == nil:
		return nil
	case status == silentOK, status == silentItemNotFound:
		return l10n.Errorf("invalid Keychain search result")
	default:
		return silentStatusError("SecKeychainSearchCopyNext", status)
	}
}

func (api silentAPI) copyRevision(item unsafe.Pointer) (raw []byte, err error) {
	const maxReferenceLength = 4096
	var ref unsafe.Pointer
	status := api.persistentRef(item, &ref)
	if ref != nil {
		defer api.release(ref)
	}
	if status != silentOK || ref == nil {
		return nil, errLoginItemRevision
	}
	length, data := api.dataLength(ref), api.dataBytes(ref)
	if length <= 0 || length > maxReferenceLength || data == nil {
		return nil, errLoginItemRevision
	}
	identity := sha256.Sum256(unsafe.Slice(data, length))
	attribute := silentAttribute{tag: silentModifiedAttr}
	list := silentAttributes{count: 1, attr: &attribute}
	status = api.copyContent(item, nil, &list, nil, nil)
	if attribute.data != nil {
		defer func() {
			if api.freeContent(&list, nil) != silentOK {
				raw, err = nil, errLoginItemRevision
			}
		}()
	}
	if status != silentOK || attribute.data == nil || (attribute.length != 15 && attribute.length != 16) {
		return nil, errLoginItemRevision
	}
	value := bytes.TrimSuffix(unsafe.Slice(attribute.data, attribute.length), []byte{0})
	if _, err := time.Parse(loginItemRevisionTime, string(value)); err != nil {
		return nil, errLoginItemRevision
	}
	return append(identity[:], value...), nil
}

func (api silentAPI) copyPassword(item unsafe.Pointer) (payload []byte, err error) {
	var length uint32
	var data unsafe.Pointer
	status := api.copyContent(item, nil, nil, &length, &data)
	if data != nil {
		defer func() {
			if status := api.freeContent(nil, data); status != silentOK {
				clear(payload)
				payload = nil
				if err == nil {
					err = silentStatusError("SecKeychainItemFreeContent", status)
				}
			}
		}()
	}
	if status != silentOK {
		return nil, silentStatusError("SecKeychainItemCopyContent", status)
	}
	if data == nil || length == 0 || length > silentMaxPayload {
		return nil, l10n.Errorf("invalid Keychain payload buffer or length")
	}
	return bytes.Clone(unsafe.Slice((*byte)(data), length)), nil
}

func silentStatusError(operation string, status silentStatus) error {
	return l10n.Errorf("Keychain %s failed (OSStatus %d)", operation, status)
}

func bindSilentReader() (*silentReader, error) {
	r := new(silentReader)
	security, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, l10n.Errorf("load Security framework for exact Keychain read")
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		_ = purego.Dlclose(security)
		return nil, l10n.Errorf("load CoreFoundation framework for exact Keychain read")
	}
	for _, binding := range []struct {
		name   string
		target any
	}{
		{"SecKeychainGetUserInteractionAllowed", &r.api.getInteraction},
		{"SecKeychainSetUserInteractionAllowed", &r.api.setInteraction},
		{"SecKeychainOpen", &r.api.open},
		{"SecKeychainGetPath", &r.api.getPath},
		{"SecKeychainGetStatus", &r.api.getStatus},
		{"SecKeychainGetKeychainVersion", &r.api.getVersion},
		{"SecKeychainGetPreferenceDomain", &r.api.getDomain},
		{"SecKeychainCopyLogin", &r.api.copyLogin},
		{"SecKeychainCopyDefault", &r.api.copyDefault},
		{"SecKeychainCopyDomainSearchList", &r.api.copyUserSearch},
		{"SecKeychainCopySearchList", &r.api.copySearchList},
		{"CFArrayGetCount", &r.api.arrayCount},
		{"CFArrayGetValueAtIndex", &r.api.arrayValue},
		{"SecKeychainSearchCreateFromAttributes", &r.api.createSearch},
		{"SecKeychainSearchCopyNext", &r.api.next},
		{"SecKeychainItemCopyContent", &r.api.copyContent},
		{"SecKeychainItemFreeContent", &r.api.freeContent},
		{"SecKeychainItemCreatePersistentReference", &r.api.persistentRef},
		{"CFDataGetLength", &r.api.dataLength},
		{"CFDataGetBytePtr", &r.api.dataBytes},
		{"CFRelease", &r.api.release},
	} {
		handle := security
		if strings.HasPrefix(binding.name, "CF") {
			handle = cf
		}
		addr, err := purego.Dlsym(handle, binding.name)
		if err != nil {
			_ = purego.Dlclose(cf)
			_ = purego.Dlclose(security)
			return nil, l10n.Errorf("bind Keychain function %s", binding.name)
		}
		purego.RegisterFunc(binding.target, addr)
	}
	// Keep the handles alive for the cached reader.
	return r, nil
}
