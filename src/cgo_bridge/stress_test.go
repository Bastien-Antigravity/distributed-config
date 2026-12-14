package cgo_bridge

// =============================================================================
// ESSENTIAL PROCESS:
// High-concurrency stress test suite verifying thread-safety and race-free
// operation of concurrent session creation, reads, writes, and deletions.
//
// DATA FLOW:
// 1. Input: 50 concurrent goroutines performing 100 iterations of session lifecycle actions.
// 2. Logic: Exercises FacadeMu under high contention with concurrent Get/Set/Close.
// 3. Output: Validates zero data races and absence of use-after-free panic conditions.
//
// KEY PARAMETERS:
// - numGoroutines: Concurrency level (50).
// - iterations: Repetitions per goroutine (100).
// =============================================================================

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	safesocket "github.com/Bastien-Antigravity/safe-socket"

	"google.golang.org/protobuf/proto"
)

// -----------------------------------------------------------------------------

func TestCGOBridge_StressRace(t *testing.T) {
	// Stress test for concurrent New, Get, Set, and Close.
	// This should be run with -race flag.
	tempDir := t.TempDir()
	fixturePath := filepath.Join(tempDir, "stress_standalone.yaml")
	fixture := `
common:
  name: "stress-test"
capabilities:
  log_server:
    ip: "127.0.0.1"
    port: "9020"
  config_server:
    ip: "127.0.0.1"
    port: "3306"
`
	if err := os.WriteFile(fixturePath, []byte(fixture), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", fixturePath)

	const numGoroutines = 50
	const iterations = 100
	var wg sync.WaitGroup

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				// 1. Create a new handle using standalone to test handle lifecycle without network noise
				handle := New("standalone")
				if handle == 0 {
					continue
				}

				// 2. Perform concurrent operations on this handle
				var innerWg sync.WaitGroup
				innerWg.Add(3)

				// Getter
				go func() {
					defer innerWg.Done()
					for k := 0; k < 10; k++ {
						_ = Get(handle, "section", "key")
						time.Sleep(1 * time.Microsecond)
					}
				}()

				// Setter
				go func() {
					defer innerWg.Done()
					for k := 0; k < 10; k++ {
						_ = Set(handle, "section", "key", fmt.Sprintf("val-%d", k))
						time.Sleep(1 * time.Microsecond)
					}
				}()

				// Closer (triggered after a short delay)
				go func() {
					defer innerWg.Done()
					time.Sleep(5 * time.Microsecond)
					Close(handle)
				}()

				innerWg.Wait()
			}
		}(i)
	}

	wg.Wait()
}

// -----------------------------------------------------------------------------

func TestCGOBridge_ConcurrentNetworkAndCloseNoHoLBlocking(t *testing.T) {
	// Start a mock config-server that answers GET_SYNC immediately and stalls PUT_SYNC so
	// handleA stays blocked on a network write while handleB serves hot-path Get() reads.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback TCP listen unavailable: %v", err)
	}
	addr := ln.Addr().String()
	host, port, _ := net.SplitHostPort(addr)
	_ = ln.Close()

	srv, err := safesocket.Create("tcp-hello:ffi-stall-server", addr, "127.0.0.1", "server", false)
	if err != nil {
		t.Fatalf("create mock server: %v", err)
	}
	if err := srv.Listen(); err != nil {
		t.Fatalf("listen mock server: %v", err)
	}
	defer func() { _ = srv.Close() }()

	putStalled := make(chan struct{}, 1)
	go func() {
		conn, err := srv.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			req := &pb.ConfigMsg{}
			if err := proto.Unmarshal(raw, req); err != nil {
				return
			}
			if req.Command == pb.ConfigMsg_GET_SYNC {
				snap, _ := json.Marshal(map[string]map[string]string{"app": {"mode": "ready"}})
				resp, _ := proto.Marshal(&pb.ConfigMsg{
					Command:     pb.ConfigMsg_GET_SYNC,
					Payload:     snap,
					Version:     1,
					RequestId:   req.RequestId,
					ServerEpoch: "ffi-epoch",
				})
				_, _ = conn.Write(resp)
			} else if req.Command == pb.ConfigMsg_PUT_SYNC {
				var parsed map[string]map[string]string
				_ = json.Unmarshal(req.Payload, &parsed)
				if _, isSlow := parsed["slow"]; !isSlow {
					// Acknowledge initial boot Sync() immediately so NewE completes cleanly.
					ack, _ := proto.Marshal(&pb.ConfigMsg{
						Command:     pb.ConfigMsg_ACK,
						Version:     2,
						RequestId:   req.RequestId,
						ServerEpoch: "ffi-epoch",
					})
					_, _ = conn.Write(ack)
					continue
				}
				select {
				case putStalled <- struct{}{}:
				default:
				}
				// Stall until client closes.
				time.Sleep(5 * time.Second)
				return
			}
		}
	}()

	tempDir := t.TempDir()
	prodYAML := filepath.Join(tempDir, "ffi_prod.yaml")
	fixture := fmt.Sprintf(`
common:
  name: "ffi-net-test"
capabilities:
  log_server:
    ip: "127.0.0.1"
    port: "9020"
  config_server:
    ip: "%s"
    port: "%s"
`, host, port)
	if err := os.WriteFile(prodYAML, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", prodYAML)
	t.Setenv("DOCKER_ENV", "true")

	handleA, err := NewE("production")
	if err != nil || handleA == 0 {
		t.Fatalf("NewE(production) failed: handle=%d err=%v", handleA, err)
	}
	handleB, err := NewE("standalone")
	if err != nil || handleB == 0 {
		Close(handleA)
		t.Fatalf("NewE(standalone) failed: handle=%d err=%v", handleB, err)
	}
	defer Close(handleB)

	if err := Set(handleB, "fast", "k", "v"); err != nil {
		Close(handleA)
		t.Fatalf("Set(handleB) failed: %v", err)
	}

	// Start a stalling network Set on handleA.
	setADone := make(chan error, 1)
	go func() {
		setADone <- Set(handleA, "slow", "k", "v")
	}()

	select {
	case <-putStalled:
	case <-time.After(2 * time.Second):
		Close(handleA)
		t.Fatal("timed out waiting for handleA PUT_SYNC to reach server")
	}

	// Verify handleB hot-path Get() stays completely unblocked even while handleA is waiting on network
	// and while Close(handleA) executes concurrently.
	closeDone := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		Close(handleA)
		closeDone <- time.Since(start)
	}()

	startGet := time.Now()
	if got := Get(handleB, "fast", "k"); got != "v" {
		t.Fatalf("expected handleB fast.k='v', got %q", got)
	}
	if getElapsed := time.Since(startGet); getElapsed > 100*time.Millisecond {
		t.Fatalf("handleB Get() was head-of-line blocked by handleA Close/Set: %v", getElapsed)
	}

	select {
	case closeElapsed := <-closeDone:
		if closeElapsed > 1*time.Second {
			t.Fatalf("Close(handleA) failed to cancel pending network op in bounded time: %v", closeElapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close(handleA) deadlocked waiting for pending network Set")
	}

	select {
	case errA := <-setADone:
		if errA == nil {
			t.Fatal("expected cancelled handleA Set to return error")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("handleA Set goroutine did not exit after Close(handleA)")
	}
}
