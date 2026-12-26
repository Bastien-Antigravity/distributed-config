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

# DistConf Polyglot SDK

This directory contains the official language wrappers for the `distributed-config` CGO bridge, exposing the Go `libdistconf` C ABI across C++, Python, Rust, and VBA.

## Directory Structure

- **[cpp/](./cpp)**: Header-only C++11+ wrapper.
- **[python/](./python)**: Pure Python ctypes-based wrapper.
- **[rust/](./rust)**: Safe Rust wrapper using `libloading`.
- **[vba/](./vba)**: VBA module for Excel/Access integration.

## Core API Design

All wrappers follow the same naming convention and provide the following core methods:

| Method | Description |
| :--- | :--- |
| `ABIVersion()` / `abi_version()` | Returns the compiled C ABI version (`DISTCONF_ABI_VERSION = 1`). |
| `New(profile)` | Initializes a new configuration session via `NewE` (fails fast if invalid). |
| `IsValid()` / `is_valid()` | Checks whether the session handle is still active. |
| `Close()` | Releases the session handle, cancels network activity, and drains active calls/callbacks. |
| `Get(section, key)` | Retrieves a configuration value. |
| `Set(section, key, val)` | Executes strategy-aware `SetSingle` (pushes `PUT_SYNC` in `production`/`test`; updates locally in `standalone`/`staging`). |
| `Sync()` | Forces a refresh from the Config Server. |
| `ShareConfig(payload)` | Broadcasts state to the entire ecosystem. |
| `ApplyFileOverride(path)` | Loads a YAML override, enforces `ValidateUniquePorts()`, and returns the `local` block as JSON/dict. |
| `ValidateMandatoryServices()` | Ensures connectivity environment is valid. |
| `Decrypt(ciphertext)` | Decrypts RSA-protected secrets via the session's scoped private key. |
| `OnLiveConfUpdate(cb)` | Registers a listener for real-time config updates. |
| `OnRegistryUpdate(cb)` | Registers a listener for service registry updates. |
| `GetAddress(capability)` | Resolves primary `host:port` for a capability. |
| `GetGRPCAddress(capability)` | Resolves gRPC `host:port` for a capability. |
| `GetRESTAddress(capability)` | Resolves REST `host:port` for a capability. |
| `GetCapability(capability)` | Returns merged capability fields as a dictionary/JSON object. |
| `GetFullConfig()` | Returns the full `common`, `capabilities`, and `live` snapshot. |

## Build Instructions

Before using any of these SDKs, you must build the shared library:

```bash
cd ..
make build-lib
```

This generates the necessary binaries in `distconf/libdistconf/libdistconf.so` (or `.dylib`).

## Testing

Each compiled/scripted binding (`cpp/`, `python/`, `rust/`) has its own test suite documented in its subfolder `TESTING.md`; VBA setup instructions are in `vba/README.md`.
