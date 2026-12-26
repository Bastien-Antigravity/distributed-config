package facade

// =============================================================================
// ESSENTIAL PROCESS:
// Primary developer-facing Config facade wrapping core atomic data structures,
// active strategy lifecycle, network proto handlers, and live callback dispatching.
// Boundary Failure Policy: NewConfigE fails fast on strategy creation, profile load,
// or mandatory synchronization errors while permitting intentional offline cloud boot.
//
// DATA FLOW:
// 1. Input: Profile string ("standalone", "test", "staging", "production") and overrides.
// 2. Logic: Coordinates factory strategy loading, RCU atomic state, write outcomes, and hooks.
// 3. Output: Encapsulated *Config facade ready for client microservice consumption.
//
// KEY PARAMETERS:
// - profile: Selected operational profile determining network sync and caching rules.
// - ParentOnLiveConfUpdate: Client callback executed upon remote or local config mutations.
// =============================================================================

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/factory"
	"github.com/Bastien-Antigravity/distributed-config/src/interfaces"
	"github.com/Bastien-Antigravity/distributed-config/src/loader"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
	"github.com/Bastien-Antigravity/distributed-config/src/utils"
)

// -----------------------------------------------------------------------------

// Config is the primary developer-facing configuration facade.
type Config struct {
	*core.Config
	strategy interfaces.ConfigStrategy
	handler  *network.ConfigProtoHandler

	// Callbacks
	cbMu                   sync.RWMutex
	ParentOnLiveConfUpdate func(map[string]map[string]string)
	ParentOnRegistryUpdate func(map[string][]string)
}

// -----------------------------------------------------------------------------

// NewConfigE initializes the configuration based on profile and fails fast on any startup error.
// Intentional offline cloud boot remains permitted when CloudStrategy.Load succeeds with a valid seed.
func NewConfigE(profile string) (*Config, error) {
	return NewConfigEWithLogger(profile, nil)
}

// NewConfigEWithLogger initializes the configuration with an explicit non-owning Logger
// from the very first cold-path checkpoint and fails fast on any startup error.
func NewConfigEWithLogger(profile string, logger utils.Logger) (*Config, error) {
	cfgData := core.NewDefaultConfig()
	cfgData.SetLogger(logger)

	configWrapper := &Config{
		Config: cfgData,
	}

	profile = strings.TrimSpace(profile)
	cfgData.GetLogger().Info("Initializing Config with Profile: %s", profile)

	strategy, err := factory.NewStrategy(profile)
	if err != nil {
		return nil, fmt.Errorf("distributed-config: create strategy %q: %w", profile, err)
	}
	if strategy == nil {
		return nil, fmt.Errorf("distributed-config: strategy factory returned nil for profile %q", profile)
	}

	configWrapper.strategy = strategy

	if err := strategy.Load(configWrapper.Config); err != nil {
		_ = strategy.Close()
		configWrapper.strategy = nil
		return nil, fmt.Errorf("distributed-config: load profile %q: %w", profile, err)
	}

	configWrapper.handler = strategy.GetHandler()

	if err := strategy.Sync(configWrapper.Config); err != nil && !errors.Is(err, core.ErrConfigServerOffline) {
		_ = strategy.Close()
		configWrapper.strategy = nil
		configWrapper.handler = nil
		return nil, fmt.Errorf("distributed-config: synchronize profile %q: %w", profile, err)
	}

	return configWrapper, nil
}

// -----------------------------------------------------------------------------

// NewConfig initializes the configuration based on the requested profile.
// Deprecated: prefer NewConfigE to handle cold-path initialization failures explicitly.
func NewConfig(profile string) *Config {
	cfg, err := NewConfigE(profile)
	if err != nil {
		fallback := core.NewDefaultConfig()
		fallback.GetLogger().Error("Config initialization error (%s): %v", profile, err)
		return &Config{Config: fallback}
	}
	return cfg
}

// -----------------------------------------------------------------------------

// GetVersion returns the last seen server configuration version lock-free.
func (config *Config) GetVersion() uint64 {
	if config.handler != nil {
		return config.handler.GetLastSeenVersion()
	}
	return config.Config.GetVersion()
}

