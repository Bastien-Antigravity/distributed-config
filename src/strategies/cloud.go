package strategies

// =============================================================================
// ESSENTIAL PROCESS:
// Unified cloud configuration strategy implementation for Staging and Production,
// connecting over safe-socket to config-server for dynamic LiveConfig sync.
//
// DATA FLOW:
// 1. Input: Config server network streams, local YAML files, and environment overrides.
// 2. Logic: Merges remote and local configurations; enforces production integrity rules.
// 3. Output: Populated *core.Config with active safe-socket synchronization loops.
//
// KEY PARAMETERS:
// - Profile: "production" (full sync) or "staging" (read-only mode).
// - ReadOnly: Flag disabling writeback/sync mutations in staging environments.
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

// CloudStrategy: Unified strategy for Staging and Production.
// Connects to Config Server for remote configuration.
//
// 1. Common Config:
//   - Source: Environment -> Server -> File.
//   - Logic: Local File is the authoritative source (overrides Server).
//
// 2. Live Config:
//   - Behavior: Fetched from Server (GET).
//
// 3. Persistence / Sync:
//   - On Missing File: Optional. Proceeds with Environment/Server data.
//   - Production: Sync is ACTIVE (PUT to server). Integrity checks enabled.
//   - Staging: Sync is DISABLED (Read-Only). Integrity checks skipped.
// -----------------------------------------------------------------------------

