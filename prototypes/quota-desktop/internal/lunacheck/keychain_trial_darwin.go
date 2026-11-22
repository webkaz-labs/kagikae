//go:build darwin && cgo && luna_keychain_trial

package lunacheck

/*
#cgo CFLAGS: -DKAGIKAE_LUNA_KEYCHAIN_TRIAL
#include <stdlib.h>
int lunaTrialRegistrationAbsent(const char *service, const char *account, _Bool deleteFirst);
*/
import "C"

import "unsafe"

func registrationTrialItemAbsent(account string, deleteFirst bool) bool {
	if !validKeychainAccount(account) {
		return false
	}
	service := C.CString(registrationKeychainService)
	defer C.free(unsafe.Pointer(service))
	identifier := C.CString(account)
	defer C.free(unsafe.Pointer(identifier))
	return C.lunaTrialRegistrationAbsent(service, identifier, C._Bool(deleteFirst)) != 0
}
