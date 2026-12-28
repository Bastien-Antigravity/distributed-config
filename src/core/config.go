package core

// =============================================================================
// ESSENTIAL PROCESS:
// Core configuration model defining the unified Config struct, immutable atomic
// capability snapshots, atomic RuntimeSnapshot (sections + server_epoch + version),
// and explicit distributed write outcome contracts.
// Boundary Failure Policy: Rejects stale snapshots, version gaps, and epoch
// mismatches explicitly via sentinel errors without mutating local runtime state.
//
// DATA FLOW:
// 1. Input: Static YAML maps, capability overrides, and versioned remote sync payloads.
// 2. Logic: Enforces lock-free RCU reads over immutable snapshots serialized on write paths.
// 3. Output: Detached capability snapshots, RuntimeSnapshot views, and atomic LiveConfig swaps.
//
// KEY PARAMETERS:
// - capabilities: atomic.Pointer to immutable capabilitySnapshot map.
// - runtime: atomic.Pointer to RuntimeSnapshot bundling Sections, ServerEpoch, and Version.
// - LiveConfig: atomic.Pointer kept synchronized with runtime.Sections for lock-free reads.
// =============================================================================

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/Bastien-Antigravity/distributed-config/src/utils"

	"gopkg.in/yaml.v3"
)

// -----------------------------------------------------------------------------

// WriteOutcome classifies the result of a configuration mutation request.
type WriteOutcome uint8

const (
	WriteRejected WriteOutcome = iota
	WriteCommitted
	WriteLocalOnly
)

// String returns the canonical string representation of WriteOutcome.
func (o WriteOutcome) String() string {
	switch o {
	case WriteCommitted:
		return "COMMITTED"
	case WriteLocalOnly:
		return "LOCAL_ONLY"
	default:
		return "REJECTED"
	}
}

// -----------------------------------------------------------------------------

var (
	// ErrConfigServerOffline is returned when a distributed mutation cannot reach config-server.
	ErrConfigServerOffline = errors.New("configuration server is offline")
	// ErrConfigNotSynchronized is returned when a remote mutation is attempted before initial snapshot sync completes.
	ErrConfigNotSynchronized = errors.New("configuration client connected but not yet synchronized")
	// ErrStaleSnapshot is returned when a full snapshot carries an older revision within the same server epoch.
	ErrStaleSnapshot = errors.New("stale configuration snapshot")
	// ErrStaleUpdate is returned when a delta broadcast carries an older or duplicate revision.
	ErrStaleUpdate = errors.New("stale configuration delta")
	// ErrVersionGap is returned when a delta broadcast skips one or more revisions.
	ErrVersionGap = errors.New("configuration revision gap detected")
	// ErrEpochMismatch is returned when a delta broadcast arrives from a different server epoch prior to full sync.
	ErrEpochMismatch = errors.New("server epoch mismatch requires full snapshot")
)

// -----------------------------------------------------------------------------

// CommonConfig holds static node, tenant, resilience, security, and observability parameters shared across the ecosystem.
type CommonConfig struct {
	// Service & Multi-Brain Identity (empty until configured via YAML, ENV, or CLI; zero silent fallback)
	Name      string `yaml:"name,omitempty" json:"name,omitempty"`
	BrainID   string `yaml:"brain_id,omitempty" json:"brain_id,omitempty"`
	PublicIP  string `yaml:"public_ip,omitempty" json:"public_ip,omitempty"`
	PublicKey string `yaml:"public_key,omitempty" json:"public_key,omitempty"`

	// Transport Resilience & Bounded RPC Timing
	RetryBaseMS      string `yaml:"retry_base_ms,omitempty" json:"retry_base_ms,omitempty"`
	RetryMaxSec      string `yaml:"retry_max_sec,omitempty" json:"retry_max_sec,omitempty"`
	RequestTimeoutMS string `yaml:"request_timeout_ms,omitempty" json:"request_timeout_ms,omitempty"`

	// Ecosystem Security, Logging, Telemetry & Event-Bus Scope
	TLSMode        string `yaml:"tls_mode,omitempty" json:"tls_mode,omitempty"`
	LogLevel       string `yaml:"log_level,omitempty" json:"log_level,omitempty"`
	WiretapEnabled string `yaml:"wiretap_enabled,omitempty" json:"wiretap_enabled,omitempty"`
	SubjectPrefix  string `yaml:"subject_prefix,omitempty" json:"subject_prefix,omitempty"`
}

