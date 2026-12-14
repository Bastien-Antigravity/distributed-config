package main

// =============================================================================
// ESSENTIAL PROCESS:
// CGO entrypoint compiling into the shared library libdistconf (so/dylib),
// exposing a stable C ABI for polyglot consumers (Python, Rust, C++, VBA).
//
// DATA FLOW:
// 1. Input: C strings, handle IDs (uintptr_t), and JSON payloads from FFI callers.
// 2. Logic: Translates C calls to Go src/cgo_bridge functions; manages callback lifecycles.
// 3. Output: C-compatible return values (strings, int error codes) and asynchronous C callbacks.
//
// KEY PARAMETERS:
// - handle: Safe handle identifier referencing an active configuration session.
// - profile: String parameter selecting initial configuration profile.
// =============================================================================

/*
#include <stdlib.h>
#include <stdint.h>
#include <string.h>

#ifndef HELPERS_H
#define HELPERS_H

// Standardized Error Codes
#define DISTCONF_SUCCESS                0
#define DISTCONF_ERR_GENERIC            1
#define DISTCONF_ERR_INVALID_HANDLE      2
#define DISTCONF_ERR_KEY_NOT_FOUND       3
#define DISTCONF_ERR_VALIDATION_FAILED   4
#define DISTCONF_ERR_NETWORK_FAILURE     5
#define DISTCONF_ERR_DECRYPTION_FAILED   6
#define DISTCONF_ERR_INVALID_INPUT       7

#ifdef __cplusplus
extern "C" {
#endif
void set_last_error(int code, const char* err);
const char* get_last_error(void);
int get_last_error_code(void);
#ifdef __cplusplus
}
#endif

#endif

// Define the callback type for C
typedef void (*config_update_cb)(uintptr_t handle, const char* json_data);

// Helper to safely execute a C callback from Go
static inline void call_config_update_cb(config_update_cb cb, uintptr_t handle, const char* json_data) {
    if (cb != NULL) {
        cb(handle, json_data);
    }
}
*/
import "C"

import (
	"encoding/json"
	"strings"
	"unsafe"

	"github.com/Bastien-Antigravity/distributed-config/src/cgo_bridge"
)

func main() {}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

func mapErrorCode(err error) C.int {
	if err == nil {
		return C.DISTCONF_SUCCESS
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found"):
		return C.DISTCONF_ERR_KEY_NOT_FOUND
	case strings.Contains(msg, "invalid handle"):
		return C.DISTCONF_ERR_INVALID_HANDLE
	case strings.Contains(msg, "validation failed"):
		return C.DISTCONF_ERR_VALIDATION_FAILED
	case strings.Contains(msg, "network") || strings.Contains(msg, "connection"):
		return C.DISTCONF_ERR_NETWORK_FAILURE
	case strings.Contains(msg, "decryption"):
		return C.DISTCONF_ERR_DECRYPTION_FAILED
	default:
		return C.DISTCONF_ERR_GENERIC
	}
}

func setLastError(code C.int, msg string) {
	if code == C.DISTCONF_SUCCESS {
		C.set_last_error(code, nil)
	} else {
		cStr := C.CString(msg)
		defer C.free(unsafe.Pointer(cStr))
		C.set_last_error(code, cStr)
	}
}

// -------------------------------------------------------------------------

