---
microservice: distributed-config
type: note
status: active
tags:
- '#service/distributed-config'
- '#type/note'
- '#state/active'
- '#zone/3-fleet'
---

# AGENTS.md: distributed-config

## Service Mission & Architecture Role
`distributed-config` is the foundational configuration engine of the Bastien-Antigravity ecosystem. It implements layered configuration merging (CLI flags > local YAML > config server > environment variables), secret decryption (`ENC(...)`), real-time bidirectional synchronization with `config-server`, and provides a unified CGO bridge (`libdistconf`) for polyglot consumers (Python, Rust, C++, VBA).

- **Ecosystem Role**: Core engine wrapped by `microservice-toolbox`.
- **CGO Core**: `src/cgo_bridge` compiles into `libdistconf` for non-Go consumers.
- **Remote Sync Protocol**: `safe-socket` client connecting to `config-server` (port `3306`) with monotonic sequence gap self-healing.
- **Configuration Link**: `standalone.yaml -> ../docker-deployment/modes/local/config/native.yaml`

## Key Build & Test Commands
```bash
# Run standalone race-checked unit & integration suite
make verify-standalone

# Build shared CGO engine and verify C ABI + C++/Rust bindings
make build-lib && make verify-abi

# Build CLI tools
go build -o bin/config-tool ./cmd/config-tool
go build -o bin/config-cli ./cmd/config-cli
```

## Internal Architecture & Subsystems
1. **Core State, Immutable Capabilities, Atomic Logger & RCU (`src/core`, `src/utils`)**:
   - `runtime atomic.Pointer[RuntimeSnapshot]` atomically bundles live `Sections`, `ServerEpoch`, and monotonic `Version`, synchronized with `LiveConfig atomic.Pointer[map[string]map[string]string]` for lock-free reads (`Get()`, `GetVersion()` are zero-allocation per `BenchmarkConfig_Get` / `BenchmarkConfig_GetVersion`).
   - Unexported `capabilities atomic.Pointer[map[string]interface{}]` (`src/core/capabilities.go`) provides lock-free CAS immutable capability snapshots (`ReplaceCapabilities`, `MergeCapabilities`, `CapabilitiesSnapshot`, `CapabilityNames`, `LookupCapabilityMap`), zero-alloc `equalCapSlug` matching in `getAddr()`, and cold-path `ValidateUniquePorts()` endpoint collision enforcement across TCP/gRPC/REST.
   - `atomicLogger atomic.Pointer[utils.Logger]` exposes canonical 11-level non-owning logging (`NewEWithLogger`, `SetLogger`, `GetLogger`, zero-alloc `defaultNoOpLogger`, zero `STRICT_LOGGER` env lookup) propagated live to `safe-socket` via `configLoggerProxy`.
   - `PreviewSet` handles delta merging and `"__DELETED__"` sentinel handling to prune deleted keys and empty sections; `ApplyLocalSetWithOCC`/`ApplyLocalDeleteWithOCC` serialize standalone OCC checks and swaps under a single `writeMu` lock.
2. **Network Client, Single Reader & Protocol Handler (`src/network`)**:
   - `Client` (`src/network/client.go`): Manages dual-mode `auto-hello:<service>` `safe-socket` connections (forwarding `Common.PublicIP` verbatim with zero `"127.0.0.1"` fallback) with a **single reader loop (`readLoop`) per TCP socket**, exponential backoff reconnection supervision (`Watch()` with 30s-throttled `WARNING`s, `LOGON`/`LOGOUT` lifecycle checkpoints), and multiplexed `request_id`-correlated RPCs via `requestRouter` (`src/network/request_router.go`, `strconv.AppendUint`) with bounded context timeouts (`DefaultRequestTimeout = 5s` / `common.request_timeout_ms`).
   - `ConfigProtoHandler` (`src/network/proto_handler.go`): Deserializes `ConfigMsg` envelopes, tracks `lastSeenVersion`/`lastAckedVersion` via `atomic.Uint64`, and validates `(ServerEpoch, Version)` against `RuntimeSnapshot` (`ReplaceRemoteSnapshot`, `ApplyRemoteDelta`), rejecting stale snapshots/deltas and triggering out-of-band `FullRefreshContext()` on sequence gaps or server epoch changes.
