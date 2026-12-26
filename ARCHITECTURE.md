---
microservice: distributed-config
type: architecture
status: active
language: go
tags:
- '#service/distributed-config'
- '#domain/configuration'
- '#domain/networking'
- '#zone/3-fleet'
- '#type/architecture'
- '#state/active'
---

# Architecture: distributed-config

`distributed-config` is the Tier-1 configuration discovery, encryption, live-synchronization, and polyglot FFI engine for the Bastien-Antigravity microservice ecosystem (Go reference core + C ABI v1 bindings for Python, Rust, C++11+, and VBA). It depends exclusively on Tier-0 `safe-socket` and standard third-party codec libraries (`gopkg.in/yaml.v3`, `google.golang.org/protobuf`) so Tier-2 libraries (`flexible-logger`, `universal-logger`, `microservice-toolbox`) and Tier-3 services can consume it without dependency cycles.

---

## 1. Layered Topology

```text
+------------------------------------------------------------------------------+
|  Root Facade (distributed_config.go)                                         |
|  NewE / NewEWithLogger / Logger / NoOpLogger / EnsureSafeLogger /            |
|  WriteOutcome / ProcessNode / ResolveConfigPath / Encrypt / Decrypt*         |
+--------------------------------------+---------------------------------------+
                                       |
         +-----------------------------+-----------------------------+
         v                                                           v
+-------------------------------+                     +------------------------------+
| Facade & Factory              |                     | Polyglot C ABI v1            |
| src/facade/config_facade.go   |                     | cmd/libdistconf/main.go      |
| src/factory/config_factory.go |                     | src/cgo_bridge/              |
| - NewConfigEWithLogger        |                     | - DISTCONF_ABI_VERSION = 1   |
| - Mutex-guarded Reload hooks  |                     | - Refcounted ConfigSession   |
| - Standalone / CloudStrategy  |                     | - runtime.LockOSThread() +   |
|   (production, staging, test) |                     |   _Thread_local errors       |
+---------------+---------------+                     | - distconf/{py,rs,cpp,vba}   |
                |                                     +--------------+---------------+
                v                                                    |
+--------------------------------------------------------------------+---------------+
| Core State, RCU & Capability Resolution (src/core/)                                |
| - runtime atomic.Pointer[RuntimeSnapshot] (Sections, ServerEpoch, Version)         |
| - LiveConfig atomic.Pointer[map[string]map[string]string] (0 B/op Get)             |
| - capabilities atomic.Pointer[map[string]interface{}] (lock-free CAS snapshots)    |
| - atomicLogger atomic.Pointer[utils.Logger] (11-level non-owning, lock-free reads) |
| - writeMu sync.Mutex (serializes mutations + atomic standalone OCC Set/Delete)     |
| - Zero-alloc equalCapSlug + split bind/advertise host resolution                   |
+--------------------------------------+---------------------------------------------+
                                       |
         +-----------------------------+-----------------------------+
         v                                                           v
+-------------------------------+                     +------------------------------+
| Loader & Secret Engine        |                     | Resilient Network Client     |
| src/loader/ & src/secret/     |                     | src/network/                 |
| - ResolveConfigPath (4-level  |                     | - Single readLoop per socket |
|   project-root discovery)     |                     | - requestRouter (request_id, |
| - Single-pass ProcessNode     |                     |   strconv.AppendUint IDs)    |
| - RSA-2048 OAEP SHA-256 +     |                     | - ConfigProtoHandler (atomic |
|   os.OpenRoot scoped keys     |                     |   lastSeen/lastAckedVersion) |
| - CheckProductionIPs /        |                     | - auto-hello:<svc> + live    |
|   ValidateUniquePorts         |                     |   configLoggerProxy -> SS    |
+-------------------------------+                     +------------------------------+
```

