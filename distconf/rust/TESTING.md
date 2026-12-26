# Testing: Rust SDK

## Prerequisites

1. Build the Go shared library from the repository root:
   ```bash
   make build-lib
   ```
2. Rust toolchain (`rust:1.91` baseline, `cargo`).

## Running Tests

From the repository root:

```bash
LIBDISTCONF_PATH="$PWD/distconf/libdistconf/libdistconf.dylib" \
  cargo test --manifest-path distconf/rust/Cargo.toml --locked
```

## Coverage

- **Lifecycle & Cached Symbols**: Verifies `abi_version() == 1`, `is_valid()`, cached `LoadedLibrary` symbol dispatch, and `Drop` teardown.
- **Data Access & Overrides**: Tests `get`/`set`, `apply_file_override`, `get_address`/`get_grpc_address`/`get_rest_address`, `get_capability`, `get_full_config`, and `share_config`.
- **FFI Validation Example**: `cargo run --example ffi_validation --locked` validates static loading (`ADR-002`) and callback safety.
