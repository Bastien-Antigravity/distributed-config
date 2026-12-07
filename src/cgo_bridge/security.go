package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO secret decryption bridge allowing non-Go callers to decrypt inline ENC(...)
// configuration tokens via RSA-OAEP.
//
// DATA FLOW:
// 1. Input: Ciphertext string (ENC(...) format) originating across C ABI.
// 2. Logic: Sanitizes input string and delegates to distributed_config.Decrypt.
// 3. Output: Plaintext secret string or decryption error.
//
// KEY PARAMETERS:
// - ciphertext: Encrypted token string.
// =============================================================================

/*
#include <stdlib.h>
*/
import "C"

// -----------------------------------------------------------------------------

import (
	"strings"

	"github.com/Bastien-Antigravity/distributed-config"
)

// -----------------------------------------------------------------------------

// Decrypt is a Go-native wrapper for distributed_config.Decrypt.
func Decrypt(ciphertext string) (string, error) {
	return distributed_config.Decrypt(sanitizeString(ciphertext))
}

// -----------------------------------------------------------------------------

// DecryptForHandle resolves the service identity from the active session handle
// and delegates decryption to distributed_config.DecryptForService.
func DecryptForHandle(handle uintptr, ciphertext string) (string, error) {
	svcName := ""
	if handle != 0 {
		FacadeMu.RLock()
		if session, ok := FacadeStore[handle]; ok && session.Config != nil {
			svcName = strings.TrimSpace(session.Config.Common.Name)
			if svcName == "" {
				svcName = strings.TrimSpace(session.Config.Get("common", "name"))
			}
		}
		FacadeMu.RUnlock()
	}
	return distributed_config.DecryptForService(sanitizeString(ciphertext), svcName)
}
