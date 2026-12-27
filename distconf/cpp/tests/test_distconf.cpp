// =============================================================================
// ESSENTIAL PROCESS:
// Automated unit and regression test suite for the C++ DistConfig client.
//
// DATA FLOW:
// 1. Input: Test scenarios covering getters, setters, decryption, and sync.
// 2. Logic: Executes C++ wrapper methods and verifies expected states with assertions.
// 3. Output: Pass/fail test results report.
//
// KEY PARAMETERS:
// - None
// =============================================================================

#include "../DistConf.hpp"
#include <cassert>
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <iostream>
#include <string>
#include <thread>
#include <unistd.h>

using namespace distconf;

void test_lifecycle() {
  std::cout << "Testing Lifecycle..." << std::endl;
  {
    DistConfig cfg("standalone");
    // RAII should handle cleanup
  }
  std::cout << "  Passed." << std::endl;
}

void test_data_operations() {
  std::cout << "Testing Data Operations (Get/Set/FullConfig)..." << std::endl;
  DistConfig cfg("standalone");

  // Presence detection: missing vs existing empty vs non-empty
  assert(!cfg.Lookup("cpp_test", "missing").has_value());
  cfg.Set("cpp_test", "empty_key", "");
  auto empty_val = cfg.Lookup("cpp_test", "empty_key");
  assert(empty_val.has_value() && empty_val->empty());

  // Set/Get
  cfg.Set("cpp_test", "key1", "val1");
  assert(cfg.Get("cpp_test", "key1") == "val1");
  auto present_val = cfg.Lookup("cpp_test", "key1");
  assert(present_val.has_value() && *present_val == "val1");

  // Full Config
  std::string full = cfg.GetFullConfig();
  assert(full.find("cpp_test") != std::string::npos);
  assert(full.find("val1") != std::string::npos);

  std::cout << "  Passed." << std::endl;
}

void test_capabilities() {
  std::cout << "Testing Capabilities..." << std::endl;
  DistConfig cfg("standalone");

  // Standalone generates default capabilities (config_server, log_server)
  std::string cap = cfg.GetCapability("config_server");
  assert(cap.find("ip") != std::string::npos);

  // Networking
  std::string addr = cfg.GetAddress("config_server");
  assert(!addr.empty());
  assert(addr.find(":") != std::string::npos);

  std::cout << "  Passed." << std::endl;
}

void test_ecosystem_sharing() {
  std::cout << "Testing Ecosystem Sharing (ShareConfig)..." << std::endl;
  DistConfig cfg("standalone");

  // ShareConfig merges top-level keys as sections into LiveConfig
  std::string payload =
      "{\"cpp_service\": {\"status\":\"online\",\"version\":\"2.0\"}}";
  bool success = cfg.ShareConfig(payload);
  assert(success == true);

  // After ShareConfig, data is accessible via Get(section, key)
  std::string status = cfg.Get("cpp_service", "status");
  assert(status == "online");

  std::cout << "  Passed." << std::endl;
}

void test_security() {
  std::cout << "Testing Security (Decrypt)..." << std::endl;
  DistConfig cfg("standalone");

  // ENC(...) detection
  std::string ciphertext = "ENC(dummy)";
  try {
    std::string decrypted = cfg.Decrypt(ciphertext);
    assert(!decrypted.empty());
  } catch (const std::exception &e) {
    // Without keys in CI/CD, we expect a transparent error message
    std::string err = e.what();
    assert(!err.empty());
    std::cout << "  Passed (Caught Transparent Error: " << err << ")"
              << std::endl;
  }

  std::cout << "  Passed." << std::endl;
}

void test_validation() {
  std::cout << "Testing Validation (Fail-Fast)..." << std::endl;
  DistConfig cfg("standalone");

  // Standalone should be valid by default
  assert(cfg.ValidateMandatoryServices() == true);

  std::cout << "  Passed." << std::endl;
}

void test_abi_version_is_valid_and_file_override() {
  std::cout << "Testing C ABI v1 Version, IsValid, Move & ApplyFileOverride..." << std::endl;
  std::string override_path =
      "/tmp/distconf_cpp_override_" + std::to_string(getpid()) + ".yaml";
  {
    std::ofstream ofs(override_path);
    ofs << "capabilities:\n"
        << "  cpp_override_svc:\n"
        << "    ip: \"10.77.0.9\"\n"
        << "    port: \"9111\"\n"
        << "local:\n"
        << "  cpp_flag: true\n";
  }

  DistConfig cfg("standalone");
  assert(cfg.GetABIVersion() == 1);
  assert(cfg.IsValid() == true);

  DistConfig moved(std::move(cfg));
  assert(cfg.IsValid() == false);
  assert(moved.IsValid() == true);

  std::string local_json = moved.ApplyFileOverride(override_path);
  assert(local_json.find("cpp_flag") != std::string::npos);
  assert(moved.GetAddress("cpp_override_svc") == "10.77.0.9:9111");

  moved.Close();
  assert(moved.IsValid() == false);
  std::remove(override_path.c_str());

  std::cout << "  Passed." << std::endl;
}

int main() {
  std::string cfg_path =
      "/tmp/distconf_cpp_test_" + std::to_string(getpid()) + ".yaml";
  {
    std::ofstream ofs(cfg_path);
    ofs << "common:\n"
        << "  name: \"cpp-distconf-test\"\n"
        << "  public_ip: \"127.0.0.1\"\n"
        << "capabilities:\n"
        << "  config_server:\n"
        << "    ip: \"127.0.0.1\"\n"
        << "    port: \"3306\"\n"
        << "  log_server:\n"
        << "    ip: \"127.0.0.1\"\n"
        << "    port: \"9020\"\n";
  }
  setenv("CONFIG_PATH", cfg_path.c_str(), 1);

  try {
    test_lifecycle();
    test_data_operations();
    test_capabilities();
    test_ecosystem_sharing();
    test_security();
    test_validation();
    test_abi_version_is_valid_and_file_override();

    std::cout << "\n=======================================" << std::endl;
    std::cout << "  All C++ SDK Parity Tests Passed! " << std::endl;
    std::cout << "=======================================" << std::endl;
  } catch (const std::exception &e) {
    unsetenv("CONFIG_PATH");
    std::remove(cfg_path.c_str());
    std::cerr << "\n!!! TEST FAILED: " << e.what() << std::endl;
    return 1;
  }
  unsetenv("CONFIG_PATH");
  std::remove(cfg_path.c_str());
  return 0;
}
