package strategies

// =============================================================================
// ESSENTIAL PROCESS:
// Unified cloud configuration strategy implementation for Staging, Test, and Production,
// connecting over safe-socket to config-server for dynamic LiveConfig synchronization.
// Boundary Failure Policy: Cold-path Load fails fast on missing mandatory services or
// invalid IPs while permitting intentional offline cloud boot with background Watch()
// self-healing. Distributed writes reject offline mutations with ErrConfigServerOffline
// without silent local mutation.
//
// DATA FLOW:
// 1. Input: Config server network streams, local YAML files, and environment overrides.
// 2. Logic: Publishes immutable capability snapshots, validates production IPs, and
//    coordinates versioned server mutations.
// 3. Output: Populated *core.Config with active single-reader synchronization supervisor.
//
// KEY PARAMETERS:
// - Profile: "production", "staging", or "test".
// - ReadOnly: Flag disabling distributed server writes in staging environments.
// =============================================================================

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/loader"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
)

// -----------------------------------------------------------------------------

// CloudStrategy: Unified strategy for Staging, Test, and Production.
type CloudStrategy struct {
	Client      *network.Client
	Profile     string // "production", "staging", or "test"
	ReadOnly    bool   // Disables remote sync/authoritative updates
	RequireFile bool   // Fails fast if local YAML file is missing
}

