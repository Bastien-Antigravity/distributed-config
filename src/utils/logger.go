package utils

// =============================================================================
// ESSENTIAL PROCESS:
// Standardized 11-level non-owning logging abstraction compatible with
// flexible-logger, universal-logger, microservice-toolbox, and safe-socket,
// providing a zero-allocation NoOpLogger singleton fallback.
//
// DATA FLOW:
// 1. Input: Log format strings and arguments across the 11 canonical active levels.
// 2. Logic: Routes calls to the injected Logger or zero-alloc NoOpLogger singleton.
// 3. Output: Non-owning log emissions (never closes caller-owned loggers).
//
// KEY PARAMETERS:
// - Logger: Non-owning 11-level Printf-style interface (no Close method).
// - NoOpLogger: Zero-allocation discard implementation.
// =============================================================================

// -----------------------------------------------------------------------------

// Logger defines the 11 active canonical Printf-style logging levels without
// lifecycle ownership (no Close method) so any ecosystem logger plugs in directly.
type Logger interface {
	Debug(format string, args ...any)
	Stream(format string, args ...any)
	Info(format string, args ...any)
	Logon(format string, args ...any)
	Logout(format string, args ...any)
	Trade(format string, args ...any)
	Schedule(format string, args ...any)
	Report(format string, args ...any)
	Warning(format string, args ...any)
	Error(format string, args ...any)
	Critical(format string, args ...any)
}

// -----------------------------------------------------------------------------

// NoOpLogger discards all log events with zero heap allocation.
type NoOpLogger struct{}

func (NoOpLogger) Debug(string, ...any)    {}
func (NoOpLogger) Stream(string, ...any)   {}
func (NoOpLogger) Info(string, ...any)     {}
func (NoOpLogger) Logon(string, ...any)    {}
func (NoOpLogger) Logout(string, ...any)   {}
func (NoOpLogger) Trade(string, ...any)    {}
func (NoOpLogger) Schedule(string, ...any) {}
func (NoOpLogger) Report(string, ...any)   {}
func (NoOpLogger) Warning(string, ...any)  {}
func (NoOpLogger) Error(string, ...any)    {}
func (NoOpLogger) Critical(string, ...any) {}

var defaultNoOpLogger Logger = NoOpLogger{}

// -----------------------------------------------------------------------------

// EnsureSafeLogger returns log if non-nil, or the shared zero-alloc NoOpLogger singleton.
func EnsureSafeLogger(log Logger) Logger {
	if log == nil {
		return defaultNoOpLogger
	}
	return log
}
