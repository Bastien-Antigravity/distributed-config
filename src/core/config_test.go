package core

// =============================================================================
// ESSENTIAL PROCESS:
// Unit and concurrency tests validating atomic pointer swapping (RCU), lock-free
// read consistency, and capability resolution in the core Config struct.
//
// DATA FLOW:
// 1. Input: Simulated configuration deltas and concurrent goroutine access.
// 2. Logic: Executes concurrent writes and reads against atomic.Pointer LiveConfig.
// 3. Output: Test assertion results verifying zero data races and read consistency.
//
// KEY PARAMETERS:
// - t: Standard testing harness context.
// =============================================================================

import (
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// -----------------------------------------------------------------------------

func TestConfig_SetAndGet(t *testing.T) {
	cfg := &Config{}
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	t.Run("SingleUpdate", func(t *testing.T) {
		updates := map[string]map[string]string{
			"SECTION1": {"KEY1": "VAL1"},
		}
		cfg.Set(updates)

		val := cfg.Get("SECTION1", "KEY1")
		if val != "VAL1" {
			t.Errorf("Expected VAL1, got %s", val)
		}
	})

	t.Run("BulkUpdate_MultipleSections", func(t *testing.T) {
		updates := map[string]map[string]string{
			"SECTION1": {"KEY2": "VAL2"},
			"SECTION2": {"KEY3": "VAL3"},
		}
		cfg.Set(updates)

		if cfg.Get("SECTION1", "KEY1") != "VAL1" {
			t.Error("Previously set value SECTION1/KEY1 was lost")
		}
		if cfg.Get("SECTION1", "KEY2") != "VAL2" {
			t.Errorf("Expected VAL2, got %s", cfg.Get("SECTION1", "KEY2"))
		}
		if cfg.Get("SECTION2", "KEY3") != "VAL3" {
			t.Errorf("Expected VAL3, got %s", cfg.Get("SECTION2", "KEY3"))
		}
	})

	t.Run("NilUpdates_ShouldNotPanic", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("Set(nil) caused a panic: %v", r)
			}
		}()
		cfg.Set(nil)
	})
}

func TestConfig_ShareConfig(t *testing.T) {
	cfg := &Config{}
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	t.Run("ShareNestedMap", func(t *testing.T) {
		payload := map[string]map[string]string{
			"service_a": {"status": "up"},
		}
		err := cfg.ShareConfig(payload)
		if err != nil {
			t.Errorf("ShareConfig failed: %v", err)
		}
		if cfg.Get("service_a", "status") != "up" {
			t.Error("Nested map share failed")
		}
	})

	t.Run("ShareFlatMap_DefaultsToShared", func(t *testing.T) {
		payload := map[string]string{"ping": "pong"}
		err := cfg.ShareConfig(payload)
		if err != nil {
			t.Errorf("ShareConfig failed: %v", err)
		}
		if cfg.Get("shared", "ping") != "pong" {
			t.Error("Flat map share failed to use 'shared' section")
		}
	})

	t.Run("ShareInterfaceMap_Conversion", func(t *testing.T) {
		payload := map[string]interface{}{
			"version": 1.2,
			"active":  true,
		}
		err := cfg.ShareConfig(payload)
		if err != nil {
			t.Errorf("ShareConfig failed: %v", err)
		}
		if cfg.Get("shared", "version") != "1.2" {
			t.Errorf("Expected '1.2', got %s", cfg.Get("shared", "version"))
		}
		if cfg.Get("shared", "active") != "true" {
			t.Errorf("Expected 'true', got %s", cfg.Get("shared", "active"))
		}
	})
}

func TestConfig_ValidateMandatoryServices(t *testing.T) {
	t.Run("FailOnMissingServices", func(t *testing.T) {
		cfg := NewConfigWithCapabilities(make(map[string]interface{}))
		err := cfg.ValidateMandatoryServices()
		if err == nil {
			t.Error("Expected validation to fail on empty capabilities")
		}
	})

	t.Run("PassOnValidServices", func(t *testing.T) {
		cfg := NewConfigWithCapabilities(map[string]interface{}{
			"log_server":    map[string]interface{}{"ip": "10.0.0.1", "port": "9000"},
			"config_server": map[string]interface{}{"ip": "10.0.0.1", "port": "3000"},
		})
		err := cfg.ValidateMandatoryServices()
		if err != nil {
			t.Errorf("Expected validation to pass, got: %v", err)
		}
	})
}