// NewTestStrategy returns the canonical CloudStrategy configured for the "test" profile.
func NewTestStrategy() *CloudStrategy {
	return &CloudStrategy{
		Profile:     "test",
		ReadOnly:    false,
		RequireFile: true,
	}
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Name() string { return s.Profile }

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Load(cfg *core.Config) error {
	cfg.GetLogger().Info("Strategy: Cloud (%s)", s.Profile)

	// 1. Initial File Load (Reads YAML from disk once without extra stat; fails fast when RequireFile is true)
	fullPath := loader.ResolveConfigPath(s.Profile)
	var fileExists bool
	if s.RequireFile {
		if err := loader.LoadConfigFromFile(cfg, fullPath); err != nil {
			return err
		}
		fileExists = true
	} else {
		loaded, err := loader.LoadConfigFromFileOptional(cfg, fullPath)
		if err != nil {
			return err
		}
		fileExists = loaded
	}

	fileName := cfg.Common.Name
	filePublicIP := cfg.Common.PublicIP
	fileCaps := cfg.CapabilitiesSnapshot()

	// 2. Env Load (Overrides IP or NAME if provided dynamically)
	loader.LoadCommonFromEnv(cfg)
	seedCaps := cfg.CapabilitiesSnapshot()

	// Finalize Common metadata once on the cold path so background sync callbacks never race on cfg.Common.
	if fileExists {
		if fileName != "" && os.Getenv("NAME") == "" {
			cfg.Common.Name = fileName
		}
		if filePublicIP != "" {
			cfg.Common.PublicIP = filePublicIP
		}

		// Pre-network cold-path fail-fast validation (FEAT-009): never open a socket or push
		// invalid profile IPs or colliding IP:Port endpoints to config-server.
		if s.Profile == "production" {
			if err := loader.CheckProductionIPs(cfg); err != nil {
				return err
			}
		} else if s.Profile == "test" && os.Getenv("CHECK_TEST_IPS") == "true" {
			if err := loader.CheckTestIPs(cfg); err != nil {
				return err
			}
		}
		if err := cfg.ValidateUniquePorts(); err != nil {
			return fmt.Errorf("cloud strategy (%s): validation failed: %w", s.Profile, err)
		}
	}

	// 3. Server Load (with background self-healing when config-server is temporarily offline)
	if s.Client != nil {
		_ = s.Client.Close()
		s.Client = nil
	}
	isExplicitConfigPath := strings.TrimSpace(os.Getenv("CONFIG_PATH")) != ""
	isSeedYAML := !isExplicitConfigPath && filepath.Base(fullPath) == "standalone.yaml"
	applyLocalCapabilityOverrides := func(serverHydrated bool) {
		if !fileExists {
			return
		}
		if serverHydrated && isSeedYAML {
			return
		}
		if len(fileCaps) > 0 {
			cfg.MergeCapabilities(fileCaps)
		}
	}

	serverHydrated := false
	var cs core.ConfigServerCap
	if err := cfg.GetCapability("config_server", &cs); err == nil {
		addr := fmt.Sprintf("%s:%s", cs.IP, cs.Port)
		client, err := network.NewClient(addr, cfg)
		if err == nil {
			client.RequireSync()
			client.Handler.SetOnSyncApplied(func() {
				hydrateCapabilitiesFromLiveConfig(cfg, seedCaps)
				applyLocalCapabilityOverrides(true)
				syncCapabilitiesToLiveConfig(cfg)
			})
			if _, syncErr := client.GetConfig(); syncErr == nil {
				s.Client = client
				serverHydrated = true
				cfg.GetLogger().Info("Cloud (%s): Loaded configuration from Server", s.Profile)
			} else {
				cfg.GetLogger().Warning("Cloud (%s): Failed to load configuration from Server (%v); closing unsynchronized socket", s.Profile, syncErr)
				_ = client.Close()
				if s.Profile != "test" {
					s.Client = network.NewDisconnectedClient(addr, cfg)
					s.Client.RequireSync()
					s.Client.Handler.SetOnSyncApplied(func() {
						hydrateCapabilitiesFromLiveConfig(cfg, seedCaps)
						applyLocalCapabilityOverrides(true)
						syncCapabilitiesToLiveConfig(cfg)
					})
				}
			}
		} else if s.Profile != "test" {
			cfg.GetLogger().Warning("Cloud (%s): Could not connect to Config Server at %s (%v); scheduling background Watch() recovery", s.Profile, addr, err)
			s.Client = network.NewDisconnectedClient(addr, cfg)
			s.Client.RequireSync()
			s.Client.Handler.SetOnSyncApplied(func() {
				hydrateCapabilitiesFromLiveConfig(cfg, seedCaps)
				applyLocalCapabilityOverrides(true)
				syncCapabilitiesToLiveConfig(cfg)
			})
		} else {
			cfg.GetLogger().Warning("Cloud (%s): Could not connect to Config Server at %s: %v", s.Profile, addr, err)
		}
	} else {
		cfg.GetLogger().Error("Cloud (%s): Required capability 'config_server' is missing!", s.Profile)
	}

	// 4. In-Memory File Override (File Wins when an explicit profile YAML exists)
	applyLocalCapabilityOverrides(serverHydrated)
	syncCapabilitiesToLiveConfig(cfg)

	// 5. Integrity Check (Profile-specific)
	if s.Profile == "production" {
		if err := loader.CheckProductionIPs(cfg); err != nil {
			if s.Client != nil {
				_ = s.Client.Close()
				s.Client = nil
			}
			return err
		}
	} else if s.Profile == "test" && os.Getenv("CHECK_TEST_IPS") == "true" {
		if err := loader.CheckTestIPs(cfg); err != nil {
			if s.Client != nil {
				_ = s.Client.Close()
				s.Client = nil
			}
			return err
		}
	}

	// 6. Mandatory Service & Unique Endpoint Validation (Post-Hydration Gate before Watch/Sync)
	if err := cfg.ValidateMandatoryServices(); err != nil {
		if s.Client != nil {
			_ = s.Client.Close()
			s.Client = nil
		}
		return fmt.Errorf("cloud strategy (%s): validation failed: %w", s.Profile, err)
	}
	if err := cfg.ValidateUniquePorts(); err != nil {
		if s.Client != nil {
			_ = s.Client.Close()
			s.Client = nil
		}
		return fmt.Errorf("cloud strategy (%s): validation failed: %w", s.Profile, err)
	}

	// 7. Start background hot-reload / self-healing supervisor after all cold-path checks pass
	if s.Client != nil {
		s.Client.Watch()
	}

	return nil
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Sync(cfg *core.Config) error {
	if s.Client == nil || !s.Client.IsConnected() {
		return fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigServerOffline)
	}
	if !s.Client.IsReadyForMutation() {
		return fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigNotSynchronized)
	}
	if s.ReadOnly {
		cfg.GetLogger().Info("Cloud (%s): Sync push skipped (Read-Only Mode; server connected)", s.Profile)
		return nil
	}

	cfg.GetLogger().Info("Cloud (%s): Syncing updates to Server...", s.Profile)
	return s.Client.UpdateConfig(cfg)
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Set(cfg *core.Config, updates map[string]map[string]string) error {
	if s.ReadOnly {
		// Staging/Read-only behavior: Update locally only.
		cfg.Set(updates)
		return nil
	}
	_, err := s.SetWithOutcome(cfg, updates, 0)
	return err
}

// -----------------------------------------------------------------------------

// SetWithOCC pushes updates with an expected version to validate OCC.
func (s *CloudStrategy) SetWithOCC(cfg *core.Config, updates map[string]map[string]string, expectedVersion uint64) error {
	_, err := s.SetWithOutcome(cfg, updates, expectedVersion)
	return err
}

// -----------------------------------------------------------------------------

// SetWithOutcome pushes updates to config-server and returns an explicit WriteOutcome.
// Rejects offline mutations with ErrConfigServerOffline without mutating local runtime state.
// Note: WriteCommitted confirms server in-memory acceptance (ACK); disk persistence is asynchronous.
func (s *CloudStrategy) SetWithOutcome(cfg *core.Config, updates map[string]map[string]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if s.ReadOnly {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): cannot update in read-only mode", s.Profile)
	}

	if s.Client == nil || !s.Client.IsConnected() {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigServerOffline)
	}
	if !s.Client.IsReadyForMutation() {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigNotSynchronized)
	}

	cfg.GetLogger().Info("Cloud (%s): Pushing authoritative update request (expected version: %d)...", s.Profile, expectedVersion)
	ackVer, epoch, err := s.Client.UpdateConfigMapWithOCCMeta(updates, expectedVersion)
	if err != nil {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): server rejected update: %w", s.Profile, err)
	}

	// Apply locally only if the FIFO broadcast stream has not already advanced to >= ackVer.
	cfg.ApplyCommittedMutation(updates, epoch, ackVer)
	return core.WriteCommitted, nil
}

