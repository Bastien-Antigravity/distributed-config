// =============================================================================
// ESSENTIAL PROCESS:
// Rust wrapper crate for distributed-config, providing safe idiomatic abstractions,
// error types, configuration accessors, and cached-symbol FFI bindings to libdistconf
// (C ABI v1) adhering strictly to ADR-002 (Static Loading Law — never dlclose).
//
// DATA FLOW:
// 1. Input: Rust string slices (&str), section keys, and callback closures.
// 2. Logic: Loads libdistconf once via libloading 0.9, caches all C ABI symbol
//    pointers in LoadedLibrary (zero per-call dlsym), and marshals safe FFI calls.
// 3. Output: Result types containing configuration values or DistConfError.
//
// KEY PARAMETERS:
// - profile: Configuration profile to load ("standalone", "test", "staging", "production").
// - lib_path: Path to the compiled libdistconf dynamic library.
// =============================================================================

use libc::{c_char, c_int, uintptr_t};
use libloading::{Library, Symbol};
use serde_json::Value;
use std::collections::HashMap;
use std::ffi::{CStr, CString};
use std::fmt;
use std::sync::{Mutex, OnceLock};

// -----------------------------------------------------------------------------------------------

pub type ConfigUpdateCb = extern "C" fn(handle: uintptr_t, json_data: *const c_char);

pub const DISTCONF_ABI_VERSION: i32 = 1;

// Standardized Error Codes (must match src/cgo_bridge/helpers.h)
pub const DISTCONF_SUCCESS: i32 = 0;
pub const DISTCONF_ERR_GENERIC: i32 = 1;
pub const DISTCONF_ERR_INVALID_HANDLE: i32 = 2;
pub const DISTCONF_ERR_KEY_NOT_FOUND: i32 = 3;
pub const DISTCONF_ERR_VALIDATION_FAILED: i32 = 4;
pub const DISTCONF_ERR_NETWORK_FAILURE: i32 = 5;
pub const DISTCONF_ERR_DECRYPTION_FAILED: i32 = 6;
pub const DISTCONF_ERR_INVALID_INPUT: i32 = 7;

// -----------------------------------------------------------------------------------------------

struct LoadedLibrary {
    _lib: &'static Library,
    get_abi_version: Option<unsafe extern "C" fn() -> c_int>,
    new_fn: unsafe extern "C" fn(*const c_char) -> uintptr_t,
    close_fn: unsafe extern "C" fn(uintptr_t),
    is_valid_fn: unsafe extern "C" fn(uintptr_t) -> c_int,
    get_fn: unsafe extern "C" fn(uintptr_t, *const c_char, *const c_char) -> *mut c_char,
    set_fn: unsafe extern "C" fn(uintptr_t, *const c_char, *const c_char, *const c_char) -> c_int,
    sync_fn: unsafe extern "C" fn(uintptr_t) -> c_int,
    share_config_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> c_int,
    on_live_conf_update_fn: unsafe extern "C" fn(uintptr_t, ConfigUpdateCb),
    on_registry_update_fn: unsafe extern "C" fn(uintptr_t, ConfigUpdateCb),
    validate_mandatory_fn: unsafe extern "C" fn(uintptr_t) -> c_int,
    apply_file_override_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    get_address_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    get_grpc_address_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    get_rest_address_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    get_capability_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    get_full_config_fn: unsafe extern "C" fn(uintptr_t) -> *mut c_char,
    decrypt_fn: unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
    free_string_fn: unsafe extern "C" fn(*mut c_char),
    get_last_error_fn: unsafe extern "C" fn() -> *const c_char,
    get_last_error_code_fn: unsafe extern "C" fn() -> c_int,
}

unsafe impl Send for LoadedLibrary {}
unsafe impl Sync for LoadedLibrary {}

static LIB_CACHE: OnceLock<Mutex<HashMap<String, &'static LoadedLibrary>>> = OnceLock::new();

impl LoadedLibrary {
    fn load(lib_path: &str) -> Result<&'static LoadedLibrary, Box<dyn std::error::Error>> {
        let cache = LIB_CACHE.get_or_init(|| Mutex::new(HashMap::new()));
        let mut guard = cache.lock().unwrap();
        if let Some(&cached) = guard.get(lib_path) {
            return Ok(cached);
        }

