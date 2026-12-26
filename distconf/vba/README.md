# DistConf VBA SDK

Integrate Excel, Access, and other Office applications into the `distributed-config` ecosystem via `libdistconf` (`DISTCONF_ABI_VERSION = 1`).

## Setup

1. Build `libdistconf.dll` (Windows) or `libdistconf.dylib` (macOS) via `make build-lib`.
2. Import `DistConf.bas` into your VBA project.
3. On macOS, ensure the library is placed in an Excel-accessible path matching the `Declare PtrSafe` statements.

## Exported C ABI Declarations (`DistConf.bas`)

`DistConf.bas` declares the full C ABI v1 surface (`DistConf_GetABIVersion`, `DistConf_New`, `DistConf_Close`, `DistConf_IsValid`, `DistConf_Get`, `DistConf_Set`, `DistConf_Sync`, `DistConf_ShareConfig`, `DistConf_ApplyFileOverride`, `DistConf_ValidateMandatoryServices`, `DistConf_GetAddress`, `DistConf_GetGRPCAddress`, `DistConf_GetRESTAddress`, `DistConf_GetCapability`, `DistConf_GetFullConfig`, `DistConf_Decrypt`, `DistConf_GetLastError`, `DistConf_GetLastErrorCode`, `DistConf_FreeString`).

## Usage

```vba
Sub Demo()
    Dim handle As LongPtr
    handle = DistConf_New("standalone")
    If handle = 0 Or DistConf_IsValid(handle) = 0 Then
        MsgBox "Init failed: " & PtrToString(DistConf_GetLastError())
        Exit Sub
    End If

    ' Always copy and free Go-allocated strings via DistConf_FreeString
    Dim ptr As LongPtr
    ptr = DistConf_Get(handle, "common", "name")
    MsgBox "Service: " & PtrToStringAndFree(ptr)

    DistConf_Close handle
End Sub
```
