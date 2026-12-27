#!/usr/bin/env python
# coding:utf-8

"""
=============================================================================
ESSENTIAL PROCESS:
Memoized ctypes loader and Python client facade for libdistconf (C ABI v1),
enforcing ADR-002 Static Loading Law with thread-safe CDLL caching and
deterministic DistConf_FreeString cleanup.

DATA FLOW:
1. Input: Profile string, optional shared library path, keys, and JSON payloads.
2. Logic: Loads and caches libdistconf once per resolved path, binds C ABI
   signatures once at cold load, and delegates session I/O via opaque handles.
3. Output: Synchronized configuration strings, JSON dicts, and RAII cleanup.

KEY PARAMETERS:
- LIBDISTCONF_PATH: Optional environment override for the shared library path.
- _LIB_CACHE: Process-wide memoized CDLL map (never unloaded per ADR-002).
=============================================================================
"""

from ctypes import (
    CDLL as ctypesCDLL,
    CFUNCTYPE as ctypesCFUNCTYPE,
    c_char_p as ctypesCCharP,
    c_int as ctypesCInt,
    c_void_p as ctypesCVoidP,
    string_at as ctypesStringAt,
)
from json import dumps as jsonDumps, loads as jsonLoads
from os import getenv as osGetenv
from os.path import abspath as osPathAbspath, dirname as osPathDirname, expanduser as osPathExpanduser, join as osPathJoin
from platform import system as platformSystem
from threading import Lock as threadingLock
from typing import Any as typeAny, Callable as typeCallable, Dict as typeDict, List as typeList, Optional as typeOptional, Tuple as typeTuple

from .errors import DISTCONF_ERR_GENERIC, DISTCONF_ERR_KEY_NOT_FOUND, DistConfError

# -----------------------------------------------------------------------------------------------

# Callback type: void (*config_update_cb)(uintptr_t handle, const char* json_data)
CALLBACK_TYPE = ctypesCFUNCTYPE(None, ctypesCVoidP, ctypesCCharP)

_LIB_CACHE_LOCK = threadingLock()
_LIB_CACHE: typeDict[str, ctypesCDLL] = {}


def _shared_lib_filename() -> str:
    system = platformSystem()
    if system == "Darwin":
        return "libdistconf.dylib"
    if system == "Windows":
        return "libdistconf.dll"
    return "libdistconf.so"


def _bind_libdistconf_signatures(*, lib: ctypesCDLL) -> None:
    lib.DistConf_New.argtypes = [ctypesCCharP]
    lib.DistConf_New.restype = ctypesCVoidP

    lib.DistConf_Close.argtypes = [ctypesCVoidP]
    lib.DistConf_Close.restype = None

    lib.DistConf_Get.argtypes = [ctypesCVoidP, ctypesCCharP, ctypesCCharP]
    lib.DistConf_Get.restype = ctypesCVoidP

    lib.DistConf_Set.argtypes = [ctypesCVoidP, ctypesCCharP, ctypesCCharP, ctypesCCharP]
    lib.DistConf_Set.restype = ctypesCInt

    lib.DistConf_Sync.argtypes = [ctypesCVoidP]
    lib.DistConf_Sync.restype = ctypesCInt

    lib.DistConf_OnLiveConfUpdate.argtypes = [ctypesCVoidP, CALLBACK_TYPE]
    lib.DistConf_OnLiveConfUpdate.restype = None

    lib.DistConf_OnRegistryUpdate.argtypes = [ctypesCVoidP, CALLBACK_TYPE]
    lib.DistConf_OnRegistryUpdate.restype = None

    lib.DistConf_ShareConfig.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_ShareConfig.restype = ctypesCInt

    lib.DistConf_ValidateMandatoryServices.argtypes = [ctypesCVoidP]
    lib.DistConf_ValidateMandatoryServices.restype = ctypesCInt

    lib.DistConf_GetAddress.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_GetAddress.restype = ctypesCVoidP

    lib.DistConf_GetGRPCAddress.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_GetGRPCAddress.restype = ctypesCVoidP

    lib.DistConf_GetRESTAddress.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_GetRESTAddress.restype = ctypesCVoidP

    lib.DistConf_GetCapability.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_GetCapability.restype = ctypesCVoidP

    lib.DistConf_GetFullConfig.argtypes = [ctypesCVoidP]
    lib.DistConf_GetFullConfig.restype = ctypesCVoidP

    lib.DistConf_Decrypt.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_Decrypt.restype = ctypesCVoidP

    lib.DistConf_ApplyFileOverride.argtypes = [ctypesCVoidP, ctypesCCharP]
    lib.DistConf_ApplyFileOverride.restype = ctypesCVoidP

    lib.DistConf_IsValid.argtypes = [ctypesCVoidP]
    lib.DistConf_IsValid.restype = ctypesCInt

    lib.DistConf_FreeString.argtypes = [ctypesCVoidP]
    lib.DistConf_FreeString.restype = None

    lib.DistConf_GetLastError.argtypes = []
    lib.DistConf_GetLastError.restype = ctypesCCharP

    lib.DistConf_GetLastErrorCode.argtypes = []
    lib.DistConf_GetLastErrorCode.restype = ctypesCInt

    lib.DistConf_GetABIVersion.argtypes = []
    lib.DistConf_GetABIVersion.restype = ctypesCInt