func TestConfig_ShadowPort(t *testing.T) {
	cfg := NewConfigWithCapabilities(map[string]interface{}{
		"my_service": map[string]interface{}{
			"ip":   "127.0.0.1",
			"port": "8000",
		},
		"grpc_fallback_service": map[string]interface{}{
			"ip":        "127.0.0.1",
			"port":      "8000",
			"grpc_port": "9998",
		},
		"explicit_service": map[string]interface{}{
			"ip":        "127.0.0.1",
			"port":      "8000",
			"grpc_ip":   "127.0.0.2",
			"grpc_port": "9999",
			"rest_port": "8080",
		},
		"explicit_rest_service": map[string]interface{}{
			"ip":        "127.0.0.1",
			"rest_ip":   "127.0.0.3",
			"rest_port": "8081",
		},
	})
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	t.Run("MissingGRPCPortReturnsError", func(t *testing.T) {
		_, err := cfg.GetGRPCAddress("my_service")
		if err == nil {
			t.Fatalf("Expected error for missing grpc_port, got nil")
		}
	})

	t.Run("GRPCIPFallsBackToIP", func(t *testing.T) {
		addr, err := cfg.GetGRPCAddress("grpc_fallback_service")
		if err != nil {
			t.Fatalf("Expected success, got: %v", err)
		}
		if addr != "127.0.0.1:9998" {
			t.Errorf("Expected 127.0.0.1:9998, got %s", addr)
		}
	})

	t.Run("ExplicitGRPCIPAndPort", func(t *testing.T) {
		addr, err := cfg.GetGRPCAddress("explicit_service")
		if err != nil {
			t.Fatalf("Expected success, got: %v", err)
		}
		if addr != "127.0.0.2:9999" {
			t.Errorf("Expected 127.0.0.2:9999, got %s", addr)
		}
	})

	t.Run("RESTIPFallsBackToIP", func(t *testing.T) {
		addr, err := cfg.GetRESTAddress("explicit_service")
		if err != nil {
			t.Fatalf("Expected success, got: %v", err)
		}
		if addr != "127.0.0.1:8080" {
			t.Errorf("Expected 127.0.0.1:8080, got %s", addr)
		}
	})

	t.Run("ExplicitRESTIPAndPort", func(t *testing.T) {
		addr, err := cfg.GetRESTAddress("explicit_rest_service")
		if err != nil {
			t.Fatalf("Expected success, got: %v", err)
		}
		if addr != "127.0.0.3:8081" {
			t.Errorf("Expected 127.0.0.3:8081, got %s", addr)
		}
	})

	t.Run("MissingRESTPortReturnsError", func(t *testing.T) {
		_, err := cfg.GetRESTAddress("my_service")
		if err == nil {
			t.Fatalf("Expected error for missing rest_port, got nil")
		}
	})
}

func TestConfig_Concurrency(t *testing.T) {
	cfg := &Config{}
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	const workers = 10
	const iterations = 100
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				// Concurrent writes
				cfg.Set(map[string]map[string]string{
					"worker": {"last_id": string(rune(id))},
				})
				// Concurrent reads
				cfg.Get("worker", "last_id")
			}
		}(i)
	}

	wg.Wait()
}

// -----------------------------------------------------------------------------