type CloudStrategy struct {
	Client      *network.Client
	Profile     string // "production", "staging", or "test"
	ReadOnly    bool   // Disables remote sync/authoritative updates
	RequireFile bool   // Fails fast if local YAML file is missing
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Name() string { return s.Profile }

// -----------------------------------------------------------------------------

func deepCopyInterfaceMap(src map[string]interface{}) map[string]interface{} {
	if src == nil {
		return nil
	}
	dst := make(map[string]interface{}, len(src))
	for k, v := range src {
		switch typed := v.(type) {
		case map[string]interface{}:
			dst[k] = deepCopyInterfaceMap(typed)
		case map[string]string:
			inner := make(map[string]string, len(typed))
			for sk, sv := range typed {
				inner[sk] = sv
			}
			dst[k] = inner
		default:
			dst[k] = v
		}
	}
	return dst
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Load(cfg *core.Config) error {
	cfg.Logger.Info("Strategy: Cloud (%s)", s.Profile)

	// 1. Initial File Load (Reads YAML from disk once; fails fast when RequireFile is true)
	fullPath := loader.ResolveConfigPath(s.Profile)
	if s.RequireFile {
		if err := loader.LoadConfigFromFile(cfg, fullPath); err != nil {
			return err
		}
	} else {
		if err := loader.LoadConfigFromFileSafe(cfg, fullPath); err != nil {
			return err
		}
	}

	_, statErr := os.Stat(fullPath)
	fileExists := statErr == nil
	fileName := cfg.Common.Name
	filePublicIP := cfg.Common.PublicIP
	fileCaps := deepCopyInterfaceMap(cfg.Capabilities)

	// 2. Env Load (Overrides IP or NAME if provided dynamically)
	loader.LoadCommonFromEnv(cfg)

	// 3. Server Load (with background self-healing when config-server is temporarily offline)
	if s.Client != nil {
		_ = s.Client.Close()
		s.Client = nil
	}
	isExplicitConfigPath := strings.TrimSpace(os.Getenv("CONFIG_PATH")) != ""
	isSeedYAML := !isExplicitConfigPath && filepath.Base(fullPath) == "standalone.yaml"
	applyLocalFileOverrides := func(serverHydrated bool) {
		if !fileExists {
			return
		}
		if serverHydrated && isSeedYAML {
			return
		}
		if len(fileCaps) > 0 {
			cfg.Capabilities = core.DeepMerge(cfg.Capabilities, fileCaps)
		}
		if fileName != "" && os.Getenv("NAME") == "" {
			cfg.Common.Name = fileName
		}
		if filePublicIP != "" {
			cfg.Common.PublicIP = filePublicIP
		}
	}

	serverHydrated := false
	var cs core.ConfigServerCap
	if err := cfg.GetCapability("config_server", &cs); err == nil {
		addr := fmt.Sprintf("%s:%s", cs.IP, cs.Port)
		client, err := network.NewClient(addr, cfg)
		if err == nil {
			s.Client = client
			s.Client.Handler.SetOnSyncApplied(func() {
				hydrateCapabilitiesFromLiveConfig(cfg)
				applyLocalFileOverrides(true)
				syncCapabilitiesToLiveConfig(cfg)
			})
			if _, syncErr := client.GetConfig(); syncErr == nil {
				serverHydrated = true
				cfg.Logger.Info("Cloud (%s): Loaded configuration from Server", s.Profile)
			} else {
				cfg.Logger.Warning("Cloud (%s): Failed to load configuration from Server: %v", s.Profile, syncErr)
			}
		} else if s.Profile != "test" {
			cfg.Logger.Warning("Cloud (%s): Could not connect to Config Server at %s (%v); scheduling background Watch() recovery", s.Profile, addr, err)
			s.Client = network.NewDisconnectedClient(addr, cfg)
			s.Client.Handler.SetOnSyncApplied(func() {
				hydrateCapabilitiesFromLiveConfig(cfg)
				applyLocalFileOverrides(true)
				syncCapabilitiesToLiveConfig(cfg)
			})
		} else {
			cfg.Logger.Warning("Cloud (%s): Could not connect to Config Server at %s: %v", s.Profile, addr, err)
		}
	} else {
		cfg.Logger.Error("Cloud (%s): Required capability 'config_server' is missing!", s.Profile)
	}

	// 4. In-Memory File Override (File Wins when an explicit profile YAML exists)
	// When ResolveConfigPath fell back to standalone.yaml solely as bootstrap seed and
	// config-server hydrated LiveConfig, preserve server-hydrated capabilities as authoritative.
	applyLocalFileOverrides(serverHydrated)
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

	// 6. Mandatory Service Validation
	if err := cfg.ValidateMandatoryServices(); err != nil {
		if s.Client != nil {
			_ = s.Client.Close()
			s.Client = nil
		}
		return fmt.Errorf("cloud strategy (%s): validation failed: %w", s.Profile, err)
	}

	// 7. Start background hot-reload / self-healing listener after all cold-path checks pass
	if s.Client != nil {
		s.Client.Watch()
	}

	return nil
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Sync(cfg *core.Config) error {
	if s.ReadOnly {
		cfg.Logger.Info("Cloud (%s): Sync disabled (Read-Only Mode)", s.Profile)
		return nil
	}

	if s.Client != nil && s.Client.IsConnected() {
		cfg.Logger.Info("Cloud (%s): Syncing updates to Server...", s.Profile)
		return s.Client.UpdateConfig(cfg)
	}
	return nil
}

// -----------------------------------------------------------------------------

func (s *CloudStrategy) Set(cfg *core.Config, updates map[string]map[string]string) error {
	if s.ReadOnly {
		// Staging/Read-only behavior: Update locally only.
		cfg.Set(updates)
		return nil
	}

	if s.Client == nil || !s.Client.IsConnected() {
		// Offline fallback when config-server is not currently reachable
		cfg.Set(updates)
		return nil
	}

	// 1. Push delta to server and wait for ACK confirmation
	cfg.Logger.Info("Cloud (%s): Pushing authoritative update request to Server...", s.Profile)
	if err := s.Client.UpdateConfigMapWithOCC(updates, 0); err != nil {
		return fmt.Errorf("cloud strategy (%s): server rejected update: %w", s.Profile, err)
	}

	// 2. Success! Now apply delta locally
	cfg.Set(updates)
	return nil
}

// -----------------------------------------------------------------------------

// SetWithOCC pushes updates with an expected version to validate OCC.
func (s *CloudStrategy) SetWithOCC(cfg *core.Config, updates map[string]map[string]string, expectedVersion uint64) error {
	if s.ReadOnly {
		return fmt.Errorf("cloud strategy (%s): cannot update in read-only mode", s.Profile)
	}

	if s.Client == nil || !s.Client.IsConnected() {
		cfg.Set(updates)
		return nil
	}

	cfg.Logger.Info("Cloud (%s): Pushing OCC update request (expected version: %d)...", s.Profile, expectedVersion)
	if err := s.Client.UpdateConfigMapWithOCC(updates, expectedVersion); err != nil {
		return err
	}

	cfg.Set(updates)
	return nil
}

// -----------------------------------------------------------------------------

// DeleteKeys sends key deletion request to the server and waits for ACK before deleting locally.
func (s *CloudStrategy) DeleteKeys(cfg *core.Config, deletions map[string][]string) error {
	if s.ReadOnly {
		return fmt.Errorf("cloud strategy (%s): cannot delete in read-only mode", s.Profile)
	}

	if s.Client == nil || !s.Client.IsConnected() {
		cfg.Delete(deletions)
		return nil
	}

	cfg.Logger.Info("Cloud (%s): Pushing key deletions to Server...", s.Profile)
	if err := s.Client.DeleteKeysWithOCC(deletions, 0); err != nil {
		return err
	}

	cfg.Delete(deletions)
	return nil
}

// -----------------------------------------------------------------------------

// DeleteKeysWithOCC sends key deletion request to the server with OCC validation.
func (s *CloudStrategy) DeleteKeysWithOCC(cfg *core.Config, deletions map[string][]string, expectedVersion uint64) error {
	if s.ReadOnly {
		return fmt.Errorf("cloud strategy (%s): cannot delete in read-only mode", s.Profile)
	}

	if s.Client == nil || !s.Client.IsConnected() {
		cfg.Delete(deletions)
		return nil
	}

	cfg.Logger.Info("Cloud (%s): Pushing OCC key deletions to Server (expected version: %d)...", s.Profile, expectedVersion)
	if err := s.Client.DeleteKeysWithOCC(deletions, expectedVersion); err != nil {
		return err
	}

	cfg.Delete(deletions)
	return nil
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

// isWildcardBindIP reports whether a capability key is a bind address field ("ip", "grpc_ip",
// or "rest_ip") whose value is a local wildcard bind address ("0.0.0.0" or "::") that must not
// overwrite peer-routable DNS addresses in config-server's shared LiveConfig store.
func isWildcardBindIP(key, val string) bool {
	if key != "ip" && key != "grpc_ip" && key != "rest_ip" {
		return false
	}
	trimmed := strings.TrimSpace(val)
	return trimmed == "0.0.0.0" || trimmed == "::"
}

// -----------------------------------------------------------------------------

// syncCapabilitiesToLiveConfig extracts scalar string/number/bool fields from cfg.Capabilities
// into a map[string]map[string]string delta and merges them into cfg.LiveConfig via cfg.Set.
func syncCapabilitiesToLiveConfig(cfg *core.Config) {
	if len(cfg.Capabilities) == 0 {
		return
	}
	capUpdates := make(map[string]map[string]string, len(cfg.Capabilities))
	for capName, capVal := range cfg.Capabilities {
		sec := make(map[string]string)
		switch capMap := capVal.(type) {
		case map[string]interface{}:
			for k, v := range capMap {
				switch typed := v.(type) {
				case string:
					if typed != "" && !isWildcardBindIP(k, typed) {
						sec[k] = typed
					}
				case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
					sec[k] = fmt.Sprintf("%v", typed)
				}
			}
		case map[string]string:
			for k, v := range capMap {
				if v != "" && !isWildcardBindIP(k, v) {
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

// hydrateCapabilitiesFromLiveConfig copies server-provided capability sections
// from LiveConfig into cfg.Capabilities before the local YAML override pass.
func hydrateCapabilitiesFromLiveConfig(cfg *core.Config) {
	livePtr := cfg.LiveConfig.Load()
	if livePtr == nil {
		return
	}
	if cfg.Capabilities == nil {
		cfg.Capabilities = make(map[string]interface{})
	}
	for section, kv := range *livePtr {
		if section == "common" || section == "shared" || section == "local" {
			continue
		}
		capMap, ok := cfg.Capabilities[section].(map[string]interface{})
		if !ok {
			capMap = make(map[string]interface{})
			cfg.Capabilities[section] = capMap
		}
		for k, v := range kv {
			switch capMap[k].(type) {
			case map[string]interface{}, map[string]string, []interface{}, []string:
				continue
			}
			capMap[k] = v
		}
	}
}