        // ADR-002 Static Loading Law: Go c-shared runtimes cannot be unloaded via dlclose.
        let lib: &'static Library = Box::leak(Box::new(unsafe { Library::new(lib_path)? }));

        let loaded = unsafe {
            let get_abi_version = lib
                .get::<unsafe extern "C" fn() -> c_int>(b"DistConf_GetABIVersion")
                .ok()
                .map(|s| *s);
            let new_fn: Symbol<unsafe extern "C" fn(*const c_char) -> uintptr_t> =
                lib.get(b"DistConf_New")?;
            let close_fn: Symbol<unsafe extern "C" fn(uintptr_t)> = lib.get(b"DistConf_Close")?;
            let is_valid_fn: Symbol<unsafe extern "C" fn(uintptr_t) -> c_int> =
                lib.get(b"DistConf_IsValid")?;
            let get_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_Get")?;
            let set_fn: Symbol<
                unsafe extern "C" fn(
                    uintptr_t,
                    *const c_char,
                    *const c_char,
                    *const c_char,
                ) -> c_int,
            > = lib.get(b"DistConf_Set")?;
            let sync_fn: Symbol<unsafe extern "C" fn(uintptr_t) -> c_int> =
                lib.get(b"DistConf_Sync")?;
            let share_config_fn: Symbol<unsafe extern "C" fn(uintptr_t, *const c_char) -> c_int> =
                lib.get(b"DistConf_ShareConfig")?;
            let on_live_conf_update_fn: Symbol<unsafe extern "C" fn(uintptr_t, ConfigUpdateCb)> =
                lib.get(b"DistConf_OnLiveConfUpdate")?;
            let on_registry_update_fn: Symbol<unsafe extern "C" fn(uintptr_t, ConfigUpdateCb)> =
                lib.get(b"DistConf_OnRegistryUpdate")?;
            let validate_mandatory_fn: Symbol<unsafe extern "C" fn(uintptr_t) -> c_int> =
                lib.get(b"DistConf_ValidateMandatoryServices")?;
            let apply_file_override_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_ApplyFileOverride")?;
            let get_address_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_GetAddress")?;
            let get_grpc_address_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_GetGRPCAddress")?;
            let get_rest_address_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_GetRESTAddress")?;
            let get_capability_fn: Symbol<
                unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char,
            > = lib.get(b"DistConf_GetCapability")?;
            let get_full_config_fn: Symbol<unsafe extern "C" fn(uintptr_t) -> *mut c_char> =
                lib.get(b"DistConf_GetFullConfig")?;
            let decrypt_fn: Symbol<unsafe extern "C" fn(uintptr_t, *const c_char) -> *mut c_char> =
                lib.get(b"DistConf_Decrypt")?;
            let free_string_fn: Symbol<unsafe extern "C" fn(*mut c_char)> =
                lib.get(b"DistConf_FreeString")?;
            let get_last_error_fn: Symbol<unsafe extern "C" fn() -> *const c_char> =
                lib.get(b"DistConf_GetLastError")?;
            let get_last_error_code_fn: Symbol<unsafe extern "C" fn() -> c_int> =
                lib.get(b"DistConf_GetLastErrorCode")?;

            LoadedLibrary {
                _lib: lib,
                get_abi_version,
                new_fn: *new_fn,
                close_fn: *close_fn,
                is_valid_fn: *is_valid_fn,
                get_fn: *get_fn,
                set_fn: *set_fn,
                sync_fn: *sync_fn,
                share_config_fn: *share_config_fn,
                on_live_conf_update_fn: *on_live_conf_update_fn,
                on_registry_update_fn: *on_registry_update_fn,
                validate_mandatory_fn: *validate_mandatory_fn,
                apply_file_override_fn: *apply_file_override_fn,
                get_address_fn: *get_address_fn,
                get_grpc_address_fn: *get_grpc_address_fn,
                get_rest_address_fn: *get_rest_address_fn,
                get_capability_fn: *get_capability_fn,
                get_full_config_fn: *get_full_config_fn,
                decrypt_fn: *decrypt_fn,
                free_string_fn: *free_string_fn,
                get_last_error_fn: *get_last_error_fn,
                get_last_error_code_fn: *get_last_error_code_fn,
            }
        };

