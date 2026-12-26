#!/usr/bin/env python
# coding:utf-8
# cli:allow-print

"""
=============================================================================
ESSENTIAL PROCESS:
FFI validation script verifying Python ctypes bindings against the exported
libdistconf C ABI v1 symbols with deterministic DistConf_FreeString cleanup
and Zone-1 isolated temporary YAML fixture support.

DATA FLOW:
1. Input: libdistconf shared library and isolated standalone YAML fixture.
2. Logic: Invokes DistConf_GetABIVersion, DistConf_New, DistConf_Set,
   DistConf_Get, DistConf_FreeString, and DistConf_Close.
3. Output: Diagnostic validation summary and exit code (0 on success).

KEY PARAMETERS:
- LIBDISTCONF_PATH: Optional environment override for the shared library path.
=============================================================================
"""

from ctypes import (
    CDLL as ctypesCDLL,
    c_char_p as ctypesCCharP,
    c_int as ctypesCInt,
    c_void_p as ctypesCVoidP,
    string_at as ctypesStringAt,
)
from os import environ as osEnviron, getenv as osGetenv
from os.path import abspath as osPathAbspath, dirname as osPathDirname, join as osPathJoin
from platform import system as platformSystem
from sys import exit as sysExit
from tempfile import TemporaryDirectory as tempTemporaryDirectory

# -----------------------------------------------------------------------------------------------


def _resolve_lib_path() -> str:
    env_path = osGetenv("LIBDISTCONF_PATH")
    if env_path:
        return env_path
    sys_name = platformSystem()
    ext = ".dylib" if sys_name == "Darwin" else (".dll" if sys_name == "Windows" else ".so")
    return osPathAbspath(osPathJoin(osPathDirname(osPathAbspath(__file__)), "..", "libdistconf", f"libdistconf{ext}"))


# -----------------------------------------------------------------------------------------------


def validate_ffi() -> None:
    print("--- FFI Validation: Python ---")
    lib_path = _resolve_lib_path()
    try:
        lib = ctypesCDLL(lib_path)
    except OSError as err:
        print(f"FAIL: Could not load libdistconf at {lib_path}: {err}")
        sysExit(1)

    lib.DistConf_GetABIVersion.argtypes = []
    lib.DistConf_GetABIVersion.restype = ctypesCInt
    lib.DistConf_New.argtypes = [ctypesCCharP]
    lib.DistConf_New.restype = ctypesCVoidP
    lib.DistConf_Get.argtypes = [ctypesCVoidP, ctypesCCharP, ctypesCCharP]
    lib.DistConf_Get.restype = ctypesCVoidP
    lib.DistConf_Set.argtypes = [ctypesCVoidP, ctypesCCharP, ctypesCCharP, ctypesCCharP]
    lib.DistConf_Set.restype = ctypesCInt
    lib.DistConf_FreeString.argtypes = [ctypesCVoidP]
    lib.DistConf_FreeString.restype = None
    lib.DistConf_Close.argtypes = [ctypesCVoidP]
    lib.DistConf_Close.restype = None

    abi_ver = int(lib.DistConf_GetABIVersion())
    if abi_ver != 1:
        print(f"FAIL: Expected ABI version 1, got {abi_ver}")
        sysExit(1)
    print(f"OK: ABI version {abi_ver}")

    prev_cfg = osEnviron.get("CONFIG_PATH")
    with tempTemporaryDirectory() as tmp_dir:
        if not prev_cfg:
            cfg_path = osPathJoin(tmp_dir, "standalone.yaml")
            with open(cfg_path, "w", encoding="utf-8") as fh:
                fh.write(
                    'common:\n'
                    '  name: "py-ffi-validation"\n'
                    'capabilities:\n'
                    '  config_server:\n'
                    '    ip: "127.0.0.1"\n'
                    '    port: "13306"\n'
                    '  log_server:\n'
                    '    ip: "127.0.0.1"\n'
                    '    port: "19020"\n'
                )
            osEnviron["CONFIG_PATH"] = cfg_path

        handle = 0
        try:
            handle = lib.DistConf_New(b"standalone")
            if not handle:
                print("FAIL: Failed to create handle")
                sysExit(1)
            print(f"OK: Created handle {handle}")

            if lib.DistConf_Set(handle, b"section1", b"key1", b"value1") == 0:
                print("FAIL: DistConf_Set returned 0")
                sysExit(1)

            ptr = lib.DistConf_Get(handle, b"section1", b"key1")
            if not ptr:
                print("FAIL: DistConf_Get returned NULL")
                sysExit(1)
            try:
                val = ctypesStringAt(ptr).decode("utf-8")
            finally:
                lib.DistConf_FreeString(ptr)

            if val != "value1":
                print(f"FAIL: Get returned {val!r}")
                sysExit(1)
            print(f"OK: Get returned expected value: {val}")
        finally:
            if handle:
                lib.DistConf_Close(handle)
                print("OK: Closed handle")
            if prev_cfg is None:
                osEnviron.pop("CONFIG_PATH", None)
            else:
                osEnviron["CONFIG_PATH"] = prev_cfg

    print("--- FFI Validation Success ---")


# -----------------------------------------------------------------------------------------------

if __name__ == "__main__":
    validate_ffi()
