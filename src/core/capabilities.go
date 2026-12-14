package core

// =============================================================================
// ESSENTIAL PROCESS:
// Manages lock-free immutable capability snapshots via atomic pointer CAS loops
// and enforces ecosystem-wide IP:Port uniqueness validation on the cold path.
// Boundary Failure Policy: Rejects duplicate IP:Port endpoints (including
// localhost/127.0.0.1 equivalence and wildcard 0.0.0.0/:: overlap) fail-fast.
//
// DATA FLOW:
// 1. Input: Capability maps from YAML loading, remote hydration, or overrides.
// 2. Logic: Clones inputs, publishes immutable maps via atomic CAS without locks,
//    and checks resolved TCP/gRPC/REST endpoints for port collisions.
// 3. Output: Lock-free read views, detached snapshots, or endpoint conflict errors.
//
// KEY PARAMETERS:
// - capabilities: atomic.Pointer to immutable map[string]interface{} snapshot.
// =============================================================================

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

// -----------------------------------------------------------------------------

func cloneValue(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for key, item := range v {
			out[key] = cloneValue(item)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for key, item := range v {
			out[key] = item
		}
		return out
	case map[interface{}]interface{}:
		out := make(map[string]interface{}, len(v))
		for key, item := range v {
			out[fmt.Sprintf("%v", key)] = cloneValue(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = cloneValue(item)
		}
		return out
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	default:
		return v
	}
}

func cloneCapabilities(source map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{}, len(source))
	for key, value := range source {
		result[key] = cloneValue(value)
	}
	return result
}

// -----------------------------------------------------------------------------

func (c *Config) capabilitiesReadOnly() map[string]interface{} {
	if c == nil {
		return nil
	}
	snap := c.capabilities.Load()
	if snap == nil {
		return nil
	}
	return *snap
}

// ReplaceCapabilities deep-clones next and atomically publishes a new immutable capability snapshot.
func (c *Config) ReplaceCapabilities(next map[string]interface{}) {
	cloned := cloneCapabilities(next)
	c.capabilities.Store(&cloned)
}

// MergeCapabilities deep-merges overrides onto the current immutable snapshot lock-free via CAS.
func (c *Config) MergeCapabilities(overrides map[string]interface{}) {
	if len(overrides) == 0 {
		return
	}
	clonedOverrides := cloneCapabilities(overrides)

	for {
		current := c.capabilities.Load()
		var base map[string]interface{}
		if current != nil {
			base = cloneCapabilities(*current)
		} else {
			base = make(map[string]interface{}, len(clonedOverrides))
		}
		merged := DeepMerge(base, cloneCapabilities(clonedOverrides))
		if c.capabilities.CompareAndSwap(current, &merged) {
			return
		}
	}
}

// MergeCapabilitiesDefaults fills missing keys/sub-maps from defaults while preserving existing values.
func (c *Config) MergeCapabilitiesDefaults(defaults map[string]interface{}) {
	if len(defaults) == 0 {
		return
	}
	clonedDefaults := cloneCapabilities(defaults)

	for {
		current := c.capabilities.Load()
		var existing map[string]interface{}
		if current != nil {
			existing = cloneCapabilities(*current)
		}
		merged := DeepMerge(cloneCapabilities(clonedDefaults), existing)
		if c.capabilities.CompareAndSwap(current, &merged) {
			return
		}
	}
}

// SetCapability publishes a new immutable capability snapshot with key set to a cloned value.
func (c *Config) SetCapability(key string, value interface{}) {
	clonedVal := cloneValue(value)

	for {
		current := c.capabilities.Load()
		var next map[string]interface{}
		if current != nil {
			next = make(map[string]interface{}, len(*current)+1)
			for k, v := range *current {
				next[k] = v
			}
		} else {
			next = make(map[string]interface{}, 1)
		}
		next[key] = clonedVal
		if c.capabilities.CompareAndSwap(current, &next) {
			return
		}
	}
}

// DeleteCapability publishes a new immutable capability snapshot with key removed.
func (c *Config) DeleteCapability(key string) {
	for {
		current := c.capabilities.Load()
		if current == nil {
			return
		}
		if _, exists := (*current)[key]; !exists {
			return
		}
		next := make(map[string]interface{}, len(*current)-1)
		for k, v := range *current {
			if k != key {
				next[k] = v
			}
		}
		if c.capabilities.CompareAndSwap(current, &next) {
			return
		}
	}
}

// -----------------------------------------------------------------------------

