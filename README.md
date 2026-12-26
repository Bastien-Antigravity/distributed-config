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
3.  **Environment Variables**: Values in the YAML file can use `${VAR_NAME:default}` or `${VAR_NAME:-default}` syntax (`ProcessNode` in `src/loader/loader.go`). These are expanded using the system's environment variables at runtime (and `NAME`, `BRAIN_ID`, `PUBLIC_IP`/`HOST_IP`, `RETRY_BASE_MS`, `RETRY_MAX_SEC`, `REQUEST_TIMEOUT_MS`, `TLS_MODE`, `LOG_LEVEL`, `WIRETAP_ENABLED`, `NATS_SUBJECT_PREFIX`, `CF_IP`, `CF_PORT`, `LS_IP`, `LS_PORT` are applied via `LoadCommonFromEnv`).
4.  **Remote Dynamic Sync (`LiveConfig`)**: For `test`, `staging`, and `production`, the library connects to `config-server` to hydrate and continuously stream `LiveConfig` updates (`GET_SYNC` + `Watch()`), while static `common`/`capabilities`/`local:` settings remain anchored by the resolved YAML profile and CLI overrides (`microservice-toolbox` `LoadConfig`).

## Features

- **Multi-Profile Strategy**: Built-in support for `production`, `staging`, `test`, and `standalone` environments.
- **Remote Synchronization**: Automatically fetches and updates configuration from a central server using [safe-socket](https://github.com/Bastien-Antigravity/safe-socket). `CloudStrategy.Sync()` returns `core.ErrConfigServerOffline` whenever `config-server` is disconnected, enabling `microservice-toolbox` `ConfigMode` (`REMOTE_REQUIRED` fail-fast vs `REMOTE_OPTIONAL` degraded vs `LOCAL_ONLY`) readiness reporting.
- **Secrets Management**: Native support for environment variable expansion (e.g., `${TS_PASSWORD}`).
- **Robust Expansion Engine**: Uses a dedicated Regex-based expansion engine that supports both `${VAR:default}` and `${VAR:-default}` syntax, ensuring reliable fallbacks even when environment variables are missing.
- **Environment-First Flexibility**: Supports "Pure-Environment" deployments where a local config file is optional. If missing, the system uses `CF_IP`/`CF_PORT` to connect to the central server and hydrate required capabilities.
- **Fail-Safe & Strict**: Enforces `ValidateMandatoryServices()` (`log_server`, `config_server`) and `ValidateUniquePorts()` (failing fast on colliding `(IP, Port)` across TCP/gRPC/REST, including `localhost == 127.0.0.1` and `0.0.0.0`/`::` wildcards, both pre-network and post-hydration).
- **Live Updates, Explicit Write Outcomes & In-Memory `ACK` Semantics**: Supports dynamic configuration updates via callbacks. Calling `Set()`, `SetSingle()`, `SetWithOutcome(updates, expectedVersion)`, or `DeleteKeysWithOutcome(deletions, expectedVersion)` sends mutations to `config-server` and returns an explicit `WriteOutcome` (`WriteCommitted`, `WriteRejected`, or `WriteLocalOnly` — there is no offline write queue). Server `ACK` (`WriteCommitted`) confirms an **in-memory server commit** (disk persistence on `config-server` is debounced asynchronously every 1s). Offline distributed writes return `(WriteRejected, ErrConfigServerOffline)` without mutating local runtime state; intentional process-local overrides use `SetLocalOnly(updates)` (`WriteLocalOnly`).
- **Lock-Free Atomic Reads (RCU)**: Uses atomic pointer snapshots (`RuntimeSnapshot`, `LiveConfig`, lock-free CAS `capabilities`, and lock-free `atomicLogger`) paired with a writer mutex (`writeMu`) serializing runtime mutations (`Set`, `Delete`, `ReplaceLive`, `ApplyLocalSetWithOCC`, `ApplyLocalDeleteWithOCC`, `ReplaceRemoteSnapshot`, `ApplyRemoteDelta`). All read paths (`Get`, `GetVersion`, `GetLogger`, `ResolveCapability`, `GetCapability`, `GetAddress`, `GetGRPCAddress`, `GetRESTAddress`, `CapabilitiesSnapshot`) are **lock-free**; `Get(section, key)` and `GetVersion()` are zero-allocation (`0 B/op, 0 allocs/op`, verified by `BenchmarkConfig_Get` / `BenchmarkConfig_GetVersion` in `src/core/config_test.go`), while `GetAddress` uses zero-alloc `equalCapSlug` (`1 allocs/op` for `net.JoinHostPort`) and `GetCapability` allocates merged maps/JSON buffers for typed unmarshaling. Dynamic capabilities added via `LiveConfig` resolve addresses seamlessly.
- **Canonical 11-Level Non-Owning Drop-In Logger**: Exposes `distributed_config.Logger` (`Debug`, `Stream`, `Info`, `Logon`, `Logout`, `Trade`, `Schedule`, `Report`, `Warning`, `Error`, `Critical`, zero `Close()` ownership), `NewEWithLogger(profile, logger)`, and lock-free `SetLogger(logger)` / `GetLogger()`, propagating live logs down to underlying `safe-socket` transports via `configLoggerProxy` and throttling offline reconnect warnings to 30s (`FEAT-014`).
- **Polyglot Ecosystem (C ABI v1)**: Native support for **Python, Rust (`libloading 0.9` with cached symbols), C/C++, and VBA** via a centralized CGO-based shared library (`libdistconf`, `DISTCONF_ABI_VERSION = 1`). Achieve 100% architectural parity across your entire microservice fleet with raw error transparency and refcounted session draining.
 
## 🛡️ Feature Specs & Governance (BDD)
The behavior of this microservice is governed by strict specifications in the **Obsidian Brain** (`02-Business-BDD/02-Behavior-Specs/distributed-config/`) and architecture records (`03-Tech-Stack/02-Project-Architecture/ADRs/`):
- **Core Strategy**: [FEAT-001: Configuration Discovery](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-001-Configuration-Discovery.md), [FEAT-002: Environment Expansion](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-002-Environment-Expansion.md), [FEAT-003: Multi-Profile Strategies](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-003-Multi-Profile-Strategies.md)
- **Live Sync, OCC & Precedence**: [FEAT-004: Live Sync](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-004-Live-Configuration-Sync.md), [FEAT-005: Configuration Precedence](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-005-Configuration-Precedence.md), [FEAT-013: Epoch-Aware OCC & 3-State Write Outcomes](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-013-Epoch-Aware-OCC-And-Three-State-Write-Outcomes.md)
- **Security**: [FEAT-006: Secret Decryption](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-006-Secret-Decryption.md)
- **Polyglot & FFI**: [FEAT-007: CGO FFI Bridge](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-007-CGO-FFI-Bridge.md), [FEAT-011: Memory Space Unification](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-011-Memory-Space-Unification.md), [FEAT-012: Handle Safety](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-012-Handle-Safety.md)
- **Resilience, Logging & Validation**: [FEAT-008: Resilience Backoff](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-008-Resilience-Backoff.md), [FEAT-009: Mandatory Service Validation](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-009-Mandatory-Service-Validation.md), [FEAT-014: Drop-In Logger Propagation & Reconnect Observability](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-014-Drop-In-Logger-Propagation-And-Reconnect-Observability.md)
- **Advanced Injection**: [FEAT-010: Shared Config Injection](../obsidian-brain/02-Business-BDD/02-Behavior-Specs/distributed-config/FEAT-010-Shared-Config-Injection.md)
- **Architecture & Testing**: [ARCHITECTURE.md](./ARCHITECTURE.md), [TESTING.md](./TESTING.md), [ADR-005](../obsidian-brain/03-Tech-Stack/02-Project-Architecture/ADRs/ADR-005-Distributed-Config-Atomic-RCU-Epoch-OCC-Scoped-Keys-And-Cached-FFI.md)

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
	// Initialize configuration for "production" environment (fail-fast constructor)
	// Options: "production", "staging", "test", "standalone"
	// Note: New(profile) is deprecated because it swallows cold-path initialization errors.
	cfg, err := distributed_config.NewE("production")
	if err != nil {
		panic(err)
	}
	defer cfg.Close()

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

	// Obtain detached snapshots of immutable capabilities and runtime revision state
	caps := cfg.CapabilitiesSnapshot()
	rt := cfg.GetRuntimeSnapshot()
	fmt.Printf("Capabilities: %d | Epoch: %s | Version: %d\n", len(caps), rt.ServerEpoch, rt.Version)

	// Access dynamic (Live) configuration directly via atomic snapshot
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

	// Distributed update with explicit WriteOutcome (WriteCommitted = in-memory server ACK;
	// returns WriteRejected + ErrConfigServerOffline if config-server is unreachable)
	outcome, err := cfg.SetWithOutcome(map[string]map[string]string{
		"custom_section": {"status": "active"},
	}, 0)
	fmt.Printf("Distributed write outcome: %s (err=%v)\n", outcome, err)

	// Explicit process-local override (does not claim distributed commit)
	_, _ = cfg.SetLocalOnly(map[string]map[string]string{
		"custom_section": {"mode": "local-override"},
	})
}
```

## Configuration Profiles

| Profile      | Description |
|---|---|
| **standalone** | Loads from local YAML file only. Enforces `ValidateUniquePorts()`. Atomic standalone OCC via `ApplyLocalSetWithOCC`/`ApplyLocalDeleteWithOCC`. No network connection. |
| **test**       | `NewTestStrategy()` (`CloudStrategy` with `Profile: "test"`, `RequireFile: true`). Connects to `config-server` (`GET_SYNC` & `Watch()`), enforces `CheckTestIPs` when `CHECK_TEST_IPS=true`, and enforces `ValidateUniquePorts()` with zero hardcoded fallback ports/IPs. |
| **staging**    | `CloudStrategy` (`ReadOnly: true`, `RequireFile: false` — Environment-First parity with `production`). Optional local YAML; connects to `config-server` (`GET_SYNC` & `Watch()`), disables outbound `Sync()`, and rejects `SetWithOutcome`/`SetWithOCC`/`DeleteKeysWithOutcome` (`WriteRejected`); legacy `Set()` mutates locally only. |
| **production** | `CloudStrategy` (`ReadOnly: false`, `RequireFile: false`). Enforces `CheckProductionIPs` (no `127.0.0.2` outside `DOCKER_ENV=true`), `ValidateMandatoryServices()`, and `ValidateUniquePorts()`. If `config-server` is temporarily unreachable at boot and a valid local/env seed satisfies mandatory services, boots with a `WARNING` and runs background `Watch()` self-healing. |

## Secrets

You can use environment variables in your YAML configuration files. They will be expanded at runtime:

```yaml
capabilities:
  tele_remote:
    token: "${TR_TOKEN}"
    chat_id: "${TR_CHATID}"
