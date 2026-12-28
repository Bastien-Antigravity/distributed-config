# Testing: C++ SDK

## Prerequisites

1. Build the Go shared library from the repository root:
   ```bash
   make build-lib
   ```
2. A C++17-compatible compiler (`g++` or `clang++`).

## Running Tests

From the `distconf/cpp` directory:

```bash
make clean && make test && make clean
```

Or via the root ABI verification gate:

```bash
make verify-abi
```

## Coverage

- **RAII & Move Semantics**: Verifies handle lifecycle, `GetABIVersion() == 1`, `IsValid()`, and safe destruction.
- **Data Integrity & Overrides**: Verifies `Get`/`Set`, `ApplyFileOverride`, `GetAddress`/`GetGRPCAddress`/`GetRESTAddress`, `GetCapability`, `GetFullConfig`, `ShareConfig`, and `Decrypt`.
- **Safety Checks**: Validates `ValidateMandatoryServices`, `ADR-002` static loading in `examples/ffi_validation.cpp`, and raw `DistConf_GetLastError()` exception propagation.
