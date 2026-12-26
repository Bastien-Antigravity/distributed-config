package facade

// =============================================================================
// ESSENTIAL PROCESS:
// Unit test suite verifying facade initialization, multi-profile loading, and
// local callback execution upon SetSingle mutations.
//
// DATA FLOW:
// 1. Input: Profile names ("standalone", "test", "staging", "production").
// 2. Logic: Initializes facade for each profile and validates callback triggers.
// 3. Output: Test assertion results verifying strict eventing and value retention.
//
// KEY PARAMETERS:
// - t: Testing context handle.
// =============================================================================

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
)

// -----------------------------------------------------------------------------

func writeTempConfigFixture(t *testing.T) {
	t.Helper()
	closedPort := 59999
	if ln, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		closedPort = ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
	}
	tempDir := t.TempDir()
	fixturePath := filepath.Join(tempDir, "facade_test.yaml")
	fixture := fmt.Sprintf(`
common:
  name: "facade-test"
capabilities:
  log_server:
    ip: "127.0.0.1"
    port: "9020"
  config_server:
    ip: "127.0.0.1"
    port: "%d"
`, closedPort)
	if err := os.WriteFile(fixturePath, []byte(fixture), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", fixturePath)
	t.Setenv("DOCKER_ENV", "true")
}

// -----------------------------------------------------------------------------

func TestNewConfig(t *testing.T) {
	writeTempConfigFixture(t)
	profiles := []string{"standalone", "test", "staging", "production"}

	for _, profile := range profiles {
		t.Run("Profile-"+profile, func(t *testing.T) {
			cfg := NewConfig(profile)
			if cfg == nil {
				t.Fatalf("NewConfig(%s) returned nil", profile)
			}
			defer func() { _ = cfg.Close() }()
			if cfg.Config == nil {
				t.Fatalf("NewConfig(%s).Config is nil", profile)
			}

			// Test callback registration & local trigger via SetSingle
			var triggered atomic.Bool
			var mu sync.Mutex
			var capturedUpdates map[string]map[string]string
			cfg.OnLiveConfUpdate(func(updates map[string]map[string]string) {
				mu.Lock()
				capturedUpdates = updates
				mu.Unlock()
				triggered.Store(true)
			})

			setErr := cfg.SetSingle("TEST_SECTION", "TEST_KEY", "TEST_VAL")

			if cfg.strategy != nil {
				expectTrigger := profile == "standalone" || profile == "staging"

				if expectTrigger {
					if setErr != nil {
						t.Errorf("NewConfig(%s): SetSingle failed unexpectedly: %v", profile, setErr)
					}
					if !triggered.Load() {
						t.Errorf("NewConfig(%s): SetSingle should have triggered the local callback", profile)
					}
					mu.Lock()
					gotVal := capturedUpdates["TEST_SECTION"]["TEST_KEY"]
					mu.Unlock()
					if gotVal != "TEST_VAL" {
						t.Errorf("NewConfig(%s): Callback captured wrong value: %v", profile, gotVal)
					}
					if cfg.Get("TEST_SECTION", "TEST_KEY") != "TEST_VAL" {
						t.Errorf("NewConfig(%s): Get should return values set via SetSingle", profile)
					}
				} else {
					// Offline production/test profiles must reject distributed writes without silent local mutation.
					if !errors.Is(setErr, core.ErrConfigServerOffline) {
						t.Errorf("NewConfig(%s): expected ErrConfigServerOffline when server is offline, got %v", profile, setErr)
					}
					if triggered.Load() {
						t.Errorf("NewConfig(%s): SetSingle should NOT have triggered the local callback when offline", profile)
					}
					if cfg.Get("TEST_SECTION", "TEST_KEY") != "" {
						t.Errorf("NewConfig(%s): offline SetSingle must not silently mutate local state, got %q", profile, cfg.Get("TEST_SECTION", "TEST_KEY"))
					}
					outcome, localErr := cfg.SetLocalOnly(map[string]map[string]string{
						"TEST_SECTION": {"TEST_KEY": "LOCAL_OVERRIDE"},
					})
					if localErr != nil || outcome != core.WriteLocalOnly {
						t.Errorf("NewConfig(%s): SetLocalOnly failed: outcome=%v err=%v", profile, outcome, localErr)
					}
					if cfg.Get("TEST_SECTION", "TEST_KEY") != "LOCAL_OVERRIDE" {
						t.Errorf("NewConfig(%s): SetLocalOnly did not apply local value", profile)
					}
				}
			}
		})
	}
}

// -----------------------------------------------------------------------------

