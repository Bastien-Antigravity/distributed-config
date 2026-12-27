---
microservice: distributed-config
type: session-state
status: active
tags:
- '#service/distributed-config'
- '#type/session-state'
- '#state/active'
- '#zone/3-fleet'
---

# AI Session State: distributed-config

Mission-ID: MISSION-AUTONOMOUS-001
Trace-ID: TRACE-AUTONOMOUS-001
Status: Active / Ready

## Wave 4: SoC Architecture Restructuring & Volatile Crypto Helpers (2026-12-06)
- **Core Capability Resolver Split (`src/core/`)**: Split `config.go` (522L) into `config.go` (RCU `LiveConfig` atomic store, revisions, share payload parsing) and `capability_resolver.go` (`ResolveCapability`, `GetCapability`, `ValidateMandatoryServices`, and TCP/gRPC/REST address getters).
- **Stateless Volatile RSA-OAEP Helpers (`src/secret/volatile.go`, `distributed_config.go`)**: Added zero-persistence `ParsePublicKeyPEM`, `EncryptVolatile` (PKIX + PKCS#1), `DecryptWithPrivateKeyPEM` (zero cache/disk mutation), and `GenerateEphemeralKeyPairPEM`, plus 3 new unit tests in `src/secret/crypto_test.go`.
- **CLI Certificate Helper Split (`cmd/config-tool/`)**: Split `tlsgen.go` (458L) into CLI/orchestration (`tlsgen.go`) and pure X.509/SAN/PEM helpers (`tlsgen_x509.go`).

## Hybrid Security Phase 2: Scoped Per-Service RSA Keys, SPIFFE mTLS SANs & Split Bind/Advertise Host Discovery (2026-12-06)
- **Scoped Per-Service RSA Decryption (`src/secret/crypto.go`, `distributed_config.go`, `src/cgo_bridge/security.go`, `cmd/libdistconf/main.go`, `src/loader/loader.go`)**: Added `DecryptForService`, `ProcessConfigSecretsForService`, `SetDefaultServiceName`, `BASTIEN_KEYS_DIR` lookup (`<service>.pem` with fail-fast isolation and zero silent fallback on RSA mismatch), handle-aware `cgo_bridge.DecryptForHandle`, and scoped public key discovery (`<BASTIEN_PUBLIC_KEYS_DIR>/<slug>.pub`).
- **SPIFFE mTLS & Per-Service Keygen (`cmd/config-tool/{main,tlsgen,tlsgen_x509}.go`)**: Extended `keygen` (`--service`, `--all`, `--pub-dir`, `--force`) and `tlsgen` (`--ca-dir`, `--node`, `--brain`) to embed `spiffe://bastien-antigravity/ns/<brain>/sa/<svc>/node/<node>` URI SANs and copy only `ca.crt` (never `ca.key`) into external bundle directories.
- **Split Bind/Advertise Host Discovery (`src/core/capability_resolver.go`)**: Own capability resolves `bind_*` / `ip` while peers resolve `advertise_*` across TCP/gRPC/REST and `ResolveCapability`.
- **Verification**: Rebuilt `bin/config-tool` and `libdistconf`; `GOWORK=off go test -race ./...` PASS; `validate-compliance --strict-imports --strict-lean` ALL CLEAR; 0 removed tests.

---

## 2026-12-06 — Hybrid Distributed Security Phase 3 (`auto-hello` Client Wiring)
- Switched `src/network/client.go` from hardcoded `"tcp-hello:<id>"` to `"auto-hello:<id>"` with `local.tls` path extraction into `SocketConfig`, rebuilt `distconf/libdistconf/libdistconf.dylib`, and verified `go test -race ./...` + `validate-compliance distributed-config --strict-imports --strict-lean` (`ALL CLEAR`, 0 removed tests).

- **2026-12-07 (Phase 4 Data-Plane Security)**: Extended `config-tool tlsgen` (`defaultFleetTLSServices` & `buildSANs`) with `nats-server` (`nats`, `nats-server-docker`, `nats-server-prod`, `nats-server-local`) and `timescale-db` (`timescale_db`, `rag-db`, `rag-db-docker`, `rag-db-prod`, `rag-db-local`) leaf certs and SAN aliases; added `TestTLSGen_DataPlaneServiceSANs` and rebuilt `config-tool`.

- **2026-12-07 (Dead-Code Pruning)**: Removed unused `getPrivateKey()` wrapper in `src/secret/crypto.go` (superseded by `getPrivateKeyForService`) and updated test comment in `src/secret/crypto_test.go`.

- **2026-12-09 (CGO FFI Live `CONFIG_PATH` Synchronization)**: Added `syncConfigEnvFromC()` in `src/cgo_bridge/initialize.go` (`New`) to synchronize C-level `CONFIG_PATH` and `SHARED_CONFIG_PATH` (`C.getenv`) into Go's `os.Getenv` snapshot so C++ (`setenv` after `-ldistconf` load) and Rust (`std::env::set_var`) single-repo tests resolve isolated temp YAML fixtures deterministically.

- **2026-12-09 (CI Hotfix — Self-Contained `libdistconf.h`)**: Inlined `helpers.h` constants and `extern "C"` prototypes (`#ifndef HELPERS_H`) directly into `cmd/libdistconf/main.go` and regenerated `distconf/libdistconf/libdistconf.h` so relocatable `~/.bastien/lib/libdistconf.h` compiles cleanly in downstream C++ repositories (`microservice-toolbox/cpp`) without `../../src/cgo_bridge/helpers.h`.

- **2026-12-14 (Protocol Reliability, Pre-Network Endpoint Guard & Debloat Hardening)**:
  - Centralized lock-free immutable `Capabilities` CAS snapshots + `ValidateUniquePorts()` in `src/core/capabilities.go` (removing `capabilitiesWriteMu`, redundant `version` atomic, and unused `WriteQueued`), unified `IsWildcardBindIP` with IPv6 bracket trimming (`src/core/capability_resolver.go`), moved `ParseSharePayload` to `src/core/merger.go`, split `src/network/request_router.go` from `client.go`, and removed TOCTOU `os.Stat` pre-checks in `src/loader/loader.go`.
  - Enforced fail-fast `NewE()`, explicit offline `WriteOutcome` rejection (`ErrConfigServerOffline`), Protobuf `request_id`/`server_epoch` single-reader multiplexing, `os.OpenRoot` scoped key confinement, refcounted CGO `ConfigSession` shutdown drainage, and pre-network + post-hydration `ValidateUniquePorts()` in `StandaloneStrategy`, `CloudStrategy`, and `ApplyFileOverride`.
  - Refactored `CommonConfig` & `NewDefaultConfig()` (`defaults.go`, `env_loader.go`) to drop dead `CommonFilePath`/`Reset` and add ecosystem baselines (`BrainID`, `RequestTimeoutMS`, `TLSMode`, `LogLevel`, `WiretapEnabled`, `SubjectPrefix`).
  - Verified: `go test -race ./...` PASS, `debloat-audit distributed-config` (`0` findings), `validate-compliance --strict-imports --strict-lean` (`ALL CLEAR`), `libdistconf` C++/Rust/Python FFI tests PASS.


---

## 2026-12-14 (UTC) — Code-vs-Documentation Parity & Zero-Overclaim Alignment (Mission: `CODE-DOC-PARITY-2026-12-14`)
- **Role**: `DocMaintainer` / `Sentinel` / `FleetCommander`
- **Summary**: Audited all repository docs (`README.md`, `AGENTS.md`, `AI-Project-DNA.md`, `distconf/README.md`, `quick-overview/{Architecture-Overview,Features-Behavior,Testing-Playbook}.md`) against source code truth:
  - Distinguished lock-free reads (`Get`, `GetCapability`, `GetAddress`, `CapabilitiesSnapshot`) from zero-allocation `Get(section, key)` (`BenchmarkConfig_Get`), removing allocation overclaims.
  - Documented `NewE(profile)` fail-fast constructor, `RuntimeSnapshot` (`Sections`, `ServerEpoch`, `Version`), lock-free CAS `capabilities`, `ValidateUniquePorts()`, single reader loop (`readLoop`) + `request_id` correlation (`request_router.go`), explicit `WriteOutcome` (`WriteCommitted` = in-memory server `ACK`, `WriteRejected`, `WriteLocalOnly`) + `SetLocalOnly()`, RSA-2048 OAEP SHA-256 5-tier key hierarchy (`os.OpenRoot` scoped keys), and atomic per-session `ConfigSession` FFI draining (`cmd/libdistconf/main.go` + `src/cgo_bridge/`).
  - Re-synced `11-Code-Doc` mirrors and verified `0` drifted documents / `0` broken links in `09-RAG-Engine`.

---

## 2026-12-26 (UTC) — Release-Candidate (RC) Hardening, Hot-Path Optimization, 11-Level Drop-In Logger & Docs Parity
- **Role**: `Architect` / `Developer` / `DocMaintainer` / `FleetCommander`
- **Summary**: Completed full 8-pillar RC hardening review of `distributed-config`:
  - **Code Simplification**: Consolidated `TestStrategy` into `NewTestStrategy()` (`src/strategies/cloud.go`, removed `src/strategies/test.go`), removed dead `LoadConfigFromFileSafe`, `SetOnSyncReceived`/`SetOnResponse`/`HandleOutgoing`, obsolete `distconf/libdistconf/helpers.h`, `.dockerignore`, and 5 legacy `standalone.yaml` symlinks; updated `Makefile`, `.gitignore`, `ci.yml`, and `release.yml`.
  - **Hot-Path & Concurrency**: Eliminated double-cloning on first CAS attempt in `MergeCapabilities`/`MergeCapabilitiesDefaults`; added zero-alloc `equalCapSlug` + single-load `getAddr` (`1 allocs/op`); moved `lastSeenVersion`/`lastAckedVersion` to `atomic.Uint64` (lock-free `GetVersion()`, `0 B/op`); serialized standalone OCC under single `writeMu` (`ApplyLocalSetWithOCC`/`ApplyLocalDeleteWithOCC`); switched `requestRouter.nextID()` to `strconv.AppendUint`; single-marshaled `cgo_bridge.GetCapability` via `ResolveCapability`.
  - **11-Level Non-Owning Drop-In Logger & Dynamism**: Removed `STRICT_LOGGER` and hardcoded `"127.0.0.1"` `publicIP` fallback in `client.go`, guarded `./public.pem` behind `APP_ENV != "production"`, exposed `NewEWithLogger`/`SetLogger`/`GetLogger` (with `microservice-toolbox` `LoadConfigWithLogger` wiring), propagated live logs to `safe-socket` via `configLoggerProxy`, emitted `LOGON`/`LOGOUT`, throttled `Watch()` reconnect warnings to 30s, and enforced via `DISTCONF_ENV_OR_FALLBACK_LEAK` in `./fleet.sh audit`.
  - **C ABI v1 & Polyglot SDKs**: Exported `DISTCONF_ABI_VERSION = 1` / `DistConf_GetABIVersion()`, added `runtime.LockOSThread()`, `NULL` `*C.char` guards, `GetChecked`, extended `syncConfigEnvFromC`, and refcount-guarded live/registry C callbacks; refactored Python SDK (Bastien granular camelCase imports + memoized `_LIB_CACHE`), upgraded Rust SDK to `libloading 0.9` with cached symbol pointers and committed `Cargo.lock`, hardened C++ RAII (`TakeCString`, move semantics, removed `dlclose` per `ADR-002`), and aligned VBA/CLI tools.
  - **Tests, Governance & Docs**: Added core/bridge benchmarks, facade/network/FFI unit tests, Zone-2 drop-in logger & Cap'n Proto anti-recursion scenario (`sandbox-testing/02-Scenarios/go/distributed_config_logger_dropin_test.go`), root `ARCHITECTURE.md` & `TESTING.md`, synced all `distconf/**` and `quick-overview/**` docs, aligned `FEAT-001`/`002`/`003`/`008` & `07-Configuration-Standard.md`, and authored `FEAT-013`, `FEAT-014`, and `ADR-005`.
  - **Fleet PR & Hygiene Engine**: Added standard `./fleet.sh pr` (`obsidian-brain/08-Squad-Agent/src/fleet/github_pr.py`) for GitHub hygiene (Dependabot PR/branch & temporary restore-tag pruning) and Release PR (`develop -> main`) promotion.

---

## 2026-12-27 (UTC) — Targeted Stabilization Fixes (Exact Key Presence, RCU Snapshot Isolation, Sync State & Write Timeout Resync)
- **Exact Key Presence (`src/core/config.go`, `src/cgo_bridge/config.go`, `distconf/{python,rust,cpp}`)**: Added zero-allocation `Config.Lookup(section, key) (string, bool)` (`Get` delegates inline at `0 B/op`) and wired `cgo_bridge.GetChecked` so existing empty `""` keys return `found=true` (`DISTCONF_SUCCESS`) rather than `DISTCONF_ERR_KEY_NOT_FOUND`; added additive `lookup`/`Lookup` helpers across Python, Rust, and C++ without changing C ABI v1 symbols.
- **Authoritative `RuntimeSnapshot` & Callback Isolation (`src/core/config.go`, `src/facade/config_facade.go`, `src/cgo_bridge/networking.go`, `cmd/config-cli/main.go`, `src/network/`, `src/strategies/cloud.go`)**: Preserved `LiveConfig` and `ReplaceLive` compatibility for downstream consumers (`notif-server`, `tele-remote`) while routing internal callers through `GetRuntimeSnapshot().Sections`, detaching `PreviewSet(nil)`, and cloning snapshots passed into `OnLiveConfUpdate` callbacks via `dispatchLiveUpdate()`.
- **Connected vs. Synchronized State & Ambiguous Write Timeout Resync (`src/core/config.go`, `src/network/{client,request_router}.go`, `src/strategies/cloud.go`)**: Added explicit `ClientState` (`StateDisconnected`, `StateConnected`, `StateSynchronized`, `StateClosing`) and `ErrConfigNotSynchronized`; `Watch()` and `CloudStrategy.Load` close and retry half-synced connections when initial `GET_SYNC` fails, `CloudStrategy` rejects remote mutations while unsynchronized (`WriteRejected`), and write RPC timeouts (`PUT_SYNC`/`DELETE_SYNC`) or late unmatched `ACK`s mark the client unsynchronized and schedule single-flight `FullRefresh` without auto-retrying writes.
