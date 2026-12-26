# Architecture: C++ SDK

`DistConf.hpp` provides a move-only, header-only C++17 RAII wrapper over `distconf/libdistconf/libdistconf.h` (`DISTCONF_ABI_VERSION = 1`).

## Design Patterns

- **Move-Only RAII Lifecycle**: `DistConfig` deletes copy construction/assignment, supports move construction/assignment (transferring handle ownership cleanly), and calls `DistConf_Close(handle)` automatically on destruction.
- **Exception-Safe String Transfer (`detail::TakeCString`)**: Every Go-allocated `char*` returned by the C ABI is captured into an `std::string` and immediately freed via `DistConf_FreeString` even if an exception occurs.
- **Static-Immortal Linking (`ADR-002`)**: Executables link directly against `-ldistconf` (or keep `dlopen` handles alive for process lifetime) and NEVER invoke `dlclose` on the Go `c-shared` runtime.
- **Lambda Callback Bridge**: `OnLiveConfUpdate` and `OnRegistryUpdate` store `std::function<void(const std::string&)>` callbacks in mutex-guarded per-handle dispatch maps and clean them up during `Close()` / destruction.
