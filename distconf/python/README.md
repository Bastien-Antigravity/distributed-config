# DistConf Python SDK

A native Bastien-standard Python wrapper (`distconf/python/distconf/{errors.py,client.py,__init__.py}`) for `libdistconf` (`DISTCONF_ABI_VERSION = 1`).

## Installation & Library Discovery

Ensure `libdistconf.dylib` (macOS) or `libdistconf.so` (Linux) is built via `make build-lib`. The SDK resolves the shared library automatically from:
1. Explicit `lib_path` argument or `LIBDISTCONF_PATH` environment variable
2. Adjacent `distconf/libdistconf/libdistconf.{dylib,so,dll}`
3. `~/.bastien/lib/libdistconf.{dylib,so,dll}` and `/usr/local/lib/`

The loaded library handle is memoized at module level (`_LIB_CACHE`) per `ADR-002` and never unloaded.

## Usage

```python
from distconf import DistConfig, DistConfError

with DistConfig("standalone") as cfg:
    abi = cfg.abi_version()  # 1
    assert cfg.is_valid()

    # Get / Set / File Override
    val = cfg.get("common", "name")
    cfg.set("local", "status", "ready")
    local_overrides = cfg.apply_file_override("/path/to/override.yaml")

    # Capabilities & Addresses
    log_addr = cfg.get_address("log_server")
    cap_dict = cfg.get_capability("log_server")

    # Event Callbacks
    cfg.on_live_conf_update(lambda updates: print("Config changed:", updates))
    cfg.on_registry_update(lambda registry: print("Registry changed:", registry))

    # Broadcast state & Validation
    cfg.share_config({"status": "healthy", "metrics": {"cpu": 45}})
    if cfg.validate_mandatory_services():
        print("Environment OK")
```

## Testing

```bash
pytest -v distconf/python/tests/test_distconf.py
python3 distconf/python/ffi_validation.py
```