        let leaked: &'static LoadedLibrary = Box::leak(Box::new(loaded));
        guard.insert(lib_path.to_string(), leaked);
        Ok(leaked)
    }

    fn last_error(&self) -> DistConfError {
        unsafe {
            let code = (self.get_last_error_code_fn)();
            let msg_ptr = (self.get_last_error_fn)();
            let message = if msg_ptr.is_null() {
                "Unknown error".to_string()
            } else {
                CStr::from_ptr(msg_ptr).to_string_lossy().into_owned()
            };
            DistConfError { message, code }
        }
    }

    unsafe fn take_c_string(&self, ptr: *mut c_char) -> String {
        let val = CStr::from_ptr(ptr).to_string_lossy().into_owned();
        (self.free_string_fn)(ptr);
        val
    }
}

// -----------------------------------------------------------------------------------------------

#[derive(Debug)]
pub struct DistConfError {
    pub message: String,
    pub code: i32,
}

impl fmt::Display for DistConfError {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        write!(f, "DistConf Error ({}): {}", self.code, self.message)
    }
}

impl std::error::Error for DistConfError {}

fn to_cstring(field: &str, value: &str) -> Result<CString, DistConfError> {
    CString::new(value).map_err(|_| DistConfError {
        message: format!("invalid interior NUL byte in {}", field),
        code: DISTCONF_ERR_INVALID_INPUT,
    })
}

// -----------------------------------------------------------------------------------------------

pub struct DistConfig {
    lib: &'static LoadedLibrary,
    handle: uintptr_t,
}

impl DistConfig {
    pub fn new(profile: &str, lib_path: &str) -> Result<Self, Box<dyn std::error::Error>> {
        let lib = LoadedLibrary::load(lib_path)?;
        let profile_c = CString::new(profile)?;
        let handle = unsafe { (lib.new_fn)(profile_c.as_ptr()) };

        if handle == 0 {
            return Err(lib.last_error().into());
        }

        Ok(DistConfig { lib, handle })
    }

    // -----------------------------------------------------------------------------------------------

