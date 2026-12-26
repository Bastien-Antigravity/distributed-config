---
microservice: distributed-config
type: documentation
status: active
tags:
- '#ai/ignore'
- '#zone/3-fleet'
- '#type/documentation'
- '#service/distributed-config'
- '#state/active'
---
# Architecture Overview

The `distributed-config` project is a robust, strategy-based configuration management library designed for high-performance, polyglot environments. It emphasizes thread-safety, real-time updates (hot-reloading), and environment-specific behaviors.

## Core Design Principles

### Strategy-Based Configuration
The system uses a "Strategy" pattern to handle different execution environments.
-   **CloudStrategy**: Unified logic for `production` (`RequireFile: false`), `staging` (`ReadOnly: true`, `RequireFile: false` — Environment-First parity with `production`), and `test` (`NewTestStrategy()` in `src/strategies/cloud.go` with `RequireFile: true` and opt-in `CHECK_TEST_IPS=true`, zero hardcoded `127.0.0.2` defaults).
-   **StandaloneStrategy**: File-only mode enforcing `ValidateUniquePorts()`.
-   **Location**: `src/strategies/`

### Layered Configuration Loading
Configuration is resolved through a deterministic hierarchy:
1.  **Minimal Baselines**: Ecosystem resilience/observability defaults in `src/core/defaults.go` (zero hardcoded service IPs or ports).
2.  **File Discovery**: Local YAML files (`CONFIG_PATH` / `SHARED_CONFIG_PATH` / `<profile>.yaml` / `standalone.yaml`).
3.  **Environment Expansion**: Dynamic replacement of `${VAR}`, `${VAR:default}`, and `${VAR:-default}` tokens in YAML (`ProcessNode`).
4.  **Pre-Network & Post-Hydration Gates**: Profile IP checks (`CheckProductionIPs` / `CheckTestIPs`), `ValidateMandatoryServices()`, and `ValidateUniquePorts()` fail fast before opening sockets or starting `Watch()`.
5.  **Remote Sync**: (`CloudStrategy`) Hydrates and continuously streams dynamic `LiveConfig` updates from `config-server`.

### Read-Copy-Update (RCU) for Performance
To keep reads lock-free, the core configuration uses atomic pointer snapshots paired with a writer lock (`writeMu`):
-   **Implementation**: `src/core/config.go` and `src/core/capabilities.go` maintain `runtime atomic.Pointer[RuntimeSnapshot]` (bundling `Sections`, `ServerEpoch`, and `Version`), synchronized `LiveConfig atomic.Pointer[map[string]map[string]string]`, lock-free CAS `capabilities atomic.Pointer[map[string]interface{}]`, and lock-free `atomicLogger atomic.Pointer[utils.Logger]`. Mutations (`Set`, `Delete`, `ReplaceLive`, `ApplyLocalSetWithOCC`, `ApplyLocalDeleteWithOCC`, `ReplaceRemoteSnapshot`, `ApplyRemoteDelta`, `ApplyCommittedMutation`, `ApplyCommittedDeletion`) are serialized under `writeMu sync.Mutex`.
-   **Benefit**: Readers (`Get`, `GetVersion`, `GetLogger`, `ResolveCapability`, `GetCapability`, `GetAddress`, `CapabilitiesSnapshot`) execute without lock contention (`Get(section, key)` and `GetVersion()` are `0 B/op, 0 allocs/op` per `BenchmarkConfig_Get` / `BenchmarkConfig_GetVersion`; `getAddr` uses zero-alloc `equalCapSlug` with `1 allocs/op` for `net.JoinHostPort`), while concurrent writers and background snapshots never overwrite each other.
-   **Dynamic Capability Resolution**: `GetAddress()`, `GetGRPCAddress()`, and `GetRESTAddress()` resolve capabilities added dynamically via `LiveConfig` even when absent from static `capabilities`.

### Optimistic Concurrency Control (OCC) & Write Outcomes
For sensitive read-modify-write workflows:
-   **Per-Request Opt-in**: Call `cfg.SetWithOutcome(updates, expectedVersion)` / `cfg.SetWithOCC(updates, expectedVersion)` or `client.UpdateConfigMapWithOCC()`.
-   **Explicit Write Outcomes**: Returns `WriteCommitted` (server **in-memory** `ACK`; disk persistence on `config-server` is async/debounced), `WriteRejected` (e.g., `ErrConfigServerOffline` or `ErrVersionConflict`, with no local mutation), or `WriteLocalOnly` (via standalone strategy or explicit `cfg.SetLocalOnly()`).
-   **Version Discovery**: `cfg.GetVersion()` and `cfg.GetRuntimeSnapshot()` expose the current known server revision and epoch.