func (config *Config) liveUpdateCallback() func(map[string]map[string]string) {
	config.cbMu.RLock()
	cb := config.ParentOnLiveConfUpdate
	config.cbMu.RUnlock()
	return cb
}

func (config *Config) OnLiveConfUpdate(onLiveConfUpdateFn func(map[string]map[string]string)) {
	config.cbMu.Lock()
	config.ParentOnLiveConfUpdate = onLiveConfUpdateFn
	config.cbMu.Unlock()
	if config.handler != nil {
		config.handler.SetOnLiveConfUpdate(onLiveConfUpdateFn)
	}
}

func (config *Config) OnRegistryUpdate(onRegistryUpdateFn func(map[string][]string)) {
	config.cbMu.Lock()
	config.ParentOnRegistryUpdate = onRegistryUpdateFn
	config.cbMu.Unlock()
	if config.handler != nil {
		config.handler.SetOnRegistryUpdate(onRegistryUpdateFn)
	}
}

// -----------------------------------------------------------------------------

// Set overrides core.Config.Set to trigger local callbacks and global synchronization.
func (config *Config) Set(updates map[string]map[string]string) error {
	if config.strategy != nil {
		if err := config.strategy.Set(config.Config, updates); err != nil {
			config.GetLogger().Error("Strategy.Set failed: %v", err)
			return err
		}

		// Single Source of Truth Eventing:
		// If pushing to a central server, Watch() delivers BROADCAST_SYNC to observers.
		name := config.strategy.Name()
		if name == "production" || name == "test" {
			return nil
		}
	} else {
		config.Config.Set(updates)
	}

	if cb := config.liveUpdateCallback(); cb != nil {
		cb(*config.LiveConfig.Load())
	}
	return nil
}

// SetSingle is a helper for updating a single configuration value.
func (config *Config) SetSingle(section, key, value string) error {
	return config.Set(map[string]map[string]string{
		section: {key: value},
	})
}

// -----------------------------------------------------------------------------

// SetWithOCC updates configuration with optimistic concurrency control.
// Returns ErrVersionConflict if expectedVersion does not match server version.
func (config *Config) SetWithOCC(updates map[string]map[string]string, expectedVersion uint64) error {
	_, err := config.SetWithOutcome(updates, expectedVersion)
	return err
}

// SetWithOutcome updates configuration with OCC and returns an explicit WriteOutcome.
func (config *Config) SetWithOutcome(updates map[string]map[string]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if config.strategy != nil {
		outcome, err := config.strategy.SetWithOutcome(config.Config, updates, expectedVersion)
		if err != nil {
			config.GetLogger().Error("Strategy.SetWithOutcome failed (%s): %v", outcome.String(), err)
			return outcome, err
		}
		if outcome == core.WriteLocalOnly {
			if cb := config.liveUpdateCallback(); cb != nil {
				cb(*config.LiveConfig.Load())
			}
		}
		return outcome, nil
	}

	config.Config.Set(updates)
	if cb := config.liveUpdateCallback(); cb != nil {
		cb(*config.LiveConfig.Load())
	}
	return core.WriteLocalOnly, nil
}

// SetLocalOnly explicitly applies a local process-only configuration override without
// claiming distributed persistence to config-server.
func (config *Config) SetLocalOnly(updates map[string]map[string]string) (core.WriteOutcome, error) {
	config.Config.Set(updates)
	if cb := config.liveUpdateCallback(); cb != nil {
		cb(*config.LiveConfig.Load())
	}
	return core.WriteLocalOnly, nil
}

// -----------------------------------------------------------------------------

// DeleteKeys removes specified section keys from live configuration and syncs to server.
func (config *Config) DeleteKeys(deletions map[string][]string) error {
	_, err := config.DeleteKeysWithOutcome(deletions, 0)
	return err
}

// -----------------------------------------------------------------------------

// DeleteKeysWithOCC removes specified section keys with OCC validation.
// Returns ErrVersionConflict if expectedVersion does not match server version.
func (config *Config) DeleteKeysWithOCC(deletions map[string][]string, expectedVersion uint64) error {
	_, err := config.DeleteKeysWithOutcome(deletions, expectedVersion)
	return err
}

