#!/usr/bin/env python
# coding:utf-8

"""
=============================================================================
ESSENTIAL PROCESS:
Defines the standardized C ABI error codes and DistConfError exception type
for the distributed-config Python SDK.

DATA FLOW:
1. Input: Raw integer error code and UTF-8 message from libdistconf C ABI.
2. Logic: Encapsulates engine-level error code and message into DistConfError.
3. Output: Typed exception raised on FFI failures.

KEY PARAMETERS:
- DISTCONF_ABI_VERSION: Expected libdistconf C ABI version (1).
- DISTCONF_SUCCESS..DISTCONF_ERR_INVALID_INPUT: Canonical error constants.
=============================================================================
"""

# -----------------------------------------------------------------------------------------------

DISTCONF_ABI_VERSION = 1

# Standardized Error Codes (must match src/cgo_bridge/helpers.h)
DISTCONF_SUCCESS = 0
DISTCONF_ERR_GENERIC = 1
DISTCONF_ERR_INVALID_HANDLE = 2
DISTCONF_ERR_KEY_NOT_FOUND = 3
DISTCONF_ERR_VALIDATION_FAILED = 4
DISTCONF_ERR_NETWORK_FAILURE = 5
DISTCONF_ERR_DECRYPTION_FAILED = 6
DISTCONF_ERR_INVALID_INPUT = 7

# -----------------------------------------------------------------------------------------------


class DistConfError(Exception):
    """Base exception for all libdistconf FFI errors."""

    Name = "DistConfError"

    def __init__(self, message: str, code: int) -> None:
        super().__init__(message)
        self.code = code
