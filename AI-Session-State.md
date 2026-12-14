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
