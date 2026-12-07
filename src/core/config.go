package core

// =============================================================================
// ESSENTIAL PROCESS:
// Core configuration model defining the unified Config struct, atomic LiveConfig
// snapshot pointer swaps (RCU), and typed capability extraction helpers.
//
// DATA FLOW:
// 1. Input: Static YAML map structures and dynamic LiveConfig update maps.
// 2. Logic: Enforces atomic pointer swaps for lock-free reads; unmarshals capabilities.
// 3. Output: Strongly typed Capability structs, raw string values, and service addresses.
//
// KEY PARAMETERS:
// - LiveConfig: atomic.Pointer to map[string]map[string]string for lock-free dynamic reads.
// - Capabilities: Map of registered ecosystem capabilities (ports, hosts, credentials).
// =============================================================================

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/Bastien-Antigravity/distributed-config/src/utils"
)

// -----------------------------------------------------------------------------

// Common Config
// -----------------------------------------------------------------------------

type CommonConfig struct {
	Name           string `yaml:"name" json:"name"`
	CommonFilePath string `yaml:"common_file_path" json:"common_file_path"`
	PublicKey      string `yaml:"public_key" json:"public_key"`
	Reset          bool   `yaml:"reset" json:"reset"`

	// Network Settings
	PublicIP    string `yaml:"public_ip" json:"public_ip"`         // Binding interface, defaults to 127.0.0.1
	RetryBaseMS string `yaml:"retry_base_ms" json:"retry_base_ms"` // Base delay for backoff, defaults to "100"
	RetryMaxSec string `yaml:"retry_max_sec" json:"retry_max_sec"` // Max delay for backoff, defaults to "5"
}

// Config Data Struct (Pure Data)
// -----------------------------------------------------------------------------

type Config struct {
	// Distributed system name
	Common CommonConfig `yaml:"common" json:"common"`

	// Data storage for Config params
	// main config
	Capabilities map[string]interface{}                       `yaml:"capabilities" json:"capabilities"`
	Local        map[string]interface{}                       `yaml:"local" json:"local"`
	LiveConfig   atomic.Pointer[map[string]map[string]string] `yaml:"-"`

	// Writer lock serializing Set, Delete, and ReplaceLive mutations
	// while keeping Get, GetCapability, ResolveCapability, and GetAddress 100% lock-free.
	writeMu sync.Mutex `yaml:"-"`

	// Monotonic configuration revision synchronized from config-server.
	version atomic.Uint64 `yaml:"-"`

	// Internal state
	Logger utils.Logger `yaml:"-"`
}

// GetVersion returns the last applied configuration revision.
func (c *Config) GetVersion() uint64 {
	return c.version.Load()
}

// SetVersion atomically updates the tracked configuration revision.
func (c *Config) SetVersion(v uint64) {
	c.version.Store(v)
}

// -----------------------------------------------------------------------------

// Get returns a value from a specified section and key.
// Returns an empty string if not found.
func (c *Config) Get(section, key string) string {
	ptr := c.LiveConfig.Load()
	if ptr == nil {
		return ""
	}
	live := *ptr
	if s, ok := live[section]; ok {
		if val, ok := s[key]; ok {
			return val
		}
	}
	return ""
}

// -----------------------------------------------------------------------------

