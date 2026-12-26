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
# Polyglot SDK Guide

`distributed-config` provides a centralized Go core that is exposed to other languages through a C-compatible ABI (CGO Bridge). This ensures 100% architectural parity across the entire microservice fleet.

## 🏗️ The CGO Bridge

The core logic resides in `src/cgo_bridge/`, which manages:
- **Session Handles**: Thread-safe mapping of integer handles to Go `Config` instances.
- **Memory Safety**: Careful management of string pointers across the FFI boundary.
- **Async Callbacks**: Bridging Go channels/callbacks to native language function pointers.

## 📚 Language Bindings (`DISTCONF_ABI_VERSION = 1`, `ADR-002` Static Loading)

| Language | Directory | Implementation |
| :--- | :--- | :--- |
| **Go** | `src/` | Native Core |
| **Python** | `distconf/python/` | Modular `ctypes` (`errors.py`, `client.py`, memoized `_LIB_CACHE`) |
| **Rust** | `distconf/rust/` | `libloading = "0.9"` with one-time cached symbol pointers (`Cargo.lock`) |
| **C++** | `distconf/cpp/` | Move-only C++17 header-only RAII wrapper (`DistConf.hpp`) |
| **VBA** | `distconf/vba/` | `Declare PtrSafe` bindings for Excel/Access |

## 🛠️ Core API Methods

Every SDK provides the following standardized interface:

- `ABIVersion()` / `abi_version()`: Return the compiled C ABI version (`1`).
- `New(profile)`: Initialize a new session via `NewE` (fails fast on startup errors).
- `IsValid()` / `is_valid()` & `Close()`: Validate handle liveness and drain/release session resources.
- `Get(section, key)`: Retrieve a value.
- `Set(section, key, val)`: Execute strategy-aware `SetSingle` (pushes `PUT_SYNC` in `production`/`test`; local in `standalone`/`staging`).
- `Sync()` & `ValidateMandatoryServices()`: Trigger manual refresh and verify mandatory infrastructure.
- `OnLiveConfUpdate(callback)`: Listen for real-time remote updates.
- `OnRegistryUpdate(callback)`: Listen for real-time service registry updates.
- `ShareConfig(json_payload)`: Broadcast local state to the ecosystem.
- `ApplyFileOverride(filename)`: Load a local YAML override, enforce `ValidateUniquePorts()`, and return the `local` section as JSON.
- `GetAddress(capability)`: Resolve primary `host:port` for a capability.
- `GetGRPCAddress(capability)`: Resolve gRPC `host:port` for a capability.
- `GetRESTAddress(capability)`: Resolve REST `host:port` for a capability.
- `GetCapability(capability)`: Retrieve merged capability metadata as JSON/dict.
- `GetFullConfig()`: Retrieve full `common`, `capabilities`, and `live` configuration state.
- `Decrypt(ciphertext)`: Decrypt RSA secrets using the session's scoped private key.

## 🚀 Building & Verifying the Bridge

Before using non-Go SDKs, compile and verify the shared library:

```bash
make build-lib
make verify-abi
```

This generates `distconf/libdistconf/libdistconf.{so,dylib,dll}` and `libdistconf.h`.

## 🧪 Validation

Run the FFI validation and unit suites across languages:
```bash
pytest -v distconf/python/tests/test_distconf.py
python3 distconf/python/ffi_validation.py
LIBDISTCONF_PATH="$PWD/distconf/libdistconf/libdistconf.dylib" \
  cargo test --manifest-path distconf/rust/Cargo.toml --locked
(cd distconf/cpp && make clean && make test && make clean)
```
