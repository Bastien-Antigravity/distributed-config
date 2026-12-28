package strategies

// =============================================================================
// ESSENTIAL PROCESS:
// Strategy integration test suite verifying standalone fallback generation,
// cloud read-only vs writeback rules, and test environment IP enforcement.
//
// DATA FLOW:
// 1. Input: Temporary directory sandboxes, simulated configs, and mock network clients.
// 2. Logic: Invokes Strategy.Load and validates resulting config mutations.
// 3. Output: Test assertion results verifying strategy lifecycle correctness.
//
// KEY PARAMETERS:
// - t: Standard testing harness context.
// =============================================================================

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	safesocket "github.com/Bastien-Antigravity/safe-socket"

	"google.golang.org/protobuf/proto"
)

// -----------------------------------------------------------------------------

func TestStandaloneStrategy(t *testing.T) {
	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()

	t.Run("TestStandalone_FailsFastWhenFileMissing", func(t *testing.T) {
		_ = os.Chdir(tempDir)
		defer func() { _ = os.Chdir(oldCwd) }()

		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := &StandaloneStrategy{}

		err := strategy.Load(cfg)
		if err == nil {
			t.Errorf("Expected StandaloneStrategy Load to fail fast when standalone.yaml is missing")
		}
	})

	t.Run("TestStandalone_LoadsSelfContainedStandaloneYAML", func(t *testing.T) {
		standaloneDir := t.TempDir()
		standaloneYAML := filepath.Join(standaloneDir, "standalone.yaml")
		yamlContent := `
common:
  name: "common"
capabilities:
  log_server:
    ip: "127.0.0.1"
    port: "9020"
  config_server:
    ip: "127.0.0.1"
    port: "3306"
`
		if err := os.WriteFile(standaloneYAML, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CONFIG_PATH", standaloneYAML)

		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := &StandaloneStrategy{}

		err := strategy.Load(cfg)
		if err != nil {
			t.Errorf("Expected StandaloneStrategy Load to succeed from standalone.yaml, got: %v", err)
		}

		if cfg.Common.Name != "common" {
			t.Errorf("Expected name 'common' from standalone.yaml, got: %v", cfg.Common.Name)
		}

		if addr, err := cfg.GetAddress("log_server"); err != nil || addr != "127.0.0.1:9020" {
			t.Errorf("Expected GetAddress('log_server') == '127.0.0.1:9020', got %q (err=%v)", addr, err)
		}

		if err := cfg.ValidateMandatoryServices(); err != nil {
			t.Errorf("Expected Standalone configuration to pass mandatory service validation, got: %v", err)
		}
	})
}

func TestCloudStrategy_Production(t *testing.T) {
	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	_ = os.Chdir(tempDir)
	defer func() { _ = os.Chdir(oldCwd) }()

	t.Run("TestProduction_FailsOnMissingEnvData", func(t *testing.T) {
		// In Production, missing files are ignored (returns nil).
		// However! Since no file provides config_server and environment
		// variables are not set, it will fail the ValidateMandatoryServices check at the end.
		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := &CloudStrategy{Profile: "production", ReadOnly: false}

		err := strategy.Load(cfg)
		if err == nil {
			t.Errorf("Expected CloudStrategy (production) to fail-fast due to missing mandatory configuration (Log/Config Server)")
		}

		if _, hasLog := cfg.LookupCapabilityRaw("log_server"); hasLog {
			t.Errorf("Should not have generated any capabilities for production missing file.")
		}
	})

	t.Run("TestProduction_IPSanityFailure", func(t *testing.T) {
		// Mock out a bad production file containing a test IP.
		t.Setenv("DOCKER_ENV", "")
		badProdYaml := `
capabilities:
  log_server:
    ip: "127.0.0.2"
    port: "5000"
  config_server:
    ip: "127.0.0.1"
    port: "19306"
`
		_ = os.WriteFile("production.yaml", []byte(badProdYaml), 0644)

		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := &CloudStrategy{Profile: "production", ReadOnly: false}

		err := strategy.Load(cfg)
		if err == nil {
			t.Errorf("Expected CloudStrategy (production) to fail due to CheckProductionIPs catching the 127.0.0.2 leak")
		}
	})
}

func TestCloudStrategy_Staging(t *testing.T) {
	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	_ = os.Chdir(tempDir)
	defer func() { _ = os.Chdir(oldCwd) }()

	t.Run("TestStaging_EnvironmentFirst_MissingDataFails", func(t *testing.T) {
		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := &CloudStrategy{Profile: "staging", ReadOnly: true}

		err := strategy.Load(cfg)
		if err == nil {
			t.Errorf("Expected CloudStrategy (staging) to fail-fast due to missing mandatory infrastructure")
		}
	})
}

// -----------------------------------------------------------------------------

func TestTestStrategy(t *testing.T) {
	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()

	t.Run("TestTestStrategy_FailsFastWhenFileMissing", func(t *testing.T) {
		_ = os.Chdir(tempDir)
		defer func() { _ = os.Chdir(oldCwd) }()

		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := NewTestStrategy()

		err := strategy.Load(cfg)
		if err == nil {
			t.Errorf("Expected TestStrategy Load to fail fast when test.yaml is missing")
		}
	})

	t.Run("TestTestStrategy_SucceedsWithValidYAML", func(t *testing.T) {
		_ = os.Chdir(tempDir)
		defer func() { _ = os.Chdir(oldCwd) }()

		testYaml := `
common:
  name: "test-service"
capabilities:
  log_server:
    ip: "127.0.0.2"
    port: "5000"
  config_server:
    ip: "127.0.0.2"
    port: "19306"
`
		_ = os.WriteFile("test.yaml", []byte(testYaml), 0644)

		cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
		strategy := NewTestStrategy()

		err := strategy.Load(cfg)
		if err != nil {
			t.Errorf("Expected TestStrategy Load to succeed with valid test config, got: %v", err)
		}
		if cfg.Common.Name != "test-service" {
			t.Errorf("Expected name 'test-service', got '%s'", cfg.Common.Name)
		}
		if cfg.Get("log_server", "ip") != "127.0.0.2" || cfg.Get("log_server", "port") != "5000" {
			t.Errorf("Expected LiveConfig to contain test.yaml capabilities, got ip=%q port=%q", cfg.Get("log_server", "ip"), cfg.Get("log_server", "port"))
		}
	})
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_SyncsCapabilitiesToLiveConfigAndServer(t *testing.T) {
	// Find an ephemeral port on 127.0.0.1
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	serverSock, err := safesocket.CreateWithConfig("tcp-hello", addr, safesocket.SocketConfig{
		Deadline: 5 * time.Second,
	}, "server", false)
	if err != nil {
		t.Fatalf("failed to create mock config-server socket: %v", err)
	}
	defer func() { _ = serverSock.Close() }()

	putSyncCh := make(chan map[string]map[string]string, 1)
	serverErrCh := make(chan error, 1)
	serverReady := make(chan struct{})
	go func() {
		if err := serverSock.Listen(); err != nil {
			serverErrCh <- fmt.Errorf("mock server Listen error: %w", err)
			return
		}
		close(serverReady)

		conn, err := serverSock.Accept()
		if err != nil {
			serverErrCh <- fmt.Errorf("mock server Accept error: %w", err)
			return
		}
		defer func() { _ = conn.Close() }()

		// Wait for the client's GET_SYNC frame before replying, proving end-to-end
		// that GET_SYNC produces a non-empty wire frame delivered by safe-socket.
		reqData, err := conn.ReadMessage()
		if err != nil {
			serverErrCh <- fmt.Errorf("mock server ReadMessage GET_SYNC error: %w", err)
			return
		}
		reqMsg := &pb.ConfigMsg{}
		if err := proto.Unmarshal(reqData, reqMsg); err != nil {
			serverErrCh <- fmt.Errorf("mock server Unmarshal GET_SYNC error: %w", err)
			return
		}
		if reqMsg.Command != pb.ConfigMsg_GET_SYNC {
			serverErrCh <- fmt.Errorf("expected client GET_SYNC command, got %v", reqMsg.Command)
			return
		}

		stale := map[string]map[string]string{
			"log_server": {"ip": "stale-ip", "port": "9999"},
			"shared":     {"keep": "yes"},
		}
		payload, _ := json.Marshal(stale)
		resp, _ := proto.Marshal(&pb.ConfigMsg{
			Command: pb.ConfigMsg_GET_SYNC,
			Payload: payload,
			Version: 1,
		})
		if _, err := conn.Write(resp); err != nil {
			serverErrCh <- fmt.Errorf("mock server Write GET_SYNC resp error: %w", err)
			return
		}

		for {
			data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			msg := &pb.ConfigMsg{}
			if err := proto.Unmarshal(data, msg); err != nil {
				return
			}
			if msg.Command == pb.ConfigMsg_PUT_SYNC {
				var pushed map[string]map[string]string
				if err := json.Unmarshal(msg.Payload, &pushed); err == nil {
					putSyncCh <- pushed
				}
				ack, _ := proto.Marshal(&pb.ConfigMsg{
					Command: pb.ConfigMsg_ACK,
					Version: 2,
				})
				_, _ = conn.Write(ack)
				return
			}
		}
	}()

	select {
	case <-serverReady:
	case err := <-serverErrCh:
		t.Fatalf("mock config-server error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("mock config-server failed to listen in time")
	}

	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	_ = os.Chdir(tempDir)
	defer func() { _ = os.Chdir(oldCwd) }()

	t.Setenv("DOCKER_ENV", "true")
	prodYaml := fmt.Sprintf(`
common:
  name: "cloud-test-service"
capabilities:
  config_server:
    ip: "127.0.0.1"
    port: "%d"
  log_server:
    ip: "127.0.0.2"
    port: 9020
    enabled: true
    empty_field: ""
    nested:
      ignored: "value"
`, port)
	_ = os.WriteFile("production.yaml", []byte(prodYaml), 0644)
	t.Setenv("CONFIG_PATH", "production.yaml")

	cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
	strategy := &CloudStrategy{Profile: "production", ReadOnly: false}
	defer func() { _ = strategy.Close() }()

	if err := strategy.Load(cfg); err != nil {
		t.Fatalf("CloudStrategy.Load failed: %v", err)
	}

	if cfg.Get("log_server", "ip") != "127.0.0.2" {
		t.Fatalf("expected local file IP 127.0.0.2 to override stale server IP in LiveConfig, got %q", cfg.Get("log_server", "ip"))
	}
	if cfg.Get("log_server", "port") != "9020" {
		t.Fatalf("expected port 9020 in LiveConfig, got %q", cfg.Get("log_server", "port"))
	}
	if cfg.Get("log_server", "enabled") != "true" {
		t.Fatalf("expected bool scalar enabled=true in LiveConfig, got %q", cfg.Get("log_server", "enabled"))
	}
	if cfg.Get("log_server", "nested") != "" {
		t.Fatalf("expected nested map to be excluded from flat LiveConfig, got %q", cfg.Get("log_server", "nested"))
	}
	if cfg.Get("shared", "keep") != "yes" {
		t.Fatalf("expected server shared section to be preserved in LiveConfig, got %q", cfg.Get("shared", "keep"))
	}

	if err := strategy.Sync(cfg); err != nil {
		t.Fatalf("CloudStrategy.Sync failed: %v", err)
	}

	select {
	case pushed := <-putSyncCh:
		if pushed["log_server"]["ip"] != "127.0.0.2" || pushed["log_server"]["port"] != "9020" {
			t.Fatalf("expected PUT_SYNC to contain local log_server capabilities, got %+v", pushed["log_server"])
		}
		if pushed["config_server"]["ip"] != "127.0.0.1" {
			t.Fatalf("expected PUT_SYNC to contain config_server capabilities, got %+v", pushed["config_server"])
		}
	case err := <-serverErrCh:
		t.Fatalf("mock config-server error: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PUT_SYNC from CloudStrategy.Sync")
	}
}

// -----------------------------------------------------------------------------

func TestSyncCapabilitiesToLiveConfig_SkipsWildcardBindIPs(t *testing.T) {
	cfg := core.NewConfigWithCapabilities(map[string]interface{}{
		"notif_server": map[string]interface{}{
			"ip":        "0.0.0.0",
			"grpc_ip":   "::",
			"rest_ip":   " 0.0.0.0 ",
			"port":      1027,
			"grpc_port": 1028,
		},
		"log_server": map[string]string{
			"ip":      " :: ",
			"grpc_ip": "0.0.0.0",
			"rest_ip": "127.0.0.2",
			"port":    "9020",
		},
		"peer_service": map[string]interface{}{
			"ip":   "notif-server",
			"port": "5005",
		},
	})
	cfg.Logger = &strategyTestLogger{t: t}
	// Pre-seed peer-routable DNS addresses as if fetched from config-server.
	cfg.Set(map[string]map[string]string{
		"notif_server": {
			"ip":      "notif-server",
			"grpc_ip": "notif-server",
			"rest_ip": "notif-server",
		},
		"log_server": {
			"ip":      "log-server",
			"grpc_ip": "log-server",
		},
	})

	syncCapabilitiesToLiveConfig(cfg)

	if got := cfg.Get("notif_server", "ip"); got != "notif-server" {
		t.Fatalf("expected notif_server ip to remain 'notif-server', got %q", got)
	}
	if got := cfg.Get("notif_server", "grpc_ip"); got != "notif-server" {
		t.Fatalf("expected notif_server grpc_ip to remain 'notif-server', got %q", got)
	}
	if got := cfg.Get("notif_server", "rest_ip"); got != "notif-server" {
		t.Fatalf("expected notif_server rest_ip to remain 'notif-server', got %q", got)
	}
	if got := cfg.Get("notif_server", "port"); got != "1027" {
		t.Fatalf("expected notif_server port '1027' to be synced, got %q", got)
	}
	if got := cfg.Get("notif_server", "grpc_port"); got != "1028" {
		t.Fatalf("expected notif_server grpc_port '1028' to be synced, got %q", got)
	}

	if got := cfg.Get("log_server", "ip"); got != "log-server" {
		t.Fatalf("expected log_server ip to remain 'log-server', got %q", got)
	}
	if got := cfg.Get("log_server", "grpc_ip"); got != "log-server" {
		t.Fatalf("expected log_server grpc_ip to remain 'log-server', got %q", got)
	}
	if got := cfg.Get("log_server", "rest_ip"); got != "127.0.0.2" {
		t.Fatalf("expected non-wildcard log_server rest_ip '127.0.0.2' to be synced, got %q", got)
	}
	if got := cfg.Get("log_server", "port"); got != "9020" {
		t.Fatalf("expected log_server port '9020' to be synced, got %q", got)
	}

	if got := cfg.Get("peer_service", "ip"); got != "notif-server" {
		t.Fatalf("expected peer_service ip 'notif-server' to be synced, got %q", got)
	}
	if got := cfg.Get("peer_service", "port"); got != "5005" {
		t.Fatalf("expected peer_service port '5005' to be synced, got %q", got)
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_SkipsWildcardBindIPsOnLoadAndSync(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	serverSock, err := safesocket.CreateWithConfig("tcp-hello", addr, safesocket.SocketConfig{
		Deadline: 5 * time.Second,
	}, "server", false)
	if err != nil {
		t.Fatalf("failed to create mock config-server socket: %v", err)
	}
	defer func() { _ = serverSock.Close() }()

	putSyncCh := make(chan map[string]map[string]string, 1)
	serverErrCh := make(chan error, 1)
	serverReady := make(chan struct{})
	go func() {
		if err := serverSock.Listen(); err != nil {
			serverErrCh <- fmt.Errorf("mock server Listen error: %w", err)
			return
		}
		close(serverReady)

		conn, err := serverSock.Accept()
		if err != nil {
			serverErrCh <- fmt.Errorf("mock server Accept error: %w", err)
			return
		}
		defer func() { _ = conn.Close() }()

		reqData, err := conn.ReadMessage()
		if err != nil {
			serverErrCh <- fmt.Errorf("mock server ReadMessage GET_SYNC error: %w", err)
			return
		}
		reqMsg := &pb.ConfigMsg{}
		if err := proto.Unmarshal(reqData, reqMsg); err != nil {
			serverErrCh <- fmt.Errorf("mock server Unmarshal GET_SYNC error: %w", err)
			return
		}
		if reqMsg.Command != pb.ConfigMsg_GET_SYNC {
			serverErrCh <- fmt.Errorf("expected client GET_SYNC command, got %v", reqMsg.Command)
			return
		}

		serverState := map[string]map[string]string{
			"notif_server": {"ip": "notif-server", "grpc_ip": "notif-server", "port": "1027"},
			"log_server":   {"ip": "log-server", "rest_ip": "log-server", "port": "9020"},
		}
		payload, _ := json.Marshal(serverState)
		resp, _ := proto.Marshal(&pb.ConfigMsg{
			Command: pb.ConfigMsg_GET_SYNC,
			Payload: payload,
			Version: 1,
		})
		if _, err := conn.Write(resp); err != nil {
			serverErrCh <- fmt.Errorf("mock server Write GET_SYNC resp error: %w", err)
			return
		}

		for {
			data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			msg := &pb.ConfigMsg{}
			if err := proto.Unmarshal(data, msg); err != nil {
				return
			}
			if msg.Command == pb.ConfigMsg_PUT_SYNC {
				var pushed map[string]map[string]string
				if err := json.Unmarshal(msg.Payload, &pushed); err == nil {
					putSyncCh <- pushed
				}
				ack, _ := proto.Marshal(&pb.ConfigMsg{
					Command: pb.ConfigMsg_ACK,
					Version: 2,
				})
				_, _ = conn.Write(ack)
				return
			}
		}
	}()

	select {
	case <-serverReady:
	case err := <-serverErrCh:
		t.Fatalf("mock config-server error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("mock config-server failed to listen in time")
	}

	tempDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	_ = os.Chdir(tempDir)
	defer func() { _ = os.Chdir(oldCwd) }()

	t.Setenv("DOCKER_ENV", "true")
	prodYaml := fmt.Sprintf(`
common:
  name: "cloud-wildcard-test"
capabilities:
  config_server:
    ip: "127.0.0.1"
    port: "%d"
  notif_server:
    ip: "0.0.0.0"
    grpc_ip: "::"
    rest_ip: "0.0.0.0"
    port: 1027
  log_server:
    ip: "127.0.0.2"
    rest_ip: "::"
    port: 9021
  web_interface:
    ip: "0.0.0.0"
    port: 8080
`, port)
	_ = os.WriteFile("production.yaml", []byte(prodYaml), 0644)
	t.Setenv("CONFIG_PATH", "production.yaml")

	cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
	strategy := &CloudStrategy{Profile: "production", ReadOnly: false}
	defer func() { _ = strategy.Close() }()

	if err := strategy.Load(cfg); err != nil {
		t.Fatalf("CloudStrategy.Load failed: %v", err)
	}

	if got := cfg.Get("notif_server", "ip"); got != "notif-server" {
		t.Fatalf("expected notif_server ip 'notif-server' preserved in LiveConfig, got %q", got)
	}
	if got := cfg.Get("notif_server", "grpc_ip"); got != "notif-server" {
		t.Fatalf("expected notif_server grpc_ip 'notif-server' preserved in LiveConfig, got %q", got)
	}
	if got := cfg.Get("notif_server", "rest_ip"); got != "" {
		t.Fatalf("expected notif_server wildcard rest_ip not synced into LiveConfig, got %q", got)
	}
	if got := cfg.Get("log_server", "ip"); got != "127.0.0.2" {
		t.Fatalf("expected non-wildcard log_server ip '127.0.0.2' synced, got %q", got)
	}
	if got := cfg.Get("log_server", "port"); got != "9021" {
		t.Fatalf("expected log_server port '9021' synced, got %q", got)
	}
	if got := cfg.Get("web_interface", "ip"); got != "" {
		t.Fatalf("expected wildcard web_interface ip not synced into LiveConfig, got %q", got)
	}
	if got := cfg.Get("web_interface", "port"); got != "8080" {
		t.Fatalf("expected web_interface port '8080' synced into LiveConfig, got %q", got)
	}

	if err := strategy.Sync(cfg); err != nil {
		t.Fatalf("CloudStrategy.Sync failed: %v", err)
	}

	select {
	case pushed := <-putSyncCh:
		if pushed["notif_server"]["ip"] != "notif-server" || pushed["notif_server"]["grpc_ip"] != "notif-server" {
			t.Fatalf("expected PUT_SYNC to keep peer-routable notif_server addresses, got %+v", pushed["notif_server"])
		}
		if _, hasRestIP := pushed["notif_server"]["rest_ip"]; hasRestIP {
			t.Fatalf("expected PUT_SYNC not to contain wildcard notif_server rest_ip, got %+v", pushed["notif_server"])
		}
		if pushed["log_server"]["ip"] != "127.0.0.2" || pushed["log_server"]["port"] != "9021" {
			t.Fatalf("expected PUT_SYNC to contain non-wildcard log_server overrides, got %+v", pushed["log_server"])
		}
		if pushed["log_server"]["rest_ip"] != "log-server" {
			t.Fatalf("expected PUT_SYNC to preserve log_server rest_ip 'log-server', got %+v", pushed["log_server"])
		}
		if _, hasWebIP := pushed["web_interface"]["ip"]; hasWebIP {
			t.Fatalf("expected PUT_SYNC not to contain wildcard web_interface ip, got %+v", pushed["web_interface"])
		}
		if pushed["web_interface"]["port"] != "8080" {
			t.Fatalf("expected PUT_SYNC to contain web_interface port '8080', got %+v", pushed["web_interface"])
		}
	case err := <-serverErrCh:
		t.Fatalf("mock config-server error: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PUT_SYNC from CloudStrategy.Sync")
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_SetAndDeleteWaitForServerAck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	serverSock, err := safesocket.CreateWithConfig("tcp-hello", addr, safesocket.SocketConfig{
		Deadline: 5 * time.Second,
	}, "server", false)
	if err != nil {
		t.Fatalf("failed to create mock config-server socket: %v", err)
	}
	defer func() { _ = serverSock.Close() }()

	receivedDeltaCh := make(chan map[string]map[string]string, 1)
	serverReady := make(chan struct{})
	go func() {
		if err := serverSock.Listen(); err != nil {
			return
		}
		close(serverReady)
		conn, err := serverSock.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		// 1. First request: PUT_SYNC from CloudStrategy.Set -> verify delta-only and reply ACK
		data1, err := conn.ReadMessage()
		if err != nil {
			return
		}
		msg1 := &pb.ConfigMsg{}
		_ = proto.Unmarshal(data1, msg1)
		var delta map[string]map[string]string
		_ = json.Unmarshal(msg1.Payload, &delta)
		receivedDeltaCh <- delta

		ack1, _ := proto.Marshal(&pb.ConfigMsg{Command: pb.ConfigMsg_ACK, Version: 10})
		_, _ = conn.Write(ack1)

		// 2. Second request: PUT_SYNC that server rejects with ERROR
		_, err = conn.ReadMessage()
		if err != nil {
			return
		}
		errResp, _ := proto.Marshal(&pb.ConfigMsg{
			Command: pb.ConfigMsg_ERROR,
			Payload: []byte("rejected by policy"),
			Version: 10,
		})
		_, _ = conn.Write(errResp)

		// 3. Third request: DELETE_SYNC -> reply ACK
		_, err = conn.ReadMessage()
		if err != nil {
			return
		}
		ack3, _ := proto.Marshal(&pb.ConfigMsg{Command: pb.ConfigMsg_ACK, Version: 11})
		_, _ = conn.Write(ack3)
	}()

	<-serverReady

	cfg := &core.Config{Logger: &strategyTestLogger{t: t}}
	cfg.Set(map[string]map[string]string{
		"existing_section": {" untouched ": "true"},
	})

	strategy := &CloudStrategy{Profile: "production", ReadOnly: false}
	client, err := safesocketClientForTest(addr, cfg)
	if err != nil {
		t.Fatalf("failed to connect client: %v", err)
	}
	strategy.Client = client
	defer func() { _ = strategy.Close() }()

	// 1. Set should send ONLY the delta and apply locally after ACK
	err = strategy.Set(cfg, map[string]map[string]string{
		"delta_sec": {"k": "v1"},
	})
	if err != nil {
		t.Fatalf("expected Set to succeed on ACK, got: %v", err)
	}
	pushedDelta := <-receivedDeltaCh
	if _, hasExisting := pushedDelta["existing_section"]; hasExisting {
		t.Fatalf("expected Set to push delta only, but full state was sent: %+v", pushedDelta)
	}
	if cfg.Get("delta_sec", "k") != "v1" {
		t.Fatalf("expected local config to be updated after ACK, got %q", cfg.Get("delta_sec", "k"))
	}

	// 2. Rejected Set must NOT mutate local state
	err = strategy.Set(cfg, map[string]map[string]string{
		"delta_sec": {"k": "v2_rejected"},
	})
	if err == nil {
		t.Fatal("expected Set to return error when server replies ERROR")
	}
	if cfg.Get("delta_sec", "k") != "v1" {
		t.Fatalf("expected local state to remain 'v1' after rejected Set, got %q", cfg.Get("delta_sec", "k"))
	}

	// 3. DeleteKeys waits for ACK and removes key locally
	if err := strategy.DeleteKeys(cfg, map[string][]string{"delta_sec": {"k"}}); err != nil {
		t.Fatalf("expected DeleteKeys to succeed on ACK, got: %v", err)
	}
	if cfg.Get("delta_sec", "k") != "" {
		t.Fatalf("expected key to be deleted after ACK, got %q", cfg.Get("delta_sec", "k"))
	}
}

// -----------------------------------------------------------------------------

func TestStandaloneStrategy_OCCAndVersionIncrement(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "standalone.yaml")
	if err := os.WriteFile(yamlPath, []byte("common:\n  name: occ-standalone\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", yamlPath)

	cfg := core.NewDefaultConfig()
	cfg.Logger = &strategyTestLogger{t: t}
	strategy := &StandaloneStrategy{}

	if err := strategy.Load(cfg); err != nil {
		t.Fatalf("StandaloneStrategy.Load failed: %v", err)
	}
	if cfg.GetVersion() != 0 {
		t.Fatalf("expected initial version 0, got %d", cfg.GetVersion())
	}

	if err := strategy.Set(cfg, map[string]map[string]string{"sec": {"k": "v1"}}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if cfg.GetVersion() != 1 {
		t.Fatalf("expected version 1 after Set, got %d", cfg.GetVersion())
	}

	if err := strategy.SetWithOCC(cfg, map[string]map[string]string{"sec": {"k": "v2"}}, 1); err != nil {
		t.Fatalf("SetWithOCC(1) failed: %v", err)
	}
	if cfg.GetVersion() != 2 || cfg.Get("sec", "k") != "v2" {
		t.Fatalf("expected version 2 and v2, got ver=%d val=%q", cfg.GetVersion(), cfg.Get("sec", "k"))
	}

	if err := strategy.SetWithOCC(cfg, map[string]map[string]string{"sec": {"k": "stale"}}, 1); !errors.Is(err, network.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict for stale SetWithOCC, got %v", err)
	}
	if cfg.GetVersion() != 2 || cfg.Get("sec", "k") != "v2" {
		t.Fatalf("expected version 2 and v2 after failed SetWithOCC, got ver=%d val=%q", cfg.GetVersion(), cfg.Get("sec", "k"))
	}

	if err := strategy.DeleteKeysWithOCC(cfg, map[string][]string{"sec": {"k"}}, 1); !errors.Is(err, network.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict for stale DeleteKeysWithOCC, got %v", err)
	}
	if err := strategy.DeleteKeysWithOCC(cfg, map[string][]string{"sec": {"k"}}, 2); err != nil {
		t.Fatalf("DeleteKeysWithOCC(2) failed: %v", err)
	}
	if cfg.GetVersion() != 3 || cfg.Get("sec", "k") != "" {
		t.Fatalf("expected version 3 and empty key after DeleteKeysWithOCC, got ver=%d val=%q", cfg.GetVersion(), cfg.Get("sec", "k"))
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_EnvironmentFirstBootWithCFAndLS(t *testing.T) {
	emptyDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	_ = os.Chdir(emptyDir)
	defer func() { _ = os.Chdir(oldCwd) }()

	t.Setenv("CONFIG_PATH", "")
	t.Setenv("SHARED_CONFIG_PATH", "")
	t.Setenv("CF_IP", "10.0.0.10")
	t.Setenv("CF_PORT", "3306")
	t.Setenv("LS_IP", "10.0.0.11")
	t.Setenv("LS_PORT", "9020")

	cfg := core.NewDefaultConfig()
	cfg.Logger = &strategyTestLogger{t: t}
	strategy := &CloudStrategy{Profile: "staging", ReadOnly: true}
	defer func() { _ = strategy.Close() }()

	if err := strategy.Load(cfg); err != nil {
		t.Fatalf("expected Environment-First CloudStrategy.Load to succeed without YAML, got: %v", err)
	}

	if addr, err := cfg.GetAddress("config_server"); err != nil || addr != "10.0.0.10:3306" {
		t.Fatalf("expected config_server 10.0.0.10:3306, got %q (err=%v)", addr, err)
	}
	if addr, err := cfg.GetAddress("log_server"); err != nil || addr != "10.0.0.11:9020" {
		t.Fatalf("expected log_server 10.0.0.11:9020, got %q (err=%v)", addr, err)
	}
}

func safesocketClientForTest(addr string, cfg *core.Config) (*network.Client, error) {
	return network.NewClient(addr, cfg)
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_OfflineBootSelfHealsWhenServerComesOnline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "production.yaml")
	prodYAML := fmt.Sprintf(`
common:
  name: "self-healing-service"
  backoff_initial_ms: 50
  backoff_max_ms: 200
capabilities:
  config_server:
    ip: "127.0.0.1"
    port: "%d"
  log_server:
    ip: "127.0.0.1"
    port: "9020"
`, port)
	if err := os.WriteFile(yamlPath, []byte(prodYAML), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_ENV", "true")
	t.Setenv("CONFIG_PATH", yamlPath)

	cfg := core.NewDefaultConfig()
	cfg.Logger = &strategyTestLogger{t: t}
	strategy := &CloudStrategy{Profile: "production", ReadOnly: false}
	defer func() { _ = strategy.Close() }()

	// 1. Boot while config-server is offline: Load must succeed with disconnected Watch() client
	if err := strategy.Load(cfg); err != nil {
		t.Fatalf("expected CloudStrategy.Load to succeed on offline seed YAML, got: %v", err)
	}
	if strategy.GetHandler() == nil {
		t.Fatal("expected CloudStrategy.GetHandler() to be non-nil for OnLiveConfUpdate registration even when server was offline at boot")
	}

	liveUpdateCh := make(chan map[string]map[string]string, 1)
	strategy.GetHandler().SetOnLiveConfUpdate(func(m map[string]map[string]string) {
		select {
		case liveUpdateCh <- m:
		default:
		}
	})

	// 2. Start config-server AFTER service boot and verify automatic GET_SYNC + callback firing
	serverSock, err := safesocket.CreateHybrid("tcp-hello", addr, "", "server", false)
	if err != nil {
		t.Fatalf("failed to create late config-server socket: %v", err)
	}
	defer func() { _ = serverSock.Close() }()

	if err := serverSock.Listen(); err != nil {
		t.Fatalf("failed to listen on late config-server socket: %v", err)
	}

	go func() {
		conn, err := serverSock.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		reqData, err := conn.ReadMessage()
		if err != nil {
			return
		}
		reqMsg := &pb.ConfigMsg{}
		if err := proto.Unmarshal(reqData, reqMsg); err != nil || reqMsg.Command != pb.ConfigMsg_GET_SYNC {
			return
		}

		snap, _ := json.Marshal(map[string]map[string]string{
			"dynamic_feature": {"mode": "recovered"},
		})
		resp, _ := proto.Marshal(&pb.ConfigMsg{
			Command: pb.ConfigMsg_GET_SYNC,
			Payload: snap,
			Version: 7,
		})
		_, _ = conn.Write(resp)
		time.Sleep(200 * time.Millisecond)
	}()

	select {
	case <-liveUpdateCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background Watch() recovery to hydrate LiveConfig")
	}

	if got := cfg.Get("dynamic_feature", "mode"); got != "recovered" {
		t.Fatalf("expected recovered dynamic_feature.mode='recovered', got %q", got)
	}
	if got := cfg.Get("log_server", "port"); got != "9020" {
		t.Fatalf("expected local capability log_server.port='9020' preserved across sync, got %q", got)
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_WildcardIPv4AndBracketedIPv6FilteredFromLiveConfig(t *testing.T) {
	cfg := core.NewDefaultConfig()
	cfg.ReplaceCapabilities(map[string]interface{}{
		"ipv4_wildcard": map[string]interface{}{
			"ip":      "0.0.0.0",
			"grpc_ip": "0.0.0.0",
			"port":    "8080",
		},
		"ipv6_bare": map[string]interface{}{
			"ip":      "::",
			"rest_ip": "::",
			"port":    "8090",
		},
		"ipv6_bracketed": map[string]interface{}{
			"ip":   "[::]",
			"port": "8090",
		},
		"routable_svc": map[string]interface{}{
			"ip":   "127.0.0.1",
			"port": "9090",
		},
	})

	syncCapabilitiesToLiveConfig(cfg)

	if got := cfg.Get("ipv4_wildcard", "ip"); got != "" {
		t.Fatalf("expected 0.0.0.0 to be filtered from LiveConfig, got %q", got)
	}
	if got := cfg.Get("ipv4_wildcard", "grpc_ip"); got != "" {
		t.Fatalf("expected 0.0.0.0 grpc_ip to be filtered from LiveConfig, got %q", got)
	}
	if got := cfg.Get("ipv6_bare", "ip"); got != "" {
		t.Fatalf("expected :: to be filtered from LiveConfig, got %q", got)
	}
	if got := cfg.Get("ipv6_bracketed", "ip"); got != "" {
		t.Fatalf("expected [::] to be filtered from LiveConfig, got %q", got)
	}
	if got := cfg.Get("routable_svc", "ip"); got != "127.0.0.1" {
		t.Fatalf("expected routable IP 127.0.0.1 to sync to LiveConfig, got %q", got)
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_DuplicatePortsFailsFastBeforeContactingServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer func() { _ = ln.Close() }()

	var accepted atomic.Int32
	go func() {
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	yamlPath := filepath.Join(t.TempDir(), "dup.yaml")
	yamlContent := fmt.Sprintf(`
common:
  name: "dup-test"
capabilities:
  config_server:
    ip: "127.0.0.1"
    port: "%d"
  log_server:
    ip: "127.0.0.1"
    port: "19020"
  svc1:
    ip: "[::]"
    port: "8090"
  svc2:
    ip: "[::1]"
    port: "8090"
`, port)
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", yamlPath)

	cfg := core.NewDefaultConfig()
	cfg.Logger = &strategyTestLogger{t: t}
	strategy := &CloudStrategy{Profile: "test", RequireFile: true}
	defer func() { _ = strategy.Close() }()

	loadErr := strategy.Load(cfg)
	if loadErr == nil || !strings.Contains(loadErr.Error(), "duplicate endpoint detected") {
		t.Fatalf("expected duplicate endpoint error on Load, got: %v", loadErr)
	}
	if got := accepted.Load(); got != 0 {
		t.Fatalf("expected 0 TCP connections to config_server before validation fails, got %d", got)
	}
}

// -----------------------------------------------------------------------------

func TestCloudStrategy_RejectsMutationsWhenConnectedButUnsynchronized(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate ephemeral port failed: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	serverSock, err := safesocket.CreateWithConfig("tcp-hello", addr, safesocket.SocketConfig{
		Deadline: 5 * time.Second,
	}, "server", false)
	if err != nil {
		t.Fatalf("create mock server failed: %v", err)
	}
	defer func() { _ = serverSock.Close() }()

	serverReady := make(chan struct{})
	go func() {
		if err := serverSock.Listen(); err != nil {
			return
		}
		close(serverReady)
		conn, aErr := serverSock.Accept()
		if aErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			data, rErr := conn.ReadMessage()
			if rErr != nil {
				return
			}
			msg := &pb.ConfigMsg{}
			if err := proto.Unmarshal(data, msg); err != nil {
				return
			}
			if msg.Command == pb.ConfigMsg_GET_SYNC {
				payload, _ := json.Marshal(map[string]map[string]string{"sec": {"k": "from-server"}})
				resp, _ := proto.Marshal(&pb.ConfigMsg{
					Command:     pb.ConfigMsg_GET_SYNC,
					Payload:     payload,
					Version:     1,
					ServerEpoch: "epoch-cloud-sync",
					RequestId:   msg.RequestId,
				})
				_, _ = conn.Write(resp)
			}
		}
	}()
	<-serverReady

	cfg := core.NewDefaultConfig()
	cfg.Logger = &strategyTestLogger{t: t}
	client, err := network.NewClient(addr, cfg)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	client.RequireSync()

	strategy := &CloudStrategy{Profile: "production", ReadOnly: false, Client: client}
	defer func() { _ = strategy.Close() }()

	// Connected transport, but GET_SYNC has not completed yet -> StateConnected, mutations must be rejected!
	if client.State() != network.StateConnected {
		t.Fatalf("expected StateConnected before GET_SYNC, got %s", client.State())
	}
	outcome, setErr := strategy.SetWithOutcome(cfg, map[string]map[string]string{"sec": {"k": "premature"}}, 0)
	if outcome != core.WriteRejected || !errors.Is(setErr, core.ErrConfigNotSynchronized) {
		t.Fatalf("expected (WriteRejected, ErrConfigNotSynchronized), got (%s, %v)", outcome, setErr)
	}
	if got := cfg.Get("sec", "k"); got != "" {
		t.Fatalf("premature mutation must not modify local state, got %q", got)
	}

	delOutcome, delErr := strategy.DeleteKeysWithOutcome(cfg, map[string][]string{"sec": {"k"}}, 0)
	if delOutcome != core.WriteRejected || !errors.Is(delErr, core.ErrConfigNotSynchronized) {
		t.Fatalf("expected DeleteKeysWithOutcome (WriteRejected, ErrConfigNotSynchronized), got (%s, %v)", delOutcome, delErr)
	}

	if syncErr := strategy.Sync(cfg); !errors.Is(syncErr, core.ErrConfigNotSynchronized) {
		t.Fatalf("expected Sync to return ErrConfigNotSynchronized before initial snapshot, got %v", syncErr)
	}

	// Complete initial snapshot -> client transitions to StateSynchronized
	if _, err := client.GetConfig(); err != nil {
		t.Fatalf("GetConfig failed: %v", err)
	}
	if client.State() != network.StateSynchronized || !client.IsReadyForMutation() {
		t.Fatalf("expected StateSynchronized and ready for mutation after GetConfig, got state=%s", client.State())
	}
}

// -----------------------------------------------------------------------------

type strategyTestLogger struct {
	t *testing.T
}

func (l *strategyTestLogger) Debug(format string, args ...any)   { l.t.Logf("[DEBUG] "+format, args...) }
func (l *strategyTestLogger) Info(format string, args ...any)    { l.t.Logf("[INFO] "+format, args...) }
func (l *strategyTestLogger) Warning(format string, args ...any) { l.t.Logf("[WARN] "+format, args...) }
func (l *strategyTestLogger) Error(format string, args ...any)   { l.t.Logf("[ERROR] "+format, args...) }
func (l *strategyTestLogger) Critical(format string, args ...any) {
	l.t.Logf("[CRIT] "+format, args...)
}
func (l *strategyTestLogger) Logon(format string, args ...any)    {}
func (l *strategyTestLogger) Logout(format string, args ...any)   {}
func (l *strategyTestLogger) Trade(format string, args ...any)    {}
func (l *strategyTestLogger) Schedule(format string, args ...any) {}
func (l *strategyTestLogger) Report(format string, args ...any)   {}
func (l *strategyTestLogger) Stream(format string, args ...any)   {}
