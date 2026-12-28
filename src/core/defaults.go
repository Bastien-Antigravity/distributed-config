package core

// =============================================================================
// ESSENTIAL PROCESS:
// Instantiates an empty, initialized in-memory Config struct with coherent
// ecosystem operational baselines and zero silent identity, IP, capability,
// or port fallbacks (enforcing the Fail-Fast configuration contract).
//
// DATA FLOW:
// 1. Input: None.
// 2. Logic: Allocates immutable empty Capabilities, Local, and atomic RuntimeSnapshot
//    structures with named transport-resilience, TLS, logging, and NATS baselines.
// 3. Output: Empty baseline *Config ready for YAML loading, env expansion, and remote LiveConfig sync.
//
// KEY PARAMETERS:
// - DefaultRetryBaseMS / DefaultRetryMaxSec: Reconnect exponential backoff bounds ("100" ms / "5" s).
// - DefaultRequestTimeout / DefaultRequestTimeoutMS: Bounded RPC correlation timeout (5s / 5000 ms).
// - DefaultTLSMode: Dual-mode auto-hello mTLS policy ("auto").
// - DefaultLogLevel: Baseline canonical flexible-logger severity ("INFO").
// - DefaultSubjectPrefix: Canonical NATS control/data-plane subject namespace ("bastien-antigravity").
// =============================================================================

import (
	"strconv"
	"time"
)

// -----------------------------------------------------------------------------

const (
	DefaultRetryBaseMS    = "100"
	DefaultRetryMaxSec    = "5"
	DefaultRequestTimeout = 5 * time.Second
	DefaultTLSMode        = "auto"
	DefaultLogLevel       = "INFO"
	DefaultSubjectPrefix  = "bastien-antigravity"
)

// DefaultRequestTimeoutMS is the millisecond string representation of DefaultRequestTimeout
// stored in CommonConfig.RequestTimeoutMS for YAML, env, and LiveConfig parity.
var DefaultRequestTimeoutMS = strconv.FormatInt(DefaultRequestTimeout.Milliseconds(), 10)

// -----------------------------------------------------------------------------

func NewDefaultConfig() *Config {
	initialLive := make(map[string]map[string]string)
	cfg := &Config{
		Common: CommonConfig{
			RetryBaseMS:      DefaultRetryBaseMS,
			RetryMaxSec:      DefaultRetryMaxSec,
			RequestTimeoutMS: DefaultRequestTimeoutMS,
			TLSMode:          DefaultTLSMode,
			LogLevel:         DefaultLogLevel,
			SubjectPrefix:    DefaultSubjectPrefix,
		},
		Local: make(map[string]interface{}),
	}
	cfg.ReplaceCapabilities(make(map[string]interface{}))
	cfg.storeRuntimeLocked(initialLive, "", 0)
	cfg.SetLogger(nil)
	return cfg
}