func TestFacade_OCCAndDeletions(t *testing.T) {
	writeTempConfigFixture(t)
	cfg := NewConfig("standalone")
	if cfg == nil {
		t.Fatal("Failed to create standalone config")
	}

	// 1. Initial GetVersion
	if cfg.GetVersion() != 0 {
		t.Errorf("Expected initial version 0, got %d", cfg.GetVersion())
	}

	// 2. SetWithOCC
	err := cfg.SetWithOCC(map[string]map[string]string{
		"DATABASE": {
			"HOST": "127.0.0.1",
			"PORT": "5432",
		},
		"APP": {
			"ENV": "test",
		},
	}, 0)
	if err != nil {
		t.Fatalf("SetWithOCC failed: %v", err)
	}

	if cfg.Get("DATABASE", "HOST") != "127.0.0.1" {
		t.Errorf("Expected DATABASE.HOST=127.0.0.1, got %v", cfg.Get("DATABASE", "HOST"))
	}

	// 3. DeleteKey (single key)
	if err := cfg.DeleteKey("DATABASE", "PORT"); err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	if cfg.Get("DATABASE", "PORT") != "" {
		t.Errorf("Expected DATABASE.PORT to be empty after deletion, got %v", cfg.Get("DATABASE", "PORT"))
	}
	if cfg.Get("DATABASE", "HOST") != "127.0.0.1" {
		t.Errorf("Expected DATABASE.HOST to be retained, got %v", cfg.Get("DATABASE", "HOST"))
	}

	// 4. DeleteKeys (multiple keys / entire section)
	if err := cfg.DeleteKeys(map[string][]string{
		"DATABASE": {"HOST"},
		"APP":      {}, // empty slice deletes whole APP section
	}); err != nil {
		t.Fatalf("DeleteKeys failed: %v", err)
	}

	if cfg.Get("DATABASE", "HOST") != "" {
		t.Errorf("Expected DATABASE.HOST to be deleted")
	}
	if cfg.Get("APP", "ENV") != "" {
		t.Errorf("Expected APP section to be deleted")
	}

	// 5. DeleteKeysWithOCC
	_ = cfg.SetSingle("SEC", "K", "V")
	if err := cfg.DeleteKeysWithOCC(map[string][]string{"SEC": {"K"}}, 0); err != nil {
		t.Fatalf("DeleteKeysWithOCC failed: %v", err)
	}
	if cfg.Get("SEC", "K") != "" {
		t.Errorf("Expected SEC.K to be deleted via OCC delete")
	}

	// 6. ShareConfigWithOCC
	if err := cfg.ShareConfigWithOCC(map[string]interface{}{
		"SHARED_SEC": map[string]interface{}{
			"PARAM": "VALUE",
		},
	}, 0); err != nil {
		t.Fatalf("ShareConfigWithOCC failed: %v", err)
	}
	if cfg.Get("SHARED_SEC", "PARAM") != "VALUE" {
		t.Errorf("Expected SHARED_SEC.PARAM=VALUE, got %v", cfg.Get("SHARED_SEC", "PARAM"))
	}
}

// -----------------------------------------------------------------------------

func TestNewConfigE_FailFastAndWriteOutcomes(t *testing.T) {
	t.Run("InvalidProfileFailsFast", func(t *testing.T) {
		cfg, err := NewConfigE("unknown-profile")
		if err == nil || cfg != nil {
			t.Fatalf("expected error and nil config for invalid profile, got cfg=%v err=%v", cfg, err)
		}
	})

	t.Run("MissingStandaloneFileFailsFast", func(t *testing.T) {
		t.Setenv("CONFIG_PATH", filepath.Join(t.TempDir(), "does-not-exist.yaml"))
		cfg, err := NewConfigE("standalone")
		if err == nil || cfg != nil {
			t.Fatalf("expected error and nil config when standalone file is missing, got cfg=%v err=%v", cfg, err)
		}
	})

	t.Run("OfflineProductionWriteReturnsRejectedOutcome", func(t *testing.T) {
		writeTempConfigFixture(t)
		cfg, err := NewConfigE("production")
		if err != nil {
			t.Fatalf("expected offline cloud boot with valid seed to succeed, got: %v", err)
		}
		defer func() { _ = cfg.Close() }()

		outcome, err := cfg.SetWithOutcome(map[string]map[string]string{"sec": {"k": "v"}}, 0)
		if outcome != core.WriteRejected || !errors.Is(err, core.ErrConfigServerOffline) {
			t.Fatalf("expected (WriteRejected, ErrConfigServerOffline), got (%v, %v)", outcome, err)
		}
		if got := cfg.Get("sec", "k"); got != "" {
			t.Fatalf("expected rejected write not to mutate local config, got %q", got)
		}

		delOutcome, delErr := cfg.DeleteKeysWithOutcome(map[string][]string{"sec": {"k"}}, 0)
		if delOutcome != core.WriteRejected || !errors.Is(delErr, core.ErrConfigServerOffline) {
			t.Fatalf("expected delete (WriteRejected, ErrConfigServerOffline), got (%v, %v)", delOutcome, delErr)
		}
	})

	t.Run("StandaloneReturnsLocalOnlyOutcome", func(t *testing.T) {
		writeTempConfigFixture(t)
		cfg, err := NewConfigE("standalone")
		if err != nil {
			t.Fatalf("expected standalone NewConfigE to succeed, got: %v", err)
		}
		defer func() { _ = cfg.Close() }()

		outcome, err := cfg.SetWithOutcome(map[string]map[string]string{"sec": {"k": "v"}}, 0)
		if err != nil || outcome != core.WriteLocalOnly {
			t.Fatalf("expected (WriteLocalOnly, nil), got (%v, %v)", outcome, err)
		}
		if got := cfg.Get("sec", "k"); got != "v" {
			t.Fatalf("expected sec.k='v', got %q", got)
		}
	})
}

