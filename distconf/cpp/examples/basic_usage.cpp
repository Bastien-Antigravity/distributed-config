// =============================================================================
// ESSENTIAL PROCESS:
// Demonstration example showcasing basic usage of the C++ DistConfig client.
//
// DATA FLOW:
// 1. Input: Configuration profile name and sample keys.
// 2. Logic: Initializes DistConfig, reads keys, shares config, and sets runtime values.
// 3. Output: Console outputs displaying retrieved configuration values.
//
// KEY PARAMETERS:
// - CONFIG_PATH: Optional environment override for standalone YAML configuration.
// =============================================================================

#include "../DistConf.hpp"
#include <iostream>
#include <string>

using namespace distconf;

// -----------------------------------------------------------------------------

int main() {
    try {
        std::cout << "--- DistConf C++ SDK Demo ---" << std::endl;

        distconf::DistConfig cfg("standalone");

        cfg.OnLiveConfUpdate([](const std::string& jsonData) {
            std::cout << "[CALLBACK] Live Config Updated! New State: " << jsonData << std::endl;
        });

        std::string appName = cfg.Get("common", "name");
        std::cout << "App Name: " << appName << std::endl;

        cfg.Set("cpp_demo", "status", "active");
        std::cout << "Local Status: " << cfg.Get("cpp_demo", "status") << std::endl;

        std::string healthJson = "{\"health\": {\"status\": \"ok\", \"threads\": \"8\"}}";
        if (cfg.ShareConfig(healthJson)) {
            std::cout << "Successfully shared health JSON." << std::endl;
        }

        if (cfg.ValidateMandatoryServices()) {
            std::cout << "Mandatory services validation passed." << std::endl;
        }

        try {
            std::string encrypted = "ENC(SGVsbG8=)";
            std::cout << "Decrypted: " << cfg.Decrypt(encrypted) << std::endl;
        } catch (const std::exception& e) {
            std::cout << "Decryption skipped/failed as expected without matching key: " << e.what() << std::endl;
        }

    } catch (const std::exception& e) {
        std::cerr << "CRITICAL ERROR: " << e.what() << std::endl;
        return 1;
    }

    std::cout << "--- Demo Completed ---" << std::endl;
    return 0;
}