```mermaid
flowchart LR
    Caller["Go / Python / Rust / C++ / VBA"] --> Facade["src/facade (NewE / NewEWithLogger)"]
    Facade --> Factory["src/factory (standalone | test | staging | production)"]
    Factory --> Loader["src/loader (ResolveConfigPath + ProcessNode + IP/Port Gates)"]
    Factory --> Core["src/core (RCU RuntimeSnapshot + CAS Capabilities + Atomic Logger)"]
    Factory --> Net["src/network (Single readLoop + requestRouter + Watch Backoff)"]
    Net --> SS["safe-socket (auto-hello TCP/mTLS + configLoggerProxy)"]
    SS --> CS["config-server (:3306 Protobuf ConfigMsg)"]
    Facade --> Secret["src/secret (RSA-2048 OAEP + os.OpenRoot Scoped Keys)"]
```

---

## 2. Core Architectural Invariants

1. **Lock-Free Atomic RCU Reads & Single-Lock Mutation Integrity (`ADR-005`)**:
   - `core.Config` publishes immutable snapshots via `runtime atomic.Pointer[RuntimeSnapshot]` (bundling `Sections`, `ServerEpoch`, and monotonic `Version`), synchronized `LiveConfig atomic.Pointer[map[string]map[string]string]`, and lock-free CAS `capabilities atomic.Pointer[map[string]interface{}]`.
   - All hot-path readers (`Get`, `GetVersion`, `GetRuntimeSnapshot`, `GetAddress`, `GetGRPCAddress`, `GetRESTAddress`, `ResolveCapability`, `GetCapability`, `CapabilitiesSnapshot`, `GetLogger`) are **100% lock-free**.
   - `Get(section, key)` and `GetVersion()` achieve **`0 B/op, 0 allocs/op`**; `getAddr` uses zero-alloc `equalCapSlug(a, b)` and loads `(caps, live)` once per lookup (`1 allocs/op` solely for `net.JoinHostPort`).
   - All runtime mutations (`Set`, `Delete`, `ReplaceLive`, `ApplyLocalSetWithOCC`, `ApplyLocalDeleteWithOCC`, `ApplyRemoteDelta`, `ReplaceRemoteSnapshot`, `ApplyCommittedMutation`, `ApplyCommittedDeletion`) serialize under `writeMu sync.Mutex` so concurrent writers and background snapshots never race or clobber revisions.

2. **Epoch-Aware OCC, Single-Reader Multiplexing & 3-State `WriteOutcome` (`FEAT-013`)**:
   - Each active TCP connection in `network.Client` runs exactly **one** `readLoop` goroutine. Direct RPC responses (`GET_SYNC`, `FULL_REFRESH`, `ACK`, `ERROR`) correlate via `request_id` (`requestRouter`, `strconv.AppendUint`), bounded by `DefaultRequestTimeout = 5s` (or `common.request_timeout_ms`).
   - `ConfigProtoHandler` tracks `lastSeenVersion` and `lastAckedVersion` via `atomic.Uint64` (lock-free `GetLastSeenVersion()`), enforces `(ServerEpoch, Version)` monotonicity, rejects stale snapshots/deltas, and triggers an out-of-band `FullRefreshContext()` on sequence gaps or server epoch changes.
   - `SetWithOutcome` and `DeleteKeysWithOutcome` classify every write explicitly as `WriteCommitted` (server **in-memory** `ACK`; disk persistence on `config-server` is async/debounced), `WriteRejected` (e.g., `ErrConfigServerOffline`, `ErrVersionConflict`, or `staging` read-only — with **zero** local mutation), or `WriteLocalOnly` (`standalone` or explicit `SetLocalOnly`).

3. **Canonical 11-Level Non-Owning Drop-In Logger & Propagation (`FEAT-014`)**:
   - `distributed_config.Logger` (`src/utils/logger.go`) defines the 11 active canonical Printf-style methods matching `flexible-logger`, `universal-logger`, `safe-socket`, and `microservice-toolbox/go/pkg/logger` (`Debug`, `Stream`, `Info`, `Logon`, `Logout`, `Trade`, `Schedule`, `Report`, `Warning`, `Error`, `Critical`) and intentionally omits `Close()`.
   - Callers inject loggers at boot via `NewEWithLogger(profile, logger)` or dynamically at runtime via `cfg.SetLogger(logger)` (backed by `atomic.Pointer[utils.Logger]`, defaulting to a shared zero-alloc `defaultNoOpLogger` singleton with zero `STRICT_LOGGER` env inspection).
   - `network.Client.connect()` injects a lightweight `configLoggerProxy{cfg}` into `safe-socket` `SocketConfig.Logger` so transport lifecycle events (`LOGON`, `LOGOUT`, `WARNING`) automatically route to the live logger even after runtime `SetLogger` swaps, while `Watch()` throttles repeated offline reconnect warnings to 30 seconds (`DEBUG` on intermediate retries).

