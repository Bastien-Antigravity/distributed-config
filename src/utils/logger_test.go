package utils

// =============================================================================
// ESSENTIAL PROCESS:
// Unit tests for EnsureSafeLogger and the canonical 11-level non-owning Logger
// interface in distributed-config.
//
// DATA FLOW:
// 1. Input: Nil and custom 11-level Logger implementations.
// 2. Logic: Validates singleton zero-allocation fallback, all 11 levels, and non-owning contract.
// 3. Output: Test assertions confirming drop-in logger invariants.
//
// KEY PARAMETERS:
// - defaultNoOpLogger: Shared zero-allocation no-op singleton.
// =============================================================================

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// -----------------------------------------------------------------------------

type recordingLogger struct {
	levels []string
	msgs   []string
	closed bool
}

func (r *recordingLogger) record(level, format string, args ...any) {
	r.levels = append(r.levels, level)
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

func (r *recordingLogger) Debug(f string, a ...any)    { r.record("DEBUG", f, a...) }
func (r *recordingLogger) Stream(f string, a ...any)   { r.record("STREAM", f, a...) }
func (r *recordingLogger) Info(f string, a ...any)     { r.record("INFO", f, a...) }
func (r *recordingLogger) Logon(f string, a ...any)    { r.record("LOGON", f, a...) }
func (r *recordingLogger) Logout(f string, a ...any)   { r.record("LOGOUT", f, a...) }
func (r *recordingLogger) Trade(f string, a ...any)    { r.record("TRADE", f, a...) }
func (r *recordingLogger) Schedule(f string, a ...any) { r.record("SCHEDULE", f, a...) }
func (r *recordingLogger) Report(f string, a ...any)   { r.record("REPORT", f, a...) }
func (r *recordingLogger) Warning(f string, a ...any)  { r.record("WARNING", f, a...) }
func (r *recordingLogger) Error(f string, a ...any)    { r.record("ERROR", f, a...) }
func (r *recordingLogger) Critical(f string, a ...any) { r.record("CRITICAL", f, a...) }
func (r *recordingLogger) Close() error                { r.closed = true; return nil }

// -----------------------------------------------------------------------------

func TestEnsureSafeLogger_NormalFallback(t *testing.T) {
	l := EnsureSafeLogger(nil)
	assert.NotNil(t, l)
	l.Debug("test %s", "debug")
	l.Stream("test %s", "stream")
	l.Info("test %s", "info")
	l.Logon("test %s", "logon")
	l.Logout("test %s", "logout")
	l.Trade("test %s", "trade")
	l.Schedule("test %s", "schedule")
	l.Report("test %s", "report")
	l.Warning("test %s", "warning")
	l.Error("test %s", "error")
	l.Critical("test %s", "critical")
}

// -----------------------------------------------------------------------------

func TestEnsureSafeLogger_ZeroAllocSingletonAndAll11CanonicalLevels(t *testing.T) {
	l1 := EnsureSafeLogger(nil)
	l2 := EnsureSafeLogger(nil)
	assert.Equal(t, l1, l2, "EnsureSafeLogger(nil) must return the shared NoOpLogger singleton")

	allocs := testing.AllocsPerRun(100, func() {
		_ = EnsureSafeLogger(nil)
	})
	assert.Equal(t, float64(0), allocs, "EnsureSafeLogger(nil) must allocate 0 bytes")

	rec := &recordingLogger{}
	safe := EnsureSafeLogger(rec)
	safe.Debug("d=%d", 1)
	safe.Stream("s=%d", 2)
	safe.Info("i=%d", 3)
	safe.Logon("li=%d", 4)
	safe.Logout("lo=%d", 5)
	safe.Trade("t=%d", 6)
	safe.Schedule("sc=%d", 7)
	safe.Report("r=%d", 8)
	safe.Warning("w=%d", 9)
	safe.Error("e=%d", 10)
	safe.Critical("c=%d", 11)

	expected := []string{"DEBUG", "STREAM", "INFO", "LOGON", "LOGOUT", "TRADE", "SCHEDULE", "REPORT", "WARNING", "ERROR", "CRITICAL"}
	assert.Equal(t, expected, rec.levels)
	assert.Len(t, rec.msgs, 11)
}

// -----------------------------------------------------------------------------

func TestLoggerInterface_NonOwningNoCloseMethod(t *testing.T) {
	loggerType := reflect.TypeOf((*Logger)(nil)).Elem()
	assert.Equal(t, 11, loggerType.NumMethod(), "Logger must expose exactly the 11 active canonical levels")
	_, hasClose := loggerType.MethodByName("Close")
	assert.False(t, hasClose, "Logger must be non-owning and must NOT include Close()")

	rec := &recordingLogger{}
	safe := EnsureSafeLogger(rec)
	safe.Info("active")
	assert.False(t, rec.closed, "EnsureSafeLogger must never close caller-owned loggers")
}
