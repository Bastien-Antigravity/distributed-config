package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// CGO session manager tracking active library instances with lock-free atomic
// per-session reference counting and deterministic non-blocking shutdown drainage.
// Boundary Failure Policy: NewE fails fast on initialization errors returning
// handle 0; Close removes the handle, cancels active network operations, and drains
// outstanding callers without holding the global FacadeMu lock.
//
// DATA FLOW:
// 1. Input: Profile string or opaque uintptr handle from C/Python/Rust/C++ FFI callers.
// 2. Logic: Brief FacadeMu lookup + atomic session refcount acquire/release.
// 3. Output: Safe *ConfigSession borrows and bounded handle teardown.
//
// KEY PARAMETERS:
// - FacadeStore: In-memory map from uintptr handles to *ConfigSession structs.
// - sessionClosingBit: High bit in ConfigSession.state preventing post-close borrows.
// =============================================================================

/*
#include <stdlib.h>
#include "helpers.h"
*/
import "C"

// -----------------------------------------------------------------------------

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/Bastien-Antigravity/distributed-config"
)

// -----------------------------------------------------------------------------

const sessionClosingBit int64 = 1 << 62

// ConfigSession holds the state and atomic reference-counted lifecycle for a single FFI session.
type ConfigSession struct {
	Config    *distributed_config.Config
	state     atomic.Int64
	drained   chan struct{}
	drainOnce sync.Once
}

func newConfigSession(cfg *distributed_config.Config) *ConfigSession {
	return &ConfigSession{
		Config:  cfg,
		drained: make(chan struct{}),
	}
}

func (s *ConfigSession) tryAcquire() bool {
	for {
		cur := s.state.Load()
		if cur&sessionClosingBit != 0 {
			return false
		}
		if s.state.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (s *ConfigSession) release() {
	next := s.state.Add(-1)
	if next == sessionClosingBit && s.drained != nil {
		s.drainOnce.Do(func() {
			close(s.drained)
		})
	}
}

func (s *ConfigSession) beginClose() (bool, <-chan struct{}) {
	for {
		cur := s.state.Load()
		if cur&sessionClosingBit != 0 {
			return true, s.drained
		}
		if s.state.CompareAndSwap(cur, cur|sessionClosingBit) {
			if cur == 0 && s.drained != nil {
				s.drainOnce.Do(func() {
					close(s.drained)
				})
			}
			return false, s.drained
		}
	}
}

// -----------------------------------------------------------------------------

var (
	FacadeMu    sync.RWMutex
	FacadeStore         = make(map[uintptr]*ConfigSession)
	FacadeId    uintptr = 1
)

// AcquireSession looks up handle under a brief FacadeMu read lock and atomically increments
// the per-session reference count so callers execute without holding FacadeMu.
func AcquireSession(handle uintptr) (*ConfigSession, error) {
	FacadeMu.RLock()
	session := FacadeStore[handle]
	FacadeMu.RUnlock()

	if session == nil || session.Config == nil {
		return nil, errors.New("invalid handle")
	}
	if !session.tryAcquire() {
		return nil, errors.New("invalid handle: session is closing")
	}
	return session, nil
}

// ReleaseSession decrements the session's active reference count and signals Close when drained.
func ReleaseSession(session *ConfigSession) {
	if session != nil {
		session.release()
	}
}

// -----------------------------------------------------------------------------

// syncConfigEnvFromC propagates live C-level environment overrides (set via C++ setenv or Rust
// std::env::set_var after c-shared runtime initialization) into Go's os.Getenv snapshot.
func syncConfigEnvFromC() {
	for _, key := range []string{
		"CONFIG_PATH",
		"SHARED_CONFIG_PATH",
		"BASTIEN_PRIVATE_KEY_PATH",
		"BASTIEN_KEYS_DIR",
		"BASTIEN_PUBLIC_KEYS_DIR",
		"NAME",
	} {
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

// -----------------------------------------------------------------------------

// NewE initializes a configuration session using distributed_config.NewE and returns
// the exact initialization error on failure (with handle 0).
func NewE(profile string) (uintptr, error) {
	syncConfigEnvFromC()
	prof := sanitizeString(profile)

	cfg, err := distributed_config.NewE(prof)
	if err != nil {
		return 0, err
	}
	if cfg == nil {
		return 0, errors.New("failed to initialize configuration")
	}

	FacadeMu.Lock()
	if FacadeId == 0 {
		FacadeId = 1
	}
	for {
		if _, exists := FacadeStore[FacadeId]; !exists {
			break
		}
		FacadeId++
		if FacadeId == 0 {
			FacadeId = 1
		}
	}
	id := FacadeId
	FacadeStore[id] = newConfigSession(cfg)
	FacadeId++
	if FacadeId == 0 {
		FacadeId = 1
	}
	FacadeMu.Unlock()
	return id, nil
}

// New is a Go-native wrapper for DistConf_New.
func New(profile string) uintptr {
	handle, err := NewE(profile)
	if err != nil {
		return 0
	}
	return handle
}

// -----------------------------------------------------------------------------

// Close removes handle from FacadeStore, marks the session closing, cancels active network
// activity via Config.Close(), and waits for active session callers to drain without holding FacadeMu.
func Close(handle uintptr) {
	FacadeMu.Lock()
	session, ok := FacadeStore[handle]
	if ok {
		delete(FacadeStore, handle)
	}
	FacadeMu.Unlock()

	if !ok || session == nil {
		return
	}

	alreadyClosing, waitCh := session.beginClose()
	if !alreadyClosing && session.Config != nil {
		_ = session.Config.Close()
	}
	if waitCh != nil {
		<-waitCh
	}
}