// -----------------------------------------------------------------------------

// RuntimeSnapshot bundles live configuration sections with their exact server epoch and monotonic revision.
type RuntimeSnapshot struct {
	Sections    map[string]map[string]string
	ServerEpoch string
	Version     uint64
}

// -----------------------------------------------------------------------------

// Config is the thread-safe core configuration state container using immutable RCU snapshots.
type Config struct {
	// Distributed system metadata
	Common CommonConfig `yaml:"common" json:"common"`

	// Immutable capabilities snapshot, atomically replaced lock-free via atomic.Pointer CAS.
	capabilities atomic.Pointer[map[string]interface{}]

	// Local-only static YAML section (not broadcast to config-server).
	Local map[string]interface{} `yaml:"local" json:"local"`

	// Atomic runtime snapshot bundling Sections, ServerEpoch, and Version.
	runtime atomic.Pointer[RuntimeSnapshot]

	// LiveConfig pointer kept atomically synchronized with runtime.Sections for lock-free consumers.
	LiveConfig atomic.Pointer[map[string]map[string]string] `yaml:"-" json:"-"`

	// Writer lock serializing Set, Delete, ReplaceLive, and remote revision mutations
	// while keeping Get, GetCapability, ResolveCapability, and GetAddress 100% lock-free.
	writeMu sync.Mutex `yaml:"-" json:"-"`

	// Internal logger: cold-path struct literal compatibility field paired with lock-free atomicLogger.
	Logger       utils.Logger                 `yaml:"-" json:"-"`
	atomicLogger atomic.Pointer[utils.Logger] `yaml:"-" json:"-"`
}

// -----------------------------------------------------------------------------

// SetLogger atomically installs a non-owning canonical Logger for runtime and background goroutines.
func (c *Config) SetLogger(l utils.Logger) {
	if c == nil {
		return
	}
	safe := utils.EnsureSafeLogger(l)
	c.atomicLogger.Store(&safe)
}

// GetLogger returns the active non-owning Logger lock-free without ever returning nil.
func (c *Config) GetLogger() utils.Logger {
	if c == nil {
		return utils.EnsureSafeLogger(nil)
	}
	if ptr := c.atomicLogger.Load(); ptr != nil && *ptr != nil {
		return *ptr
	}
	if c.Logger != nil {
		return c.Logger
	}
	return utils.EnsureSafeLogger(nil)
}

// -----------------------------------------------------------------------------

// NewConfigWithCapabilities constructs a default Config pre-populated with an immutable capabilities snapshot.
func NewConfigWithCapabilities(caps map[string]interface{}) *Config {
	cfg := NewDefaultConfig()
	if caps != nil {
		cfg.ReplaceCapabilities(caps)
	}
	return cfg
}

// -----------------------------------------------------------------------------

// UnmarshalYAML decodes YAML into Common, Local, and an immutable Capabilities snapshot,
// preserving pre-existing default fields on Common when omitted in the YAML document.
func (c *Config) UnmarshalYAML(value *yaml.Node) error {
	type configYAML struct {
		Common       CommonConfig           `yaml:"common"`
		Capabilities map[string]interface{} `yaml:"capabilities"`
		Local        map[string]interface{} `yaml:"local"`
	}
	raw := configYAML{
		Common: c.Common,
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}
	c.Common = raw.Common
	c.Local = raw.Local
	if raw.Capabilities != nil {
		c.ReplaceCapabilities(raw.Capabilities)
	}
	return nil
}

// -----------------------------------------------------------------------------

// MarshalJSON serializes Common, an immutable Capabilities snapshot, and Local to JSON.
func (c *Config) MarshalJSON() ([]byte, error) {
	type configJSON struct {
		Common       CommonConfig           `json:"common"`
		Capabilities map[string]interface{} `json:"capabilities"`
		Local        map[string]interface{} `json:"local"`
	}
	return json.Marshal(configJSON{
		Common:       c.Common,
		Capabilities: c.CapabilitiesSnapshot(),
		Local:        c.Local,
	})
}