//export DistConf_FreeString
func DistConf_FreeString(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

//export DistConf_New
func DistConf_New(profile *C.char) uintptr {
	handle, err := cgo_bridge.NewE(C.GoString(profile))
	if err != nil || handle == 0 {
		if err != nil {
			setLastError(mapErrorCode(err), err.Error())
		} else {
			setLastError(C.DISTCONF_ERR_GENERIC, "failed to initialize configuration")
		}
		return 0
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return handle
}

//export DistConf_Close
func DistConf_Close(handle uintptr) {
	cgo_bridge.Close(handle)
	setLastError(C.DISTCONF_SUCCESS, "")
}

//export DistConf_Get
func DistConf_Get(handle uintptr, section, key *C.char) *C.char {
	val := cgo_bridge.Get(handle, C.GoString(section), C.GoString(key))
	if val == "" {
		setLastError(C.DISTCONF_ERR_KEY_NOT_FOUND, "key not found")
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(val)
}

//export DistConf_Set
func DistConf_Set(handle uintptr, section, key, value *C.char) int {
	if err := cgo_bridge.Set(handle, C.GoString(section), C.GoString(key), C.GoString(value)); err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return 0
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return 1
}

//export DistConf_Sync
func DistConf_Sync(handle uintptr) int {
	if err := cgo_bridge.Sync(handle); err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return 0
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return 1
}

//export DistConf_GetAddress
func DistConf_GetAddress(handle uintptr, capability *C.char) *C.char {
	addr, err := cgo_bridge.GetAddress(handle, C.GoString(capability))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(addr)
}

//export DistConf_GetGRPCAddress
func DistConf_GetGRPCAddress(handle uintptr, capability *C.char) *C.char {
	addr, err := cgo_bridge.GetGRPCAddress(handle, C.GoString(capability))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(addr)
}

//export DistConf_GetRESTAddress
func DistConf_GetRESTAddress(handle uintptr, capability *C.char) *C.char {
	addr, err := cgo_bridge.GetRESTAddress(handle, C.GoString(capability))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(addr)
}

//export DistConf_GetCapability
func DistConf_GetCapability(handle uintptr, capability *C.char) *C.char {
	val, err := cgo_bridge.GetCapability(handle, C.GoString(capability))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(val)
}

//export DistConf_GetFullConfig
func DistConf_GetFullConfig(handle uintptr) *C.char {
	val, err := cgo_bridge.GetFullConfig(handle)
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(val)
}

//export DistConf_GetLastError
func DistConf_GetLastError() *C.char {
	return (*C.char)(unsafe.Pointer(C.get_last_error()))
}

//export DistConf_GetLastErrorCode
func DistConf_GetLastErrorCode() int {
	return int(C.get_last_error_code())
}

//export DistConf_Decrypt
func DistConf_Decrypt(handle uintptr, ciphertext *C.char) *C.char {
	if handle != 0 && !cgo_bridge.IsValid(handle) {
		setLastError(C.DISTCONF_ERR_INVALID_HANDLE, "invalid handle")
		return nil
	}
	decrypted, err := cgo_bridge.DecryptForHandle(handle, C.GoString(ciphertext))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(decrypted)
}

//export DistConf_IsValid
func DistConf_IsValid(handle uintptr) int {
	if ok := cgo_bridge.IsValid(handle); ok {
		setLastError(C.DISTCONF_SUCCESS, "")
		return 1
	}
	setLastError(C.DISTCONF_ERR_INVALID_HANDLE, "invalid handle")
	return 0
}

//export DistConf_ApplyFileOverride
func DistConf_ApplyFileOverride(handle uintptr, filename *C.char) *C.char {
	localJSON, err := cgo_bridge.ApplyFileOverride(handle, C.GoString(filename))
	if err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return nil
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return C.CString(localJSON)
}

//export DistConf_ValidateMandatoryServices
func DistConf_ValidateMandatoryServices(handle uintptr) int {
	if err := cgo_bridge.ValidateMandatoryServices(handle); err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return 0
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return 1
}

//export DistConf_ShareConfig
func DistConf_ShareConfig(handle uintptr, jsonData *C.char) int {
	if err := cgo_bridge.ShareConfig(handle, C.GoString(jsonData)); err != nil {
		setLastError(mapErrorCode(err), err.Error())
		return 0
	}
	setLastError(C.DISTCONF_SUCCESS, "")
	return 1
}

// -------------------------------------------------------------------------
// CALLBACKS
// -------------------------------------------------------------------------

//export DistConf_OnLiveConfUpdate
func DistConf_OnLiveConfUpdate(handle uintptr, cb C.config_update_cb) {
	session, err := cgo_bridge.AcquireSession(handle)
	if err != nil {
		setLastError(C.DISTCONF_ERR_INVALID_HANDLE, "invalid handle")
		return
	}
	defer cgo_bridge.ReleaseSession(session)

	setLastError(C.DISTCONF_SUCCESS, "")
	session.Config.OnLiveConfUpdate(func(update map[string]map[string]string) {
		jsonData, err := json.Marshal(update)
		if err != nil {
			return
		}

		cStr := C.CString(string(jsonData))
		C.call_config_update_cb(cb, C.uintptr_t(handle), cStr)
		C.free(unsafe.Pointer(cStr))
	})
}

//export DistConf_OnRegistryUpdate
func DistConf_OnRegistryUpdate(handle uintptr, cb C.config_update_cb) {
	session, err := cgo_bridge.AcquireSession(handle)
	if err != nil {
		setLastError(C.DISTCONF_ERR_INVALID_HANDLE, "invalid handle")
		return
	}
	defer cgo_bridge.ReleaseSession(session)

	setLastError(C.DISTCONF_SUCCESS, "")
	session.Config.OnRegistryUpdate(func(registry map[string][]string) {
		jsonData, err := json.Marshal(registry)
		if err != nil {
			return
		}

		cStr := C.CString(string(jsonData))
		C.call_config_update_cb(cb, C.uintptr_t(handle), cStr)
		C.free(unsafe.Pointer(cStr))
	})
}
