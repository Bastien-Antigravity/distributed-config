package network

// =============================================================================
// ESSENTIAL PROCESS:
// Integration test suite validating safe-socket client resilience, server restart
// recovery, and automatic exponential backoff reconnection behavior.
//
// DATA FLOW:
// 1. Input: Ephemeral TCP server lifecycles simulating socket dropouts and restarts.
// 2. Logic: Launches client, terminates server, restarts server, and verifies reconnection.
// 3. Output: Test assertion results verifying automatic client recovery.
//
// KEY PARAMETERS:
// - t: Standard testing harness handle.
// =============================================================================

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/utils"
	safesocket "github.com/Bastien-Antigravity/safe-socket"
)

// -----------------------------------------------------------------------------

func TestNetworkResilience_Reconnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to allocate ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	server1, err := safesocket.Create("tcp-hello:server", addr, "127.0.0.1", "server", false)
	if err != nil {
		t.Fatalf("Failed to create server: %v", err)
	}

	// Use a channel to control server lifecycle
	serverStop1 := make(chan struct{})
	serverReady1 := make(chan struct{})
	go func() {
		<-serverStop1
		_ = server1.Close()
	}()
	go func() {
		if err := server1.Listen(); err != nil {
			fmt.Printf("Server Listen Error: %v\n", err)
			return
		}
		close(serverReady1)

		for {
			conn, err := server1.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				for {
					_, err := conn.ReadMessage()
					if err != nil {
						return
					}
				}
			}()
		}
	}()

	// Wait for server to be ready
	select {
	case <-serverReady1:
		// OK
	case <-time.After(2 * time.Second):
		t.Fatalf("Server failed to start in time")
	}

	// 2. Setup Client
	cfg := &core.Config{}
	cfg.Common.Name = "test-client"
	cfg.Logger = utils.EnsureSafeLogger(nil)
	client, err := NewClient(addr, cfg)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer func() { _ = client.Close() }()

	client.Watch()
	time.Sleep(200 * time.Millisecond)

	// 3. Kill Server
	fmt.Println("Killing server...")
	close(serverStop1)
	time.Sleep(1 * time.Second)

	// 4. Restart Server
	fmt.Println("Restarting server...")
	serverStop2 := make(chan struct{})
	serverReady2 := make(chan struct{})
	newServer, err := safesocket.Create("tcp-hello:server", addr, "127.0.0.1", "server", false)
	if err != nil {
		t.Fatalf("Failed to create new server: %v", err)
	}

	go func() {
		<-serverStop2
		_ = newServer.Close()
	}()
	go func() {
		if err := newServer.Listen(); err != nil {
			return
		}
		close(serverReady2)
		for {
			conn, err := newServer.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				for {
					_, err := conn.ReadMessage()
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	<-serverReady2
	defer close(serverStop2)

	// 5. Wait for Client to reconnect
	reconnected := false
	for i := 0; i < 20; i++ {
		if client.IsConnected() {
			reconnected = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	if !reconnected {
		t.Errorf("Client failed to reconnect after server restart")
	}
}

// -----------------------------------------------------------------------------

type netCaptureLogger struct {
	mu      sync.Mutex
	levels  []string
	entries []string
}

func (l *netCaptureLogger) log(level, format string, args ...any) {
	l.mu.Lock()
	l.levels = append(l.levels, level)
	l.entries = append(l.entries, level+":"+fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *netCaptureLogger) Debug(f string, a ...any)    { l.log("DEBUG", f, a...) }
func (l *netCaptureLogger) Stream(f string, a ...any)   { l.log("STREAM", f, a...) }
func (l *netCaptureLogger) Info(f string, a ...any)     { l.log("INFO", f, a...) }
func (l *netCaptureLogger) Logon(f string, a ...any)    { l.log("LOGON", f, a...) }
func (l *netCaptureLogger) Logout(f string, a ...any)   { l.log("LOGOUT", f, a...) }
func (l *netCaptureLogger) Trade(f string, a ...any)    { l.log("TRADE", f, a...) }
func (l *netCaptureLogger) Schedule(f string, a ...any) { l.log("SCHEDULE", f, a...) }
func (l *netCaptureLogger) Report(f string, a ...any)   { l.log("REPORT", f, a...) }
func (l *netCaptureLogger) Warning(f string, a ...any)  { l.log("WARNING", f, a...) }
func (l *netCaptureLogger) Error(f string, a ...any)    { l.log("ERROR", f, a...) }
func (l *netCaptureLogger) Critical(f string, a ...any) { l.log("CRITICAL", f, a...) }

func TestNetworkClient_EmptyPublicIPVerbatim_LoggerPropagationAndThrottledReconnectWarnings(t *testing.T) {
	// 1. Verify empty Common.PublicIP is passed verbatim (NOT hardcoded to "127.0.0.1")
	//    and safe-socket lifecycle logs propagate through cfg.GetLogger().
	srv, err := safesocket.CreateServerWithConfig("auto-hello:mock-cs", "127.0.0.1:0", safesocket.SocketConfig{
		TLSMode: "auto",
	}, true)
	if err != nil {
		t.Fatalf("create server failed: %v", err)
	}
	addr, err := srv.GetAddr()
	if err != nil {
		_ = srv.Close()
		t.Fatalf("GetAddr failed: %v", err)
	}

	gotPublicIPCh := make(chan string, 1)
	go func() {
		conn, aErr := srv.Accept()
		if aErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if id := safesocket.GetIdentity(conn); id != nil {
			pub, _ := id.FromPublicIP()
			gotPublicIPCh <- pub
		} else {
			gotPublicIPCh <- "<missing>"
		}
		time.Sleep(100 * time.Millisecond)
	}()

	cfg := core.NewDefaultConfig()
	cfg.Common.Name = "verbatim-pubip-client"
	cfg.Common.PublicIP = "" // Explicitly empty: must NOT become "127.0.0.1"
	capLog := &netCaptureLogger{}
	cfg.SetLogger(capLog)

	cli, err := NewClient(addr, cfg)
	if err != nil {
		_ = srv.Close()
		t.Fatalf("NewClient failed: %v", err)
	}

	select {
	case gotPub := <-gotPublicIPCh:
		if gotPub != "" {
			_ = cli.Close()
			_ = srv.Close()
			t.Fatalf("expected empty FromPublicIP verbatim, got %q (hardcoded fallback leak)", gotPub)
		}
	case <-time.After(2 * time.Second):
		_ = cli.Close()
		_ = srv.Close()
		t.Fatal("timed out waiting for server handshake identity")
	}

	_ = cli.Close()
	_ = srv.Close()

	capLog.mu.Lock()
	joined := strings.Join(capLog.entries, "\n")
	capLog.mu.Unlock()
	if !strings.Contains(joined, "LOGON:Client: Connected to config-server") {
		t.Fatalf("expected LOGON event from distributed-config client, got:\n%s", joined)
	}

	// 2. Verify Watch() emits throttled WARNING (1 warning, zero INFO spam) during sustained outage
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ephemeral listen failed: %v", err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	outageCfg := core.NewDefaultConfig()
	outageCfg.Common.Name = "outage-throttle-client"
	outageCfg.Common.RetryBaseMS = "25"
	outageCfg.Common.RetryMaxSec = "1"
	outageLog := &netCaptureLogger{}
	outageCfg.SetLogger(outageLog)

	offlineCli := NewDisconnectedClient(deadAddr, outageCfg)
	offlineCli.Watch()
	time.Sleep(300 * time.Millisecond)
	_ = offlineCli.Close()

	outageLog.mu.Lock()
	warnCount := 0
	infoStormCount := 0
	for _, entry := range outageLog.entries {
		if strings.HasPrefix(entry, "WARNING:Client: Config server at") {
			warnCount++
		}
		if strings.HasPrefix(entry, "INFO:Client: Connection lost") {
			infoStormCount++
		}
	}
	allEntries := strings.Join(outageLog.entries, "\n")
	outageLog.mu.Unlock()

	if warnCount != 1 {
		t.Fatalf("expected exactly 1 rate-limited WARNING during 300ms outage, got %d:\n%s", warnCount, allEntries)
	}
	if infoStormCount != 0 {
		t.Fatalf("expected 0 unthrottled INFO reconnect messages, got %d:\n%s", infoStormCount, allEntries)
	}
}
