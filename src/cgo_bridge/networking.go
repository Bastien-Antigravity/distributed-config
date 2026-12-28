package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO networking functions providing capability lookups, endpoint address
// resolution, and full config snapshots using reference-counted session borrows.
// Boundary Failure Policy: Returns explicit error on invalid or closing handles.
//
// DATA FLOW:
// 1. Input: Session handle (uintptr) and capability keys.
// 2. Logic: Acquires session atomically and calls facade address/capability methods.
// 3. Output: Resolved address strings or serialized JSON capability dictionaries.
//
// KEY PARAMETERS:
// - handle: Safe handle identifier for the active configuration session.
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

// GetAddress is a Go-native wrapper for DistConf_GetAddress.
func GetAddress(handle uintptr, capability string) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	return session.Config.GetAddress(sanitizeString(capability))
}

// -----------------------------------------------------------------------------

// GetGRPCAddress is a Go-native wrapper for DistConf_GetGRPCAddress.
func GetGRPCAddress(handle uintptr, capability string) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	return session.Config.GetGRPCAddress(sanitizeString(capability))
}

// -----------------------------------------------------------------------------

// GetRESTAddress is a Go-native wrapper for DistConf_GetRESTAddress.
func GetRESTAddress(handle uintptr, capability string) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	return session.Config.GetRESTAddress(sanitizeString(capability))
}

// -----------------------------------------------------------------------------

// GetCapability is a Go-native wrapper for DistConf_GetCapability.
// Uses ResolveCapability directly so only a single JSON serialization pass runs across FFI.
func GetCapability(handle uintptr, capability string) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	capKey := sanitizeString(capability)
	mergedMap, err := session.Config.ResolveCapability(capKey)
	if err != nil {
		return "", err
	}

	jsonData, err := json.Marshal(mergedMap)
	if err != nil {
		return "", err
	}
	return string(jsonData), nil
}

// -----------------------------------------------------------------------------

// GetFullConfig is a Go-native wrapper for DistConf_GetFullConfig.
func GetFullConfig(handle uintptr) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	full := map[string]interface{}{
		"common":       session.Config.Common,
		"capabilities": session.Config.CapabilitiesSnapshot(),
		"live":         session.Config.GetRuntimeSnapshot().Sections,
	}

	jsonData, err := json.Marshal(full)
	if err != nil {
		return "", err
	}
	return string(jsonData), nil
}
