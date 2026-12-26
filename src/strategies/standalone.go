package strategies

// =============================================================================
// ESSENTIAL PROCESS:
// Standalone configuration strategy operating completely offline without
// network dependencies, loading strictly from local YAML files and env vars.
//
// DATA FLOW:
// 1. Input: Local YAML files and system environment variables.
// 2. Logic: Merges local file contents into default config; sync is disabled.
// 3. Output: Populated *core.Config instance without active network clients.
//
// KEY PARAMETERS:
// - CONFIG_PATH: Optional environment override to local YAML path.
// =============================================================================

import (
	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/loader"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
)

// -----------------------------------------------------------------------------

// StandaloneStrategy: Local YAML only. No Server.
//
// 1. Common Config:
//   - Source: Generated Defaults -> File -> Environment Overrides.
//   - Logic: Local file authoritative.
//
// 2. Live Config:
//   - Behavior: Remains empty (No Server connection).
//
// 3. Persistence / Dump:
//   - On Missing File: Fails fast (never auto-generates skeleton files).
//   - Sync: Disabled.
// -----------------------------------------------------------------------------

type StandaloneStrategy struct{}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) Name() string { return "standalone" }

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) Load(cfg *core.Config) error {
	cfg.GetLogger().Info("Strategy: Standalone")

	// 1. Resolve Path (Exe name or config/ fallback)
	fullPath := loader.ResolveConfigPath("standalone")

	// 2. Load File (Fails fast if missing)
	if err := loader.LoadConfigFromFile(cfg, fullPath); err != nil {
		return err
	}

	// 3. Env Load (Overrides NAME/capabilities if provided dynamically)
	loader.LoadCommonFromEnv(cfg)

	// 4. Validate unique IP:Port endpoints on the cold path
	return cfg.ValidateUniquePorts()
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) Sync(cfg *core.Config) error {
	// No sync in standalone
	return nil
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) Set(cfg *core.Config, updates map[string]map[string]string) error {
	_, err := s.SetWithOutcome(cfg, updates, 0)
	return err
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) SetWithOCC(cfg *core.Config, updates map[string]map[string]string, expectedVersion uint64) error {
	_, err := s.SetWithOutcome(cfg, updates, expectedVersion)
	return err
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) SetWithOutcome(cfg *core.Config, updates map[string]map[string]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if err := cfg.ApplyLocalSetWithOCC(updates, expectedVersion, network.ErrVersionConflict); err != nil {
		return core.WriteRejected, err
	}
	return core.WriteLocalOnly, nil
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) DeleteKeys(cfg *core.Config, deletions map[string][]string) error {
	_, err := s.DeleteKeysWithOutcome(cfg, deletions, 0)
	return err
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) DeleteKeysWithOCC(cfg *core.Config, deletions map[string][]string, expectedVersion uint64) error {
	_, err := s.DeleteKeysWithOutcome(cfg, deletions, expectedVersion)
	return err
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) DeleteKeysWithOutcome(cfg *core.Config, deletions map[string][]string, expectedVersion uint64) (core.WriteOutcome, error) {
	if err := cfg.ApplyLocalDeleteWithOCC(deletions, expectedVersion, network.ErrVersionConflict); err != nil {
		return core.WriteRejected, err
	}
	return core.WriteLocalOnly, nil
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) GetHandler() *network.ConfigProtoHandler {
	return nil
}

// -----------------------------------------------------------------------------

func (s *StandaloneStrategy) Close() error {
	return nil
}
