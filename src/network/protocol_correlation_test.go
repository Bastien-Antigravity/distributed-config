package network

// =============================================================================
// ESSENTIAL PROCESS:
// Protocol reliability and adversarial concurrency tests verifying request_id
// correlation, multiplexed single-reader routing, bounded initial sync timeouts,
// immediate disconnect wakeup, stale snapshot rejection, gap recovery, epoch
// transitions across restarts, and bounded Close() drainage.
//
// DATA FLOW:
// 1. Input: Ephemeral safe-socket mock servers injecting delayed ACKs, out-of-order
//    responses, stalls, gaps, disconnects, and server_epoch transitions.
// 2. Logic: Drives real Client RPCs and background Watch() supervisor under -race.
// 3. Output: Assertions guaranteeing deterministic correlation and bounded lifecycles.
//
// KEY PARAMETERS:
// - t: Testing harness handle.
// =============================================================================

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"
	"github.com/Bastien-Antigravity/distributed-config/src/utils"

	safesocket "github.com/Bastien-Antigravity/safe-socket"
	socket_interfaces "github.com/Bastien-Antigravity/safe-socket/src/interfaces"

	"google.golang.org/protobuf/proto"
)

// -----------------------------------------------------------------------------

func startProtoMockServer(t *testing.T, handler func(conn socket_interfaces.TransportConnection)) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	srv, err := safesocket.Create("tcp-hello:mock-config-server", addr, "127.0.0.1", "server", false)
	if err != nil {
		t.Fatalf("create mock server: %v", err)
	}
	if err := srv.Listen(); err != nil {
		t.Fatalf("listen mock server: %v", err)
	}

	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := srv.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c socket_interfaces.TransportConnection) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				handler(c)
			}(conn)
		}
	}()

	stop := func() {
		select {
		case <-stopCh:
		default:
			close(stopCh)
			_ = srv.Close()
		}
		wg.Wait()
	}
	t.Cleanup(stop)
	return addr, stop
}

func newTestClientConfig(name string) *core.Config {
	cfg := core.NewDefaultConfig()
	cfg.Common.Name = name
	cfg.Common.RetryBaseMS = "50"
	cfg.Common.RetryMaxSec = "1"
	cfg.Logger = utils.EnsureSafeLogger(nil)
	return cfg
}

// -----------------------------------------------------------------------------

func TestProtocol_DelayedAckCannotCompleteNextRequest(t *testing.T) {
	reqAReceived := make(chan string, 1)
	releaseReqA := make(chan struct{})
	reqBReceived := make(chan string, 1)

	addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
		var count int
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			req := &pb.ConfigMsg{}
			if err := proto.Unmarshal(raw, req); err != nil {
				return
			}
			count++
			if count == 1 {
				reqID := req.RequestId
				reqAReceived <- reqID
				go func(id string) {
					<-releaseReqA
					ackA, _ := proto.Marshal(&pb.ConfigMsg{
						Command:     pb.ConfigMsg_ACK,
						Version:     1,
						RequestId:   id,
						ServerEpoch: "epoch-1",
					})
					_, _ = conn.Write(ackA)
				}(reqID)
			} else if count == 2 {
				reqBReceived <- req.RequestId
				// Release delayed ACK A first, then delay ACK B slightly.
				close(releaseReqA)
				time.Sleep(120 * time.Millisecond)
				ackB, _ := proto.Marshal(&pb.ConfigMsg{
					Command:     pb.ConfigMsg_ACK,
					Version:     2,
					RequestId:   req.RequestId,
					ServerEpoch: "epoch-1",
				})
				_, _ = conn.Write(ackB)
			}
		}
	})

	cfg := newTestClientConfig("late-ack-client")
	client, err := NewClient(addr, cfg)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Request A times out after 60ms.
	ctxA, cancelA := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelA()
	if _, _, err := client.UpdateConfigMapWithOCCContext(ctxA, map[string]map[string]string{"s": {"k": "A"}}, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected Request A to time out with DeadlineExceeded, got %v", err)
	}
	<-reqAReceived

	// Request B must wait for ACK B (ver=2) and ignore delayed ACK A (ver=1).
	ctxB, cancelB := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelB()
	verB, epochB, err := client.UpdateConfigMapWithOCCContext(ctxB, map[string]map[string]string{"s": {"k": "B"}}, 0)
	if err != nil {
		t.Fatalf("Request B failed: %v", err)
	}
	<-reqBReceived
	if verB != 2 || epochB != "epoch-1" {
		t.Fatalf("expected Request B to receive ACK v2 (epoch-1), got v%d (%q) — delayed ACK A leaked!", verB, epochB)
	}
}

