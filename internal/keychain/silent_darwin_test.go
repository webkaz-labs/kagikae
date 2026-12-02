package keychain

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

func TestSilentKeychainRead(t *testing.T) {
	tests := []struct {
		name          string
		change        func(*silentFixture)
		want          string
		readsPassword bool
		metadataOnly  bool
		metadataFound bool
	}{
		{name: "unique item returns an owned copy", readsPassword: true},
		{name: "metadata checks without copying", metadataOnly: true, metadataFound: true},
		{name: "empty metadata search", metadataOnly: true, change: func(f *silentFixture) { f.matches = nil }},
		{name: "ambiguous metadata search", metadataOnly: true, change: func(f *silentFixture) { f.matches = []silentStatus{silentOK, silentOK} }, want: "ambiguous"},
		{name: "already silent", change: func(f *silentFixture) { f.policy = 0 }, readsPassword: true},
		{name: "empty result may hide activation failure", change: func(f *silentFixture) { f.matches = nil }, want: "could not verify an exact Keychain match"},
		{name: "open store not found", change: func(f *silentFixture) { f.openStatus = -25294 }, want: "-25294"},
		{name: "open item not found is a store error", change: func(f *silentFixture) { f.openStatus = silentItemNotFound }, want: "-25300"},
		{name: "open returns null", change: func(f *silentFixture) { f.nullStore = true }, want: "missing selected"},
		{name: "wrong Keychain ref", change: func(f *silentFixture) { f.nativePath = "/other.keychain-db" }, want: "different path"},
		{name: "oversize path result", change: func(f *silentFixture) { f.pathLength = ^uint32(0) }, want: "different path"},
		{name: "locked before lookup", change: func(f *silentFixture) { f.storeFlags[0] = silentReadable }, want: "locked"},
		{name: "unreadable before lookup", change: func(f *silentFixture) { f.storeFlags[0] = silentUnlocked }, want: "unreadable"},
		{name: "old format at modern path", change: func(f *silentFixture) { f.version = 0x100 }, want: "format is unverified"},
		{name: "format cannot be read", change: func(f *silentFixture) { f.versionStatus = -50 }, want: "format is unverified"},
		{name: "store status failure", change: func(f *silentFixture) { f.storeStatus = silentItemNotFound }, want: "-25300"},
		{name: "store locks during empty search", change: func(f *silentFixture) {
			f.matches = nil
			f.storeFlags[1] = silentReadable
		}, want: "locked"},
		{name: "store becomes unreadable after copy", change: func(f *silentFixture) {
			f.storeFlags[1] = silentUnlocked
		}, want: "unreadable", readsPassword: true},
		{name: "search creation failure", change: func(f *silentFixture) { f.searchStatus = silentItemNotFound }, want: "-25300"},
		{name: "search denied", change: func(f *silentFixture) { f.matches = []silentStatus{-25293} }, want: "-25293"},
		{name: "second match is ambiguous", change: func(f *silentFixture) { f.matches = []silentStatus{silentOK, silentOK} }, want: "ambiguous"},
		{name: "second match cannot be determined", change: func(f *silentFixture) { f.matches = []silentStatus{silentOK, -25308} }, want: "-25308"},
		{name: "successful search with null item", change: func(f *silentFixture) { f.nullItem = true }, want: "invalid Keychain search"},
		{name: "absence with non-null item", change: func(f *silentFixture) { f.absentWithRef = true }, want: "invalid Keychain search"},
		{name: "copy requires interaction", change: func(f *silentFixture) { f.copyStatus = -25315 }, want: "-25315", readsPassword: true},
		{name: "copy disallows interaction", change: func(f *silentFixture) { f.copyStatus = -25308 }, want: "-25308", readsPassword: true},
		{name: "copy denied", change: func(f *silentFixture) { f.copyStatus = -25293 }, want: "-25293", readsPassword: true},
		{name: "item disappears after enumeration", change: func(f *silentFixture) { f.copyStatus = silentItemNotFound }, want: "-25300", readsPassword: true},
		{name: "oversize length", change: func(f *silentFixture) { f.length = silentMaxPayload + 1 }, want: "invalid Keychain payload", readsPassword: true},
		{name: "zero length", change: func(f *silentFixture) { f.length = 0 }, want: "invalid Keychain payload", readsPassword: true},
		{name: "null buffer", change: func(f *silentFixture) { f.nullData = true }, want: "invalid Keychain payload", readsPassword: true},
		{name: "native free fails", change: func(f *silentFixture) { f.freeStatus = -50 }, want: "SecKeychainItemFreeContent", readsPassword: true},
		{name: "read policy fails", change: func(f *silentFixture) { f.getPolicyStatus = -50 }, want: "SecKeychainGetUserInteractionAllowed"},
		{name: "invalid policy result", change: func(f *silentFixture) { f.policy = 2 }, want: "invalid Keychain interaction"},
		{name: "disable fails after setting", change: func(f *silentFixture) { f.disableStatus = -50 }, want: "SecKeychainSetUserInteractionAllowed"},
		{name: "disable is ignored", change: func(f *silentFixture) { f.ignoreDisable = true }, want: "did not take effect"},
		{name: "restore fails after a successful copy", change: func(f *silentFixture) { f.restoreStatus = -50 }, want: "restore Keychain", readsPassword: true},
		{name: "restore fails after absence", change: func(f *silentFixture) {
			f.matches = nil
			f.restoreStatus = -50
		}, want: "restore Keychain"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := silentFixturePath(t)
			f := &silentFixture{
				policy:     1,
				nativePath: path,
				loginPath:  path,
				matches:    []silentStatus{silentOK},
				version:    silentPartitionVersion,
				storeFlags: [2]uint32{silentUnlocked | silentReadable, silentUnlocked | silentReadable},
				data:       []byte("dummy\x00\n"),
				length:     uint32(len("dummy\x00\n")),
			}
			if test.change != nil {
				test.change(f)
			}
			initialPolicy := f.policy
			r := &silentReader{api: f.api(t)}
			var payload []byte
			var found bool
			var err error
			if test.metadataOnly {
				found, err = r.hasItem(path, "service-é", "side")
			} else {
				payload, found, err = r.read(path, "service-é", "side")
			}
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) || payload != nil || found {
					t.Fatalf("expected %q without a result, found=%v err=%v", test.want, found, err)
				}
				if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "service-é") ||
					strings.Contains(err.Error(), "dummy") {
					t.Fatal("error exposed a lookup input or payload")
				}
			} else if test.metadataOnly {
				if found != test.metadataFound || err != nil || payload != nil {
					t.Fatalf("unexpected metadata result: found=%v err=%v", found, err)
				}
			} else {
				if !found || err != nil || !slices.Equal(payload, []byte("dummy\x00\n")) {
					t.Fatalf("expected an owned copy preserving the exact bytes, found=%v err=%v", found, err)
				}
			}

			if f.copied != test.readsPassword || f.freed != (f.copied && !f.nullData) || len(f.refs) != 0 {
				t.Fatalf("incorrect native resource handling, copied=%v freed=%v refs left=%d", f.copied, f.freed, len(f.refs))
			}
			if f.restoreStatus == silentOK && f.policy != initialPolicy {
				t.Fatal("original interaction policy was not restored")
			}
			if f.restoreStatus != silentOK {
				if _, _, err := r.read(path, "service-é", "side"); err == nil || !strings.Contains(err.Error(), "state is unknown") {
					t.Fatal("reader reused an unknown interaction policy")
				}
			}
		})
	}
}

