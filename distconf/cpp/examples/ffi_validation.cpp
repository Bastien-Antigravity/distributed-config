// =============================================================================
// ESSENTIAL PROCESS:
// FFI validation test for the C++ distributed-config client wrapper obeying
// ADR-002 (Static Loading Law — strictly no dlclose on Go c-shared libraries).
//
// DATA FLOW:
// 1. Input: Isolated standalone YAML fixture and libdistconf shared library.
// 2. Logic: Loads libdistconf via dlopen (never dlclosed) and exercises C ABI v1.
// 3. Output: Pass/fail diagnostic status reporting.
//
// KEY PARAMETERS:
// - LIBDISTCONF_PATH: Optional environment override for shared library path.
// =============================================================================

#include <cstdio>
#include <cstdlib>
#include <dlfcn.h>
#include <fstream>
#include <iostream>
#include <string>
#include <unistd.h>

typedef int (*DistConf_GetABIVersion_t)(void);
typedef size_t (*DistConf_New_t)(const char* profile);
typedef char* (*DistConf_Get_t)(size_t handle, const char* section, const char* key);
typedef int (*DistConf_Set_t)(size_t handle, const char* section, const char* key, const char* value);
typedef void (*DistConf_Close_t)(size_t handle);
typedef void (*DistConf_FreeString_t)(char* ptr);

// -----------------------------------------------------------------------------

int main() {
    std::cout << "--- FFI Validation: C++ ---" << std::endl;

    const char* env_lib = std::getenv("LIBDISTCONF_PATH");
    const char* lib_path = env_lib && env_lib[0] != '\0' ? env_lib : "../../distconf/libdistconf/libdistconf.dylib";
#ifdef __linux__
    if (!env_lib || env_lib[0] == '\0') {
        lib_path = "../../distconf/libdistconf/libdistconf.so";
    }
#endif

    // ADR-002 Static Loading Law: intentionally keep handle_lib open for process lifetime (no dlclose).
    void* handle_lib = dlopen(lib_path, RTLD_LAZY);
    if (!handle_lib) {
        std::cerr << "FAIL: Could not load library at " << lib_path << " (" << dlerror() << ")" << std::endl;
        return 1;
    }

    auto dist_conf_abi = (DistConf_GetABIVersion_t)dlsym(handle_lib, "DistConf_GetABIVersion");
    auto dist_conf_new = (DistConf_New_t)dlsym(handle_lib, "DistConf_New");
    auto dist_conf_get = (DistConf_Get_t)dlsym(handle_lib, "DistConf_Get");
    auto dist_conf_set = (DistConf_Set_t)dlsym(handle_lib, "DistConf_Set");
    auto dist_conf_close = (DistConf_Close_t)dlsym(handle_lib, "DistConf_Close");
    auto dist_conf_free_string = (DistConf_FreeString_t)dlsym(handle_lib, "DistConf_FreeString");

    if (!dist_conf_abi || dist_conf_abi() != 1) {
        std::cerr << "FAIL: Expected DistConf_GetABIVersion() == 1" << std::endl;
        return 1;
    }

    std::string temp_cfg;
    const char* existing_cfg = std::getenv("CONFIG_PATH");
    if (!existing_cfg || existing_cfg[0] == '\0') {
        temp_cfg = "/tmp/distconf_cpp_ffi_val_" + std::to_string(getpid()) + ".yaml";
        std::ofstream ofs(temp_cfg);
        ofs << "common:\n"
            << "  name: \"cpp-ffi-validation\"\n"
            << "capabilities:\n"
            << "  config_server:\n"
            << "    ip: \"127.0.0.1\"\n"
            << "    port: \"3306\"\n"
            << "  log_server:\n"
            << "    ip: \"127.0.0.1\"\n"
            << "    port: \"9020\"\n";
        ofs.close();
        setenv("CONFIG_PATH", temp_cfg.c_str(), 1);
    }

    size_t handle = dist_conf_new("standalone");
    if (handle == 0) {
        if (!temp_cfg.empty()) {
            unsetenv("CONFIG_PATH");
            std::remove(temp_cfg.c_str());
        }
        std::cerr << "FAIL: Failed to create handle" << std::endl;
        return 1;
    }
    std::cout << "OK: Created handle " << handle << std::endl;

    dist_conf_set(handle, "section1", "key1", "value-cpp");
    char* val = dist_conf_get(handle, "section1", "key1");
    bool ok = (val && std::string(val) == "value-cpp");
    if (val) {
        dist_conf_free_string(val);
    }
    dist_conf_close(handle);

    if (!temp_cfg.empty()) {
        unsetenv("CONFIG_PATH");
        std::remove(temp_cfg.c_str());
    }

    if (!ok) {
        std::cerr << "FAIL: Get did not return value-cpp" << std::endl;
        return 1;
    }

    std::cout << "OK: Get returned expected value and closed handle cleanly" << std::endl;
    std::cout << "--- FFI Validation Success ---" << std::endl;
    return 0;
}
