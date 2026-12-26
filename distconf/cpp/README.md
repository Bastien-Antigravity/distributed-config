# DistConf C++ SDK

A header-only C++17 RAII wrapper (`DistConf.hpp`) for `libdistconf` (`DISTCONF_ABI_VERSION = 1`).

## Usage

```cpp
#include "DistConf.hpp"
#include <iostream>

using namespace distconf;

int main() {
    try {
        DistConfig cfg("standalone");
        int abi = DistConfig::GetABIVersion(); // 1

        cfg.OnLiveConfUpdate([](const std::string& json) {
            std::cout << "Update received: " << json << std::endl;
        });

        cfg.OnRegistryUpdate([](const std::string& json) {
            std::cout << "Registry changed: " << json << std::endl;
        });

        if (cfg.IsValid()) {
            std::string name = cfg.Get("common", "name");
            cfg.Set("local", "status", "active");
            std::string localJson = cfg.ApplyFileOverride("/path/to/override.yaml");
            cfg.ShareConfig(R"({"status":"healthy"})");
            (void)abi;
            (void)name;
            (void)localJson;
        }
    } catch (const std::exception& e) {
        std::cerr << e.what() << std::endl;
    }
    return 0;
}
```

## Compilation & Testing

```bash
cd distconf/cpp
make test && make clean
```
