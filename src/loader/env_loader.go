package loader

// =============================================================================
// ESSENTIAL PROCESS:
// Environment variable extractor populating ecosystem-level CommonConfig fields
// and mandatory infrastructure capability bootstrap coordinates from OS env vars.
//
// DATA FLOW:
// 1. Input: OS environment variables via os.LookupEnv.
// 2. Logic: Applies explicit non-empty overrides to CommonConfig and mandatory capability entries.
// 3. Output: Updated CommonConfig and Capabilities snapshot on the target *core.Config pointer.
//
// KEY PARAMETERS:
// - NAME / BRAIN_ID / PUBLIC_IP / HOST_IP: Service and tenant identity coordinates.
// - RETRY_BASE_MS / RETRY_MAX_SEC / REQUEST_TIMEOUT_MS: Transport resilience timing overrides.
// - TLS_MODE / LOG_LEVEL / WIRETAP_ENABLED / NATS_SUBJECT_PREFIX: Security, logging, telemetry, and NATS scope.
// - CF_IP / CF_PORT / LS_IP / LS_PORT: Mandatory infrastructure bootstrap addresses.
// =============================================================================

import (
	"os"
	"strings"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
)

// -----------------------------------------------------------------------------

func setCapabilityEnv(config *core.Config, capName, key, envVar string) {
	val, exists := os.LookupEnv(envVar)
	if !exists {
		return
	}
	config.MergeCapabilities(map[string]interface{}{
		capName: map[string]interface{}{
			key: val,
		},
	})
}

// -----------------------------------------------------------------------------

func LoadCommonFromEnv(config *core.Config) {
	if val, exists := os.LookupEnv("NAME"); exists {
		config.Common.Name = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("BRAIN_ID"); exists {
		config.Common.BrainID = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("PUBLIC_IP"); exists && strings.TrimSpace(val) != "" {
		config.Common.PublicIP = strings.TrimSpace(val)
	} else if val, exists := os.LookupEnv("HOST_IP"); exists && strings.TrimSpace(val) != "" && config.Common.PublicIP == "" {
		config.Common.PublicIP = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("RETRY_BASE_MS"); exists && strings.TrimSpace(val) != "" {
		config.Common.RetryBaseMS = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("RETRY_MAX_SEC"); exists && strings.TrimSpace(val) != "" {
		config.Common.RetryMaxSec = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("REQUEST_TIMEOUT_MS"); exists && strings.TrimSpace(val) != "" {
		config.Common.RequestTimeoutMS = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("TLS_MODE"); exists && strings.TrimSpace(val) != "" {
		config.Common.TLSMode = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("LOG_LEVEL"); exists && strings.TrimSpace(val) != "" {
		config.Common.LogLevel = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("WIRETAP_ENABLED"); exists && strings.TrimSpace(val) != "" {
		config.Common.WiretapEnabled = strings.TrimSpace(val)
	}
	if val, exists := os.LookupEnv("NATS_SUBJECT_PREFIX"); exists && strings.TrimSpace(val) != "" {
		config.Common.SubjectPrefix = strings.TrimSpace(val)
	}

	// Environment-First bootstrapping for mandatory infrastructure services
	setCapabilityEnv(config, "config_server", "ip", "CF_IP")
	setCapabilityEnv(config, "config_server", "port", "CF_PORT")
	setCapabilityEnv(config, "log_server", "ip", "LS_IP")
	setCapabilityEnv(config, "log_server", "port", "LS_PORT")
}