// -----------------------------------------------------------------------------

func cloneSections(sections map[string]map[string]string) map[string]map[string]string {
	cp := make(map[string]map[string]string, len(sections))
	for s, kv := range sections {
		secCopy := make(map[string]string, len(kv))
		for k, v := range kv {
			secCopy[k] = v
		}
		cp[s] = secCopy
	}
	return cp
}

// -----------------------------------------------------------------------------

func (c *Config) currentSections() map[string]map[string]string {
	if c == nil {
		return nil
	}
	rt := c.runtime.Load()
	livePtr := c.LiveConfig.Load()
	if rt != nil && (livePtr == nil || livePtr == &rt.Sections) {
		return rt.Sections
	}
	if livePtr != nil {
		return *livePtr
	}
	return nil
}

func (c *Config) currentRuntimeLocked() RuntimeSnapshot {
	rt := c.runtime.Load()
	livePtr := c.LiveConfig.Load()
	if rt != nil && (livePtr == nil || livePtr == &rt.Sections) {
		return *rt
	}
	var sections map[string]map[string]string
	if livePtr != nil {
		sections = *livePtr
	}
	var ver uint64
	if rt != nil {
		ver = rt.Version
	}
	return RuntimeSnapshot{
		Sections: sections,
		Version:  ver,
	}
}

func (c *Config) storeRuntimeLocked(sections map[string]map[string]string, epoch string, version uint64) {
	if sections == nil {
		sections = make(map[string]map[string]string)
	}
	next := &RuntimeSnapshot{
		Sections:    sections,
		ServerEpoch: epoch,
		Version:     version,
	}
	c.runtime.Store(next)
	c.LiveConfig.Store(&next.Sections)
}

// -----------------------------------------------------------------------------

// GetRuntimeSnapshot returns a consistent detached snapshot of live sections, server epoch, and revision.
func (c *Config) GetRuntimeSnapshot() RuntimeSnapshot {
	if c == nil {
		return RuntimeSnapshot{Sections: make(map[string]map[string]string)}
	}
	rt := c.runtime.Load()
	livePtr := c.LiveConfig.Load()
	if rt != nil && (livePtr == nil || livePtr == &rt.Sections) {
		return RuntimeSnapshot{
			Sections:    cloneSections(rt.Sections),
			ServerEpoch: rt.ServerEpoch,
			Version:     rt.Version,
		}
	}
	sections := make(map[string]map[string]string)
	if livePtr != nil {
		sections = cloneSections(*livePtr)
	}
	var ver uint64
	if rt != nil {
		ver = rt.Version
	}
	return RuntimeSnapshot{
		Sections: sections,
		Version:  ver,
	}
}

// GetServerEpoch returns the server incarnation identifier of the current runtime snapshot.
func (c *Config) GetServerEpoch() string {
	if c == nil {
		return ""
	}
	if rt := c.runtime.Load(); rt != nil {
		return rt.ServerEpoch
	}
	return ""
}

// GetVersion returns the last applied configuration revision.
func (c *Config) GetVersion() uint64 {
	if c == nil {
		return 0
	}
	if rt := c.runtime.Load(); rt != nil {
		return rt.Version
	}
	return 0
}

// SetVersion atomically updates the tracked configuration revision while preserving live sections and epoch.
func (c *Config) SetVersion(v uint64) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	c.storeRuntimeLocked(cur.Sections, cur.ServerEpoch, v)
}

// ResetRuntimeRevision clears tracked server epoch and revision without dropping current sections.
func (c *Config) ResetRuntimeRevision() {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	c.storeRuntimeLocked(cur.Sections, "", 0)
}

// -----------------------------------------------------------------------------

