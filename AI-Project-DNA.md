---
microservice: distributed-config
type: dna
status: active
tags:
- '#service/distributed-config'
- '#type/dna'
- '#state/active'
- '#zone/3-fleet'
---

# 🧬 Project DNA: distributed-config

## 🎯 High-Level Intent (BDD)
- **Goal**: Foundational configuration engine and polyglot CGO bridge for the Bastien-Antigravity ecosystem.
- **Key Pattern**: **Client-Side Discovery / Layered Merge / Lock-Free RCU Caching Proxy**.

## 🛠 Technical Constraints
- **Language**: Go (CGO core), with polyglot bindings for Python, Rust, C++, and VBA.
- **Architecture Standard**: Adheres to the ecosystem-wide standards in `obsidian-brain/03-Tech-Stack/02-Project-Architecture/`.
- **Wire Compatibility**: Interoperates with `config-server` (port 3306) and `safe-socket` framing.

## 👥 Roles & Responsibilities
- **Architect**:
  - Maintain lock-free RCU atomic pointer swaps for configuration reads (`Get(section, key)` and `GetVersion()` at `0 B/op, 0 allocs/op`, verified by `BenchmarkConfig_Get` and `BenchmarkConfig_GetVersion` in `src/core/config_test.go`).
  - Preserve backward-compatible C ABI v1 (`DISTCONF_ABI_VERSION = 1`) export signatures and `ADR-002` static-loading safety across all ecosystem microservices.
  - Enforce canonical 11-level non-owning drop-in logging (`NewEWithLogger`, `SetLogger`, `configLoggerProxy`) with zero `STRICT_LOGGER` or hardcoded IP fallbacks (`DISTCONF_ENV_OR_FALLBACK_LEAK`).
  - Guard configuration precedence (CLI flags > local YAML > config server > environment variables).
- **Developer**:
  - Ensure thread-safe access to cached configurations, capability unmarshaling, and refcounted CGO sessions/callbacks.
  - Enforce RSA-2048 OAEP secret decryption via `ENC(...)` tokens and `os.OpenRoot`-confined per-service keys (`BASTIEN_KEYS_DIR`).
  - Comply with the Triple-Block header ritual, 77/95-dash dividers, and strict error propagation.
