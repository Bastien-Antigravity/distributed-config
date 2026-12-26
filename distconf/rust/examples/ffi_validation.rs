// =============================================================================
// ESSENTIAL PROCESS:
// FFI validation example for the Rust DistConfig crate obeying ADR-002
// (Static Loading Law — never drops/dlcloses the Go c-shared library).
//
// DATA FLOW:
// 1. Input: Isolated standalone YAML fixture and libdistconf dynamic library.
// 2. Logic: Validates C ABI v1 symbols (DistConf_New, DistConf_Set, DistConf_Get,
//    DistConf_FreeString, DistConf_Close) with leaked static Library handle.
// 3. Output: Console diagnostics confirming FFI symbol execution.
//
// KEY PARAMETERS:
// - LIBDISTCONF_PATH: Optional environment override for shared library path.
// =============================================================================

use libloading::{Library, Symbol};
use std::ffi::{CStr, CString};
use std::os::raw::c_char;
use std::path::PathBuf;

// -----------------------------------------------------------------------------------------------

fn main() -> Result<(), Box<dyn std::error::Error>> {
    println!("--- FFI Validation: Rust ---");

    let lib_name = if cfg!(target_os = "macos") {
        "libdistconf.dylib"
    } else if cfg!(target_os = "windows") {
        "libdistconf.dll"
    } else {
        "libdistconf.so"
    };

    let path = match std::env::var("LIBDISTCONF_PATH") {
        Ok(p) if !p.is_empty() => PathBuf::from(p),
        _ => PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("..")
            .join("libdistconf")
            .join(lib_name),
    };

    if !path.exists() {
        return Err(format!("Library not found at {:?}", path).into());
    }

    let mut temp_cfg: Option<PathBuf> = None;
    if std::env::var("CONFIG_PATH").unwrap_or_default().is_empty() {
        let cfg_path = std::env::temp_dir().join(format!(
            "distconf_rust_ffi_val_{}.yaml",
            std::process::id()
        ));
        std::fs::write(
            &cfg_path,
            concat!(
                "common:\n",
                "  name: \"rust-ffi-validation\"\n",
                "capabilities:\n",
                "  config_server:\n",
                "    ip: \"127.0.0.1\"\n",
                "    port: \"3306\"\n",
                "  log_server:\n",
                "    ip: \"127.0.0.1\"\n",
                "    port: \"9020\"\n",
            ),
        )?;
        std::env::set_var("CONFIG_PATH", &cfg_path);
        temp_cfg = Some(cfg_path);
    }

    unsafe {
        // ADR-002 Static Loading Law: leak Go c-shared Library so dlclose is never invoked.
        let lib: &'static Library = Box::leak(Box::new(Library::new(&path)?));

        let dist_conf_new: Symbol<unsafe extern "C" fn(*const c_char) -> usize> =
            lib.get(b"DistConf_New")?;
        let dist_conf_get: Symbol<
            unsafe extern "C" fn(usize, *const c_char, *const c_char) -> *mut c_char,
        > = lib.get(b"DistConf_Get")?;
        let dist_conf_set: Symbol<
            unsafe extern "C" fn(usize, *const c_char, *const c_char, *const c_char) -> i32,
        > = lib.get(b"DistConf_Set")?;
        let dist_conf_close: Symbol<unsafe extern "C" fn(usize)> = lib.get(b"DistConf_Close")?;
        let dist_conf_free_string: Symbol<unsafe extern "C" fn(*mut c_char)> =
            lib.get(b"DistConf_FreeString")?;

        let profile = CString::new("standalone")?;
        let handle = dist_conf_new(profile.as_ptr());
        if handle == 0 {
            return Err("FAIL: Failed to create handle".into());
        }
        println!("OK: Created handle {}", handle);

        let section = CString::new("section1")?;
        let key = CString::new("key1")?;
        let value = CString::new("value-rust")?;

        if dist_conf_set(handle, section.as_ptr(), key.as_ptr(), value.as_ptr()) == 0 {
            dist_conf_close(handle);
            return Err("FAIL: DistConf_Set returned 0".into());
        }

        let res_ptr = dist_conf_get(handle, section.as_ptr(), key.as_ptr());
        if res_ptr.is_null() {
            dist_conf_close(handle);
            return Err("FAIL: Get returned null".into());
        }

        let res_str = CStr::from_ptr(res_ptr).to_str()?.to_owned();
        dist_conf_free_string(res_ptr);
        dist_conf_close(handle);

        if res_str != "value-rust" {
            return Err(format!("FAIL: Get returned {}", res_str).into());
        }
        println!("OK: Get returned expected value: {}", res_str);
    }

    if let Some(cfg_path) = temp_cfg {
        let _ = std::fs::remove_file(cfg_path);
    }
    println!("--- FFI Validation Success ---");
    Ok(())
}