// -----------------------------------------------------------------------------

// DeleteKeys sends key deletion request to the server and waits for ACK before deleting locally.
func (s *CloudStrategy) DeleteKeys(cfg *core.Config, deletions map[string][]string) error {
	_, err := s.DeleteKeysWithOutcome(cfg, deletions, 0)
	return err
}

// -----------------------------------------------------------------------------

// DeleteKeysWithOCC sends key deletion request to the server with OCC validation.
func (s *CloudStrategy) DeleteKeysWithOCC(cfg *core.Config, deletions map[string][]string, expectedVersion uint64) error {
	_, err := s.DeleteKeysWithOutcome(cfg, deletions, expectedVersion)
	return err
}

// -----------------------------------------------------------------------------

// DeleteKeysWithOutcome sends OCC key deletions and returns an explicit WriteOutcome.
// Rejects offline deletions with ErrConfigServerOffline without mutating local runtime state.
func (s *CloudStrategy) DeleteKeysWithOutcome(cfg *core.Config, deletions map[string][]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if s.ReadOnly {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): cannot delete in read-only mode", s.Profile)
	}

	if s.Client == nil || !s.Client.IsConnected() {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigServerOffline)
	}
	if !s.Client.IsReadyForMutation() {
		return core.WriteRejected, fmt.Errorf("cloud strategy (%s): %w", s.Profile, core.ErrConfigNotSynchronized)
	}

	cfg.GetLogger().Info("Cloud (%s): Pushing OCC key deletions to Server (expected version: %d)...", s.Profile, expectedVersion)
	ackVer, epoch, err := s.Client.DeleteKeysWithOCCMeta(deletions, expectedVersion)
	if err != nil {
		return core.WriteRejected, err
	}

	cfg.ApplyCommittedDeletion(deletions, epoch, ackVer)
	return core.WriteCommitted, nil
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) GetHandler() *network.ConfigProtoHandler {
	if s.Client != nil {
		return s.Client.Handler
	}
	return nil
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Close() error {
	if s.Client != nil {
		return s.Client.Close()
	}
	return nil
}

// -----------------------------------------------------------------------------

// isWildcardBindKey reports whether key is an endpoint host field holding a wildcard bind IP.
func isWildcardBindKey(key, val string) bool {
	return (key == "ip" || key == "grpc_ip" || key == "rest_ip") && core.IsWildcardBindIP(val)
}

// -----------------------------------------------------------------------------

// syncCapabilitiesToLiveConfig extracts scalar string/number/bool fields from the immutable
// capabilities snapshot into a map[string]map[string]string delta and merges them into LiveConfig.
func syncCapabilitiesToLiveConfig(cfg *core.Config) {
	caps := cfg.CapabilitiesSnapshot()
	if len(caps) == 0 {
		return
	}
	capUpdates := make(map[string]map[string]string, len(caps))
	for capName, capVal := range caps {
		sec := make(map[string]string)
		switch capMap := capVal.(type) {
		case map[string]interface{}:
			for k, v := range capMap {
				switch typed := v.(type) {
				case string:
					if typed != "" && !isWildcardBindKey(k, typed) {
						sec[k] = typed
					}
				case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
					sec[k] = fmt.Sprintf("%v", typed)
				}
			}
		case map[string]string:
			for k, v := range capMap {
				if v != "" && !isWildcardBindKey(k, v) {
					sec[k] = v
				}
			}
		}
		if len(sec) > 0 {
			capUpdates[capName] = sec
		}
	}
	if len(capUpdates) > 0 {
		cfg.Set(capUpdates)
	}
}

// -----------------------------------------------------------------------------

// hydrateCapabilitiesFromLiveConfig builds a fresh immutable capabilities snapshot combining
// the cold-path seed capabilities with server-provided LiveConfig sections, preserving nested
// maps/slices against flat string overwrites while purging keys deleted on FULL_REFRESH.
func hydrateCapabilitiesFromLiveConfig(cfg *core.Config, seedCaps map[string]interface{}) {
	live := cfg.GetRuntimeSnapshot().Sections
	if len(live) == 0 {
		return
	}
	baseCfg := core.NewConfigWithCapabilities(seedCaps)
	current := baseCfg.CapabilitiesSnapshot()
	for section, kv := range live {
		if section == "common" || section == "shared" || section == "local" {
			continue
		}
		capMap, ok := current[section].(map[string]interface{})
		if !ok {
			capMap = make(map[string]interface{}, len(kv))
			current[section] = capMap
		}
		for k, v := range kv {
			switch capMap[k].(type) {
			case map[string]interface{}, map[string]string, []interface{}, []string:
				continue
			}
			capMap[k] = v
		}
	}
	cfg.ReplaceCapabilities(current)
}