// commonFieldLookup returns the static CommonConfig field and whether it is configured (non-empty).
func (c *Config) commonFieldLookup(key string) (string, bool) {
	switch key {
	case "name":
		return c.Common.Name, c.Common.Name != ""
	case "brain_id":
		return c.Common.BrainID, c.Common.BrainID != ""
	case "public_ip":
		return c.Common.PublicIP, c.Common.PublicIP != ""
	case "public_key":
		return c.Common.PublicKey, c.Common.PublicKey != ""
	case "retry_base_ms":
		return c.Common.RetryBaseMS, c.Common.RetryBaseMS != ""
	case "retry_max_sec":
		return c.Common.RetryMaxSec, c.Common.RetryMaxSec != ""
	case "request_timeout_ms":
		return c.Common.RequestTimeoutMS, c.Common.RequestTimeoutMS != ""
	case "tls_mode":
		return c.Common.TLSMode, c.Common.TLSMode != ""
	case "log_level":
		return c.Common.LogLevel, c.Common.LogLevel != ""
	case "wiretap_enabled":
		return c.Common.WiretapEnabled, c.Common.WiretapEnabled != ""
	case "subject_prefix":
		return c.Common.SubjectPrefix, c.Common.SubjectPrefix != ""
	default:
		return "", false
	}
}

// Lookup returns a value and explicit presence flag for (section, key) lock-free and allocation-free.
// Distinguishes an existing empty value ("", true) from a missing key ("", false).
// Checks live synchronized state first; for section "common", falls back to configured CommonConfig fields.
func (c *Config) Lookup(section, key string) (string, bool) {
	if c == nil {
		return "", false
	}
	if live := c.currentSections(); live != nil {
		if s, ok := live[section]; ok {
			if val, ok := s[key]; ok {
				return val, true
			}
		}
	}
	if section == "common" {
		return c.commonFieldLookup(key)
	}
	return "", false
}

// Get returns a value from a specified section and key lock-free.
// Checks live synchronized state first; for section "common", falls back to static CommonConfig fields.
// Returns an empty string if not found.
func (c *Config) Get(section, key string) string {
	val, _ := c.Lookup(section, key)
	return val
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

	cur := c.currentRuntimeLocked()
	next := previewSetFrom(cur.Sections, updates)
	c.storeRuntimeLocked(next, cur.ServerEpoch, cur.Version)
}

// ReplaceLive atomically replaces the entire live configuration snapshot under writeMu.
func (c *Config) ReplaceLive(sections map[string]map[string]string) {
	cp := cloneSections(sections)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	c.storeRuntimeLocked(cp, cur.ServerEpoch, cur.Version)
}

// ReplaceRemoteSnapshot atomically replaces live sections together with server epoch and revision.
// Within the same server epoch, older revisions are rejected with ErrStaleSnapshot.
// Across a server restart (different non-empty epoch), the new server snapshot is adopted unconditionally.
func (c *Config) ReplaceRemoteSnapshot(sections map[string]map[string]string, epoch string, version uint64) error {
	cp := cloneSections(sections)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	epochChanged := epoch != "" && cur.ServerEpoch != "" && cur.ServerEpoch != epoch
	if !epochChanged && version > 0 && cur.Version > 0 && version < cur.Version {
		return ErrStaleSnapshot
	}

	nextEpoch := cur.ServerEpoch
	if epoch != "" {
		nextEpoch = epoch
	}
	nextVer := version
	if !epochChanged && version == 0 {
		nextVer = cur.Version
	}

	c.storeRuntimeLocked(cp, nextEpoch, nextVer)
	return nil
}

// ApplyRemoteDelta atomically validates epoch/version monotonicity and applies a delta update.
// Returns (expectedVer, false, ErrVersionGap) without mutating state when a sequence gap occurs,
// or (0, false, ErrEpochMismatch) when a delta arrives from a new server epoch prior to full sync.
func (c *Config) ApplyRemoteDelta(updates map[string]map[string]string, epoch string, version uint64, allowAckedVersion uint64) (uint64, bool, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	if epoch != "" && cur.ServerEpoch != "" && cur.ServerEpoch != epoch {
		return 0, false, ErrEpochMismatch
	}

	if version > 0 {
		if cur.Version > 0 && version <= cur.Version {
			if allowAckedVersion == 0 || version != allowAckedVersion {
				return 0, false, ErrStaleUpdate
			}
		} else if cur.Version > 0 && version > cur.Version+1 {
			return cur.Version + 1, false, ErrVersionGap
		}
	}

	nextSections := previewSetFrom(cur.Sections, updates)
	nextEpoch := cur.ServerEpoch
	if nextEpoch == "" && epoch != "" {
		nextEpoch = epoch
	}
	nextVer := cur.Version
	if version > nextVer {
		nextVer = version
	}

	c.storeRuntimeLocked(nextSections, nextEpoch, nextVer)
	return 0, true, nil
}

