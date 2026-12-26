# Architecture: libdistconf Bridge (`DISTCONF_ABI_VERSION = 1`)

The `libdistconf` bridge acts as the single compiled source of truth for the polyglot microservice ecosystem (Python, Rust, C++, VBA).

## Layered Design

1. **Go Core Engine (`src/core`, `src/facade`, `src/network`, `src/secret`)**: Identical lock-free RCU, epoch-aware OCC, and scoped RSA decryption engine used by native Go services.
2. **Refcounted Session Registry (`src/cgo_bridge/initialize.go`)**: Tracks active `ConfigSession` instances by wrap-safe opaque `uintptr` handles using `FacadeMu` strictly for map lookup/insert/delete and lock-free per-session atomic reference counting (`AcquireSession` / `ReleaseSession`) for active FFI calls and live/registry C callbacks.
3. **CGO Export Layer (`cmd/libdistconf/main.go`)**: Enforces `runtime.LockOSThread()`, `_Thread_local` 512-byte error buffers, `NULL` `*C.char` guards (`DISTCONF_ERR_INVALID_INPUT`), C environment variable synchronization (`syncConfigEnvFromC`), and self-contained header generation (`distconf/libdistconf/libdistconf.h`).
4. **Static-Immortal Shared Library (`ADR-002`)**: Loaded once per host process and never unloaded (`dlclose` is strictly forbidden).

## Thread Safety & Shutdown Draining

- Reads (`DistConf_Get`, `DistConf_GetAddress`, `DistConf_GetCapability`, `DistConf_GetFullConfig`) acquire a session reference under `FacadeMu.RLock()`, immediately release `FacadeMu`, and read lock-free atomic RCU snapshots in `core.Config`.
- `DistConf_Close(handle)` detaches the handle, closes underlying network resources, and waits for all in-flight session references (including active `OnLiveConfUpdate` / `OnRegistryUpdate` C callbacks) to drain before returning — guaranteeing zero use-after-free races without holding `FacadeMu` across I/O.

## Memory Safety & Single-Marshal JSON Glue

- Go-allocated C strings (`C.CString`) returned by getters MUST be freed via `DistConf_FreeString(ptr)`. All SDKs handle this via `try/finally` (Python) or RAII wrappers (`Detail::TakeCString` in C++, `take_c_string` in Rust).
- `DistConf_GetCapability` serializes `ResolveCapability(name)` in a single JSON marshal pass without intermediate round-trips, keeping the C ABI decoupled from internal Go structs.
