# DistConf Rust SDK

Safe, idiomatic Rust bindings (`libloading = "0.9"`, committed `Cargo.lock`) for `libdistconf` (`DISTCONF_ABI_VERSION = 1`).

## Key Capabilities

- **One-Time Cached Symbol Table (`LoadedLibrary`)**: Resolves all C ABI function pointers once on first load and leaks the `libloading::Library` handle statically per `ADR-002` — zero per-call `dlsym` overhead and zero `dlclose` teardown crashes.
- **Full C ABI v1 Parity**: `abi_version()`, `is_valid()`, `get()`, `set()`, `sync()`, `share_config()`, `apply_file_override()`, `validate_mandatory_services()`, `get_address()`, `get_grpc_address()`, `get_rest_address()`, `get_capability()`, `get_full_config()`, `decrypt()`, `on_live_conf_update()`, `on_registry_update()`.

## Usage

```rust
use distconf::DistConfig;
use serde_json::json;
use std::os::raw::c_char;

extern "C" fn on_update(_handle: usize, _json_data: *const c_char) {
    // Handle update
}

fn main() -> Result<(), String> {
    let cfg = DistConfig::new("standalone", "../libdistconf/libdistconf.dylib")?;
    assert_eq!(cfg.abi_version(), 1);
    assert!(cfg.is_valid());

    cfg.on_live_conf_update(on_update);
    cfg.on_registry_update(on_update);

    let _name = cfg.get("common", "name");
    cfg.set("local", "status", "active")?;
    let _local = cfg.apply_file_override("/path/to/override.yaml")?;
    cfg.share_config(&json!({"status": "healthy"}))?;
    Ok(())
}
```

## Testing

```bash
LIBDISTCONF_PATH="$PWD/../libdistconf/libdistconf.dylib" cargo test --locked
```