func TestConfig_WildcardBindPreservedOverLiveConfig(t *testing.T) {
	cfg := NewConfigWithCapabilities(map[string]interface{}{
		"notif_server": map[string]interface{}{
			"ip":        "0.0.0.0",
			"port":      "1026",
			"grpc_port": "1027",
			"rest_port": "1029",
		},
		"ipv6_service": map[string]interface{}{
			"ip":   "::",
			"port": "7000",
		},
		"peer_service": map[string]interface{}{
			"ip":        "127.0.0.1",
			"port":      "8000",
			"rest_port": "8080",
		},
	})
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	cfg.Set(map[string]map[string]string{
		"notif_server": {
			"ip":      "notif-server",
			"rest_ip": "notif-server",
			"port":    "1026",
		},
		"ipv6_service": {
			"ip": "ipv6-dns",
		},
		"peer_service": {
			"ip": "peer-service",
		},
	})

	if addr, err := cfg.GetAddress("notif_server"); err != nil || addr != "0.0.0.0:1026" {
		t.Fatalf("Expected GetAddress to preserve wildcard 0.0.0.0:1026, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetGRPCAddress("notif_server"); err != nil || addr != "0.0.0.0:1027" {
		t.Fatalf("Expected GetGRPCAddress to preserve wildcard 0.0.0.0:1027, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetRESTAddress("notif_server"); err != nil || addr != "0.0.0.0:1029" {
		t.Fatalf("Expected GetRESTAddress to preserve wildcard 0.0.0.0:1029, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetAddress("ipv6_service"); err != nil || addr != "[::]:7000" {
		t.Fatalf("Expected GetAddress to preserve wildcard [::]:7000, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetAddress("peer_service"); err != nil || addr != "peer-service:8000" {
		t.Fatalf("Expected non-wildcard LiveConfig override to return peer-service:8000, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetRESTAddress("peer_service"); err != nil || addr != "peer-service:8080" {
		t.Fatalf("Expected non-wildcard REST LiveConfig override to return peer-service:8080, got %q (err=%v)", addr, err)
	}

	// Peer capability lookup via GetCapability must still reflect LiveConfig DNS override
	var notifCap struct {
		IP   string `json:"ip"`
		Port string `json:"port"`
	}
	if err := cfg.GetCapability("notif_server", &notifCap); err != nil {
		t.Fatalf("GetCapability failed: %v", err)
	}
	if notifCap.IP != "notif-server" {
		t.Fatalf("Expected GetCapability to preserve LiveConfig peer IP 'notif-server', got %q", notifCap.IP)
	}
}

// -----------------------------------------------------------------------------

func TestConfig_ConcurrentWritersNoLostUpdates(t *testing.T) {
	cfg := &Config{}
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	const workers = 32
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			key := "key_" + string(rune('A'+id))
			cfg.Set(map[string]map[string]string{
				"concurrent_sec": {key: "present"},
			})
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		key := "key_" + string(rune('A'+i))
		if got := cfg.Get("concurrent_sec", key); got != "present" {
			t.Errorf("Lost update for %s: expected 'present', got %q", key, got)
		}
	}

	// Concurrent Delete of half the keys while setting new keys
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			key := "key_" + string(rune('A'+id))
			if id%2 == 0 {
				cfg.Delete(map[string][]string{"concurrent_sec": {key}})
			} else {
				cfg.Set(map[string]map[string]string{
					"concurrent_sec": {key: "updated"},
				})
			}
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		key := "key_" + string(rune('A'+i))
		got := cfg.Get("concurrent_sec", key)
		if i%2 == 0 && got != "" {
			t.Errorf("Expected key %s to be deleted, got %q", key, got)
		}
		if i%2 == 1 && got != "updated" {
			t.Errorf("Expected key %s to be 'updated', got %q", key, got)
		}
	}
}

// -----------------------------------------------------------------------------

func TestConfig_DynamicCapabilityGetAddress(t *testing.T) {
	cfg := NewConfigWithCapabilities(map[string]interface{}{
		"static_service": map[string]interface{}{
			"ip":   "127.0.0.1",
			"port": "8000",
		},
	})
	initialMap := make(map[string]map[string]string)
	cfg.ReplaceLive(initialMap)

	// Unknown capability not in static or live must still fail
	if _, err := cfg.GetAddress("dynamic_service"); err == nil {
		t.Fatal("Expected error for unknown capability before live update")
	}

	// Add capability dynamically via LiveConfig section
	cfg.Set(map[string]map[string]string{
		"dynamic_service": {
			"ip":        "10.10.0.5",
			"port":      "9090",
			"grpc_port": "9091",
			"rest_port": "9092",
		},
		"capabilities": {
			"prefixed_service.ip":   "10.10.0.6",
			"prefixed_service.port": "7070",
		},
	})

	addr, err := cfg.GetAddress("dynamic_service")
	if err != nil || addr != "10.10.0.5:9090" {
		t.Fatalf("Expected dynamic_service address 10.10.0.5:9090, got %q (err=%v)", addr, err)
	}
	grpcAddr, err := cfg.GetGRPCAddress("dynamic_service")
	if err != nil || grpcAddr != "10.10.0.5:9091" {
		t.Fatalf("Expected dynamic_service gRPC address 10.10.0.5:9091, got %q (err=%v)", grpcAddr, err)
	}
	restAddr, err := cfg.GetRESTAddress("dynamic_service")
	if err != nil || restAddr != "10.10.0.5:9092" {
		t.Fatalf("Expected dynamic_service REST address 10.10.0.5:9092, got %q (err=%v)", restAddr, err)
	}
	prefAddr, err := cfg.GetAddress("prefixed_service")
	if err != nil || prefAddr != "10.10.0.6:7070" {
		t.Fatalf("Expected prefixed_service address 10.10.0.6:7070, got %q (err=%v)", prefAddr, err)
	}
}

// -----------------------------------------------------------------------------

func TestConfig_ResolveCapabilityAndVersion(t *testing.T) {
	cfg := NewDefaultConfig()
	cfg.SetCapability("db", map[string]interface{}{
		"ip":        "10.0.0.1",
		"port":      5432,
		"rest_port": 8080,
		"pool":      "10",
		"servers":   []interface{}{"nats://127.0.0.1:4222"},
		"dashboard": map[string]interface{}{"ip": "127.0.0.1", "port": "8082"},
	})

	cfg.Set(map[string]map[string]string{
		"db": {
			"ip":        "10.0.0.2",
			"pool":      "20",
			"servers":   "[nats://127.0.0.1:4222]",
			"dashboard": "map[ip:127.0.0.1 port:8082]",
		},
		"capabilities": {
			"db.pool": "30",
		},
	})

	resolved, err := cfg.ResolveCapability("db")
	if err != nil {
		t.Fatalf("ResolveCapability failed: %v", err)
	}
	if _, isSlice := resolved["servers"].([]interface{}); !isSlice {
		t.Errorf("Expected structured slice 'servers' preserved, got %T (%v)", resolved["servers"], resolved["servers"])
	}
	if _, isMap := resolved["dashboard"].(map[string]interface{}); !isMap {
		t.Errorf("Expected structured map 'dashboard' preserved, got %T (%v)", resolved["dashboard"], resolved["dashboard"])
	}
	if resolved["ip"] != "10.0.0.2" {
		t.Errorf("Expected direct LiveConfig ip 10.0.0.2, got %v", resolved["ip"])
	}
	if resolved["pool"] != "30" {
		t.Errorf("Expected dotted LiveConfig pool 30 to take precedence, got %v", resolved["pool"])
	}
	if resolved["port"] != "5432" || resolved["rest_port"] != "8080" {
		t.Errorf("Expected port/rest_port normalized to strings, got port=%T(%v) rest_port=%T(%v)",
			resolved["port"], resolved["port"], resolved["rest_port"], resolved["rest_port"])
	}

	// Mutating returned map must not affect subsequent calls
	resolved["pool"] = "mutated"
	resolved2, err := cfg.ResolveCapability("db")
	if err != nil {
		t.Fatalf("Second ResolveCapability failed: %v", err)
	}
	if resolved2["pool"] != "30" {
		t.Errorf("Expected detached map, got %v", resolved2["pool"])
	}

	if _, err := cfg.ResolveCapability("nonexistent"); err == nil {
		t.Fatal("Expected error for missing capability")
	}

	if cfg.GetVersion() != 0 {
		t.Errorf("Expected initial version 0, got %d", cfg.GetVersion())
	}
	cfg.SetVersion(42)
	if cfg.GetVersion() != 42 {
		t.Errorf("Expected version 42, got %d", cfg.GetVersion())
	}
}

// -----------------------------------------------------------------------------

func TestConfig_SplitBindAndAdvertiseHostDiscovery(t *testing.T) {
	caps := map[string]interface{}{
		"notif_server": map[string]interface{}{
			"ip":           "0.0.0.0",
			"bind_ip":      "0.0.0.0",
			"advertise_ip": "100.64.0.22",
			"port":         "1026",
			"grpc_port":    "1027",
			"rest_port":    "1029",
		},
	}

	// 1. On notif-server itself (own capability), bind_ip/ip wins over advertise_ip.
	ownCfg := NewDefaultConfig()
	ownCfg.Common.Name = "notif-server"
	ownCfg.ReplaceCapabilities(caps)

	if addr, err := ownCfg.GetAddress("notif_server"); err != nil || addr != "0.0.0.0:1026" {
		t.Fatalf("expected own TCP listen addr 0.0.0.0:1026, got %q (err=%v)", addr, err)
	}
	if addr, err := ownCfg.GetGRPCAddress("notif_server"); err != nil || addr != "0.0.0.0:1027" {
		t.Fatalf("expected own gRPC listen addr 0.0.0.0:1027, got %q (err=%v)", addr, err)
	}
	if addr, err := ownCfg.GetRESTAddress("notif_server"); err != nil || addr != "0.0.0.0:1029" {
		t.Fatalf("expected own REST listen addr 0.0.0.0:1029, got %q (err=%v)", addr, err)
	}

	// 2. On peer web-interface, advertise_ip wins for TCP, gRPC, REST, and GetCapability.
	peerCfg := NewDefaultConfig()
	peerCfg.Common.Name = "web-interface"
	peerCfg.ReplaceCapabilities(caps)

	if addr, err := peerCfg.GetAddress("notif_server"); err != nil || addr != "100.64.0.22:1026" {
		t.Fatalf("expected peer TCP addr 100.64.0.22:1026, got %q (err=%v)", addr, err)
	}
	if addr, err := peerCfg.GetGRPCAddress("notif_server"); err != nil || addr != "100.64.0.22:1027" {
		t.Fatalf("expected peer gRPC addr 100.64.0.22:1027, got %q (err=%v)", addr, err)
	}
	if addr, err := peerCfg.GetRESTAddress("notif_server"); err != nil || addr != "100.64.0.22:1029" {
		t.Fatalf("expected peer REST addr 100.64.0.22:1029, got %q (err=%v)", addr, err)
	}

	var notifCap struct {
		IP   string `json:"ip"`
		Port string `json:"port"`
	}
	if err := peerCfg.GetCapability("notif_server", &notifCap); err != nil {
		t.Fatalf("peer GetCapability failed: %v", err)
	}
	if notifCap.IP != "100.64.0.22" {
		t.Fatalf("expected peer GetCapability IP 100.64.0.22, got %q", notifCap.IP)
	}
}

// -----------------------------------------------------------------------------

func TestNewDefaultConfig_EcosystemCoherenceAndCommonLookup(t *testing.T) {
	cfg := NewDefaultConfig()

	// Identity & network fields must start empty (zero silent "common" / "127.0.0.1" fallback).
	if cfg.Common.Name != "" || cfg.Common.BrainID != "" || cfg.Common.PublicIP != "" || cfg.Common.PublicKey != "" || cfg.Common.WiretapEnabled != "" {
		t.Fatalf("expected empty identity/network defaults, got %+v", cfg.Common)
	}

	// Operational ecosystem defaults must match named baseline constants.
	if cfg.Common.RetryBaseMS != DefaultRetryBaseMS ||
		cfg.Common.RetryMaxSec != DefaultRetryMaxSec ||
		cfg.Common.RequestTimeoutMS != DefaultRequestTimeoutMS ||
		cfg.Common.TLSMode != DefaultTLSMode ||
		cfg.Common.LogLevel != DefaultLogLevel ||
		cfg.Common.SubjectPrefix != DefaultSubjectPrefix {
		t.Fatalf("unexpected ecosystem operational defaults: %+v", cfg.Common)
	}

	// Standalone Get("common", ...) resolves from CommonConfig when LiveConfig["common"] is empty.
	if got := cfg.Get("common", "request_timeout_ms"); got != DefaultRequestTimeoutMS {
		t.Fatalf("expected Get(common, request_timeout_ms)=%q, got %q", DefaultRequestTimeoutMS, got)
	}
	if got := cfg.Get("common", "tls_mode"); got != DefaultTLSMode {
		t.Fatalf("expected Get(common, tls_mode)=%q, got %q", DefaultTLSMode, got)
	}
	if got := cfg.Get("common", "subject_prefix"); got != DefaultSubjectPrefix {
		t.Fatalf("expected Get(common, subject_prefix)=%q, got %q", DefaultSubjectPrefix, got)
	}

	// LiveConfig["common"] overrides static CommonConfig on Get("common", ...).
	cfg.Set(map[string]map[string]string{
		"common": {
			"wiretap_enabled": "true",
			"log_level":       "DEBUG",
		},
	})
	if got := cfg.Get("common", "wiretap_enabled"); got != "true" {
		t.Fatalf("expected live override wiretap_enabled=true, got %q", got)
	}
	if got := cfg.Get("common", "log_level"); got != "DEBUG" {
		t.Fatalf("expected live override log_level=DEBUG, got %q", got)
	}

	// YAML decoding preserves unquoted boolean wiretap_enabled as string and populates ecosystem Common fields.
	yamlDoc := `
common:
  name: web-interface
  brain_id: obsidian-brain
  public_ip: 127.0.0.1
  request_timeout_ms: "2500"
  tls_mode: strict
  log_level: WARNING
  wiretap_enabled: false
  subject_prefix: custom-fleet
`
	parsed := NewDefaultConfig()
	if err := yaml.Unmarshal([]byte(yamlDoc), parsed); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	if parsed.Common.Name != "web-interface" ||
		parsed.Common.BrainID != "obsidian-brain" ||
		parsed.Common.PublicIP != "127.0.0.1" ||
		parsed.Common.RequestTimeoutMS != "2500" ||
		parsed.Common.TLSMode != "strict" ||
		parsed.Common.LogLevel != "WARNING" ||
		parsed.Common.WiretapEnabled != "false" ||
		parsed.Common.SubjectPrefix != "custom-fleet" {
		t.Fatalf("unexpected decoded CommonConfig: %+v", parsed.Common)
	}
	if got := parsed.Get("common", "wiretap_enabled"); got != "false" {
		t.Fatalf("expected Get(common, wiretap_enabled)=false, got %q", got)
	}
}

// -----------------------------------------------------------------------------

func BenchmarkConfig_Get(b *testing.B) {
	cfg := &Config{}
	initial := map[string]map[string]string{
		"timescale_db": {"host": "127.0.0.1", "port": "5432"},
		"nats":         {"ip": "127.0.0.1", "port": "4222"},
	}
	cfg.ReplaceLive(initial)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = cfg.Get("timescale_db", "port")
	}
}

func BenchmarkConfig_Lookup(b *testing.B) {
	cfg := &Config{}
	initial := map[string]map[string]string{
		"timescale_db": {"host": "127.0.0.1", "port": "5432"},
		"nats":         {"ip": "127.0.0.1", "port": "4222"},
	}
	cfg.ReplaceLive(initial)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = cfg.Lookup("timescale_db", "port")
	}
}

func BenchmarkConfig_GetVersion(b *testing.B) {
	cfg := NewDefaultConfig()
	cfg.SetVersion(42)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = cfg.GetVersion()
	}
}