func TestSilentKeychainRevisionUsesOnlyAttributes(t *testing.T) {
	path := silentFixturePath(t)
	for _, date := range []string{"20261130123000Z", "20261130123000Z\x00", "20261130123000X"} {
		f := &silentFixture{
			policy: 1, nativePath: path, loginPath: path, matches: []silentStatus{silentOK},
			version: silentPartitionVersion, storeFlags: [2]uint32{silentUnlocked | silentReadable, silentUnlocked | silentReadable},
		}
		api := f.api(t)
		refBytes, dateBytes := []byte("fixture-reference"), []byte(date)
		ref := unsafe.Pointer(new(byte))
		api.persistentRef = func(item unsafe.Pointer, out *unsafe.Pointer) silentStatus {
			if f.refs[item] != "item" {
				t.Fatal("persistent reference was requested for a different item")
			}
			f.refs[ref] = "data"
			*out = ref
			return silentOK
		}
		api.dataLength = func(unsafe.Pointer) int { return len(refBytes) }
		api.dataBytes = func(unsafe.Pointer) *byte { return &refBytes[0] }
		api.copyContent = func(item unsafe.Pointer, _ *uint32, attrs *silentAttributes, length *uint32, password *unsafe.Pointer) silentStatus {
			if f.refs[item] != "item" || length != nil || password != nil || attrs == nil ||
				attrs.count != 1 || attrs.attr.tag != silentModifiedAttr {
				t.Fatal("Keychain lookup did not limit itself to the modification date")
			}
			attrs.attr.length = uint32(len(dateBytes))
			attrs.attr.data = &dateBytes[0]
			return silentOK
		}
		freed := false
		api.freeContent = func(attrs *silentAttributes, password unsafe.Pointer) silentStatus {
			if password != nil || attrs.attr.data != &dateBytes[0] {
				t.Fatal("wrong Keychain attribute release")
			}
			freed = true
			return silentOK
		}
		reader := &silentReader{api: api}
		raw, found, err := reader.lookup(path, "service-é", "side", silentRevision)
		if strings.HasSuffix(date, "X") {
			if err == nil || found || raw != nil {
				t.Fatal("invalid item modification date accepted")
			}
		} else {
			if err != nil || !found {
				t.Fatalf("could not observe revision: %v", err)
			}
			got, err := decodeLoginItemRevision(raw)
			want := LoginItemRevision{sha256.Sum256(refBytes), time.Date(2026, 11, 30, 12, 30, 0, 0, time.UTC)}
			if err != nil || got != want {
				t.Fatalf("wrong revision identity or time: %v", err)
			}
		}
		if !freed || len(f.refs) != 0 || f.policy != 1 {
			t.Fatal("the revision lookup did not restore or release resources")
		}
	}
}

