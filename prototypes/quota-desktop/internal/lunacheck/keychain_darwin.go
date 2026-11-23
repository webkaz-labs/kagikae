//go:build darwin && cgo

package lunacheck

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework LocalAuthentication -framework Security
#import <Foundation/Foundation.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/SecCode.h>
#import <Security/SecRequirement.h>
#import <Security/Security.h>
#import <Security/SecTask.h>
#include <stdlib.h>

static BOOL hasAppleSigningChain(void) {
	SecCodeRef code = NULL;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &code) != errSecSuccess) {
		return NO;
	}
	SecRequirementRef requirement = NULL;
	OSStatus status = SecRequirementCreateWithString(CFSTR("anchor apple generic"),
		kSecCSDefaultFlags, &requirement);
	if (status == errSecSuccess) {
		status = SecCodeCheckValidity(code, kSecCSDefaultFlags, requirement);
		CFRelease(requirement);
	}
	CFRelease(code);
	return status == errSecSuccess;
}

static NSString *registrationAccessGroup(void) {
	SecTaskRef task = SecTaskCreateFromSelf(NULL);
	if (task == NULL) {
		return nil;
	}
	CFStringRef signingID = SecTaskCopySigningIdentifier(task, NULL);
	CFTypeRef appID = SecTaskCopyValueForEntitlement(task, CFSTR("com.apple.application-identifier"), NULL);
	CFRelease(task);

	NSString *bundleID = @"dev.kagikae.quota-prototype";
	BOOL matchesSignature = signingID != NULL && CFEqual(signingID, (CFStringRef)bundleID);
	if (signingID != NULL) {
		CFRelease(signingID);
	}
	if (appID == NULL) {
		return nil;
	}
	if (!matchesSignature || CFGetTypeID(appID) != CFStringGetTypeID()) {
		CFRelease(appID);
		return nil;
	}

	NSString *group = [(NSString *)appID autorelease];
	NSString *suffix = [@"." stringByAppendingString:bundleID];
	const NSUInteger prefixLength = 10;
	if (group.length != prefixLength + suffix.length || ![[group substringFromIndex:prefixLength] isEqualToString:suffix]) {
		return nil;
	}
	NSCharacterSet *prefixChars = [NSCharacterSet characterSetWithCharactersInString:@"ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"];
	if ([[group substringToIndex:prefixLength] rangeOfCharacterFromSet:prefixChars.invertedSet].location != NSNotFound) {
		return nil;
	}
	return hasAppleSigningChain() ? group : nil;
}

static int hasRegistrationSigningIdentity(void) {
	@autoreleasepool {
		return registrationAccessGroup() != nil;
	}
}

static NSMutableDictionary *registrationQuery(const char *service, const char *account) {
	NSString *group = registrationAccessGroup();
	if (group == nil) {
		return nil;
	}
	LAContext *context = [[[LAContext alloc] init] autorelease];
	if (context == nil) {
		return nil;
	}
	context.interactionNotAllowed = YES;
	return [NSMutableDictionary dictionaryWithDictionary:@{
		(id)kSecClass: (id)kSecClassGenericPassword,
		(id)kSecAttrService: [NSString stringWithUTF8String:service],
		(id)kSecAttrAccount: [NSString stringWithUTF8String:account],
		(id)kSecAttrAccessGroup: group,
		(id)kSecUseDataProtectionKeychain: @YES,
		(id)kSecAttrSynchronizable: @NO,
		(id)kSecUseAuthenticationContext: context,
	}];
}

