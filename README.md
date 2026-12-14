---
microservice: distributed-config
type: repository
status: active
language: go
tags:
- '#service/distributed-config'
- '#domain/configuration'
- '#domain/networking'
- '#zone/3-fleet'
- '#type/repository'
- '#state/active'
---

# Distributed Config

A robust, strategy-based configuration management library for distributed systems in Go.

## Overview

`distributed-config` provides a unified interface for loading, validating, and synchronizing configuration across different environments. It supports local files, environment variables, and remote configuration servers.

## Configuration Loading Process

The library uses a layered approach to build the final configuration:

1.  **Minimal Struct Initialization (`src/core/defaults.go`)**: Initializes an empty `Config` container (ecosystem transport/observability baselines `RetryBaseMS`, `RetryMaxSec`, `RequestTimeoutMS`, `TLSMode`, `LogLevel`, `SubjectPrefix`, immutable empty `Capabilities`, `Local`, and atomic `RuntimeSnapshot`/`LiveConfig`) with **zero silent hardcoded identity, IP, service, or port fallbacks**. Required service capabilities must be supplied via YAML, environment variables, or `config-server` sync.
2.  **Configuration Discovery (`ResolveConfigPath`)**: The library searches for a YAML configuration file in strict priority order:
    *   **Priority 0 — Explicit Environment Overrides (Highest Precedence)**:
        *   `CONFIG_PATH`: Directly specifies the file path (fail-fast if missing when explicitly set) or a directory containing `<profile>.yaml` / `standalone.yaml`.
        *   `SHARED_CONFIG_PATH`: Alternative environment override pointing to a file or shared configuration directory (resolving `<SHARED_CONFIG_PATH>/<profile>.yaml` or `<SHARED_CONFIG_PATH>/standalone.yaml`).
    *   **Priority 1 — Direct YAML Target**: If the target name ends with `.yaml`/`.yml` and exists directly on disk, it is used immediately.
    *   **Priority 2 — Locality & Project-Root Search**: Collects search directories starting from the executable directory (or caller source directory under `go run`) and current working directory, walking up to 4 ancestor levels when inside a repository marker (`.git`, `go.mod`, `Cargo.toml`, `pyproject.toml`):
        1. `<dir>/<profile>.yaml`
        2. `<dir>/standalone.yaml` (fallback when `<profile> != "standalone"`)
    *   **Fallback Path**: `<baseDir>/<profile>.yaml` (or `config.yaml` if no target profile was given).
3.  **Environment Variables**: Values in the YAML file can use `${VAR_NAME:default}` syntax. These are expanded using the system's environment variables at runtime (and `NAME`, `BRAIN_ID`, `PUBLIC_IP`/`HOST_IP`, `RETRY_BASE_MS`, `RETRY_MAX_SEC`, `REQUEST_TIMEOUT_MS`, `TLS_MODE`, `LOG_LEVEL`, `WIRETAP_ENABLED`, `NATS_SUBJECT_PREFIX`, `CF_IP`, `CF_PORT`, `LS_IP`, `LS_PORT` are applied via `LoadCommonFromEnv`).
4.  **Remote Dynamic Sync (`LiveConfig`)**: For `test`, `staging`, and `production`, the library connects to `config-server` to hydrate and continuously stream `LiveConfig` updates (`GET_SYNC` + `Watch()`), while static `common`/`capabilities`/`local:` settings remain anchored by the resolved YAML profile and CLI overrides (`microservice-toolbox` `LoadConfig`).

## Features

