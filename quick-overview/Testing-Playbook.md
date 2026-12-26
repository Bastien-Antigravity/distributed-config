---
tags:
- '#ai/ignore'
- '#zone/3-fleet'
- '#service/distributed-config'
- '#type/overview'
- '#state/active'
microservice: distributed-config
type: overview
status: active
---
# Testing Playbook

Reliability is a core requirement for a configuration library. This project employs a multi-layered testing strategy to ensure correctness, performance, and resilience.

## Test Categories

### Unit & Concurrency Tests
Unit tests are co-located with the source code in `_test.go` files and follow **Zone-1 standalone CI isolation** (building self-contained YAML fixtures via `t.TempDir()` + `t.Setenv("CONFIG_PATH", ...)` without relying on sibling repo symlinks).
- **Examples**:
  - `src/loader/loader_test.go` validates YAML parsing, `${VAR:default}`/`${VAR:-default}` expansion, and fail-fast `CONFIG_PATH`.
  - `src/core/capability_concurrency_test.go` stress-tests concurrent `ResolveCapability` / `ReplaceCapabilities` CAS snapshots and `ValidateUniquePorts()`.
  - `src/network/protocol_correlation_test.go` verifies `request_id` correlation, delayed ACK rejection, bounded timeouts, epoch changes, and revision gap recovery.

### Benchmarks
Run allocation and throughput benchmarks for core RCU reads, capability resolution, delta mutations, and CGO capability serialization:
```bash
go test -run=^$ -bench='BenchmarkConfig_Get|BenchmarkConfig_GetVersion|BenchmarkConfig_GetAddress|BenchmarkConfig_SetDelta' -benchmem ./src/core
go test -run=^$ -bench='BenchmarkCGOBridge_GetCapability' -benchmem ./src/cgo_bridge
```
- `BenchmarkConfig_Get` & `BenchmarkConfig_GetVersion`: Verify `0 B/op, 0 allocs/op` lock-free hot-path lookups.
- `BenchmarkConfig_GetAddress_OwnAndPeer`: Verifies `1 allocs/op` capability address resolution (`equalCapSlug` + single-load `getAddr`).
- `BenchmarkConfig_SetDelta`: Benchmarks RCU copy-on-write delta mutation.
- `BenchmarkCGOBridge_GetCapability`: Benchmarks single-marshal CGO JSON serialization.

### Stress Tests
Stress tests focus on identifying race conditions, particularly in the CGO bridge where Go and C memory interact.
- **Location**: `src/cgo_bridge/stress_test.go`
- **Focus**: Concurrent initialization, access, and destruction of configuration handles.

### Network Resilience Tests
These tests simulate network failures, latency, and server drops to ensure the client reconnects and maintains a consistent state.
- **Location**: `src/network/network_resilience_test.go`
- **Key Scenarios**: Socket timeout, connection refused, intermittent drops.

### FFI / Polyglot Validation
Each language binding has its own test suite to ensure the C ABI is correctly mapped and handled.
- **Python**: `distconf/python/tests/test_distconf.py`
- **Rust**: `distconf/rust/src/lib.rs` (integrated tests)
- **C++**: `distconf/cpp/tests/test_distconf.cpp`

## Running Tests

### All Go Tests (Standalone & Race Detection)
Run the exact standalone CI gate (`GOWORK=off`, `go vet`, `-race`):
```bash
make verify-standalone
make verify-abi
```

### Zone-2 Drop-In Logger & Cross-Repository Scenarios
From the workspace root:
```bash
(cd sandbox-testing/02-Scenarios/go && go test -race -count=1 -v -run 'TestDistributedConfigLoggerDropIn|TestConfig|TestSecretIsolation|TestDynamicPorts')
./fleet.sh audit --repo distributed-config --full-debloat --unreachable --with-tests
```

### Language Binding Tests
- **Python**: `pytest -v distconf/python/tests/test_distconf.py && python3 distconf/python/ffi_validation.py`
- **Rust**: `LIBDISTCONF_PATH="$PWD/distconf/libdistconf/libdistconf.dylib" cargo test --manifest-path distconf/rust/Cargo.toml --locked`
- **C++**: `(cd distconf/cpp && make clean && make test && make clean)`

## Test Data
Test-specific configuration files are typically located in the same directory as the tests, often named `*.test.yaml`. These are used to provide deterministic inputs for validation logic.