3. **Consistency, OCC & Explicit Write Outcomes**:
   - `GetVersion()` / `GetRuntimeSnapshot()`: Returns current monotonic revision (and server epoch) from `config-server` lock-free.
   - `SetWithOutcome()` / `SetWithOCC()` / `DeleteKeysWithOutcome()` / `DeleteKeysWithOCC()`: Attach `expectedVersion` to `PUT_SYNC` / `DELETE_SYNC` and return `WriteOutcome` (`WriteCommitted`, `WriteRejected`, `WriteLocalOnly`). Server `ACK` (`WriteCommitted`) confirms an **in-memory server commit** (disk persistence on `config-server` is async/debounced); offline distributed writes return `(WriteRejected, ErrConfigServerOffline)` without mutating local state. Intentional process-local overrides use `SetLocalOnly()`. Version mismatches return `ErrVersionConflict`.
4. **Deletion Subsystem**:
   - `DeleteKey(sec, key)`, `DeleteKeys(map)`, `DeleteKeysWithOCC(map, ver)`, `DeleteKeysWithOutcome(map, ver)` transmit `DELETE_SYNC` to `config-server`.
   - Server elevates broadcasts to `FULL_REFRESH`, atomically replacing `RuntimeSnapshot` and `LiveConfig`, guaranteeing zero residual tombstones.

## AI Development & Integration Guidelines
1. **Never Break CGO ABI (`DISTCONF_ABI_VERSION = 1`)**: When modifying `cmd/libdistconf/main.go` or `src/cgo_bridge/{initialize,config,networking,security,validation,sanitizer}.go`, preserve backwards-compatible C export signatures for Python (`ctypes`), Rust (`libloading 0.9` cached symbols), C++, and VBA, maintain `runtime.LockOSThread()` + `_Thread_local` error storage, and maintain `ConfigSession` atomic per-session reference counting (including around live/registry C callbacks) so `Close()` cancels network activity and drains active callers without holding `FacadeMu`.
2. **Pure Dynamism & Zero Out-of-Scope Env Leaks**: Never reintroduce `STRICT_LOGGER` or hardcoded `"127.0.0.1"` network fallbacks in `src/{core,facade,factory,network,strategies}` (enforced mechanically by `DISTCONF_ENV_OR_FALLBACK_LEAK` in `./fleet.sh audit`).
3. **Capability Access**: `GetCapability(name, &struct)` is the canonical way to fetch capabilities. `GetLocal()` is only for non-synced local block keys.
4. **Secret Encryption Standard**: `ENC(...)` tokens are decrypted on-demand via `os.OpenRoot`-confined per-service private keys (`BASTIEN_KEYS_DIR`). Plaintext passwords must never be stored or logged.
5. **Header Ritual & Dividers**: All Go/C++ files MUST adhere to the Triple-Block header standard (`ESSENTIAL PROCESS`, `DATA FLOW`, `KEY PARAMETERS`) and 77-dash dividers (`// -----------------------------------------------------------------------------`); Python/Rust files use 95-dash dividers.
6. **OCC Usage Pattern**: When updating sensitive shared state, use `cfg.SetWithOCC(updates, expectedVer)`. In case of `ErrVersionConflict`, call `cfg.Sync()`, re-read the latest config and version via `cfg.GetVersion()`, and retry the mutation.
7. **Deletion Contract**: Do not invent custom tombstones. Use `cfg.DeleteKey` / `cfg.DeleteKeys` (or sentinel `"__DELETED__"` in maps) so deletions propagate via `DELETE_SYNC` and resolve with `FULL_REFRESH`.