    pub fn abi_version(&self) -> i32 {
        match self.lib.get_abi_version {
            Some(f) => unsafe { f() },
            None => 1,
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn is_valid(&self) -> bool {
        unsafe { (self.lib.is_valid_fn)(self.handle) != 0 }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get(&self, section: &str, key: &str) -> String {
        let Ok(section_c) = CString::new(section) else {
            return String::new();
        };
        let Ok(key_c) = CString::new(key) else {
            return String::new();
        };
        unsafe {
            let res = (self.lib.get_fn)(self.handle, section_c.as_ptr(), key_c.as_ptr());
            if res.is_null() {
                return String::new();
            }
            self.lib.take_c_string(res)
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn lookup(&self, section: &str, key: &str) -> Result<Option<String>, DistConfError> {
        let section_c = to_cstring("section", section)?;
        let key_c = to_cstring("key", key)?;
        unsafe {
            let res = (self.lib.get_fn)(self.handle, section_c.as_ptr(), key_c.as_ptr());
            if res.is_null() {
                let err = self.lib.last_error();
                if err.code == DISTCONF_ERR_KEY_NOT_FOUND {
                    return Ok(None);
                }
                return Err(err);
            }
            Ok(Some(self.lib.take_c_string(res)))
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn set(&self, section: &str, key: &str, value: &str) -> Result<(), DistConfError> {
        let section_c = to_cstring("section", section)?;
        let key_c = to_cstring("key", key)?;
        let value_c = to_cstring("value", value)?;
        unsafe {
            if (self.lib.set_fn)(
                self.handle,
                section_c.as_ptr(),
                key_c.as_ptr(),
                value_c.as_ptr(),
            ) == 0
            {
                return Err(self.lib.last_error());
            }
        }
        Ok(())
    }

    // -----------------------------------------------------------------------------------------------

    pub fn sync(&self) -> Result<(), DistConfError> {
        unsafe {
            if (self.lib.sync_fn)(self.handle) == 0 {
                return Err(self.lib.last_error());
            }
        }
        Ok(())
    }

    // -----------------------------------------------------------------------------------------------

    pub fn share_config(&self, payload: &Value) -> Result<(), DistConfError> {
        let json_data = to_cstring("payload", &payload.to_string())?;
        unsafe {
            if (self.lib.share_config_fn)(self.handle, json_data.as_ptr()) == 0 {
                return Err(self.lib.last_error());
            }
        }
        Ok(())
    }

    // -----------------------------------------------------------------------------------------------

    pub fn on_live_conf_update(&self, cb: ConfigUpdateCb) {
        unsafe {
            (self.lib.on_live_conf_update_fn)(self.handle, cb);
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn on_registry_update(&self, cb: ConfigUpdateCb) {
        unsafe {
            (self.lib.on_registry_update_fn)(self.handle, cb);
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn validate_mandatory_services(&self) -> Result<(), DistConfError> {
        unsafe {
            if (self.lib.validate_mandatory_fn)(self.handle) == 0 {
                return Err(self.lib.last_error());
            }
        }
        Ok(())
    }

    // -----------------------------------------------------------------------------------------------

    pub fn apply_file_override(&self, filename: &str) -> Result<Value, DistConfError> {
        let file_c = to_cstring("filename", filename)?;
        unsafe {
            let res = (self.lib.apply_file_override_fn)(self.handle, file_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            let val = self.lib.take_c_string(res);
            serde_json::from_str(&val).map_err(|e| DistConfError {
                message: format!("invalid override local JSON: {}", e),
                code: DISTCONF_ERR_GENERIC,
            })
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get_address(&self, capability: &str) -> Result<String, DistConfError> {
        let cap_c = to_cstring("capability", capability)?;
        unsafe {
            let res = (self.lib.get_address_fn)(self.handle, cap_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            Ok(self.lib.take_c_string(res))
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get_rest_address(&self, capability: &str) -> Result<String, DistConfError> {
        let cap_c = to_cstring("capability", capability)?;
        unsafe {
            let res = (self.lib.get_rest_address_fn)(self.handle, cap_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            Ok(self.lib.take_c_string(res))
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get_grpc_address(&self, capability: &str) -> Result<String, DistConfError> {
        let cap_c = to_cstring("capability", capability)?;
        unsafe {
            let res = (self.lib.get_grpc_address_fn)(self.handle, cap_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            Ok(self.lib.take_c_string(res))
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get_capability(&self, capability: &str) -> Result<Value, DistConfError> {
        let cap_c = to_cstring("capability", capability)?;
        unsafe {
            let res = (self.lib.get_capability_fn)(self.handle, cap_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            let val = self.lib.take_c_string(res);
            serde_json::from_str(&val).map_err(|e| DistConfError {
                message: format!("invalid capability JSON: {}", e),
                code: DISTCONF_ERR_GENERIC,
            })
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn get_full_config(&self) -> Result<Value, DistConfError> {
        unsafe {
            let res = (self.lib.get_full_config_fn)(self.handle);
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            let val = self.lib.take_c_string(res);
            serde_json::from_str(&val).map_err(|e| DistConfError {
                message: format!("invalid full config JSON: {}", e),
                code: DISTCONF_ERR_GENERIC,
            })
        }
    }

    // -----------------------------------------------------------------------------------------------

    pub fn decrypt(&self, ciphertext: &str) -> Result<String, DistConfError> {
        let cipher_c = to_cstring("ciphertext", ciphertext)?;
        unsafe {
            let res = (self.lib.decrypt_fn)(self.handle, cipher_c.as_ptr());
            if res.is_null() {
                return Err(self.lib.last_error());
            }
            Ok(self.lib.take_c_string(res))
        }
    }
}

// -----------------------------------------------------------------------------------------------

impl Drop for DistConfig {
    fn drop(&mut self) {
        if self.handle != 0 {
            unsafe {
                (self.lib.close_fn)(self.handle);
            }
            self.handle = 0;
        }
    }
}

// -----------------------------------------------------------------------------------------------

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Once;

    static INIT_TEST_CONFIG: Once = Once::new();

    fn setup_isolated_config() {
        INIT_TEST_CONFIG.call_once(|| {
            let cfg_path = std::env::temp_dir().join(format!(
                "distconf_rust_test_{}.yaml",
                std::process::id()
            ));
            let yaml = concat!(
                "common:\n",
                "  name: \"rust-distconf-test\"\n",
                "  public_ip: \"127.0.0.1\"\n",
                "capabilities:\n",
                "  config_server:\n",
                "    ip: \"127.0.0.1\"\n",
                "    port: \"3306\"\n",
                "  log_server:\n",
                "    ip: \"127.0.0.1\"\n",
                "    port: \"9020\"\n",
            );
            std::fs::write(&cfg_path, yaml).expect("failed to write isolated distconf test YAML");
            std::env::set_var("CONFIG_PATH", &cfg_path);
        });
    }

    fn get_lib_path() -> String {
        if let Ok(path) = std::env::var("LIBDISTCONF_PATH") {
            return path;
        }
        let ext = if cfg!(target_os = "macos") {
            "dylib"
        } else if cfg!(target_os = "windows") {
            "dll"
        } else {
            "so"
        };
        format!("../libdistconf/libdistconf.{}", ext)
    }

    #[test]
    fn test_lifecycle() {
        setup_isolated_config();
        let lib_path = get_lib_path();
        let cfg = DistConfig::new("standalone", &lib_path).unwrap();
        assert!(cfg.handle != 0);
        assert!(cfg.is_valid());
        assert_eq!(cfg.abi_version(), DISTCONF_ABI_VERSION);
    }

    #[test]
    fn test_get_set() {
        setup_isolated_config();
        let lib_path = get_lib_path();
        let cfg = DistConfig::new("standalone", &lib_path).unwrap();
        assert_eq!(cfg.lookup("rust_test", "missing").unwrap(), None);
        cfg.set("rust_test", "empty", "").expect("set empty failed");
        assert_eq!(cfg.lookup("rust_test", "empty").unwrap(), Some(String::new()));
        cfg.set("rust_test", "key", "val").expect("set failed");
        assert_eq!(cfg.get("rust_test", "key"), "val");
        assert_eq!(cfg.lookup("rust_test", "key").unwrap(), Some("val".to_string()));
        // Interior NUL must return Err(DISTCONF_ERR_INVALID_INPUT), never panic
        let nul_err = cfg.set("rust_test", "bad\0key", "val").unwrap_err();
        assert_eq!(nul_err.code, DISTCONF_ERR_INVALID_INPUT);
    }

    #[test]
    fn test_capabilities_and_cache_reuse() {
        setup_isolated_config();
        let lib_path = get_lib_path();
        let cfg1 = DistConfig::new("dev", &lib_path).expect("dev alias init failed");
        let cfg2 = DistConfig::new("dev", &lib_path).expect("second dev alias init failed");

        let cap = cfg1.get_capability("config_server").expect("get_capability failed");
        assert!(cap.get("ip").is_some());
        assert!(cap.get("port").is_some());

        let addr = cfg1.get_address("config_server").expect("get_address failed");
        assert!(addr.contains(':'));

        let full = cfg2.get_full_config().expect("get_full_config failed");
        assert!(full.get("capabilities").is_some());
    }

    #[test]
    fn test_apply_file_override_and_cached_symbols() {
        setup_isolated_config();
        let lib_path = get_lib_path();
        let cfg = DistConfig::new("standalone", &lib_path).expect("init failed");

        let override_path = std::env::temp_dir().join(format!(
            "distconf_rust_override_{}.yaml",
            std::process::id()
        ));
        let yaml = concat!(
            "capabilities:\n",
            "  extra_svc:\n",
            "    ip: \"10.42.0.10\"\n",
            "    port: \"7788\"\n",
            "local:\n",
            "  feature_enabled: true\n",
        );
        std::fs::write(&override_path, yaml).expect("write override yaml");

        let local = cfg
            .apply_file_override(override_path.to_str().unwrap())
            .expect("apply_file_override failed");
        assert_eq!(local.get("feature_enabled"), Some(&Value::Bool(true)));
        assert_eq!(
            cfg.get_address("extra_svc").expect("extra_svc addr"),
            "10.42.0.10:7788"
        );
        let _ = std::fs::remove_file(&override_path);
    }
}
