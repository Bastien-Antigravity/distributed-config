# Testing: Python SDK

## Prerequisites

1. Build the Go shared library from the repository root:
   ```bash
   make build-lib
   ```
2. Python 3.12+ with `pytest`.

## Running Tests

From the `distributed-config` repository root:

```bash
pytest -v distconf/python/tests/test_distconf.py
python3 distconf/python/ffi_validation.py
```

## Coverage

- **Lifecycle & Context Manager**: Verifies initialization, `is_valid()`, `abi_version()`, `with DistConfig(...)`, and clean disposal.
- **Data Access & Overrides**: Tests synchronous `get`/`set`, `apply_file_override`, `get_address`/`get_grpc_address`/`get_rest_address`, `get_capability`, `get_full_config`, and `share_config`.
- **Validation & Secrets**: Tests `validate_mandatory_services`, `decrypt`, and raw `DistConfError` propagation.