// DeleteKeysWithOutcome removes specified section keys with OCC and returns an explicit WriteOutcome.
func (config *Config) DeleteKeysWithOutcome(deletions map[string][]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if config.strategy != nil {
		outcome, err := config.strategy.DeleteKeysWithOutcome(config.Config, deletions, expectedVersion)
		if err != nil {
			config.GetLogger().Error("Strategy.DeleteKeysWithOutcome failed (%s): %v", outcome.String(), err)
			return outcome, err
		}
		if outcome == core.WriteLocalOnly {
			if cb := config.liveUpdateCallback(); cb != nil {
				cb(*config.LiveConfig.Load())
			}
		}
		return outcome, nil
	}

	config.Config.Delete(deletions)
	if cb := config.liveUpdateCallback(); cb != nil {
		cb(*config.LiveConfig.Load())
	}
	return core.WriteLocalOnly, nil
}

// -----------------------------------------------------------------------------

// DeleteKey removes a single key from a section.
func (config *Config) DeleteKey(section, key string) error {
	return config.DeleteKeys(map[string][]string{
		section: {key},
	})
}

// -----------------------------------------------------------------------------

// Sync manually triggers a refresh from the underlying strategy (e.g. Config Server).
func (config *Config) Sync() error {
	if config.strategy == nil {
		return fmt.Errorf("no strategy associated with this configuration")
	}
	return config.strategy.Sync(config.Config)
}

// Reload manually re-triggers the configuration loading from its primary source (e.g., file).
func (config *Config) Reload() error {
	if config.strategy == nil {
		return fmt.Errorf("no strategy associated with this configuration")
	}
	_ = config.strategy.Close()
	if err := config.strategy.Load(config.Config); err != nil {
		return err
	}
	config.handler = config.strategy.GetHandler()
	if config.handler != nil {
		config.cbMu.RLock()
		liveCb := config.ParentOnLiveConfUpdate
		regCb := config.ParentOnRegistryUpdate
		config.cbMu.RUnlock()
		if liveCb != nil {
			config.handler.SetOnLiveConfUpdate(liveCb)
		}
		if regCb != nil {
			config.handler.SetOnRegistryUpdate(regCb)
		}
	}
	return nil
}

// -----------------------------------------------------------------------------

// Close shuts down any active resources associated with the configuration strategy.
func (config *Config) Close() error {
	if config.strategy != nil {
		return config.strategy.Close()
	}
	return nil
}

// -----------------------------------------------------------------------------

// ShareConfig overrides core.Config.ShareConfig to ensure updates are synchronized
// according to the current strategy (e.g., pushed to Config Server in Production).
func (config *Config) ShareConfig(payload interface{}) error {
	updates, err := core.ParseSharePayload(payload)
	if err != nil {
		return err
	}
	return config.Set(updates)
}

// -----------------------------------------------------------------------------

// ShareConfigWithOCC converts payload and updates configuration with optimistic concurrency control.
func (config *Config) ShareConfigWithOCC(payload interface{}, expectedVersion uint64) error {
	updates, err := core.ParseSharePayload(payload)
	if err != nil {
		return err
	}
	return config.SetWithOCC(updates, expectedVersion)
}

// -----------------------------------------------------------------------------

// ApplyFileOverride loads a YAML file, expands environment variables, and merges standard
// sections into the current configuration. It returns the 'local' section as a JSON string
// to be managed by the calling AppConfig wrapper.
func (config *Config) ApplyFileOverride(filePath string) (string, error) {
	if err := loader.LoadYAML(filePath, config.Config); err != nil {
		return "", fmt.Errorf("failed to apply override file: %w", err)
	}
	if err := config.Config.ValidateUniquePorts(); err != nil {
		return "", fmt.Errorf("failed to apply override file: %w", err)
	}

	localJSON := "{}"
	if len(config.Config.Local) > 0 {
		b, err := json.Marshal(config.Config.Local)
		if err == nil {
			localJSON = string(b)
		}
	}

	config.GetLogger().Info("Standardized File Override applied from: %s", filePath)
	return localJSON, nil
}
