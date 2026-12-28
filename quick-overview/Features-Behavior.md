---
microservice: distributed-config
type: documentation
status: active
tags:
- '#ai/ignore'
- '#zone/3-fleet'
- '#type/documentation'
- '#domain/configuration'
- '#service/distributed-config'
- '#state/active'
---
# Features & Behavior

Detailed technical breakdown of the behaviors and logic patterns within `distributed-config`.

## 1. CloudStrategy (Production, Staging & Test)

The `CloudStrategy` (in `src/strategies/cloud.go`) is the primary mechanism for microservices connecting to the central `config-server`.

### Consolidation Logic
To adhere to the **Purger Rule**, `production`, `staging`, and `test` all run directly on `CloudStrategy` (`NewTestStrategy()` in `src/strategies/cloud.go` configures `Profile: "test"`, `ReadOnly: false`, `RequireFile: true`; legacy `src/strategies/test.go` has been removed). It uses `ReadOnly`, `RequireFile`, and `Profile` to differentiate behavior.

### Loading Hierarchy (`src/strategies/cloud.go`)
1.  **Local Discovery (Single Disk Read)**: Resolves the profile YAML (or `standalone.yaml` seed) and reads it from disk once, snapshotting file capabilities in memory.
2.  **Environment Expansion**: Injects `${VAR}` / `${VAR:default}` / `${VAR:-default}` tokens and reserved bootstrap variables (`CF_IP`, `CF_PORT`, `LS_IP`, `LS_PORT`) for Environment-First bootstrapping.
3.  **Pre-Network Fail-Fast Gate**: Runs profile IP validation (`CheckProductionIPs` / `CheckTestIPs`) and `ValidateUniquePorts()` before opening any TCP socket to `config-server`.
4.  **Server Baseline (`GET_SYNC`)**: Connects via `auto-hello:<service>` (`GET_SYNC`) and hydrates server capabilities; if `config-server` is temporarily offline in `production`/`staging`, logs a `WARNING` and prepares `NewDisconnectedClient` for background recovery.
5.  **Local Override (Authoritative)**: Re-applies the in-memory file snapshot over server data (unless `ResolveConfigPath` fell back to `standalone.yaml` as a seed while connected to `config-server`).
6.  **Post-Hydration Validation Gate**: Enforces profile IP rules, `ValidateMandatoryServices()` (`log_server`, `config_server`), and `ValidateUniquePorts()`.
7.  **Background Supervisor (`Watch()`)**: Launches the background hot-reload and reconnect supervisor only after all cold-path checks pass.

### Profile-Specific Integrity & Write Semantics
-   **Production**: Enforces `CheckProductionIPs` across `ip`, `grpc_ip`, and `rest_ip` (preventing `127.0.0.2` outside `DOCKER_ENV=true`). Distributed mutations (`Set`, `SetWithOutcome`, `DeleteKeysWithOutcome`) return `WriteCommitted` on server **in-memory** `ACK` (server disk flush is async/debounced) and return `(WriteRejected, ErrConfigServerOffline)` without local mutation when offline; explicit local overrides require `SetLocalOnly()`.
-   **Staging**: Read-Only Environment-First mode (`ReadOnly: true`, `RequireFile: false`). Local YAML is optional (matching `production`). Outbound `Sync()`, `SetWithOutcome`, `SetWithOCC`, and deletions return `WriteRejected`, while legacy `Set()` mutates locally only.
-   **Test**: Requires a local YAML file (`RequireFile: true`) and enforces `CheckTestIPs` across `ip`, `grpc_ip`, and `rest_ip` when `CHECK_TEST_IPS=true`.

## 2. Lock-Free Live Config (RCU)

High-throughput trading microservices cannot afford lock contention on configuration lookups.

-   **Mechanism**: Uses `atomic.Pointer` to store the live configuration map.
-   **Read Pattern**: `cfg.Get()` loads the pointer and performs a map lookup. This is 100% non-blocking.
-   **Update Pattern**: `cfg.Set()` performs a **Read-Copy-Update (RCU)**. It copies the current map, applies updates, and atomically swaps the pointer.

## 3. Polyglot FFI Bridge (`DISTCONF_ABI_VERSION = 1`)

The library exports its Go core to C/C++, Python, Rust, and VBA.

-   **Memory Safety**: The bridge ensures that all strings passed to guest languages are allocated in C-memory and freed via `DistConf_FreeString`, with `NULL` `*C.char` guards and `runtime.LockOSThread()` `_Thread_local` error reporting.
-   **Sanitization**: `src/cgo_bridge/sanitizer.go` automatically trims whitespace and removes null bytes from incoming strings to prevent memory corruption in guest language runtimes.
-   **Refcounted Handle Isolation**: Each guest language session maps to a unique wrap-safe `uintptr` handle in `FacadeStore` with atomic per-session reference counting draining active calls and live/registry C callbacks cleanly on `DistConf_Close`.

## 4. Resilience, Logging & Networking

-   **SafeSocket Alignment & Logger Propagation**: Uses dual-mode `auto-hello:<service>` (`tcp-hello` local / `tls-hello` mTLS) via `safe-socket`, forwarding `Common.PublicIP` verbatim and routing live `cfg.GetLogger()` calls down to `safe-socket` via `configLoggerProxy` (`LOGON`/`LOGOUT`, 30s-throttled offline reconnect `WARNING`s).
-   **Single Reader & Request Routing**: One `readLoop` per socket handles all frames, routing correlated responses by `request_id` (`src/network/request_router.go`) and supervising reconnects in `Watch()`.
-   **Hybrid Idle & Bounded RPC Timeouts**: Uses `safe-socket` hybrid client idle timeouts (`60s` local / `30s` Docker) and bounded RPC timeouts (`5s` default, configurable via `common.request_timeout_ms`).
-   **Backoff**: Uses jittered exponential backoff for re-establishing server connections.
