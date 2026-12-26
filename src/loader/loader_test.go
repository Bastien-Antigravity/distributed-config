package loader

// =============================================================================
// ESSENTIAL PROCESS:
// Unit test suite validating YAML document deserialization, environment variable
// interpolation with defaults, and capability struct hydration.
//
// DATA FLOW:
// 1. Input: Sample YAML fragments and controlled environment overrides.
// 2. Logic: Executes LoadConfigFile, LoadConfigBytes, and node processing.
// 3. Output: Test assertion results verifying parsed capability correctness.
//
// KEY PARAMETERS:
// - t: Standard testing harness handle.
// =============================================================================

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/utils"
)

// -----------------------------------------------------------------------------

type MockTS struct {
	DBName   string `json:"db_name"`
	Password string `json:"password"`
}

func TestLoader(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("TestYAML-Parsing", func(t *testing.T) {
		yamlContent := `
common:
  name: "test-app"
capabilities:
  timescale_db:
    db_name: "prod_db"
`
		configPath := filepath.Join(tempDir, "config.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Errorf("Expected success, got error: %v", err)
		}

		if cfg.Common.Name != "test-app" {
			t.Errorf("Expected name 'test-app', got '%s'", cfg.Common.Name)
		}

		var ts MockTS
		if err := cfg.GetCapability("timescale_db", &ts); err != nil {
			t.Fatalf("Failed to get capability: %v", err)
		}
		if ts.DBName != "prod_db" {
			t.Errorf("Expected db_name 'prod_db', got '%s'", ts.DBName)
		}
	})

	t.Run("TestSecretManagement-EnvExpansion", func(t *testing.T) {
		// Mock environment variables
		t.Setenv("TS_PASSWORD_MOCK", "TopSecret123!")
		t.Setenv("TS_SERVICE_ID", "S123")

		yamlContent := `
common:
  name: "service-${TS_SERVICE_ID}"
capabilities:
  timescale_db:
    password: "${TS_PASSWORD_MOCK}"
`
		configPath := filepath.Join(tempDir, "secrets.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Errorf("Expected success, got error: %v", err)
		}

		if cfg.Common.Name != "service-S123" {
			t.Errorf("Expected name 'service-S123', got '%s'", cfg.Common.Name)
		}

		var ts MockTS
		if err := cfg.GetCapability("timescale_db", &ts); err != nil {
			t.Fatalf("Failed to get capability: %v", err)
		}
		if ts.Password != "TopSecret123!" {
			t.Errorf("Expected expansion to 'TopSecret123!', got '%s'", ts.Password)
		}
	})

	t.Run("TestEnvExpansion-WithDefaults", func(t *testing.T) {
		t.Setenv("VAR_EXISTS", "RealValue")
		t.Setenv("VAR_EMPTY", "")
		// VAR_UNSET is not set

		yamlContent := `
common:
  name: "${VAR_EXISTS:DefaultValue}"
capabilities:
  timescale_db:
    db_name: "${VAR_UNSET:DefaultDB}"
    password: "${VAR_EMPTY:DefaultPass}"
`
		configPath := filepath.Join(tempDir, "defaults.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Errorf("Expected success, got error: %v", err)
		}

		if cfg.Common.Name != "RealValue" {
			t.Errorf("Expected 'RealValue', got '%s'", cfg.Common.Name)
		}

		var ts MockTS
		if err := cfg.GetCapability("timescale_db", &ts); err != nil {
			t.Fatalf("Failed to get capability: %v", err)
		}
		if ts.DBName != "DefaultDB" {
			t.Errorf("Expected 'DefaultDB', got '%s'", ts.DBName)
		}
		if ts.Password != "DefaultPass" {
			t.Errorf("Expected 'DefaultPass', got '%s'", ts.Password)
		}
	})

	t.Run("TestEnvExpansion-ForcesString", func(t *testing.T) {
		t.Setenv("PORT_VAR", "8080")
		yamlContent := `
capabilities:
  server:
    port: ${PORT_VAR:9090}
`
		configPath := filepath.Join(tempDir, "force_str.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Fatal(err)
		}

		server, ok := cfg.LookupCapabilityMap("server")
		if !ok {
			t.Fatal("expected server map")
		}
		port, ok := server["port"].(string)
		if !ok {
			t.Errorf("expected port to be string, got %T (%v)", server["port"], server["port"])
		}
		if port != "8080" {
			t.Errorf("expected 8080, got %v", port)
		}
	})

	t.Run("TestTypes-ConditionalForcing", func(t *testing.T) {
		t.Setenv("ENABLE_VAR", "true")
		yamlContent := `
capabilities:
  server:
    port: 8080
    enabled: ${ENABLE_VAR:false}
    debug: true
    label: true-app
`
		configPath := filepath.Join(tempDir, "conditional.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Fatal(err)
		}

		server, _ := cfg.LookupCapabilityMap("server")

		// 8080 should be string
		if _, ok := server["port"].(string); !ok {
			t.Errorf("expected port to be string, got %T", server["port"])
		}

		// enabled (from env var true) should be bool
		if _, ok := server["enabled"].(bool); !ok {
			t.Errorf("expected enabled to be bool, got %T", server["enabled"])
		}

		// debug (true) should be bool
		if _, ok := server["debug"].(bool); !ok {
			t.Errorf("expected debug to be bool, got %T", server["debug"])
		}

		// label (true-app) should be string
		if _, ok := server["label"].(string); !ok {
			t.Errorf("expected label to be string, got %T", server["label"])
		}
	})

	t.Run("TestTypes-QuotedBooleansPreservedAsString", func(t *testing.T) {
		yamlContent := `
capabilities:
  service:
    token: "false"
    mode: 'true'
    flag: true
    enabled: ${UNSET_BOOL_VAR:false}
`
		configPath := filepath.Join(tempDir, "quoted_bools.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Fatal(err)
		}

		svc, _ := cfg.LookupCapabilityMap("service")
		if token, ok := svc["token"].(string); !ok || token != "false" {
			t.Errorf("expected quoted token to remain string \"false\", got %T (%v)", svc["token"], svc["token"])
		}
		if mode, ok := svc["mode"].(string); !ok || mode != "true" {
			t.Errorf("expected single-quoted mode to remain string 'true', got %T (%v)", svc["mode"], svc["mode"])
		}
		if flag, ok := svc["flag"].(bool); !ok || !flag {
			t.Errorf("expected unquoted flag to be bool true, got %T (%v)", svc["flag"], svc["flag"])
		}
		if enabled, ok := svc["enabled"].(bool); !ok || enabled {
			t.Errorf("expected unquoted env fallback false to be bool false, got %T (%v)", svc["enabled"], svc["enabled"])
		}
	})

	t.Run("TestFailFastOnMissingFile", func(t *testing.T) {
		configPath := filepath.Join(tempDir, "missing.yaml")
		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err == nil {
			t.Errorf("LoadConfigFromFile should fail fast when file is missing: %s", configPath)
		}
		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Errorf("Expected missing file %s to NOT be auto-created", configPath)
		}
	})

	t.Run("TestEnvironmentFirstBoot-SafeLoader", func(t *testing.T) {
		configPath := filepath.Join(tempDir, "missing_safe.yaml")
		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}

		// LoadConfigFromFileOptional should NOT create a file and should return (false, nil)
		loaded, err := LoadConfigFromFileOptional(cfg, configPath)
		if err != nil || loaded {
			t.Errorf("Expected (false, nil) for missing optional file, got loaded=%v err=%v", loaded, err)
		}

		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Errorf("Expected file %s to NOT be created in optional mode", configPath)
		}
	})

	t.Run("TestSecretsRemainEncryptedAtLoadTime", func(t *testing.T) {
		// Verify zero-knowledge boundary: secrets MUST remain ENC(...) at load time
		encValue := "ENC(sample_encrypted_ciphertext_blob_12345)"
		yamlContent := `
common:
  name: "zero-knowledge-test"
capabilities:
  tele_remote:
    token: "` + encValue + `"
`
		configPath := filepath.Join(tempDir, "zero_knowledge.yaml")
		if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}

		cfg := &core.Config{Logger: utils.EnsureSafeLogger(nil)}
		if err := LoadConfigFromFile(cfg, configPath); err != nil {
			t.Fatalf("Failed to load config: %v", err)
		}

		trCap, ok := cfg.LookupCapabilityMap("tele_remote")
		if !ok {
			t.Fatalf("expected tele_remote capability map")
		}

		token, ok := trCap["token"].(string)
		if !ok {
			t.Fatalf("expected token to be string")
		}

		if token != encValue {
			t.Errorf("Expected secret to remain encrypted '%s', got '%s'", encValue, token)
		}
	})
}