// -----------------------------------------------------------------------------

func TestProtocol_ConcurrentMultiplexedRequestsMatchCallers(t *testing.T) {
	addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
		var reqs []*pb.ConfigMsg
		for len(reqs) < 2 {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			req := &pb.ConfigMsg{}
			if err := proto.Unmarshal(raw, req); err != nil {
				return
			}
			reqs = append(reqs, req)
		}
		// Reply in reverse order (second request first, first request second) with distinct versions.
		for i := len(reqs) - 1; i >= 0; i-- {
			r := reqs[i]
			var payload map[string]map[string]string
			_ = json.Unmarshal(r.Payload, &payload)
			ver := uint64(100)
			if payload["s"]["caller"] == "caller-2" {
				ver = 200
			}
			ack, _ := proto.Marshal(&pb.ConfigMsg{
				Command:     pb.ConfigMsg_ACK,
				Version:     ver,
				RequestId:   r.RequestId,
				ServerEpoch: "epoch-mux",
			})
			_, _ = conn.Write(ack)
		}
	})

	cfg := newTestClientConfig("mux-client")
	client, err := NewClient(addr, cfg)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	var wg sync.WaitGroup
	var ver1, ver2 uint64
	var err1, err2 error

	wg.Add(2)
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ver1, _, err1 = client.UpdateConfigMapWithOCCContext(ctx, map[string]map[string]string{"s": {"caller": "caller-1"}}, 0)
	}()
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ver2, _, err2 = client.UpdateConfigMapWithOCCContext(ctx, map[string]map[string]string{"s": {"caller": "caller-2"}}, 0)
	}()
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("concurrent requests failed: err1=%v err2=%v", err1, err2)
	}
	if ver1 != 100 || ver2 != 200 {
		t.Fatalf("mismatched responses: expected ver1=100 ver2=200, got ver1=%d ver2=%d", ver1, ver2)
	}
}

// -----------------------------------------------------------------------------

func TestProtocol_InitialSyncTimeoutAndDisconnectWakeup(t *testing.T) {
	t.Run("InitialSyncTimesOutWhenServerStalls", func(t *testing.T) {
		addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
			// Accept handshake and read GET_SYNC, then stall indefinitely without replying.
			_, _ = conn.ReadMessage()
			time.Sleep(2 * time.Second)
		})

		cfg := newTestClientConfig("timeout-client")
		client, err := NewClient(addr, cfg)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		defer func() { _ = client.Close() }()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()
		_, err = client.GetConfigContext(ctx)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
		if elapsed > 750*time.Millisecond {
			t.Fatalf("initial sync exceeded timeout bound: %v", elapsed)
		}
	})

	t.Run("DisconnectDuringInitialSyncReleasesCallerImmediately", func(t *testing.T) {
		addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
			_, _ = conn.ReadMessage()
			// Close connection immediately without sending a response.
			_ = conn.Close()
		})

		cfg := newTestClientConfig("disconnect-client")
		client, err := NewClient(addr, cfg)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		defer func() { _ = client.Close() }()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err = client.GetConfigContext(ctx)
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected disconnect error during initial sync")
		}
		if elapsed > 1*time.Second {
			t.Fatalf("disconnect took too long to wake caller: %v", elapsed)
		}
	})
}

// -----------------------------------------------------------------------------