// -----------------------------------------------------------------------------

type facadeTestLogger struct {
	mu      sync.Mutex
	entries []string
	closed  atomic.Bool
}

func (l *facadeTestLogger) add(lvl, format string, args ...any) {
	l.mu.Lock()
	l.entries = append(l.entries, lvl+":"+fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *facadeTestLogger) Debug(f string, a ...any)    { l.add("DEBUG", f, a...) }
func (l *facadeTestLogger) Stream(f string, a ...any)   { l.add("STREAM", f, a...) }
func (l *facadeTestLogger) Info(f string, a ...any)     { l.add("INFO", f, a...) }
func (l *facadeTestLogger) Logon(f string, a ...any)    { l.add("LOGON", f, a...) }
func (l *facadeTestLogger) Logout(f string, a ...any)   { l.add("LOGOUT", f, a...) }
func (l *facadeTestLogger) Trade(f string, a ...any)    { l.add("TRADE", f, a...) }
func (l *facadeTestLogger) Schedule(f string, a ...any) { l.add("SCHEDULE", f, a...) }
func (l *facadeTestLogger) Report(f string, a ...any)   { l.add("REPORT", f, a...) }
func (l *facadeTestLogger) Warning(f string, a ...any)  { l.add("WARNING", f, a...) }
func (l *facadeTestLogger) Error(f string, a ...any)    { l.add("ERROR", f, a...) }
func (l *facadeTestLogger) Critical(f string, a ...any) { l.add("CRITICAL", f, a...) }
func (l *facadeTestLogger) Close() error                { l.closed.Store(true); return nil }

func TestFacade_NewConfigEWithLogger_SetLoggerAndReloadCallbacks(t *testing.T) {
	writeTempConfigFixture(t)

	bootLog := &facadeTestLogger{}
	cfg, err := NewConfigEWithLogger("standalone", bootLog)
	if err != nil {
		t.Fatalf("NewConfigEWithLogger failed: %v", err)
	}

	bootLog.mu.Lock()
	bootCount := len(bootLog.entries)
	bootLog.mu.Unlock()
	if bootCount == 0 {
		t.Fatal("expected cold-path boot checkpoints to be logged via NewConfigEWithLogger")
	}

	// Atomically swap logger at runtime
	runtimeLog := &facadeTestLogger{}
	cfg.SetLogger(runtimeLog)

	var liveHits atomic.Int32
	cfg.OnLiveConfUpdate(func(map[string]map[string]string) {
		liveHits.Add(1)
	})
	cfg.OnRegistryUpdate(func(map[string][]string) {})

	// Reload must preserve callbacks and emit cold-path INFO through runtimeLog
	if err := cfg.Reload(); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if err := cfg.SetSingle("reload_sec", "k", "v"); err != nil {
		t.Fatalf("SetSingle after Reload failed: %v", err)
	}
	if liveHits.Load() == 0 {
		t.Fatal("expected OnLiveConfUpdate callback to fire after Reload")
	}

	runtimeLog.mu.Lock()
	rtCount := len(runtimeLog.entries)
	runtimeLog.mu.Unlock()
	if rtCount == 0 {
		t.Fatal("expected Reload checkpoints to route through runtime SetLogger")
	}

	// Non-owning close contract: Close() must never close caller-owned loggers
	if err := cfg.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if bootLog.closed.Load() || runtimeLog.closed.Load() {
		t.Fatal("Config.Close() must NEVER close caller-owned loggers")
	}
}
