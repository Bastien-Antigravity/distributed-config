package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO validation and sharing functions operating on reference-counted session handles
// without holding the global FacadeMu lock across execution.
// Boundary Failure Policy: Returns false or explicit error on invalid/closing handles.
//
// DATA FLOW:
// 1. Input: Session handle (uintptr) and JSON configuration payloads.
// 2. Logic: Checks handle liveness and delegates validation/sharing to facade.Config.
// 3. Output: Handle validity status or error on missing services / malformed JSON.
//
// KEY PARAMETERS:
// - handle: Safe handle identifier for active session.
// =============================================================================

/*
#include <stdlib.h>
*/
import "C"

// -----------------------------------------------------------------------------

import (
	"encoding/json"
)

// -----------------------------------------------------------------------------

// IsValid is a Go-native wrapper for checking handle validity.
func IsValid(handle uintptr) bool {
	session, err := AcquireSession(handle)
	if err != nil {
		return false
	}
	ReleaseSession(session)
	return true
}

// -----------------------------------------------------------------------------

// ValidateMandatoryServices is a Go-native wrapper.
func ValidateMandatoryServices(handle uintptr) error {
	session, err := AcquireSession(handle)
	if err != nil {
		return err
	}
	defer ReleaseSession(session)

	return session.Config.ValidateMandatoryServices()
}

// -----------------------------------------------------------------------------

// ShareConfig is a Go-native wrapper for DistConf_ShareConfig.
func ShareConfig(handle uintptr, jsonData string) error {
	session, err := AcquireSession(handle)
	if err != nil {
		return err
	}
	defer ReleaseSession(session)

	var payload interface{}
	if err := json.Unmarshal([]byte(jsonData), &payload); err != nil {
		return err
	}
	return session.Config.ShareConfig(payload)
}