- **Multi-Profile Strategy**: Built-in support for `production`, `staging`, `test`, and `standalone` environments.
- **Remote Synchronization**: Automatically fetches and updates configuration from a central server using [safe-socket](https://github.com/Bastien-Antigravity/safe-socket).
- **Secrets Management**: Native support for environment variable expansion (e.g., `${TS_PASSWORD}`).
- **Robust Expansion Engine**: Uses a dedicated Regex-based expansion engine that supports the `${VAR:default}` syntax, ensuring reliable fallbacks even when environment variables are missing.
- **Environment-First Flexibility**: Supports "Pure-Environment" deployments where a local config file is optional. If missing, the system uses `CF_IP`/`CF_PORT` to connect to the central server and hydrate required capabilities.
- **Fail-Safe & Strict**: Enforces "Mandatory Service Validation" (Fail-Fast logic) to ensure critical infrastructure like `log_server` is correctly configured (via any source) before boot.
- **Live Updates & Acknowledged Delta Commits**: Support for dynamic configuration updates via callbacks. Calling `Set()` (bulk) or `SetSingle()` (convenience) pushes delta updates to `config-server`, waits for an authoritative `ACK` response, and applies updates locally with monotonic revision protection against stale broadcasts or delayed full refreshes.
- **High Performance & Lock-Free**: Uses an **Atomic Pointer Swap (RCU)** architecture paired with a writer mutex (`writeMu`). Configuration reads (`Get`, `GetCapability`, `GetAddress`) are 100% lock-free and non-blocking, while concurrent writers (`Set`, `Delete`, `ReplaceLive`) are serialized to prevent lost updates. Dynamic capabilities added via `LiveConfig` resolve addresses seamlessly.
- **Polyglot Ecosystem (v0.0.1)**: Native support for **Python, Rust, C/C++, and VBA** via a centralized CGO-based shared library (`libdistconf`). Achieve 100% architectural parity across your entire microservice fleet with raw error transparency.
 
## 🛡️ Feature Specs & Governance (BDD)
The behavior of this microservice is governed by strict specifications in the **Obsidian Brain** (`02-Business-BDD/02-Behavior-Specs/distributed-config/`):
- **Core Strategy**: [FEAT-001: Configuration Discovery](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-001-Configuration-Discovery.md), [FEAT-002: Environment Expansion](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-002-Environment-Expansion.md), [FEAT-003: Multi-Profile Strategies](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-003-Multi-Profile-Strategies.md)
- **Live Sync & Precedence**: [FEAT-004: Live Sync](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-004-Live-Configuration-Sync.md), [FEAT-005: Configuration Precedence](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-005-Configuration-Precedence.md)
- **Security**: [FEAT-006: Secret Decryption](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-006-Secret-Decryption.md)
- **Polyglot & FFI**: [FEAT-007: CGO FFI Bridge](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-007-CGO-FFI-Bridge.md), [FEAT-011: Memory Space Unification](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-011-Memory-Space-Unification.md), [FEAT-012: Handle Safety](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-012-Handle-Safety.md)
- **Resilience & Validation**: [FEAT-008: Resilience Backoff](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-008-Resilience-Backoff.md), [FEAT-009: Mandatory Service Validation](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-009-Mandatory-Service-Validation.md)
- **Advanced Injection**: [FEAT-010: Shared Config Injection](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-010-Shared-Config-Injection.md)

## Installation

```bash
go get github.com/Bastien-Antigravity/distributed-config
```

### **Shared Library (Polyglot Support)**
For Python, Rust, or C++ integration, build the centralized shared library:
```bash
make build-lib
```
This generates `distconf/libdistconf/libdistconf.so` (or `.dylib` on macOS), which is used by polyglot consumers and the `microservice-toolbox` facades.

## Usage

Import the library and initialize it with your desired profile:

```go
package main

import (
	"fmt"

	distributed_config "github.com/Bastien-Antigravity/distributed-config"
)

func main() {
	// Initialize configuration for "production" environment
	// Options: "production", "staging", "test", "standalone"
	cfg := distributed_config.New("production")

	// Access static configuration values using typed unmarshaling helpers
	fmt.Printf("Service Name: %s\n", cfg.Common.Name)
	
	type GenericServer struct {
		IP   string `json:"ip"`
		Port string `json:"port"`
	}
	var tsDb GenericServer
	if err := cfg.GetCapability("timescaledb", &tsDb); err == nil && tsDb.IP != "" {
		fmt.Printf("DB Host: %s\n", tsDb.IP)
	}

    // Access dynamic (Live) configuration
    // Updates are automatically synchronized and use Atomic Pointer Swaps.
    // For iterating over all values, load the current snapshot:
    if snapshot := cfg.LiveConfig.Load(); snapshot != nil {
        for section, kv := range *snapshot {
            fmt.Printf("LiveConfig section %s has %d keys\n", section, len(kv))
        }
    }

    // Register a callback for when remote configuration is updated
    cfg.OnLiveConfUpdate(func(updates map[string]map[string]string) {
        fmt.Println("Live Configuration updated remotely!")
    })

    // Register a callback for when the Service Registry shifts (nodes join/leave)
    cfg.OnRegistryUpdate(func(registry map[string][]string) {
        fmt.Printf("Active nodes tracking %d services\n", len(registry["active_services"]))
    })

    // Update configuration (Bulk)
    cfg.Set(map[string]map[string]string{
        "custom_section": {"status": "active"},
    })

    // Update configuration (Single - Helper)
    cfg.SetSingle("custom_section", "mode", "optimized")
}
```

## Configuration Profiles

| Profile      | Description |
|---|---|
| **standalone** | Loads from local YAML file only. No network connection. |
| **test**       | Connects to `config-server` (`GET_SYNC` & `Watch()`) to mimic production behavior against test YAML/env configuration (zero hardcoded fallback ports). |
| **staging**    | CloudStrategy (Read-Only). Remote sync disabled. Mandatory local configuration file. |
| **production** | CloudStrategy (Full Sync). Enforces strict safety checks (e.g. No 127.0.0.2). |

## Secrets

You can use environment variables in your YAML configuration files. They will be expanded at runtime:

```yaml
capabilities:
  tele_remote:
    token: "${TR_TOKEN}"
    chat_id: "${TR_CHATID}"
```

## Security & Encryption (v0.0.1)

`distributed-config` supports native RSA encryption for sensitive fields. If a string is wrapped in `ENC(...)`, it remains encrypted in configuration memory and is decrypted on-demand by consuming microservices via `Decrypt()` / `DecryptSecret()`.

### **Key Distribution Policy**
- **Public Key (`public.pem`)**: Non-sensitive. Used by developers to encrypt secrets. Distribute via secure internal channels; **DO NOT** commit to Git.
- **Private Key (`private.pem`)**: Critical secret. **MUST NOT** be committed to Git. In production, mount it at `/etc/bastien/private.pem`.

### **Utilities**
The unified **`config-tool`** is provided in the `cmd/` directory:

1.  **Generate Keys**:
    ```bash
    go run ./cmd/config-tool keygen --dir .
    ```

2.  **Encrypt a Secret**:
    ```bash
    go run ./cmd/config-tool encrypt --key public.pem --token "your-secret-here"
    ```

## **Polyglot Usage (Python/Rust/C++/VBA)**

The `distributed-config` core is exposed via a stable C ABI. 

### **Key Bridge API:** 
- `DistConf_New(profile)`: Initialize a new session.
- `DistConf_Get(handle, section, key)`: Retrieve a value.
- `DistConf_Set(handle, section, key, val)`: Update a value locally (triggers callbacks).
- `DistConf_OnLiveConfUpdate(handle, callback)`: Register a live update listener.
- `DistConf_Sync(handle)`: Force a manual refresh from the Config Server.
- `DistConf_ShareConfig(handle, json)`: Broadcast state (flat or nested map) to the ecosystem.
- `DistConf_ApplyFileOverride(handle, filename)`: Load a local YAML override. Returns a JSON string of the 'local' section.
- `DistConf_ValidateMandatoryServices(handle)`: Ensure the environment satisfies mandatory services.
- `DistConf_Decrypt(handle, ciphertext)`: Decrypt a secret.
- `DistConf_GetLastError()`: Retrieve the last raw engine-level error message.

For high-level usage, refer to the **`distconf/`** directory or the **`microservice-toolbox`** implementations.

---

## Testing

Run the full test suite (including the new RSA round-trip tests):
```bash
go test -v ./...
```