func TestSilentKeychainRefusesUnverifiedPaths(t *testing.T) {
	path := silentFixturePath(t)
	extra := filepath.Join(filepath.Dir(path), "extra")
	if err := os.Mkdir(extra, 0o700); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(extra, "login.keychain-db")
	alias := filepath.Join(extra, "alias", "login.keychain-db")
	if err := os.Symlink(filepath.Dir(path), filepath.Dir(alias)); err != nil {
		t.Fatal(err)
	}
	r := &silentReader{} // Any native call would panic.
	for _, address := range [][3]string{
		{"", "service", "side"},
		{"relative.keychain-db", "service", "side"},
		{filepath.Dir(path) + "/./exact.keychain-db", "service", "side"},
		{filepath.Join(filepath.Dir(path), "missing.keychain-db"), "service", "side"},
		{filepath.Dir(path), "service", "side"},
		{path + "\x00", "service", "side"},
		{path, "", "side"},
		{path, "service", ""},
		{path, "service\x00other", "side"},
		{path, "service", "side\x00other"},
		{alias, "service", "side"},
	} {
		if payload, found, err := r.read(address[0], address[1], address[2]); err == nil || found || payload != nil {
			t.Fatal("unverified exact Keychain address accepted")
		}
	}
	if err := os.Link(path, hardLink); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.read(path, "service", "side"); err == nil {
		t.Fatal("multiply-linked store accepted")
	}
}

