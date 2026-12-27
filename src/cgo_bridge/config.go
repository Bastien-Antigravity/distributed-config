package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO configuration accessors (Get, Set, Sync, ApplyFileOverride) operating over
// lock-free reference-counted ConfigSession handles without holding global FacadeMu.
// Boundary Failure Policy: Rejects invalid or closing handles immediately with error.
//
// DATA FLOW:
// 1. Input: Session handle (uintptr), section names, keys, and values.
// 2. Logic: Borrows ConfigSession atomically and delegates to underlying facade.Config.
// 3. Output: Retrieved configuration values or updated in-memory/remote state.
//
// KEY PARAMETERS:
// - handle: Unique session identifier referencing an active configuration instance.
// =============================================================================

/*
#include <stdlib.h>
*/
import "C"

// -----------------------------------------------------------------------------

// GetChecked returns the configuration value alongside explicit handle validity and presence status.
func GetChecked(handle uintptr, section, key string) (string, bool, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", false, err
	}
	defer ReleaseSession(session)

	val, found := session.Config.Lookup(sanitizeString(section), sanitizeString(key))
	return val, found, nil
}

// -----------------------------------------------------------------------------

// Get is a Go-native wrapper for DistConf_Get, using string types for cross-package compatibility.
func Get(handle uintptr, section, key string) string {
	val, _, err := GetChecked(handle, section, key)
	if err != nil {
		return ""
	}
	return val
}

// -----------------------------------------------------------------------------

// Set is a Go-native wrapper for DistConf_Set, using string types.
func Set(handle uintptr, section, key, value string) error {
	session, err := AcquireSession(handle)
	if err != nil {
		return err
	}
	defer ReleaseSession(session)

	updates := map[string]map[string]string{
		sanitizeString(section): {
			sanitizeString(key): sanitizeString(value),
		},
	}

	return session.Config.Set(updates)
}

// -----------------------------------------------------------------------------

// Sync is a Go-native wrapper for DistConf_Sync.
func Sync(handle uintptr) error {
	session, err := AcquireSession(handle)
	if err != nil {
		return err
	}
	defer ReleaseSession(session)

	return session.Config.Sync()
}

// -----------------------------------------------------------------------------

// ApplyFileOverride is a Go-native wrapper for DistConf_ApplyFileOverride.
func ApplyFileOverride(handle uintptr, filePath string) (string, error) {
	session, err := AcquireSession(handle)
	if err != nil {
		return "", err
	}
	defer ReleaseSession(session)

	return session.Config.ApplyFileOverride(sanitizeString(filePath))
}
