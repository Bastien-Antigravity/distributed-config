---
microservice: obsidian-brain
type: note
status: active
tags:
- '#service/obsidian-brain'
- '#type/note'
- '#state/active'
- '#zone/3-fleet'
---# AGENTS.md: distributed-config

## Service Mission & Architecture Role
`distributed-config` is the foundational configuration engine of the Bastien-Antigravity ecosystem. It implements layered configuration merging (CLI flags > local YAML > config server > environment variables), secret decryption (`ENC(...)`), real-time bidirectional synchronization with `config-server`, and provides a unified CGO bridge (`libdistconf`) for polyglot consumers (Python, Rust, C++, VBA).

- **Ecosystem Role**: Core engine wrapped by `microservice-toolbox`.
- **CGO Core**: `src/cgo_bridge` compiles into `libdistconf` for non-Go consumers.
- **Remote Sync Protocol**: `safe-socket` client connecting to `config-server` (port `3306`) with monotonic sequence gap self-healing.
- **Configuration Link**: `standalone.yaml -> ../docker-deployment/modes/local/config/native.yaml`

## Key Build & Test Commands
```bash
# Run unit tests
go test -v ./...

# Build CLI tools
go build -o bin/config-tool ./cmd/config-tool
go build -o bin/config-cli ./cmd/config-cli

# Build shared CGO engine
make build-lib
```

## Internal Architecture & Subsystems
1. **Core State, Immutable Capabilities & RCU (`src/core`)**:
   - `runtime atomic.Pointer[RuntimeSnapshot]` atomically bundles live `Sections`, `ServerEpoch`, and monotonic `Version`, synchronized with `LiveConfig atomic.Pointer[map[string]map[string]string]` for lock-free reads (`Get()`, `GetVersion()`; `Get` is zero-allocation per `BenchmarkConfig_Get`).
   - Unexported `capabilities atomic.Pointer[map[string]interface{}]` (`src/core/capabilities.go`) provides lock-free CAS immutable capability snapshots (`ReplaceCapabilities`, `MergeCapabilities`, `CapabilitiesSnapshot`, `CapabilityNames`, `LookupCapabilityMap`) and cold-path `ValidateUniquePorts()` endpoint collision enforcement across TCP/gRPC/REST.
   - `PreviewSet` handles delta merging and `"__DELETED__"` sentinel handling to prune deleted keys and empty sections; `Delete(deletions)` removes specified keys or whole sections atomically under `writeMu`.
2. **Network Client, Single Reader & Protocol Handler (`src/network`)**:
   - `Client` (`src/network/client.go`): Manages dual-mode `auto-hello:<service>` `safe-socket` connections with a **single reader loop (`readLoop`) per TCP socket**, exponential backoff reconnection supervision (`Watch()`), and multiplexed `request_id`-correlated RPCs via `requestRouter` (`src/network/request_router.go`) with bounded context timeouts (`DefaultRequestTimeout = 5s` / `common.request_timeout_ms`).
   - `ConfigProtoHandler` (`src/network/proto_handler.go`): Deserializes `ConfigMsg` envelopes and validates `(ServerEpoch, Version)` against `RuntimeSnapshot` (`ReplaceRemoteSnapshot`, `ApplyRemoteDelta`), rejecting stale snapshots/deltas and triggering out-of-band `FullRefreshContext()` on sequence gaps or server epoch changes.
3. **Consistency, OCC & Explicit Write Outcomes**:
   - `GetVersion()` / `GetRuntimeSnapshot()`: Returns current monotonic revision (and server epoch) from `config-server`.
   - `SetWithOutcome()` / `SetWithOCC()` / `DeleteKeysWithOutcome()` / `DeleteKeysWithOCC()`: Attach `expectedVersion` to `PUT_SYNC` / `DELETE_SYNC` and return `WriteOutcome` (`WriteCommitted`, `WriteRejected`, `WriteLocalOnly`). Server `ACK` (`WriteCommitted`) confirms an **in-memory server commit** (disk persistence on `config-server` is async/debounced); offline distributed writes return `(WriteRejected, ErrConfigServerOffline)` without mutating local state. Intentional process-local overrides use `SetLocalOnly()`. Version mismatches return `ErrVersionConflict`.
4. **Deletion Subsystem**:
   - `DeleteKey(sec, key)`, `DeleteKeys(map)`, `DeleteKeysWithOCC(map, ver)`, `DeleteKeysWithOutcome(map, ver)` transmit `DELETE_SYNC` to `config-server`.
   - Server elevates broadcasts to `FULL_REFRESH`, atomically replacing `RuntimeSnapshot` and `LiveConfig`, guaranteeing zero residual tombstones.

## AI Development & Integration Guidelines
1. **Never Break CGO ABI**: When modifying `cmd/libdistconf/main.go` or `src/cgo_bridge/{initialize,config,networking,security,validation,sanitizer}.go`, preserve backwards-compatible C export signatures for Python (`ctypes`), Rust (`libloading`), C++, and VBA, and maintain `ConfigSession` atomic per-session reference counting so `Close()` cancels network activity and drains active callers without holding `FacadeMu`.
2. **Capability Access**: `GetCapability(name, &struct)` is the canonical way to fetch capabilities. `GetLocal()` is only for non-synced local block keys.
3. **Secret Encryption Standard**: `ENC(...)` tokens are decrypted using the ecosystem master key. Plaintext passwords must never be stored.
4. **Header Ritual**: All Go files MUST adhere to the Triple-Block header standard (`ESSENTIAL PROCESS`, `DATA FLOW`, `KEY PARAMETERS`).
5. **Section Dividers**: Use `// -----------------------------------------------------------------------------` between exported functions.
6. **OCC Usage Pattern**: When updating sensitive shared state, use `cfg.SetWithOCC(updates, expectedVer)`. In case of `ErrVersionConflict`, call `cfg.Sync()`, re-read the latest config and version via `cfg.GetVersion()`, and retry the mutation.
7. **Deletion Contract**: Do not invent custom tombstones. Use `cfg.DeleteKey` / `cfg.DeleteKeys` (or sentinel `"__DELETED__"` in maps) so deletions propagate via `DELETE_SYNC` and resolve with `FULL_REFRESH`.
