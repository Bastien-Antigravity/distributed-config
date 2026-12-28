VERSION := $(strip $(shell cat VERSION.txt))
$(if $(VERSION),,$(error VERSION.txt is missing or empty))

.PHONY: all build build-lib core test race vet verify-standalone verify-abi version clean

all: build

version:
	@echo $(VERSION)

vet:
	@echo "Running go vet (version $(VERSION))..."
	go vet ./...

race:
	@echo "Running Go race tests (version $(VERSION))..."
	go test -race -count=1 ./...

verify-standalone:
	@echo "Verifying standalone Go build, vet & race tests (GOWORK=off)..."
	GOWORK=off go build ./...
	GOWORK=off go vet ./...
	GOWORK=off go test -race -count=1 ./...

build-lib core:
	@echo "Building CGO shared library libdistconf (version $(VERSION))..."
	@mkdir -p distconf/libdistconf
	@OS=$$(uname -s); \
	case "$$OS" in \
		Darwin) \
			go build -buildmode=c-shared -o distconf/libdistconf/libdistconf.dylib ./cmd/libdistconf; \
			install_name_tool -id @rpath/libdistconf.dylib distconf/libdistconf/libdistconf.dylib ;; \
		MINGW*|MSYS*|CYGWIN*|Windows_NT) \
			go build -buildmode=c-shared -o distconf/libdistconf/libdistconf.dll ./cmd/libdistconf ;; \
		*) \
			go build -buildmode=c-shared -o distconf/libdistconf/libdistconf.so ./cmd/libdistconf ;; \
	esac

verify-abi: build-lib
	@echo "Verifying canonical C ABI v1 header and polyglot bindings..."
	grep -q "DISTCONF_ABI_VERSION 1" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_GetABIVersion" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_New" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_Close" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_IsValid" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_GetRESTAddress" distconf/libdistconf/libdistconf.h
	grep -q "DistConf_ApplyFileOverride" distconf/libdistconf/libdistconf.h
	$(MAKE) -C distconf/cpp all
	$(MAKE) -C distconf/cpp clean
	@g++ -std=c++17 -Wall -Wextra -Idistconf/cpp -Idistconf/libdistconf -fsyntax-only distconf/cpp/examples/basic_usage.cpp
	@g++ -std=c++17 -Wall -Wextra -Idistconf/cpp -Idistconf/libdistconf -fsyntax-only distconf/cpp/examples/ffi_validation.cpp
	cargo check --manifest-path distconf/rust/Cargo.toml --all-targets --locked

build: build-lib
	@echo "Building repository (version $(VERSION))..."
	go build ./...

test:
	@echo "Running Go tests (version $(VERSION))..."
	go test -v ./...

clean:
	@echo "Cleaning build artifacts..."
	@rm -rf dist build *.egg-info bin/ distconf/cpp/bin/ distconf/rust/target/ distconf/libdistconf/*.so distconf/libdistconf/*.dylib distconf/libdistconf/*.dll