static OSStatus addRegistration(const char *service, const char *account, const void *bytes, size_t length) {
	@autoreleasepool {
		NSMutableDictionary *query = registrationQuery(service, account);
		if (query == nil) {
			return errSecNotAvailable;
		}
		query[(id)kSecAttrAccessible] = (id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly;
		query[(id)kSecValueData] = [NSData dataWithBytes:bytes length:length];
		return SecItemAdd((CFDictionaryRef)query, NULL);
	}
}

static CFDataRef loadRegistration(const char *service, const char *account) {
	@autoreleasepool {
		NSMutableDictionary *query = registrationQuery(service, account);
		if (query == nil) {
			return NULL;
		}
		query[(id)kSecMatchLimit] = (id)kSecMatchLimitOne;
		query[(id)kSecReturnData] = @YES;
		CFTypeRef result = NULL;
		OSStatus status = SecItemCopyMatching((CFDictionaryRef)query, &result);
		if (result != NULL && status == errSecSuccess && CFGetTypeID(result) == CFDataGetTypeID()) {
			return (CFDataRef)result;
		}
		if (result != NULL) {
			CFRelease(result);
		}
		return NULL;
	}
}

static void releaseRegistration(CFDataRef data) {
	CFRelease(data);
}

static OSStatus removeRegistration(const char *service, const char *account) {
	@autoreleasepool {
		NSMutableDictionary *query = registrationQuery(service, account);
		if (query == nil) {
			return errSecNotAvailable;
		}
		return SecItemDelete((CFDictionaryRef)query);
	}
}

#ifdef KAGIKAE_LUNA_KEYCHAIN_TRIAL
int lunaTrialRegistrationAbsent(const char *service, const char *account) {
	@autoreleasepool {
		NSMutableDictionary *query = registrationQuery(service, account);
		if (query == nil) {
			return 0;
		}
		return SecItemCopyMatching((CFDictionaryRef)query, NULL) == errSecItemNotFound;
	}
}
#endif
*/
import "C"

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unsafe"
)

type nativeRegistrationKeychain struct{}

func (nativeRegistrationKeychain) hasSigningIdentity() bool {
	return C.hasRegistrationSigningIdentity() != 0
}

func (nativeRegistrationKeychain) add(account string, payload []byte) error {
	if !validKeychainAccount(account) || len(payload) == 0 || len(payload) > maxRegistrationRecordBytes {
		return errRegistrationStorage
	}
	service := C.CString(registrationKeychainService)
	defer C.free(unsafe.Pointer(service))
	identifier := C.CString(account)
	defer C.free(unsafe.Pointer(identifier))
	if C.addRegistration(service, identifier, unsafe.Pointer(&payload[0]), C.size_t(len(payload))) != C.errSecSuccess {
		return errRegistrationStorage
	}
	return nil
}

func (nativeRegistrationKeychain) load(account string) ([]byte, error) {
	if !validKeychainAccount(account) {
		return nil, errRegistrationStorage
	}
	service := C.CString(registrationKeychainService)
	defer C.free(unsafe.Pointer(service))
	identifier := C.CString(account)
	defer C.free(unsafe.Pointer(identifier))
	data := C.loadRegistration(service, identifier)
	if data == 0 {
		return nil, errRegistrationStorage
	}
	defer C.releaseRegistration(data)
	length := C.CFDataGetLength(data)
	if length <= 0 || length > maxRegistrationRecordBytes {
		return nil, errRegistrationStorage
	}
	bytes := C.CFDataGetBytePtr(data)
	if bytes == nil {
		return nil, errRegistrationStorage
	}
	return C.GoBytes(unsafe.Pointer(bytes), C.int(length)), nil
}

func (nativeRegistrationKeychain) remove(account string) error {
	if !validKeychainAccount(account) {
		return errRegistrationStorage
	}
	service := C.CString(registrationKeychainService)
	defer C.free(unsafe.Pointer(service))
	identifier := C.CString(account)
	defer C.free(unsafe.Pointer(identifier))
	status := C.removeRegistration(service, identifier)
	if status != C.errSecSuccess && status != C.errSecItemNotFound {
		return errRegistrationStorage
	}
	return nil
}

func validKeychainAccount(account string) bool {
	if len(account) != hex.EncodedLen(sha256.Size) || account != strings.ToLower(account) {
		return false
	}
	var hash [sha256.Size]byte
	_, err := hex.Decode(hash[:], []byte(account))
	return err == nil
}