// Set merges multiple configuration updates into the live configuration.
// Performs a thread-safe atomic swap (Read-Copy-Update) serialized by writeMu.
func (c *Config) Set(updates map[string]map[string]string) {
	if updates == nil {
		return
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	// 1. Calculate new state under writeMu
	newMap := c.PreviewSet(updates)

	// 2. Atomically swap the pointer
	c.LiveConfig.Store(newMap)
}

// ReplaceLive atomically replaces the entire live configuration snapshot under writeMu.
func (c *Config) ReplaceLive(sections map[string]map[string]string) {
	cp := make(map[string]map[string]string, len(sections))
	for s, kv := range sections {
		secCopy := make(map[string]string, len(kv))
		for k, v := range kv {
			secCopy[k] = v
		}
		cp[s] = secCopy
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.LiveConfig.Store(&cp)
}

// PreviewSet calculates the resulting configuration map after applying updates
// but DOES NOT store it. Uses path-copying to clone only touched sections while
// structurally sharing untouched immutable sections. Supports "__DELETED__" sentinel values.
func (c *Config) PreviewSet(updates map[string]map[string]string) *map[string]map[string]string {
	if updates == nil {
		return c.LiveConfig.Load()
	}

	oldPtr := c.LiveConfig.Load()
	oldLen := 0
	if oldPtr != nil {
		oldLen = len(*oldPtr)
	}

	newMap := make(map[string]map[string]string, oldLen+len(updates))
	if oldPtr != nil {
		for s, kv := range *oldPtr {
			newMap[s] = kv
		}
	}

	for section, kv := range updates {
		existingSec := newMap[section]
		clonedSec := make(map[string]string, len(existingSec)+len(kv))
		for k, v := range existingSec {
			clonedSec[k] = v
		}
		for k, v := range kv {
			if v == "__DELETED__" {
				delete(clonedSec, k)
			} else {
				clonedSec[k] = v
			}
		}
		if len(clonedSec) == 0 {
			delete(newMap, section)
		} else {
			newMap[section] = clonedSec
		}
	}

	return &newMap
}

// -----------------------------------------------------------------------------

// Delete removes specified section keys from the live configuration using path-copying.
// If keys slice is empty, removes the entire section.
func (c *Config) Delete(deletions map[string][]string) {
	if len(deletions) == 0 {
		return
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	oldPtr := c.LiveConfig.Load()
	if oldPtr == nil {
		return
	}

	newMap := make(map[string]map[string]string, len(*oldPtr))
	for s, kv := range *oldPtr {
		newMap[s] = kv
	}

	for section, keys := range deletions {
		if existingSec, ok := newMap[section]; ok {
			if len(keys) == 0 {
				delete(newMap, section)
			} else {
				clonedSec := make(map[string]string, len(existingSec))
				for k, v := range existingSec {
					clonedSec[k] = v
				}
				for _, k := range keys {
					delete(clonedSec, k)
				}
				if len(clonedSec) == 0 {
					delete(newMap, section)
				} else {
					newMap[section] = clonedSec
				}
			}
		}
	}

	c.LiveConfig.Store(&newMap)
}

// -----------------------------------------------------------------------------

// ShareConfig merges the provided configuration updates into the LiveConfig.
// It accepts either map[string]map[string]string (multi-section)
// or map[string]string (single section, using "shared" as default).
func (c *Config) ShareConfig(payload interface{}) error {
	updates, err := ParseSharePayload(payload)
	if err != nil {
		return err
	}
	c.Set(updates)
	return nil
}

// ParseSharePayload converts a generic payload into a structured configuration update map.
// Supports map[string]map[string]string, map[string]string, and map[string]interface{}.
func ParseSharePayload(payload interface{}) (map[string]map[string]string, error) {
	if payload == nil {
		return nil, nil
	}

	var updates map[string]map[string]string

	switch p := payload.(type) {
	case map[string]map[string]string:
		updates = p
	case map[string]string:
		updates = map[string]map[string]string{
			"shared": p,
		}
	case map[string]interface{}:
		updates = make(map[string]map[string]string)
		for k, v := range p {
			if nestedMap, ok := v.(map[string]interface{}); ok {
				// Nested map becomes its own section
				section := make(map[string]string)
				for nk, nv := range nestedMap {
					if s, ok := nv.(string); ok {
						section[nk] = s
					} else {
						section[nk] = fmt.Sprintf("%v", nv)
					}
				}
				updates[k] = section
			} else if nestedMap, ok := v.(map[string]string); ok {
				// Pre-cast nested map
				updates[k] = nestedMap
			} else {
				// Flat key, goes to 'shared' section
				if updates["shared"] == nil {
					updates["shared"] = make(map[string]string)
				}
				if s, ok := v.(string); ok {
					updates["shared"][k] = s
				} else {
					updates["shared"][k] = fmt.Sprintf("%v", v)
				}
			}
		}
	default:
		return nil, fmt.Errorf("unsupported payload type for ShareConfig: %T", payload)
	}

	return updates, nil
}