4. **Strict Dynamism & Cold-Path Validation Gates**:
   - Zero silent IP/port/identity fallbacks: `NewDefaultConfig()` supplies only ecosystem transport/observability baselines (`RetryBaseMS`, `RetryMaxSec`, `RequestTimeoutMS`, `TLSMode`, `LogLevel`, `SubjectPrefix`), and `client.go` forwards `Common.PublicIP` verbatim (no `"127.0.0.1"` substitution).
   - Cold-path `Load()` runs profile IP validation (`CheckProductionIPs` / opt-in `CHECK_TEST_IPS=true`), `ValidateMandatoryServices()` (`log_server`, `config_server`), and `ValidateUniquePorts()` (detecting collisions across TCP/gRPC/REST, `localhost == 127.0.0.1`, and `0.0.0.0`/`::` wildcards) before opening sockets or launching `Watch()`.
   - Mechanically enforced by `./fleet.sh audit` (`DISTCONF_ENV_OR_FALLBACK_LEAK`).

5. **Zero-Knowledge RSA-2048 OAEP Secrets & Root-Confined Scoped Keys (`FEAT-006`)**:
   - `ENC(...)` ciphertexts stay untouched in memory across `LoadYAML`, `Get`, and `config-server` sync, and decrypt strictly on-demand via `Decrypt` / `DecryptForService` / `DecryptForHandle`.
   - Private keys resolve through a 5-tier hierarchy (`BASTIEN_PRIVATE_KEY` -> `BASTIEN_PRIVATE_KEY_PATH` -> root-confined `os.OpenRoot` `<BASTIEN_KEYS_DIR:-/etc/bastien/keys>/<service>.pem` -> `/etc/bastien/private.pem` -> `./private.pem` disabled when `APP_ENV=production`) with thread-safe mtime/size/SHA-256 memoization.

6. **Polyglot C ABI v1 (`DISTCONF_ABI_VERSION = 1`, `ADR-002`, `ADR-005`)**:
   - `cmd/libdistconf` exports a self-contained C header (`distconf/libdistconf/libdistconf.h`) with `runtime.LockOSThread()`, `_Thread_local` 512-byte error storage, `NULL`-checked `*C.char` inputs (`DISTCONF_ERR_INVALID_INPUT`), `GetChecked` distinguishing `DISTCONF_ERR_INVALID_HANDLE` vs `DISTCONF_ERR_KEY_NOT_FOUND`, single-marshal `GetCapability`, C-environment synchronization (`syncConfigEnvFromC`), and lock-free atomic refcounted `ConfigSession` handles draining active calls and callbacks cleanly on `DistConf_Close`.
   - Python (`distconf/python`), Rust (`distconf/rust`, `libloading 0.9` with one-time cached `LoadedLibrary` function pointers), and C++ (`distconf/cpp`, move-only RAII `DistConfig` + `detail::TakeCString`) follow `ADR-002` (never calling `dlclose`) and expose full API parity (`abi_version`, `is_valid`, `apply_file_override`).

---

*Related Governance*: [[07-Configuration-Standard]], [[ADR-002-Static-Loading-Law]], [[ADR-005-Distributed-Config-Atomic-RCU-Epoch-OCC-Scoped-Keys-And-Cached-FFI]], [[FEAT-001-Configuration-Discovery]], [[FEAT-003-Multi-Profile-Strategies]], [[FEAT-013-Epoch-Aware-OCC-And-Three-State-Write-Outcomes]], [[FEAT-014-Drop-In-Logger-Propagation-And-Reconnect-Observability]].