def _candidate_lib_paths(*, lib_path: typeOptional[str]) -> typeList[str]:
    if lib_path:
        return [lib_path]
    env_path = osGetenv("LIBDISTCONF_PATH")
    if env_path:
        return [env_path]

    filename = _shared_lib_filename()
    pkg_dir = osPathDirname(osPathAbspath(__file__))
    return [
        osPathJoin(pkg_dir, filename),
        osPathJoin(osPathExpanduser("~"), ".bastien", "lib", filename),
        osPathAbspath(osPathJoin(pkg_dir, "..", "..", "libdistconf", filename)),
        filename,
    ]


def _load_cached_lib(*, lib_path: typeOptional[str]) -> ctypesCDLL:
    cache_key = lib_path or osGetenv("LIBDISTCONF_PATH") or "__default__"
    with _LIB_CACHE_LOCK:
        cached = _LIB_CACHE.get(cache_key)
        if cached is not None:
            return cached

        last_err: typeOptional[Exception] = None
        for candidate in _candidate_lib_paths(lib_path=lib_path):
            try:
                lib = ctypesCDLL(candidate)
                _bind_libdistconf_signatures(lib=lib)
                _LIB_CACHE[cache_key] = lib
                _LIB_CACHE[candidate] = lib
                return lib
            except OSError as err:
                last_err = err

        raise RuntimeError(f"Could not load libdistconf ({cache_key}): {last_err}") from last_err


# -----------------------------------------------------------------------------------------------


