#!/usr/bin/env python
# coding:utf-8
# cli:allow-print

"""
=============================================================================
ESSENTIAL PROCESS:
Demonstration example showing basic initialization, key-value retrieval,
state sharing, validation, and secret decryption in the Python DistConfig SDK.

DATA FLOW:
1. Input: Local configuration profile and target section/key paths.
2. Logic: Uses DistConfig context manager against memoized libdistconf.
3. Output: Formatted stdout diagnostics.

KEY PARAMETERS:
- CONFIG_PATH: Optional environment override for standalone YAML configuration.
=============================================================================
"""

from os.path import abspath as osPathAbspath, dirname as osPathDirname
from sys import path as sysPath

sysPath.append(osPathDirname(osPathDirname(osPathAbspath(__file__))))

from distconf import DistConfig, DistConfError

# -----------------------------------------------------------------------------------------------


def main() -> None:
    print("--- Initializing DistConf ---")
    with DistConfig("standalone") as cfg:
        app_name = cfg.get("common", "name")
        print(f"Application Name: {app_name}")

        print("\n--- Setting Local Config ---")
        cfg.set("local_state", "status", "ready")
        print(f"Status: {cfg.get('local_state', 'status')}")

        print("\n--- Sharing Config ---")
        payload = {
            "health_monitor": {
                "service": "python-demo",
                "health": "excellent",
                "load": "0.42",
            }
        }
        if cfg.share_config(payload):
            print("Successfully shared health data.")

        print("\n--- Validating Environment ---")
        if cfg.validate_mandatory_services():
            print("All mandatory services are correctly configured.")

        print("\n--- Secret Decryption ---")
        try:
            decrypted = cfg.decrypt("ENC(SGVsbG8gV29ybGQh)")
            print(f"Secret Token: {decrypted}")
        except DistConfError as err:
            print(f"Decryption skipped/failed as expected without matching key: {err}")

    print("\n--- Done ---")


# -----------------------------------------------------------------------------------------------

if __name__ == "__main__":
    main()
