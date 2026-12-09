package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO session manager tracking active library instances in thread-safe memory,
// assigning integer uintptr handles to callers across FFI boundaries.
//
// DATA FLOW:
// 1. Input: Profile string from C caller.
// 2. Logic: Creates distributed_config.New(profile), allocates handle ID, stores session.
// 3. Output: Opaque uintptr handle identifying the session for future C calls.
//
// KEY PARAMETERS:
// - FacadeStore: In-memory map from uintptr handles to *ConfigSession structs.
// =============================================================================

/*
#include <stdlib.h>
#include "helpers.h"
*/
import "C"

// -----------------------------------------------------------------------------

import (
	"os"
	"sync"
	"unsafe"

	"github.com/Bastien-Antigravity/distributed-config"
	"github.com/Bastien-Antigravity/distributed-config/src/factory"
)

// ConfigSession holds the state for a single library instantiation.
type ConfigSession struct {
	Config *distributed_config.Config
}

var (
	FacadeMu    sync.RWMutex
	FacadeStore         = make(map[uintptr]*ConfigSession)
	FacadeId    uintptr = 1
)

// -------------------------------------------------------------------------

// syncConfigEnvFromC propagates live C-level environment overrides (set via C++ setenv or Rust
// std::env::set_var after c-shared runtime initialization) into Go's os.Getenv snapshot.
func syncConfigEnvFromC() {
	for _, key := range []string{"CONFIG_PATH", "SHARED_CONFIG_PATH"} {
		cKey := C.CString(key)
		cVal := C.getenv(cKey)
		C.free(unsafe.Pointer(cKey))
		if cVal != nil {
			_ = os.Setenv(key, C.GoString(cVal))
		} else {
			_ = os.Unsetenv(key)
		}
	}
}

// -------------------------------------------------------------------------

// New is a Go-native wrapper for DistConf_New.
func New(profile string) uintptr {
	syncConfigEnvFromC()
	prof := sanitizeString(profile)

	if _, err := factory.NewStrategy(prof); err != nil {
		return 0
	}

	cfg := distributed_config.New(prof)
	if cfg == nil {
		return 0
	}

	FacadeMu.Lock()
	defer FacadeMu.Unlock()

	id := FacadeId
	FacadeStore[id] = &ConfigSession{
		Config: cfg,
	}
	FacadeId++
	return id
}

// -------------------------------------------------------------------------

// Close is a Go-native wrapper for DistConf_Close.
func Close(handle uintptr) {
	FacadeMu.Lock()
	session, ok := FacadeStore[handle]
	if ok {
		delete(FacadeStore, handle)
	}
	FacadeMu.Unlock()

	if ok && session.Config != nil {
		_ = session.Config.Close()
	}
}
