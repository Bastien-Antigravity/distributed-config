---
microservice: distributed-config
type: testing
status: active
language: go
tags:
- '#service/distributed-config'
- '#domain/configuration'
- '#domain/networking'
- '#zone/3-fleet'
- '#type/testing'
- '#state/active'
---

# Testing Guide: distributed-config

`distributed-config` enforces the ecosystem **2-Zone Test Boundary**:
- **Zone 1 (Standalone Unit, Benchmark & Polyglot FFI Tests inside `distributed-config/`)**: 100% self-contained in single-repository GitHub Actions checkouts (`GOWORK=off`, zero sibling repo assumptions, zero `standalone.yaml` symlink dependencies, all fixtures under `t.TempDir()` + `t.Setenv("CONFIG_PATH", ...)`).
- **Zone 2 (Cross-Repository Integration & Drop-In Scenarios in `sandbox-testing/02-Scenarios/go/`)**: Validates `distributed-config` integrated with `config-server`, `safe-socket`, `flexible-logger`, `universal-logger`, and `microservice-toolbox`.

---

## 1. Zone-1 Go Core Verification (Standalone & Race Detector)

```bash
# Standalone build + go vet + race-checked unit & integration suite (matches CI)
make verify-standalone

# Or explicitly:
GOWORK=off go vet ./...
GOWORK=off go test -race -count=1 ./...
```

### Package Coverage Map
- `src/utils/`: Canonical 11-level non-owning `Logger` interface, zero-alloc `defaultNoOpLogger` singleton, `EnsureSafeLogger(nil)` without `STRICT_LOGGER` env dependency.
- `src/core/`: Lock-free RCU `RuntimeSnapshot` / `LiveConfig`, CAS `capabilities` snapshots, `ValidateUniquePorts` (TCP/gRPC/REST, `localhost == 127.0.0.1`, wildcards), split `bind_*`/`advertise_*` resolution, zero-alloc `equalCapSlug`, concurrent atomic standalone OCC `ApplyLocalSetWithOCC`/`ApplyLocalDeleteWithOCC`, and microbenchmarks.
- `src/loader/`: `ResolveConfigPath` (explicit `CONFIG_PATH` fail-fast, directory-aware `SHARED_CONFIG_PATH`, 4-level project-root discovery), single-pass `ProcessNode` (`${VAR}`, `${VAR:default}`, `${VAR:-default}`, quoted boolean string preservation), `LoadCommonFromEnv`, `CheckProductionIPs`/`CheckTestIPs`, and `APP_ENV=production` `./public.pem` guard.
- `src/secret/`: RSA-2048 OAEP SHA-256 encrypt/decrypt round-trips, volatile PEM helpers, thread-safe key cache invalidation, `os.OpenRoot` per-service scoped key isolation (`BASTIEN_KEYS_DIR`), and `APP_ENV=production` `./private.pem` guard.
- `src/factory/` & `src/strategies/`: Profile routing (`standalone`, `test`, `staging`, `production`), `NewTestStrategy()`, staging Environment-First (`RequireFile: false`, `ReadOnly: true`), offline cloud boot + background `Watch()` recovery, and explicit `WriteOutcome` (`WriteCommitted` / `WriteRejected` / `WriteLocalOnly`).
- `src/network/`: Single-reader `readLoop`, `requestRouter` `request_id` correlation & bounded timeouts, epoch-aware monotonic revision enforcement, sequence gap `FullRefreshContext` self-healing, verbatim `PublicIP`, `configLoggerProxy` propagation into `safe-socket`, `LOGON`/`LOGOUT` logging, and 30s-throttled offline reconnect `WARNING`s.
- `src/facade/`: `NewConfigE` / `NewConfigEWithLogger`, runtime `SetLogger`, mutex-guarded `OnLiveConfUpdate`/`OnRegistryUpdate` callback preservation across `Reload()`, `ApplyFileOverride` port validation, and `SetLocalOnly`.
- `src/cgo_bridge/`: Refcounted `ConfigSession` concurrent lifecycle stress (`stress_test.go`), `GetChecked` (`INVALID_HANDLE` vs `KEY_NOT_FOUND`), single-marshal `GetCapability` benchmark, `syncConfigEnvFromC`, and handle wrap safety.
- `cmd/config-tool/`: RSA `keygen` (`0600` private keys), `encrypt`, and SPIFFE mTLS `tlsgen` (including data-plane `nats-server` / `timescale-db` SANs).

---

## 2. Benchmarks (`-benchmem`)

```bash
# Core RCU hot-path benchmarks (0 B/op, 0 allocs/op on Get & GetVersion; 1 allocs/op on GetAddress)
go test -run=^$ -bench='BenchmarkConfig_Get|BenchmarkConfig_GetVersion|BenchmarkConfig_GetAddress|BenchmarkConfig_SetDelta' -benchmem ./src/core

# Single-marshal CGO bridge capability lookup benchmark
go test -run=^$ -bench='BenchmarkCGOBridge_GetCapability' -benchmem ./src/cgo_bridge
```

---

## 3. Polyglot C ABI v1 & SDK Verification

```bash
# Rebuild libdistconf and verify C header ABI symbols + C++17 & Rust locked builds
make build-lib
make verify-abi

# Python SDK tests & FFI validation
pytest -v distconf/python/tests/test_distconf.py
python3 distconf/python/ffi_validation.py

# Rust SDK tests (libloading 0.9 cached symbol table)
LIBDISTCONF_PATH="$PWD/distconf/libdistconf/libdistconf.dylib" \
  cargo test --manifest-path distconf/rust/Cargo.toml --locked

# C++17 SDK tests (build, run, and clean binary artifacts)
(cd distconf/cpp && make clean && make test && make clean)
```

---

## 4. Zone-2 Cross-Repository Scenarios & Fleet Audit

From the workspace root:

```bash
# Drop-in logger replacement (flexible-logger, universal-logger, toolbox, safe-socket + Cap'n Proto anti-recursion)
# plus distributed-config / secret isolation / dynamic ports scenarios:
(cd sandbox-testing/02-Scenarios/go && go test -race -count=1 -v -run 'TestDistributedConfigLoggerDropIn|TestConfig|TestSecretIsolation|TestDynamicPorts')

# Unified mechanical compliance, dead-code, debloat, architecture, toolbox, secrets & test audit:
./fleet.sh audit --repo distributed-config --full-debloat --unreachable --with-tests
```