func TestSilentKeychainPathReplacement(t *testing.T) {
	path := silentFixturePath(t)
	f := &silentFixture{
		nativePath: path,
		loginPath:  path,
		version:    silentPartitionVersion,
		storeFlags: [2]uint32{silentUnlocked | silentReadable, silentUnlocked | silentReadable},
	}
	api := f.api(t)
	next := api.next
	api.next = func(search unsafe.Pointer, out *unsafe.Pointer) silentStatus {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return next(search, out)
	}
	r := &silentReader{api: api}
	if payload, found, err := r.read(path, "service-é", "side"); err == nil ||
		!strings.Contains(err.Error(), "selected Keychain path changed") || found || payload != nil {
		t.Fatal("replacement store was interpreted as confirmed absence")
	}
}

func TestSilentLoginKeychainScope(t *testing.T) {
	for _, tc := range []struct {
		name              string
		domain            int32
		defaultMismatch   bool
		loginMismatch     bool
		effectiveExtras   []string
		userExtra         bool
		emptyScope        bool
		searchMismatch    bool
		defaultDenied     bool
		changeAfterSearch bool
		wantOpen          bool
		wantFound         bool
	}{
		{name: "ordinary login route", wantOpen: true, wantFound: true},
		{name: "ordinary login with common System Keychain", effectiveExtras: []string{"/Library/Keychains/System.keychain"}, wantOpen: true, wantFound: true},
		{name: "system domain", domain: 1},
		{name: "default mismatch", defaultMismatch: true},
		{name: "designated login mismatch", loginMismatch: true},
		{name: "default denied", defaultDenied: true},
		{name: "empty scope", emptyScope: true},
		{name: "additional user search store", userExtra: true},
		{name: "additional effective search store", effectiveExtras: []string{"/other.keychain-db"}},
		{name: "search scope mismatch", searchMismatch: true},
		{name: "route changes during read", changeAfterSearch: true, wantOpen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := silentFixturePath(t)
			f := &silentFixture{
				policy:     1,
				nativePath: path,
				loginPath:  path,
				matches:    []silentStatus{silentOK},
				version:    silentPartitionVersion,
				storeFlags: [2]uint32{silentUnlocked | silentReadable, silentUnlocked | silentReadable},
				data:       []byte("dummy"),
				length:     uint32(len("dummy")),
			}
			api := f.api(t)
			opened := false
			f.domain = tc.domain
			if tc.defaultDenied {
				api.copyDefault = func(*unsafe.Pointer) silentStatus {
					return -25293
				}
			}
			if tc.defaultMismatch {
				f.defaultPath = "/other.keychain-db"
			}
			if tc.loginMismatch {
				f.designatedLogin = "/other.keychain-db"
			}
			if tc.searchMismatch {
				f.userSearch = []string{"/other.keychain-db"}
			}
			if tc.userExtra {
				f.userSearch = []string{path, "/other.keychain-db"}
			}
			if tc.emptyScope {
				f.userSearch = []string{}
			}
			f.effectiveSearch = append([]string{path}, tc.effectiveExtras...)
			if tc.changeAfterSearch {
				copyContent := api.copyContent
				api.copyContent = func(item unsafe.Pointer, kind *uint32, attrs *silentAttributes, size *uint32, data *unsafe.Pointer) silentStatus {
					f.defaultPath = "/other.keychain-db"
					return copyContent(item, kind, attrs, size, data)
				}
			}
			open := api.open
			api.open = func(path string, out *unsafe.Pointer) silentStatus {
				opened = true
				return open(path, out)
			}
			r := &silentReader{api: api}
			raw, found, err := r.read(path, "service-é", "side")
			if opened != tc.wantOpen || found != tc.wantFound || (err == nil) != tc.wantFound ||
				(!found && raw != nil) || f.policy != 1 || len(f.refs) != 0 {
				t.Fatalf("route outcome: opened=%t found=%t err=%v policy=%d refs=%d", opened, found, err, f.policy, len(f.refs))
			}
		})
	}
}

