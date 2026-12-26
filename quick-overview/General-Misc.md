---
tags:
- '#ai/ignore'
- '#zone/3-fleet'
- '#service/distributed-config'
- '#type/overview'
- '#state/active'
microservice: distributed-config
type: overview
status: active
---
# General Project Information

This document provides a quick reference for the project structure, configuration files, and common developer tasks.

## Project Structure

- **`src/`**: Core Go source code.
    - `core/`: Data structures and RCU logic.
    - `facade/`: Main API layer.
    - `loader/`: YAML and Environment parsing.
    - `network/`: Resilient client-server communication.
    - `strategies/`: Environment-specific logic (Production, Staging, etc.).
    - `cgo_bridge/`: FFI layer for multi-language support.
- **`cmd/`**: Entry points for binaries and shared libraries.
    - `config-cli/`: CLI tool for inspecting configurations and watching live updates.
    - `config-tool/`: Fleet administrative CLI for RSA keypair generation (`keygen`), secret token encryption (`encrypt`), and X.509 mTLS certificate generation (`tlsgen`).
    - `libdistconf/`: The CGO-exported shared library (`.so`, `.dylib`, `.dll`).
- **`distconf/`**: Language-specific bindings and examples.
    - `cpp/`, `python/`, `rust/`, `vba/`.
- **`quick-overview/`**: This documentation directory.

## Key Configuration & Governance Files

- **`ARCHITECTURE.md` / `TESTING.md`**: Root architectural overview and Zone-1/Zone-2 verification playbook.
- **`standalone.yaml`**: Root symlink to `docker-deployment/modes/local/config/native.yaml` used for local development (all legacy subdirectory `standalone.yaml` symlinks have been removed so Zone-1 CI tests stay 100% standalone).
- **`go.mod` / `go.sum` / `distconf/rust/Cargo.lock`**: Canonical portable lockfiles (zero local path pollution).
- **`Makefile`**: Central orchestration tool (`make build`, `make build-lib`, `make verify-standalone`, `make verify-abi`, `make clean`).
- **`VERSION.txt`**: Single source of truth for the library's semantic version.

## Developer Quick Start

### Building & Verifying
```bash
# Build all Go binaries and libdistconf
make build

# Run standalone race-checked tests & ABI/SDK checks
make verify-standalone
make verify-abi
```

### Dependency Management
The project uses Go modules. To update dependencies:
```bash
go mod tidy
```

### Versioning
Versions are tracked in `VERSION.txt`. When releasing, ensure this file is updated to reflect the new version, as it is often compiled into the binaries.

## Environment Variables
The library supports dynamic expansion of environment variables in YAML files. Use the syntax `${VAR_NAME}` or `${VAR_NAME:default_value}` within your configuration files.