// CapabilitiesSnapshot returns a detached deep copy of all registered capabilities.
func (c *Config) CapabilitiesSnapshot() map[string]interface{} {
	if c == nil {
		return make(map[string]interface{})
	}
	current := c.capabilities.Load()
	if current == nil {
		return make(map[string]interface{})
	}
	return cloneCapabilities(*current)
}

// CapabilityNames returns a sorted slice of registered capability names without deep-copying nested maps.
func (c *Config) CapabilityNames() []string {
	if c == nil {
		return nil
	}
	current := c.capabilities.Load()
	if current == nil || len(*current) == 0 {
		return nil
	}
	names := make([]string, 0, len(*current))
	for name := range *current {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// HasCapabilities reports whether at least one capability is currently registered.
func (c *Config) HasCapabilities() bool {
	if c == nil {
		return false
	}
	current := c.capabilities.Load()
	return current != nil && len(*current) > 0
}

// LookupCapabilityMap returns a detached deep copy of a single capability map if present.
func (c *Config) LookupCapabilityMap(key string) (map[string]interface{}, bool) {
	caps := c.capabilitiesReadOnly()
	if caps == nil {
		return nil, false
	}
	raw, ok := caps[key]
	if !ok || raw == nil {
		return nil, false
	}
	switch typed := raw.(type) {
	case map[string]interface{}:
		return cloneCapabilities(typed), true
	case map[string]string:
		out := make(map[string]interface{}, len(typed))
		for k, v := range typed {
			out[k] = v
		}
		return out, true
	default:
		return nil, false
	}
}

// LookupCapabilityRaw returns a detached deep copy of a single raw capability entry if present.
func (c *Config) LookupCapabilityRaw(key string) (interface{}, bool) {
	caps := c.capabilitiesReadOnly()
	if caps == nil {
		return nil, false
	}
	raw, ok := caps[key]
	if !ok {
		return nil, false
	}
	return cloneValue(raw), true
}

// -----------------------------------------------------------------------------

type endpointKey struct {
	IP   string
	Port int
}

func normalizeEndpointIP(ip string) string {
	ip = strings.ToLower(strings.Trim(strings.TrimSpace(ip), "[]"))
	if ip == "localhost" {
		return "127.0.0.1"
	}
	return ip
}

// ValidateUniquePorts enforces that no two configured capabilities collide on the same IP:Port.
func (c *Config) ValidateUniquePorts() error {
	if c == nil {
		return nil
	}

	nameSet := make(map[string]struct{})
	for _, name := range c.CapabilityNames() {
		nameSet[name] = struct{}{}
	}
	for sec := range c.currentSections() {
		if sec == "common" || sec == "shared" || sec == "local" || sec == "capabilities" {
			continue
		}
		nameSet[sec] = struct{}{}
	}
	if len(nameSet) == 0 {
		return nil
	}

	names := make([]string, 0, len(nameSet))
	for name := range nameSet {
		names = append(names, name)
	}
	sort.Strings(names)

	seen := make(map[endpointKey]string)
	checkAndAdd := func(addr, desc string) error {
		if addr == "" {
			return nil
		}
		var ip, portStr string
		if h, p, err := net.SplitHostPort(addr); err == nil {
			ip, portStr = h, p
		} else {
			idx := strings.LastIndex(addr, ":")
			if idx == -1 {
				return nil
			}
			ip, portStr = addr[:idx], addr[idx+1:]
		}
		port, err := strconv.Atoi(strings.TrimSpace(portStr))
		if err != nil || port <= 0 {
			return nil
		}

		nip := normalizeEndpointIP(ip)
		for seenKey, seenDesc := range seen {
			if seenKey.Port == port && (nip == seenKey.IP || IsWildcardBindIP(nip) || IsWildcardBindIP(seenKey.IP)) {
				return fmt.Errorf("duplicate endpoint detected: %s:%d for %s conflicts with %s:%d for %s", ip, port, desc, seenKey.IP, seenKey.Port, seenDesc)
			}
		}
		seen[endpointKey{IP: nip, Port: port}] = desc
		return nil
	}

	for _, capName := range names {
		if addr, err := c.GetAddress(capName); err == nil {
			if err := checkAndAdd(addr, fmt.Sprintf("%s (TCP)", capName)); err != nil {
				return err
			}
		}
		if addr, err := c.GetGRPCAddress(capName); err == nil {
			if err := checkAndAdd(addr, fmt.Sprintf("%s (gRPC)", capName)); err != nil {
				return err
			}
		}
		if addr, err := c.GetRESTAddress(capName); err == nil {
			if err := checkAndAdd(addr, fmt.Sprintf("%s (REST)", capName)); err != nil {
				return err
			}
		}
	}
	return nil
}