func TestProtocol_StaleSnapshotGapRecoveryEpochRestartAndClose(t *testing.T) {
	t.Run("StaleSnapshotDoesNotOverwriteOrReportFalseSync", func(t *testing.T) {
		var attempts atomic.Int32
		addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
			for {
				raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				req := &pb.ConfigMsg{}
				if err := proto.Unmarshal(raw, req); err != nil {
					return
				}
				n := attempts.Add(1)
				ver := uint64(5) // stale compared to client's v10
				val := "stale-v5"
				if n >= 2 {
					ver = 12
					val = "fresh-v12"
				}
				snap, _ := json.Marshal(map[string]map[string]string{"svc": {"k": val}})
				resp, _ := proto.Marshal(&pb.ConfigMsg{
					Command:     req.Command,
					Payload:     snap,
					Version:     ver,
					RequestId:   req.RequestId,
					ServerEpoch: "epoch-A",
				})
				_, _ = conn.Write(resp)
			}
		})

		cfg := newTestClientConfig("stale-snap-client")
		_ = cfg.ReplaceRemoteSnapshot(map[string]map[string]string{"svc": {"k": "v10"}}, "epoch-A", 10)
		client, err := NewClient(addr, cfg)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		defer func() { _ = client.Close() }()

		// Client automatically retries once on ErrStaleSnapshot and applies fresh v12.
		if _, err := client.GetConfig(); err != nil {
			t.Fatalf("GetConfig retry after stale snapshot failed: %v", err)
		}
		if cfg.Get("svc", "k") != "fresh-v12" || cfg.GetVersion() != 12 {
			t.Fatalf("expected fresh-v12 (v12), got %q (v%d)", cfg.Get("svc", "k"), cfg.GetVersion())
		}
	})

	t.Run("BroadcastRevisionGapRequestsFullSnapshot", func(t *testing.T) {
		fullRefreshRequested := make(chan struct{}, 1)
		addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
			// Initial GET_SYNC at v1
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			req := &pb.ConfigMsg{}
			_ = proto.Unmarshal(raw, req)
			snap1, _ := json.Marshal(map[string]map[string]string{"svc": {"a": "1"}})
			resp1, _ := proto.Marshal(&pb.ConfigMsg{
				Command:     pb.ConfigMsg_GET_SYNC,
				Payload:     snap1,
				Version:     1,
				RequestId:   req.RequestId,
				ServerEpoch: "epoch-gap",
			})
			_, _ = conn.Write(resp1)

			// Push gapped broadcast v3 (skipping v2)
			delta3, _ := json.Marshal(map[string]map[string]string{"svc": {"c": "3"}})
			b3, _ := proto.Marshal(&pb.ConfigMsg{
				Command:     pb.ConfigMsg_BROADCAST_SYNC,
				Payload:     delta3,
				Version:     3,
				ServerEpoch: "epoch-gap",
			})
			_, _ = conn.Write(b3)

			// Expect client to automatically request FULL_REFRESH
			raw2, err := conn.ReadMessage()
			if err != nil {
				return
			}
			req2 := &pb.ConfigMsg{}
			_ = proto.Unmarshal(raw2, req2)
			if req2.Command == pb.ConfigMsg_FULL_REFRESH {
				select {
				case fullRefreshRequested <- struct{}{}:
				default:
				}
				snap3, _ := json.Marshal(map[string]map[string]string{"svc": {"a": "1", "b": "2", "c": "3"}})
				resp3, _ := proto.Marshal(&pb.ConfigMsg{
					Command:     pb.ConfigMsg_FULL_REFRESH,
					Payload:     snap3,
					Version:     3,
					RequestId:   req2.RequestId,
					ServerEpoch: "epoch-gap",
				})
				_, _ = conn.Write(resp3)
			}
		})

		cfg := newTestClientConfig("gap-client")
		client, err := NewClient(addr, cfg)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		defer func() { _ = client.Close() }()

		if _, err := client.GetConfig(); err != nil {
			t.Fatalf("initial GetConfig failed: %v", err)
		}

		select {
		case <-fullRefreshRequested:
		case <-time.After(2 * time.Second):
			t.Fatal("expected client to trigger FULL_REFRESH on revision gap")
		}

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cfg.Get("svc", "b") == "2" && cfg.Get("svc", "c") == "3" && cfg.GetVersion() == 3 {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("expected full snapshot with a=1,b=2,c=3 at v3, got b=%q c=%q ver=%d", cfg.Get("svc", "b"), cfg.Get("svc", "c"), cfg.GetVersion())
	})

	t.Run("ReconnectAfterServerRestartAdoptsNewEpoch", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("allocate port: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		serveEpoch := func(epoch string, ver uint64, val string) func() {
			srv, err := safesocket.Create("tcp-hello:epoch-srv", addr, "127.0.0.1", "server", false)
			if err != nil {
				t.Fatalf("create server (%s): %v", epoch, err)
			}
			if err := srv.Listen(); err != nil {
				t.Fatalf("listen server (%s): %v", epoch, err)
			}
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					conn, err := srv.Accept()
					if err != nil {
						return
					}
					wg.Add(1)
					go func(c socket_interfaces.TransportConnection) {
						defer wg.Done()
						defer func() { _ = c.Close() }()
						for {
							raw, err := c.ReadMessage()
							if err != nil {
								return
							}
							req := &pb.ConfigMsg{}
							if err := proto.Unmarshal(raw, req); err != nil {
								return
							}
							snap, _ := json.Marshal(map[string]map[string]string{"svc": {"val": val}})
							resp, _ := proto.Marshal(&pb.ConfigMsg{
								Command:     req.Command,
								Payload:     snap,
								Version:     ver,
								RequestId:   req.RequestId,
								ServerEpoch: epoch,
							})
							_, _ = c.Write(resp)
						}
					}(conn)
				}
			}()
			return func() {
				_ = srv.Close()
				wg.Wait()
			}
		}

		stop1 := serveEpoch("epoch-1", 15, "before-restart")
		cfg := newTestClientConfig("restart-client")
		client, err := NewClient(addr, cfg)
		if err != nil {
			stop1()
			t.Fatalf("NewClient failed: %v", err)
		}
		defer func() { _ = client.Close() }()

		if _, err := client.GetConfig(); err != nil {
			stop1()
			t.Fatalf("initial GetConfig failed: %v", err)
		}
		if cfg.GetServerEpoch() != "epoch-1" || cfg.GetVersion() != 15 {
			stop1()
			t.Fatalf("expected epoch-1 v15, got %q v%d", cfg.GetServerEpoch(), cfg.GetVersion())
		}

		client.Watch()
		stop1()
		time.Sleep(100 * time.Millisecond)

		stop2 := serveEpoch("epoch-2", 2, "after-restart")
		defer stop2()

		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if cfg.GetServerEpoch() == "epoch-2" && cfg.GetVersion() == 2 && cfg.Get("svc", "val") == "after-restart" {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("expected client to adopt epoch-2 v2 after restart, got epoch=%q ver=%d val=%q",
			cfg.GetServerEpoch(), cfg.GetVersion(), cfg.Get("svc", "val"))
	})

	t.Run("CloseDuringPendingRequestCompletesBounded", func(t *testing.T) {
		addr, _ := startProtoMockServer(t, func(conn socket_interfaces.TransportConnection) {
			_, _ = conn.ReadMessage()
			time.Sleep(5 * time.Second)
		})

		cfg := newTestClientConfig("close-pending-client")
		client, err := NewClient(addr, cfg)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		client.Watch()

		errCh := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _, reqErr := client.UpdateConfigMapWithOCCContext(ctx, map[string]map[string]string{"s": {"k": "v"}}, 0)
			errCh <- reqErr
		}()

		time.Sleep(50 * time.Millisecond)
		start := time.Now()
		_ = client.Close()
		closeElapsed := time.Since(start)

		if closeElapsed > 500*time.Millisecond {
			t.Fatalf("Close() during pending request took too long: %v", closeElapsed)
		}
		select {
		case reqErr := <-errCh:
			if reqErr == nil {
				t.Fatal("expected pending request to fail when client closed")
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("pending request was not unblocked by Close()")
		}
	})

	t.Run("RequestTimeoutConfiguredFromCommonConfig", func(t *testing.T) {
		cfg := core.NewDefaultConfig()
		cfg.Common.RequestTimeoutMS = "1750"
		client := NewDisconnectedClient("127.0.0.2:19306", cfg)
		defer func() { _ = client.Close() }()

		if client.RequestTimeout != 1750*time.Millisecond {
			t.Fatalf("expected RequestTimeout=1750ms from CommonConfig, got %v", client.RequestTimeout)
		}
	})
}
