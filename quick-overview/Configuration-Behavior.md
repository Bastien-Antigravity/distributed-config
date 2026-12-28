---
microservice: distributed-config
type: documentation
status: active
tags:
- '#ai/ignore'
- '#zone/3-fleet'
- '#type/documentation'
- '#domain/configuration'
- '#service/distributed-config'
- '#state/active'
---
# Configuration Behavior & Priority

This document explains how `distributed-config` discovers, loads, and prioritizes configuration data across different environments and profiles.

## 1. Strategy Profiles

The library uses **Strategies** to determine how to bootstrap and synchronize data.

| Profile | Purpose | Data Source | Sync Mode | File Discovery |
| :--- | :--- | :--- | :--- | :--- |
| **Standalone** | Local Dev / Isolated Apps | Local YAML only - No server connection | Disabled | `standalone.yaml` (Required) |
| **Test** | CI/CD / Automated Testing | Network Server + Local YAML (opt-in `CHECK_TEST_IPS=true`) | GET & PUT | `test.yaml` (Required) |
| **Staging** | Staging / QA | Network Server (Read-only) + Optional Local YAML | GET Only | `staging.yaml` (Optional) |
| **Production** | Live Deployment | Network Server (Full Sync) + Optional Local YAML | GET & PUT | `production.yaml` (Optional) |

> [!IMPORTANT]
> **Missing File Behavior (Prod/Staging)**: The configuration file is **optional**. If missing, the system proceeds using Environment variables (`CF_IP`, `CF_PORT`) to discover the Config Server.

---

## 2. Resolution Hierarchy (`ResolveConfigPath`)

When searching for target config files (e.g., `"staging"`), `ResolveConfigPath` evaluates candidates in this strict priority:

1. **`CONFIG_PATH`** (File path or directory containing `<profile>.yaml` / `standalone.yaml`; fails fast if explicit file is missing)
2. **`SHARED_CONFIG_PATH`** (File path or directory containing `<profile>.yaml` / `standalone.yaml`)
3. **Direct `.yaml`/`.yml` Target** (If `targetName` itself is an existing YAML file path)
4. **`<searchDir>/<profile>.yaml`** (Executable/caller directory and CWD, walking up to 4 levels to a project root marker `.git` / `go.mod` / `Cargo.toml` / `pyproject.toml`)
5. **`<searchDir>/standalone.yaml`** (Seed fallback across the same search directories when `<profile> != "standalone"`)
6. **Default Fallback** (`<baseDir>/<profile>.yaml` or `config.yaml`)

---

## 3. Parameter Integrity & Merge Logic

| Phase | Action | Authority |
| :--- | :--- | :--- |
| **1. File Bootstrap**| Loading local properties | Local YAML |
| **2. Environment** | Dynamic process variables parsing | `os.Getenv` |
| **3. Server Baseline**| Initial HTTP/TCP payload merge | Server `GET_SYNC` |
| **4. File Override** | Re-asserting hierarchy | **File > Env > Server** |
| **5. Runtime** | Live Updates / Service Registry | `BROADCAST_SYNC` |

---

## 4. Strict Service Schemas

To ensure ecosystem robustness, the system will **fail-fast** if these mandatory services are missing from the configuration:

- **`log_server`**: Requires `ip` and `port`.
- **`config_server`**: Requires `ip` and `port`.

---

## 5. Environment Variables

The library supports single-pass dynamic expansion using `${VAR_NAME}`, `${VAR_NAME:default}`, or `${VAR_NAME:-default}` (`ProcessNode` in `src/loader/loader.go`; unset variables without defaults expand to `""`, and explicitly quoted `"true"`/`"false"` scalars stay strings).

### Reserved System Variables (`src/loader/env_loader.go`)
- `NAME`: System distributed service identity.
- `BRAIN_ID`: Brain / namespace identifier.
- `PUBLIC_IP` / `HOST_IP`: Explicit public/advertised host IP (preserved verbatim; never defaulted to `"127.0.0.1"`).
- `CF_IP` / `CF_PORT`: Environment-First bootstrap parameters for `config_server`.
- `LS_IP` / `LS_PORT`: Environment-First bootstrap parameters for `log_server`.
- `RETRY_BASE_MS` / `RETRY_MAX_SEC` / `REQUEST_TIMEOUT_MS`: Reconnect backoff and RPC timeout tuning.
- `TLS_MODE` / `LOG_LEVEL` / `WIRETAP_ENABLED` / `NATS_SUBJECT_PREFIX`: Ecosystem transport and observability baselines.

---

## 6. Thread Safety (RCU)

All configuration reads are **100% lock-free** using an Atomic Pointer Swap (Read-Copy-Update) mechanism. This ensures zero latency for high-frequency microservices, even while background synchronization is updating the configuration snapshot.