```

## Security & Encryption (v0.0.1)

`distributed-config` supports native **RSA-2048 OAEP (SHA-256)** encryption (`src/secret/crypto.go`) for sensitive fields. If a string is wrapped in `ENC(...)`, it remains encrypted in configuration memory and is decrypted on-demand by consuming microservices via `Decrypt()` / `DecryptForService()` / `DecryptSecret()`.

### **Key Distribution & Private Key Resolution Order**
- **Public Key (`public.pem` / `<service>.pub`)**: Non-sensitive. Used to encrypt secrets; **DO NOT** commit generated private keys to Git.
- **Private Key Precedence** (`src/secret/crypto.go:getPrivateKeyForService`):
  1. `BASTIEN_PRIVATE_KEY` (inline PEM string in environment)
  2. `BASTIEN_PRIVATE_KEY_PATH` (explicit file path override, also set by `--key`)
  3. Per-service scoped private key via root-confined `os.OpenRoot`: `<BASTIEN_KEYS_DIR:-/etc/bastien/keys>/<service>.pem` (hyphen/underscore forms, plus explicit trusted alias `log-shipper` → `watchdog-agent.pem`)
  4. `/etc/bastien/private.pem` (production/container fallback)
  5. `./private.pem` (local development fallback — disabled when `APP_ENV=production`)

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

### **Key Bridge API (`DISTCONF_ABI_VERSION = 1`):** 
- `DistConf_GetABIVersion()`: Return the compile-time C ABI version (`1`).
- `DistConf_New(profile)`: Initialize a new session via `NewE` (returns `0` and populates `DistConf_GetLastError()` on failure).
- `DistConf_Close(handle)`: Remove handle, cancel active network operations, and drain in-flight session callers.
- `DistConf_IsValid(handle)`: Check whether an opaque handle references an active session.
- `DistConf_Get(handle, section, key)`: Retrieve a live configuration value.
- `DistConf_Set(handle, section, key, val)`: Execute strategy-aware `SetSingle` (pushes `PUT_SYNC` to `config-server` in `production`/`test` and fails if offline; updates locally in `standalone`/`staging`).
- `DistConf_GetAddress(handle, capability)` / `DistConf_GetGRPCAddress` / `DistConf_GetRESTAddress`: Resolve capability `host:port` endpoints.
- `DistConf_GetCapability(handle, capability)`: Return merged capability fields as a JSON string.
- `DistConf_GetFullConfig(handle)`: Return full `common`, `capabilities`, and `live` snapshot as JSON.
- `DistConf_OnLiveConfUpdate(handle, callback)`: Register a live update listener.
- `DistConf_OnRegistryUpdate(handle, callback)`: Register a service registry listener.
- `DistConf_Sync(handle)`: Force a manual refresh/sync via the active strategy.
- `DistConf_ShareConfig(handle, json)`: Broadcast state (flat or nested map) to the ecosystem.
- `DistConf_ApplyFileOverride(handle, filename)`: Load a local YAML override, enforce `ValidateUniquePorts()`, and return the `local` section as JSON.
- `DistConf_ValidateMandatoryServices(handle)`: Ensure the environment satisfies mandatory services (`log_server`, `config_server`).
- `DistConf_Decrypt(handle, ciphertext)`: Decrypt an `ENC(...)` secret using the session's scoped RSA private key.
- `DistConf_GetLastError()` / `DistConf_GetLastErrorCode()`: Retrieve the last raw engine-level error message and status code.
- `DistConf_FreeString(ptr)`: Free heap-allocated C strings returned by bridge getters.

For high-level usage, refer to the **`distconf/`** directory or the **`microservice-toolbox`** implementations.

---

## Testing

Run the full standalone race-checked test suite and ABI verification (see [TESTING.md](./TESTING.md) for benchmarks, polyglot SDK suites, and Zone-2 scenarios):
```bash
make verify-standalone
make verify-abi
```
