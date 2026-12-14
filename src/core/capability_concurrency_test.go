package core

// =============================================================================
// ESSENTIAL PROCESS:
// Concurrency and invariant test suite validating lock-free atomic capability
// snapshot reads against concurrent snapshot replacements, and atomic RuntimeSnapshot
// epoch/revision transitions.
//
// DATA FLOW:
// 1. Input: High-concurrency goroutine readers and writers plus epoch/revision frames.
// 2. Logic: Exercises ResolveCapability, GetAddress, LookupCapabilityMap, ReplaceCapabilities,
//    MergeCapabilities, ReplaceRemoteSnapshot, and ApplyRemoteDelta under -race.
// 3. Output: Assertions guaranteeing race-free isolation and monotonic state consistency.
//
// KEY PARAMETERS:
// - t: Testing harness handle.
// =============================================================================

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// -----------------------------------------------------------------------------

func TestCapabilitySnapshot_ConcurrentAccess(t *testing.T) {
	cfg := NewDefaultConfig()
	cfg.ReplaceCapabilities(map[string]interface{}{
		"log_server": map[string]interface{}{
			"ip":   "127.0.0.1",
			"port": "9020",
			"nested": map[string]interface{}{
				"tier": "core",
			},
		},
	})

	// Detached snapshot guarantee: mutating returned map must not alter internal state.
	snap := cfg.CapabilitiesSnapshot()
	snap["log_server"].(map[string]interface{})["port"] = "9999"
	snap["log_server"].(map[string]interface{})["nested"].(map[string]interface{})["tier"] = "mutated"
	if addr, err := cfg.GetAddress("log_server"); err != nil || addr != "127.0.0.1:9020" {
		t.Fatalf("expected internal capability snapshot to stay 127.0.0.1:9020, got %q (err=%v)", addr, err)
	}
	if capMap, ok := cfg.LookupCapabilityMap("log_server"); !ok || capMap["nested"].(map[string]interface{})["tier"] != "core" {
		t.Fatalf("expected nested map in capability snapshot to remain immutable, got %+v", capMap)
	}

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_, _ = cfg.ResolveCapability("log_server")
				_, _ = cfg.GetAddress("log_server")
				_, _ = cfg.LookupCapabilityMap("log_server")
				_ = cfg.CapabilityNames()

				if id%4 == 0 {
					cfg.ReplaceCapabilities(map[string]interface{}{
						"log_server": map[string]interface{}{
							"ip":   "127.0.0.1",
							"port": fmt.Sprintf("%d", 9000+j),
						},
					})
				} else if id%4 == 1 && j%10 == 0 {
					cfg.MergeCapabilities(map[string]interface{}{
						"config_server": map[string]interface{}{
							"ip":   "127.0.0.1",
							"port": fmt.Sprintf("%d", 3300+(j%50)),
						},
					})
				}
			}
		}(i)
	}
	wg.Wait()
}

// -----------------------------------------------------------------------------

func TestRuntimeSnapshot_AtomicEpochAndRevision(t *testing.T) {
	cfg := NewDefaultConfig()

	// 1. Establish baseline snapshot at epoch-A, version 10.
	if err := cfg.ReplaceRemoteSnapshot(map[string]map[string]string{"svc": {"port": "8000"}}, "epoch-A", 10); err != nil {
		t.Fatalf("ReplaceRemoteSnapshot(epoch-A, 10) failed: %v", err)
	}
	rt := cfg.GetRuntimeSnapshot()
	if rt.ServerEpoch != "epoch-A" || rt.Version != 10 || rt.Sections["svc"]["port"] != "8000" {
		t.Fatalf("unexpected initial runtime snapshot: %+v", rt)
	}

	// 2. Same epoch older snapshot (v9) is rejected without overwriting v10.
	if err := cfg.ReplaceRemoteSnapshot(map[string]map[string]string{"svc": {"port": "7000"}}, "epoch-A", 9); !errors.Is(err, ErrStaleSnapshot) {
		t.Fatalf("expected ErrStaleSnapshot for v9 < v10 in epoch-A, got %v", err)
	}
	if cfg.Get("svc", "port") != "8000" || cfg.GetVersion() != 10 {
		t.Fatalf("stale snapshot mutated runtime state: port=%q ver=%d", cfg.Get("svc", "port"), cfg.GetVersion())
	}

	// 3. Exact next delta (v11) applies cleanly.
	if _, applied, err := cfg.ApplyRemoteDelta(map[string]map[string]string{"svc": {"port": "8001"}}, "epoch-A", 11, 0); err != nil || !applied {
		t.Fatalf("expected v11 delta to apply, got applied=%v err=%v", applied, err)
	}
	if cfg.Get("svc", "port") != "8001" || cfg.GetVersion() != 11 {
		t.Fatalf("expected port=8001 ver=11, got port=%q ver=%d", cfg.Get("svc", "port"), cfg.GetVersion())
	}

	// 4. Version gap (v13 when at v11) must NOT apply partial delta and must report expected=12.
	expected, applied, err := cfg.ApplyRemoteDelta(map[string]map[string]string{"svc": {"port": "8003"}}, "epoch-A", 13, 0)
	if !errors.Is(err, ErrVersionGap) || applied || expected != 12 {
		t.Fatalf("expected (12, false, ErrVersionGap), got (%d, %v, %v)", expected, applied, err)
	}
	if cfg.Get("svc", "port") != "8001" || cfg.GetVersion() != 11 {
		t.Fatalf("version gap must not mutate state: port=%q ver=%d", cfg.Get("svc", "port"), cfg.GetVersion())
	}

	// 5. Delta from a new server epoch (epoch-B) must be rejected with ErrEpochMismatch until full snapshot.
	if _, applied, err := cfg.ApplyRemoteDelta(map[string]map[string]string{"svc": {"port": "9000"}}, "epoch-B", 2, 0); !errors.Is(err, ErrEpochMismatch) || applied {
		t.Fatalf("expected ErrEpochMismatch for cross-epoch delta, got applied=%v err=%v", applied, err)
	}

	// 6. Full snapshot from new server epoch (epoch-B, lower revision 2) replaces baseline atomically.
	if err := cfg.ReplaceRemoteSnapshot(map[string]map[string]string{"svc": {"port": "9002"}}, "epoch-B", 2); err != nil {
		t.Fatalf("ReplaceRemoteSnapshot(epoch-B, 2) failed: %v", err)
	}
	if cfg.GetServerEpoch() != "epoch-B" || cfg.GetVersion() != 2 || cfg.Get("svc", "port") != "9002" {
		t.Fatalf("expected epoch-B ver=2 port=9002, got epoch=%q ver=%d port=%q", cfg.GetServerEpoch(), cfg.GetVersion(), cfg.Get("svc", "port"))
	}

	// 7. ApplyCommittedMutation must not overwrite newer version already applied from FIFO broadcast.
	cfg.ApplyCommittedMutation(map[string]map[string]string{"svc": {"port": "stale-from-ack"}}, "epoch-B", 2)
	if cfg.Get("svc", "port") != "9002" {
		t.Fatalf("ApplyCommittedMutation overwrote already-applied version 2: got %q", cfg.Get("svc", "port"))
	}
}