func BenchmarkConfig_GetAddress_OwnAndPeer(b *testing.B) {
	cfg := NewConfigWithCapabilities(map[string]interface{}{
		"config_server": map[string]interface{}{
			"ip":           "0.0.0.0",
			"port":         "3306",
			"advertise_ip": "10.0.0.10",
		},
		"log_server": map[string]interface{}{
			"ip":           "0.0.0.0",
			"port":         "9020",
			"advertise_ip": "10.0.0.20",
		},
	})
	cfg.Common.Name = "config-server"

	b.Run("OwnCapability", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = cfg.GetAddress("config_server")
		}
	})

	b.Run("PeerCapability", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = cfg.GetAddress("log_server")
		}
	})
}

func BenchmarkConfig_SetDelta(b *testing.B) {
	cfg := &Config{}
	initial := make(map[string]map[string]string, 32)
	for i := 0; i < 32; i++ {
		initial["service_"+string(rune('A'+i))] = map[string]string{"ip": "127.0.0.1", "port": "8000"}
	}
	cfg.ReplaceLive(initial)
	delta := map[string]map[string]string{"service_A": {"port": "9000"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg.Set(delta)
	}
}

// -----------------------------------------------------------------------------

func TestConfig_ApplyLocalSetAndDeleteWithOCC_ConcurrentRace(t *testing.T) {
	cfg := NewDefaultConfig()
	if err := cfg.ApplyLocalSetWithOCC(map[string]map[string]string{"sec": {"k": "v0"}}, 0, ErrStaleUpdate); err != nil {
		t.Fatalf("seed ApplyLocalSetWithOCC failed: %v", err)
	}
	if cfg.GetVersion() != 1 {
		t.Fatalf("expected version 1, got %d", cfg.GetVersion())
	}

	// Race 16 goroutines all attempting OCC update against expectedVersion == 1:
	// exactly ONE goroutine must win and advance version to 2; the other 15 must receive ErrStaleUpdate.
	const contenders = 16
	var wg sync.WaitGroup
	var wins int64
	var conflicts int64
	var mu sync.Mutex
	wg.Add(contenders)
	for i := 0; i < contenders; i++ {
		go func(id int) {
			defer wg.Done()
			err := cfg.ApplyLocalSetWithOCC(map[string]map[string]string{"sec": {"winner": string(rune('A' + id))}}, 1, ErrStaleUpdate)
			mu.Lock()
			if err == nil {
				wins++
			} else if err == ErrStaleUpdate {
				conflicts++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	if wins != 1 || conflicts != contenders-1 {
		t.Fatalf("expected exactly 1 OCC win and %d conflicts, got wins=%d conflicts=%d", contenders-1, wins, conflicts)
	}
	if cfg.GetVersion() != 2 {
		t.Fatalf("expected version 2 after single OCC win, got %d", cfg.GetVersion())
	}

	// Atomic local delete with matching OCC advances version to 3
	if err := cfg.ApplyLocalDeleteWithOCC(map[string][]string{"sec": {"k"}}, 2, ErrStaleUpdate); err != nil {
		t.Fatalf("ApplyLocalDeleteWithOCC(2) failed: %v", err)
	}
	if cfg.GetVersion() != 3 || cfg.Get("sec", "k") != "" {
		t.Fatalf("expected version 3 and deleted sec.k, got ver=%d val=%q", cfg.GetVersion(), cfg.Get("sec", "k"))
	}
}

// -----------------------------------------------------------------------------

func TestConfig_LookupDistinguishesEmptyFromMissingAndDetachesPreview(t *testing.T) {
	cfg := NewDefaultConfig()

	// Missing key -> ("", false)
	if val, found := cfg.Lookup("sec", "missing"); found || val != "" {
		t.Fatalf("expected missing key ('', false), got (%q, %v)", val, found)
	}

	// Unconfigured CommonConfig field -> ("", false); configured default -> (val, true)
	if val, found := cfg.Lookup("common", "name"); found || val != "" {
		t.Fatalf("expected unconfigured common.name ('', false), got (%q, %v)", val, found)
	}
	if val, found := cfg.Lookup("common", "log_level"); !found || val != DefaultLogLevel {
		t.Fatalf("expected default common.log_level (%q, true), got (%q, %v)", DefaultLogLevel, val, found)
	}

	// Explicit empty value in LiveConfig -> ("", true), non-empty -> ("v1", true)
	cfg.Set(map[string]map[string]string{
		"sec": {
			"empty": "",
			"k":     "v1",
		},
	})
	if val, found := cfg.Lookup("sec", "empty"); !found || val != "" {
		t.Fatalf("expected existing empty key ('', true), got (%q, %v)", val, found)
	}
	if val, found := cfg.Lookup("sec", "k"); !found || val != "v1" {
		t.Fatalf("expected existing key ('v1', true), got (%q, %v)", val, found)
	}

	// PreviewSet(nil) must return a detached copy so external mutation cannot corrupt internal RCU state
	preview := cfg.PreviewSet(nil)
	(*preview)["sec"]["k"] = "mutated-externally"
	if got := cfg.Get("sec", "k"); got != "v1" {
		t.Fatalf("PreviewSet(nil) aliased internal map: expected 'v1', got %q", got)
	}
}

// -----------------------------------------------------------------------------

func TestConfig_LegacyLiveConfigStoreCompatibility(t *testing.T) {
	// Ensures downstream consumers (e.g. notif-server tests) calling LiveConfig.Store directly remain compatible.
	cfg := NewDefaultConfig()
	legacy := map[string]map[string]string{
		"alerts": {"enabled": "true"},
	}
	cfg.LiveConfig.Store(&legacy)

	if val, found := cfg.Lookup("alerts", "enabled"); !found || val != "true" {
		t.Fatalf("expected legacy LiveConfig.Store value ('true', true), got (%q, %v)", val, found)
	}
	snap := cfg.GetRuntimeSnapshot()
	if snap.Sections["alerts"]["enabled"] != "true" {
		t.Fatalf("expected GetRuntimeSnapshot to see legacy LiveConfig.Store, got %+v", snap.Sections)
	}
}