### Clean Deletion & Convergence
Deletions are first-class operations:
-   **API**: `cfg.DeleteKey(section, key)`, `cfg.DeleteKeys(deletions)`, and `cfg.DeleteKeysWithOCC(deletions, expectedVersion)`.
-   **Sentinel Support**: Delta maps containing `"__DELETED__"` sentinel are cleaned up in `PreviewSet`.
-   **Convergence**: `DELETE_SYNC` triggers an elevated `FULL_REFRESH` from `config-server`, swapping the client's in-memory pointer to purge keys completely without tombstones.

## Major Components

### Facade (`src/facade`)
The primary entry point for users. It coordinates the lifecycle of a `Config` instance, managing the active strategy and background sync loops.

### Network (`src/network`)
Provides a resilient client built on **safe-socket** (`auto-hello:<service>` dual-mode local TCP / remote mTLS). It handles:
-   **Single Reader & Multiplexed RPC Routing**: One `readLoop` goroutine per active TCP socket dispatches broadcasts/snapshots via `ConfigProtoHandler` (with lock-free `atomic.Uint64` `lastSeenVersion`/`lastAckedVersion`) and routes `request_id`-correlated direct responses (`GET_SYNC`, `FULL_REFRESH`, `ACK`, `ERROR`) via `requestRouter` (`src/network/request_router.go`, `strconv.AppendUint`).
-   **Drop-In Logger Propagation & Throttled Reconnects**: Forwards `cfg.GetLogger()` live to `safe-socket` via `configLoggerProxy`, emits canonical `LOGON`/`LOGOUT` lifecycle checkpoints, passes `Common.PublicIP` verbatim (zero hardcoded `"127.0.0.1"` fallback), and throttles offline `Watch()` reconnect warnings to 30 seconds (`DEBUG` on intermediate retries).
-   **Hybrid Timeouts & Bounded RPCs**: Uses `safe-socket` hybrid idle timeouts (`60s` local / `30s` Docker client idle) and bounded RPC context timeouts (`DefaultRequestTimeout = 5s`, configurable via `common.request_timeout_ms`).
-   **Watch**: Background reconnection supervisor with jittered exponential backoff.
-   **Epoch & Monotonic Sequence Protection**: Validates `(ServerEpoch, Version)` against `RuntimeSnapshot` (`ReplaceRemoteSnapshot`, `ApplyRemoteDelta`), rejecting stale snapshots/deltas and triggering out-of-band `FullRefreshContext()` on sequence gaps or server epoch changes.

### Security (`src/secret`)
Integrates **RSA-2048 OAEP (SHA-256)** decryption with in-memory private key memoization (keyed by `BASTIEN_PRIVATE_KEY` SHA-256 hash or key file path + mtime + size) and root-confined `os.OpenRoot` per-service scoped key lookup (`BASTIEN_KEYS_DIR` / `/etc/bastien/keys/<service>.pem`). Values prefixed with `ENC(...)` remain ciphertext at load time and are decrypted on-demand via `Decrypt()` / `DecryptForService()` / `DecryptSecret()`, while `ProcessConfigSecrets()` fails fast on raw buffers if any `ENC(...)` token cannot be decrypted.

## Polyglot Support (FFI Bridge, `DISTCONF_ABI_VERSION = 1`)
The project exports its Go-based logic to other languages through a C-compatible ABI.
- **CGO Bridge**: `src/cgo_bridge/` manages wrap-safe opaque `uintptr` session handles with lock-free atomic per-session reference counting (`ConfigSession`, including around C live/registry callbacks) so `Close()` cancels network activity and drains in-flight callers without holding `FacadeMu`.
- **Shared Library**: `cmd/libdistconf/main.go` exports the C symbols (`DistConf_GetABIVersion`, `DistConf_New`, `DistConf_Get`, etc.) with `runtime.LockOSThread()`, `_Thread_local` errors, and `NULL` `*C.char` guards.
- **Bindings**: Located in `distconf/`, all following `ADR-002` static loading (no `dlclose`):
    - **C++**: `distconf/cpp/` (move-only C++17 RAII `DistConfig` + `detail::TakeCString`)
    - **Python**: `distconf/python/` (Bastien modular package + memoized `_LIB_CACHE`)
    - **Rust**: `distconf/rust/` (`libloading 0.9` with one-time cached symbol pointers + `Cargo.lock`)
    - **VBA**: `distconf/vba/`