// ApplyCommittedMutation applies a server-acknowledged mutation only if the FIFO broadcast stream
// has not already advanced runtime state to ackVersion or higher (preventing stale overwrites).
func (c *Config) ApplyCommittedMutation(updates map[string]map[string]string, epoch string, ackVersion uint64) {
	if updates == nil {
		return
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	sameEpoch := epoch == "" || cur.ServerEpoch == "" || cur.ServerEpoch == epoch
	if ackVersion > 0 && sameEpoch && cur.Version >= ackVersion {
		return
	}

	nextSections := previewSetFrom(cur.Sections, updates)
	nextEpoch := cur.ServerEpoch
	if epoch != "" {
		nextEpoch = epoch
	}
	nextVer := cur.Version
	if ackVersion > nextVer || !sameEpoch {
		nextVer = ackVersion
	}
	c.storeRuntimeLocked(nextSections, nextEpoch, nextVer)
}

// ApplyCommittedDeletion applies a server-acknowledged deletion only if the FIFO FULL_REFRESH stream
// has not already advanced runtime state to ackVersion or higher.
func (c *Config) ApplyCommittedDeletion(deletions map[string][]string, epoch string, ackVersion uint64) {
	if len(deletions) == 0 {
		return
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	sameEpoch := epoch == "" || cur.ServerEpoch == "" || cur.ServerEpoch == epoch
	if ackVersion > 0 && sameEpoch && cur.Version >= ackVersion {
		return
	}

	nextSections := deleteFrom(cur.Sections, deletions)
	nextEpoch := cur.ServerEpoch
	if epoch != "" {
		nextEpoch = epoch
	}
	nextVer := cur.Version
	if ackVersion > nextVer || !sameEpoch {
		nextVer = ackVersion
	}
	c.storeRuntimeLocked(nextSections, nextEpoch, nextVer)
}

// -----------------------------------------------------------------------------

// PreviewSet calculates the resulting configuration map after applying updates
// but DOES NOT store it. Uses path-copying to clone only touched sections while
// structurally sharing untouched immutable sections. Supports "__DELETED__" sentinel values.
func (c *Config) PreviewSet(updates map[string]map[string]string) *map[string]map[string]string {
	if updates == nil {
		snap := c.GetRuntimeSnapshot().Sections
		return &snap
	}

	newMap := previewSetFrom(c.currentSections(), updates)
	return &newMap
}

// ApplyLocalSetWithOCC atomically validates expectedVersion, merges updates, and increments
// the local runtime revision under a single writeMu acquisition (race-free standalone OCC).
func (c *Config) ApplyLocalSetWithOCC(updates map[string]map[string]string, expectedVersion uint64, conflictErr error) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	if expectedVersion > 0 && expectedVersion != cur.Version {
		return conflictErr
	}
	next := cur.Sections
	if updates != nil {
		next = previewSetFrom(cur.Sections, updates)
	}
	c.storeRuntimeLocked(next, cur.ServerEpoch, cur.Version+1)
	return nil
}

// ApplyLocalDeleteWithOCC atomically validates expectedVersion, deletes keys/sections, and
// increments the local runtime revision under a single writeMu acquisition.
func (c *Config) ApplyLocalDeleteWithOCC(deletions map[string][]string, expectedVersion uint64, conflictErr error) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	cur := c.currentRuntimeLocked()
	if expectedVersion > 0 && expectedVersion != cur.Version {
		return conflictErr
	}
	next := cur.Sections
	if len(deletions) > 0 && cur.Sections != nil {
		next = deleteFrom(cur.Sections, deletions)
	}
	c.storeRuntimeLocked(next, cur.ServerEpoch, cur.Version+1)
	return nil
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

	cur := c.currentRuntimeLocked()
	if cur.Sections == nil {
		return
	}
	next := deleteFrom(cur.Sections, deletions)
	c.storeRuntimeLocked(next, cur.ServerEpoch, cur.Version)
}
