# Architecture: Rust SDK

Safe, zero-`dlsym`-hot-path Rust bindings for `libdistconf` (`DISTCONF_ABI_VERSION = 1`).

## Design Patterns

- **Static-Immortal Library Cache (`ADR-002`)**: `LIB_CACHE` (`OnceLock<Mutex<HashMap<String, &'static LoadedLibrary>>>`) loads each shared library once via `libloading = "0.9"`, leaks the `Library` handle intentionally (`Box::leak`), and caches every C ABI function pointer in `LoadedLibrary` so runtime calls invoke raw function pointers directly with zero per-call symbol lookup.
- **RAII (`Drop`)**: `DistConfig` owns a `uintptr_t` handle and calls `DistConf_Close(handle)` automatically on `Drop` (safe against double-close).
- **Zero-Panic FFI Inputs**: All `&str` arguments convert safely via `CString::new(...).map_err(...)` instead of panicking on embedded NUL bytes.
- **String Ownership**: Every Go-allocated `*mut c_char` return is copied into an owned Rust `String` and immediately released via `DistConf_FreeString`.
