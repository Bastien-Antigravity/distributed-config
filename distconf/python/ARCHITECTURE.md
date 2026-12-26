# Architecture: Python SDK

The Python SDK provides a modular, Bastien-compliant FFI layer over `libdistconf` (`DISTCONF_ABI_VERSION = 1`):
- `distconf/errors.py`: `DistConfError` exception with `error_code` and raw engine error transparency.
- `distconf/client.py`: `DistConfig` handle manager, memoized `_LIB_CACHE` (`ADR-002`), and `ctypes` C ABI signatures.
- `distconf/__init__.py`: Public re-export facade.

## Design Patterns

- **Static-Immortal Library Memoization (`ADR-002`)**: `_LIB_CACHE` loads and configures each `libdistconf` path exactly once per process and never unloads it.
- **Deterministic Lifecycle**: `DistConfig` implements context manager (`__enter__`/`__exit__`) plus `__del__` cleanup calling `DistConf_Close`, and exposes `is_valid()` and `abi_version()`.
- **Exception-Safe String Ownership**: Every Go-allocated `c_void_p` string return is decoded and freed inside a `try/finally` calling `DistConf_FreeString`, preventing memory leaks even on UTF-8 or JSON errors.
- **Callback Retention**: Active `CFUNCTYPE` closures for `on_live_conf_update` and `on_registry_update` are anchored on the `DistConfig` instance until `close()` so the Python GC cannot collect live C function pointers.