// -----------------------------------------------------------------------------

func TestLoadCommonFromEnv_EcosystemParameters(t *testing.T) {
	t.Setenv("NAME", "squad-agent")
	t.Setenv("BRAIN_ID", "satellite-alpha")
	t.Setenv("PUBLIC_IP", "10.0.0.42")
	t.Setenv("RETRY_BASE_MS", "250")
	t.Setenv("RETRY_MAX_SEC", "12")
	t.Setenv("REQUEST_TIMEOUT_MS", "3500")
	t.Setenv("TLS_MODE", "strict")
	t.Setenv("LOG_LEVEL", "DEBUG")
	t.Setenv("WIRETAP_ENABLED", "false")
	t.Setenv("NATS_SUBJECT_PREFIX", "custom-prefix")

	cfg := core.NewDefaultConfig()
	LoadCommonFromEnv(cfg)

	if cfg.Common.Name != "squad-agent" ||
		cfg.Common.BrainID != "satellite-alpha" ||
		cfg.Common.PublicIP != "10.0.0.42" ||
		cfg.Common.RetryBaseMS != "250" ||
		cfg.Common.RetryMaxSec != "12" ||
		cfg.Common.RequestTimeoutMS != "3500" ||
		cfg.Common.TLSMode != "strict" ||
		cfg.Common.LogLevel != "DEBUG" ||
		cfg.Common.WiretapEnabled != "false" ||
		cfg.Common.SubjectPrefix != "custom-prefix" {
		t.Fatalf("unexpected CommonConfig after LoadCommonFromEnv: %+v", cfg.Common)
	}
}
