package core

// =============================================================================
// ESSENTIAL PROCESS:
// Instantiates an empty, initialized in-memory Config struct with zero silent
// capability or port fallbacks (enforcing the Fail-Fast configuration contract).
//
// DATA FLOW:
// 1. Input: None.
// 2. Logic: Allocates non-nil Capabilities, Local, and atomic LiveConfig maps with baseline retry timings.
// 3. Output: Empty baseline *Config ready for YAML loading, env expansion, and remote LiveConfig sync.
//
// KEY PARAMETERS:
// - PublicIP: Default loopback interface string ("127.0.0.1") prior to YAML/env loading.
// - RetryBaseMS / RetryMaxSec: Baseline reconnect backoff bounds ("100" ms / "5" s).
// =============================================================================

// -----------------------------------------------------------------------------

func NewDefaultConfig() *Config {
	initialLive := make(map[string]map[string]string)
	cfg := &Config{
		Common: CommonConfig{
			Name:        "common",
			Reset:       false,
			PublicIP:    "127.0.0.1",
			RetryBaseMS: "100",
			RetryMaxSec: "5",
		},
		Capabilities: make(map[string]interface{}),
		Local:        make(map[string]interface{}),
	}
	cfg.LiveConfig.Store(&initialLive)
	return cfg
}