class DistConfig:
    """Python RAII wrapper over the memoized libdistconf C ABI v1 shared library."""

    Name = "DistConfig"

    def __init__(self, profile: str, lib_path: typeOptional[str] = None) -> None:
        self._handle: typeOptional[int] = None
        self._callback_ref: typeAny = None
        self._registry_callback_ref: typeAny = None
        self._lib = _load_cached_lib(lib_path=lib_path)

        handle = self._lib.DistConf_New(profile.encode("utf-8"))
        if not handle:
            self._raise_last_error()
        self._handle = handle

    # -----------------------------------------------------------------------------------------------

    def _raise_last_error(self) -> None:
        code = int(self._lib.DistConf_GetLastErrorCode())
        msg_ptr = self._lib.DistConf_GetLastError()
        msg = msg_ptr.decode("utf-8", errors="replace") if msg_ptr else "Unknown error"
        raise DistConfError(msg, code)

    # -----------------------------------------------------------------------------------------------

    def _take_c_string(self, ptr: typeAny) -> str:
        try:
            return ctypesStringAt(ptr).decode("utf-8")
        finally:
            self._lib.DistConf_FreeString(ptr)

    # -----------------------------------------------------------------------------------------------

    def abi_version(self) -> int:
        return int(self._lib.DistConf_GetABIVersion())

    # -----------------------------------------------------------------------------------------------

    def is_valid(self) -> bool:
        if not self._handle:
            return False
        return bool(self._lib.DistConf_IsValid(self._handle))

    # -----------------------------------------------------------------------------------------------

    def get(self, section: str, key: str) -> str:
        ptr = self._lib.DistConf_Get(self._handle, section.encode("utf-8"), key.encode("utf-8"))
        if not ptr:
            return ""
        return self._take_c_string(ptr)

    # -----------------------------------------------------------------------------------------------

    def lookup(self, section: str, key: str) -> typeTuple[str, bool]:
        ptr = self._lib.DistConf_Get(self._handle, section.encode("utf-8"), key.encode("utf-8"))
        if not ptr:
            code = self._lib.DistConf_GetLastErrorCode()
            if code == DISTCONF_ERR_KEY_NOT_FOUND:
                return "", False
            self._raise_last_error()
        return self._take_c_string(ptr), True

    # -----------------------------------------------------------------------------------------------

    def set(self, section: str, key: str, value: str) -> bool:
        if (
            self._lib.DistConf_Set(
                self._handle,
                section.encode("utf-8"),
                key.encode("utf-8"),
                value.encode("utf-8"),
            )
            == 0
        ):
            self._raise_last_error()
        return True

    # -----------------------------------------------------------------------------------------------

    def sync(self) -> bool:
        if self._lib.DistConf_Sync(self._handle) == 0:
            self._raise_last_error()
        return True

    # -----------------------------------------------------------------------------------------------

    def share_config(self, payload: typeAny) -> bool:
        json_data = jsonDumps(payload)
        if self._lib.DistConf_ShareConfig(self._handle, json_data.encode("utf-8")) == 0:
            self._raise_last_error()
        return True

    # -----------------------------------------------------------------------------------------------

    def validate_mandatory_services(self) -> bool:
        if self._lib.DistConf_ValidateMandatoryServices(self._handle) == 0:
            self._raise_last_error()
        return True

    # -----------------------------------------------------------------------------------------------

    def apply_file_override(self, filename: str) -> typeDict[str, typeAny]:
        ptr = self._lib.DistConf_ApplyFileOverride(self._handle, filename.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return jsonLoads(self._take_c_string(ptr))

    # -----------------------------------------------------------------------------------------------

    def get_address(self, capability: str) -> str:
        ptr = self._lib.DistConf_GetAddress(self._handle, capability.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return self._take_c_string(ptr)

    # -----------------------------------------------------------------------------------------------

    def get_grpc_address(self, capability: str) -> str:
        ptr = self._lib.DistConf_GetGRPCAddress(self._handle, capability.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return self._take_c_string(ptr)

    # -----------------------------------------------------------------------------------------------

    def get_rest_address(self, capability: str) -> str:
        ptr = self._lib.DistConf_GetRESTAddress(self._handle, capability.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return self._take_c_string(ptr)

    # -----------------------------------------------------------------------------------------------

    def get_capability(self, capability: str) -> typeDict[str, typeAny]:
        ptr = self._lib.DistConf_GetCapability(self._handle, capability.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return jsonLoads(self._take_c_string(ptr))

    # -----------------------------------------------------------------------------------------------

    def get_full_config(self) -> typeDict[str, typeAny]:
        ptr = self._lib.DistConf_GetFullConfig(self._handle)
        if not ptr:
            self._raise_last_error()
        return jsonLoads(self._take_c_string(ptr))

    # -----------------------------------------------------------------------------------------------

    def decrypt(self, ciphertext: str) -> str:
        ptr = self._lib.DistConf_Decrypt(self._handle, ciphertext.encode("utf-8"))
        if not ptr:
            self._raise_last_error()
        return self._take_c_string(ptr)

    # -----------------------------------------------------------------------------------------------

    def on_live_conf_update(self, callback: typeCallable[[typeDict[str, typeAny]], None]) -> None:
        def _wrapper(handle: int, json_data: bytes) -> None:
            if not json_data:
                return
            try:
                data = jsonLoads(json_data.decode("utf-8"))
            except (UnicodeDecodeError, ValueError) as err:
                raise DistConfError(f"invalid live update JSON: {err}", DISTCONF_ERR_GENERIC) from err
            callback(data)

        self._callback_ref = CALLBACK_TYPE(_wrapper)
        self._lib.DistConf_OnLiveConfUpdate(self._handle, self._callback_ref)

    # -----------------------------------------------------------------------------------------------

    def on_registry_update(self, callback: typeCallable[[typeDict[str, typeList[str]]], None]) -> None:
        def _wrapper(handle: int, json_data: bytes) -> None:
            if not json_data:
                return
            try:
                data = jsonLoads(json_data.decode("utf-8"))
            except (UnicodeDecodeError, ValueError) as err:
                raise DistConfError(f"invalid registry update JSON: {err}", DISTCONF_ERR_GENERIC) from err
            callback(data)

        self._registry_callback_ref = CALLBACK_TYPE(_wrapper)
        self._lib.DistConf_OnRegistryUpdate(self._handle, self._registry_callback_ref)

    # -----------------------------------------------------------------------------------------------

    def close(self) -> None:
        if self._handle:
            self._lib.DistConf_Close(self._handle)
            self._handle = None

    # -----------------------------------------------------------------------------------------------

    def __enter__(self) -> "DistConfig":
        return self

    # -----------------------------------------------------------------------------------------------

    def __exit__(self, exc_type: typeAny, exc_val: typeAny, exc_tb: typeAny) -> None:
        self.close()

    # -----------------------------------------------------------------------------------------------

    def __del__(self) -> None:
        self.close()