func silentFixturePath(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "login.keychain-db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type silentFixture struct {
	nativePath                                                  string
	loginPath, defaultPath, designatedLogin                     string
	userSearch, effectiveSearch                                 []string
	domain                                                      int32
	version                                                     uint32
	versionStatus                                               silentStatus
	policy                                                      uint8
	storeFlags                                                  [2]uint32
	pathLength, length                                          uint32
	data                                                        []byte
	matches                                                     []silentStatus
	openStatus, storeStatus, searchStatus, copyStatus           silentStatus
	freeStatus, getPolicyStatus, disableStatus, restoreStatus   silentStatus
	nullStore, nullItem, nullData, absentWithRef, ignoreDisable bool
	copied, freed                                               bool
	refs                                                        map[unsafe.Pointer]string
}

func (f *silentFixture) api(t *testing.T) silentAPI {
	t.Helper()
	f.refs = make(map[unsafe.Pointer]string)
	ref := func(kind string) unsafe.Pointer {
		p := unsafe.Pointer(new(byte))
		f.refs[p] = kind
		return p
	}
	require := func(p unsafe.Pointer, kind string) {
		t.Helper()
		if f.policy != 0 || f.refs[p] != kind {
			t.Fatalf("native %s call lacked a verified reference or silent policy", kind)
		}
	}
	var lookups, statusCalls int
	entries := make(map[unsafe.Pointer][]unsafe.Pointer)
	paths := make(map[unsafe.Pointer]string)
	copyRef := func(kind, path string, out *unsafe.Pointer) silentStatus {
		*out = ref(kind)
		if path == "" {
			path = f.loginPath
		}
		paths[*out] = path
		return silentOK
	}
	getList := func(names []string, out *unsafe.Pointer) silentStatus {
		if names == nil {
			names = []string{f.loginPath}
		}
		*out = ref("list")
		for _, name := range names {
			p := ref("entry")
			paths[p] = name
			entries[*out] = append(entries[*out], p)
		}
		return silentOK
	}
	return silentAPI{
		getInteraction: func(out *uint8) silentStatus {
			*out = f.policy
			return f.getPolicyStatus
		},
		setInteraction: func(value uint8) silentStatus {
			if value == 0 && f.ignoreDisable {
				return silentOK
			}
			if value == 0 {
				f.policy = value
				return f.disableStatus
			}
			if f.restoreStatus == silentOK {
				f.policy = value
			}
			return f.restoreStatus
		},
		open: func(path string, out *unsafe.Pointer) silentStatus {
			if f.policy != 0 || path == "" {
				t.Fatal("Keychain open was not explicitly scoped and silent")
			}
			if !f.nullStore {
				*out = ref("store")
			}
			return f.openStatus
		},
		getPath: func(store unsafe.Pointer, size *uint32, out *byte) silentStatus {
			if f.policy != 0 || f.refs[store] == "" {
				t.Fatal("path was read without a native reference and silent policy")
			}
			path := f.nativePath
			if f.refs[store] != "store" {
				path = paths[store]
			}
			copy(unsafe.Slice(out, *size), path)
			*size = uint32(len(path))
			if f.refs[store] == "store" && f.pathLength != 0 {
				*size = f.pathLength
			}
			return silentOK
		},
		getStatus: func(store unsafe.Pointer, flags *uint32) silentStatus {
			require(store, "store")
			*flags = f.storeFlags[statusCalls]
			statusCalls++
			return f.storeStatus
		},
		getVersion: func(store unsafe.Pointer, version *uint32) silentStatus {
			require(store, "store")
			*version = f.version
			return f.versionStatus
		},
		getDomain: func(out *int32) silentStatus {
			if f.policy != 0 {
				t.Fatal("routing metadata was read with interaction enabled")
			}
			*out = f.domain
			return silentOK
		},
		copyDefault: func(out *unsafe.Pointer) silentStatus {
			return copyRef("default", f.defaultPath, out)
		},
		copyLogin: func(out *unsafe.Pointer) silentStatus {
			return copyRef("login", f.designatedLogin, out)
		},
		copyUserSearch: func(domain int32, list *unsafe.Pointer) silentStatus {
			if domain != silentUserDomain {
				t.Fatal("search list was not scoped to user preferences")
			}
			return getList(f.userSearch, list)
		},
		copySearchList: func(list *unsafe.Pointer) silentStatus {
			return getList(f.effectiveSearch, list)
		},
		arrayCount: func(list unsafe.Pointer) int {
			require(list, "list")
			return len(entries[list])
		},
		arrayValue: func(list unsafe.Pointer, index int) unsafe.Pointer {
			require(list, "list")
			return entries[list][index]
		},
		createSearch: func(store unsafe.Pointer, kind uint32, list *silentAttributes, out *unsafe.Pointer) silentStatus {
			require(store, "store")
			if list == nil || list.count != 2 || kind != silentGenericPassword {
				t.Fatal("query needs two exact attributes and the generic-password class")
			}
			attrs := unsafe.Slice(list.attr, list.count)
			if attrs[0].tag != silentServiceAttr || string(unsafe.Slice(attrs[0].data, attrs[0].length)) != "service-é" ||
				attrs[1].tag != silentAccountAttr || string(unsafe.Slice(attrs[1].data, attrs[1].length)) != "side" {
				t.Fatal("incorrect exact Keychain attributes")
			}
			*out = ref("search")
			return f.searchStatus
		},
		next: func(search unsafe.Pointer, out *unsafe.Pointer) silentStatus {
			require(search, "search")
			if lookups >= len(f.matches) {
				if f.absentWithRef {
					*out = ref("item")
				}
				return silentItemNotFound
			}
			status := f.matches[lookups]
			lookups++
			if status == silentOK && !f.nullItem {
				*out = ref("item")
			}
			return status
		},
		copyContent: func(item unsafe.Pointer, _ *uint32, _ *silentAttributes, size *uint32, out *unsafe.Pointer) silentStatus {
			require(item, "item")
			f.copied = true
			if !f.nullData {
				*out = unsafe.Pointer(&f.data[0])
			}
			*size = f.length
			return f.copyStatus
		},
		freeContent: func(_ *silentAttributes, data unsafe.Pointer) silentStatus {
			if f.policy != 0 || data != unsafe.Pointer(&f.data[0]) || f.freed {
				t.Fatal("incorrect native buffer release")
			}
			f.freed = true
			clear(f.data)
			return f.freeStatus
		},
		release: func(p unsafe.Pointer) {
			if f.policy != 0 || f.refs[p] == "" {
				t.Fatal("incorrect native reference release")
			}
			delete(f.refs, p)
			for _, item := range entries[p] {
				delete(f.refs, item)
				delete(paths, item)
			}
			delete(entries, p)
			delete(paths, p)
		},
	}
}

func TestSilentKeychainABI(t *testing.T) {
	// Bind the production signatures, then exercise the FFI only with a static
	// Security error string and CoreFoundation. No Keychain API is invoked.
	reader, err := loadSilentReader()
	if err != nil {
		t.Fatal(err)
	}
	handle, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := purego.Dlclose(handle); err != nil {
			t.Error(err)
		}
	}()
	addr, err := purego.Dlsym(handle, "SecCopyErrorMessageString")
	if err != nil {
		t.Fatal(err)
	}
	var copyError func(silentStatus, unsafe.Pointer) unsafe.Pointer
	purego.RegisterFunc(&copyError, addr)
	msg := copyError(-25308, nil)
	if msg == nil {
		t.Fatal(errors.New("Security error string ABI returned nil"))
	}
	reader.api.release(msg)
}
