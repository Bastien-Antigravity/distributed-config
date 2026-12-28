# libdistconf

This directory contains the core binary artifacts for the `distributed-config` polyglot ecosystem.

## Artifacts

- **`libdistconf.h`**: The C header file containing all function declarations.
- **`libdistconf.so`**: Shared library for Linux/Unix systems.
- **`libdistconf.dylib`**: Shared library for macOS systems.

## API Mapping & Parity Reference

The following table maps the C ABI exports to their original Go counterparts in the `distributed-config` library.

| C ABI Function | Go Equivalent | Description |
| :--- | :--- | :--- |
| `DistConf_GetABIVersion()` | `DISTCONF_ABI_VERSION` (`1`) | Returns the compile-time C ABI version (`1`). |
| `DistConf_New(profile)` | `distributed_config.NewE(profile)` | Initializes a new configuration session (returns `0` + sets last error on failure). |
| `DistConf_Close(handle)` | `cfg.Close()` | Cancels network operations, drains active callers/callbacks, and releases the session handle. |
| `DistConf_Get(handle, sec, key)` | `cfg.Get(sec, key)` | Retrieves a live configuration value (distinguishes `INVALID_HANDLE` vs `KEY_NOT_FOUND`). |
| `DistConf_Set(handle, sec, key, val)` | `cfg.SetSingle(sec, key, val)` | Strategy-aware write (`PUT_SYNC` in `production`/`test`; local in `standalone`/`staging`). |
| `DistConf_Sync(handle)` | `cfg.Sync()` | Triggers manual synchronization with server. |
| `DistConf_OnLiveConfUpdate(h, cb)` | `cfg.OnLiveConfUpdate(f)` | Registers a dynamic update listener. |
| `DistConf_OnRegistryUpdate(h, cb)` | `cfg.OnRegistryUpdate(f)` | Registers a service registry update listener. |
| `DistConf_ShareConfig(h, json)` | `cfg.ShareConfig(payload)` | Broadcasts state to the ecosystem. |
| `DistConf_ApplyFileOverride(h, f)` | `cfg.ApplyFileOverride(f)` | Loads YAML override, returns 'local' as JSON. |
| `DistConf_ValidateMandatoryServices(h)` | `cfg.ValidateMandatoryServices()` | Validates required infrastructure. |
| `DistConf_GetAddress(h, cap)` | `cfg.GetAddress(cap)` | Resolves `host:port` for a capability. |
| `DistConf_GetGRPCAddress(h, cap)` | `cfg.GetGRPCAddress(cap)` | Resolves gRPC `host:port`. |
| `DistConf_GetRESTAddress(h, cap)` | `cfg.GetRESTAddress(cap)` | Resolves REST `host:port`. |
| `DistConf_GetCapability(h, cap)` | `cfg.GetCapability(cap, &t)` | Returns capability as JSON string. |
| `DistConf_GetFullConfig(h)` | `cfg` (Live/Common) | Returns the entire configuration as JSON. |
| `DistConf_Decrypt(h, ciphertext)` | `secret.DecryptForService(...)` | Decrypts an RSA secret using the session's scoped private key (`os.OpenRoot`). |
| `DistConf_IsValid(h)` | N/A | Checks whether a session handle is active. |
| `DistConf_GetLastError()` | N/A | Returns the last error message string. |
| `DistConf_GetLastErrorCode()` | N/A | Returns the last standardized `DISTCONF_*` error code. |
| `DistConf_FreeString(ptr)` | N/A (Internal) | **MANDATORY** helper to free Go-allocated strings. |

### Note on Manual Synchronization (`Sync`)
While `New()` automatically performs an initial synchronization, the `Sync()` method is exposed to allow polyglot services (Python/Rust) to manually trigger a refresh of the `LiveConfig` from the central Config Server at runtime. This is particularly useful for long-running services that need to force-update their state without a full restart.

### Note on High Performance & Concurrency
All reads via `DistConf_Get` and `DistConf_GetFullConfig` are backed by an **Atomic Pointer Swap (RCU)** architecture in the Go core. This ensures that non-Go clients (Python, Rust, C++) enjoy lock-free, zero-latency configuration access even during heavy background synchronization events.
