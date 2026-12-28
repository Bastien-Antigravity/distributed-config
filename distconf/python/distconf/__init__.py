#!/usr/bin/env python
# coding:utf-8

"""
=============================================================================
ESSENTIAL PROCESS:
Public package entrypoint for the distributed-config Python SDK, re-exporting
DistConfig, DistConfError, CALLBACK_TYPE, and canonical C ABI constants.

DATA FLOW:
1. Input: Consumer imports from `distconf`.
2. Logic: Re-exports public symbols from `client.py` and `errors.py`.
3. Output: Clean top-level Python SDK surface matching Bastien standards.

KEY PARAMETERS:
- __all__: Exported public package symbols.
=============================================================================
"""

from .client import CALLBACK_TYPE, DistConfig
from .errors import (
    DISTCONF_ABI_VERSION,
    DISTCONF_ERR_DECRYPTION_FAILED,
    DISTCONF_ERR_GENERIC,
    DISTCONF_ERR_INVALID_HANDLE,
    DISTCONF_ERR_INVALID_INPUT,
    DISTCONF_ERR_KEY_NOT_FOUND,
    DISTCONF_ERR_NETWORK_FAILURE,
    DISTCONF_ERR_VALIDATION_FAILED,
    DISTCONF_SUCCESS,
    DistConfError,
)

# -----------------------------------------------------------------------------------------------

__all__ = [
    "CALLBACK_TYPE",
    "DISTCONF_ABI_VERSION",
    "DISTCONF_ERR_DECRYPTION_FAILED",
    "DISTCONF_ERR_GENERIC",
    "DISTCONF_ERR_INVALID_HANDLE",
    "DISTCONF_ERR_INVALID_INPUT",
    "DISTCONF_ERR_KEY_NOT_FOUND",
    "DISTCONF_ERR_NETWORK_FAILURE",
    "DISTCONF_ERR_VALIDATION_FAILED",
    "DISTCONF_SUCCESS",
    "DistConfError",
    "DistConfig",
]
