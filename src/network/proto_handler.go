package network

// =============================================================================
// ESSENTIAL PROCESS:
// Protobuf protocol handler deserializing incoming wire messages from config-server,
// validating epoch and monotonic revisions against atomic RuntimeSnapshot state,
// and dispatching correlated responses and live update callbacks.
// Boundary Failure Policy: Rejects stale snapshots/deltas and revision gaps without
// mutating local state; surfaces ErrVersionConflict and protocol errors explicitly.
//
// DATA FLOW:
// 1. Input: Binary serialized protobuf ConfigMsg envelopes from the single reader loop.
// 2. Logic: Validates server_epoch + monotonic Version, applies atomic snapshots/deltas,
//    and forwards correlated response frames to pending request routers.
// 3. Output: Updated *core.Config atomic state and dispatched event/response callbacks.
//
// KEY PARAMETERS:
// - Name: Identifier of the handler instance.
// - onResponse: Callback routing direct RPC responses (GET_SYNC, FULL_REFRESH, ACK, ERROR).
// =============================================================================

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	"google.golang.org/protobuf/proto"
)

// -----------------------------------------------------------------------------

// ErrVersionConflict is returned when an OCC update or delete fails due to a version mismatch.
var ErrVersionConflict = errors.New("concurrent modification detected (version mismatch)")

// configLoggerProxy forwards safe-socket lifecycle logs to the live atomic Logger on *core.Config
// without owning or closing the caller's logger.
type configLoggerProxy struct {
	cfg *core.Config
}

func (p configLoggerProxy) Debug(f string, a ...any)    { p.cfg.GetLogger().Debug(f, a...) }
func (p configLoggerProxy) Stream(f string, a ...any)   { p.cfg.GetLogger().Stream(f, a...) }
func (p configLoggerProxy) Info(f string, a ...any)     { p.cfg.GetLogger().Info(f, a...) }
func (p configLoggerProxy) Logon(f string, a ...any)    { p.cfg.GetLogger().Logon(f, a...) }
func (p configLoggerProxy) Logout(f string, a ...any)   { p.cfg.GetLogger().Logout(f, a...) }
func (p configLoggerProxy) Trade(f string, a ...any)    { p.cfg.GetLogger().Trade(f, a...) }
func (p configLoggerProxy) Schedule(f string, a ...any) { p.cfg.GetLogger().Schedule(f, a...) }
func (p configLoggerProxy) Report(f string, a ...any)   { p.cfg.GetLogger().Report(f, a...) }
func (p configLoggerProxy) Warning(f string, a ...any)  { p.cfg.GetLogger().Warning(f, a...) }
func (p configLoggerProxy) Error(f string, a ...any)    { p.cfg.GetLogger().Error(f, a...) }
func (p configLoggerProxy) Critical(f string, a ...any) { p.cfg.GetLogger().Critical(f, a...) }

// -----------------------------------------------------------------------------

type ConfigProtoHandler struct {
	Name         string
	parentConfig *core.Config

	// Callbacks
	onLiveConfUpdate func(map[string]map[string]string)
	onRegistryUpdate func(map[string][]string)
	onSyncApplied    func()
	onUpdateResult   func(newVersion uint64, err error)
	onGapDetected    func(expected, received uint64)
	lastSeenVersion  atomic.Uint64
	lastAckedVersion atomic.Uint64
	mu               sync.RWMutex
}

// -----------------------------------------------------------------------------

func NewConfigHandler(name string, config *core.Config) *ConfigProtoHandler {
	if name == "" {
		name = "ConfigProtoHandler"
	}
	return &ConfigProtoHandler{
		Name:         name,
		parentConfig: config,
	}
}

// -----------------------------------------------------------------------------

func (h *ConfigProtoHandler) SetOnLiveConfUpdate(cb func(map[string]map[string]string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onLiveConfUpdate = cb
}

func (h *ConfigProtoHandler) SetOnRegistryUpdate(cb func(map[string][]string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onRegistryUpdate = cb
}

func (h *ConfigProtoHandler) SetOnSyncApplied(cb func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onSyncApplied = cb
}

func (h *ConfigProtoHandler) SetOnGapDetected(cb func(expected, received uint64)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onGapDetected = cb
}

func (h *ConfigProtoHandler) SetOnUpdateResult(cb func(newVersion uint64, err error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onUpdateResult = cb
}

// GetLastSeenVersion returns the last seen server revision lock-free via atomic load.
func (h *ConfigProtoHandler) GetLastSeenVersion() uint64 {
	return h.lastSeenVersion.Load()
}

// ResetSessionVersion clears session-local version tracking so a restarted server
// without server_epoch support can be resynchronized via GET_SYNC.
func (h *ConfigProtoHandler) ResetSessionVersion() {
	h.lastSeenVersion.Store(0)
	h.lastAckedVersion.Store(0)
	if h.parentConfig != nil {
		h.parentConfig.ResetRuntimeRevision()
	}
}

// -----------------------------------------------------------------------------

// HandleOutgoingWithVersion builds an outgoing message with an explicit version for OCC.
func (h *ConfigProtoHandler) HandleOutgoingWithVersion(cmd pb.ConfigMsg_Cmd, payload interface{}, version uint64) ([]byte, error) {
	return h.HandleOutgoingWithRequestID(cmd, payload, version, "")
}

// HandleOutgoingWithRequestID builds an outgoing protobuf envelope carrying OCC version and request_id.
func (h *ConfigProtoHandler) HandleOutgoingWithRequestID(cmd pb.ConfigMsg_Cmd, payload interface{}, version uint64, requestID string) ([]byte, error) {
	var payloadBytes []byte
	var err error

	if payload != nil {
		payloadBytes, err = json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("json marshal error: %w", err)
		}
	} else if cmd == pb.ConfigMsg_PUT_SYNC && h.parentConfig != nil {
		if live := h.parentConfig.GetRuntimeSnapshot().Sections; len(live) > 0 {
			payloadBytes, err = json.Marshal(live)
			if err != nil {
				return nil, err
			}
		}
	}

	if cmd == pb.ConfigMsg_GET_SYNC && len(payloadBytes) == 0 {
		// Proto3 marshals GET_SYNC (enum 0) with empty fields to 0 bytes, which safe-socket
		// FramedTCPSocket treats as a heartbeat frame and skips.
		payloadBytes = []byte("{}")
	}

	msg := &pb.ConfigMsg{
		Command:   cmd,
		Payload:   payloadBytes,
		Version:   version,
		RequestId: requestID,
	}
	return proto.Marshal(msg)
}

// -----------------------------------------------------------------------------

// HandleIncoming processes an incoming protobuf frame using the handler's registered callbacks.
func (h *ConfigProtoHandler) HandleIncoming(dataSer []byte) error {
	return h.handleIncoming(dataSer, nil)
}

func (h *ConfigProtoHandler) handleIncoming(dataSer []byte, responseSink func(msg *pb.ConfigMsg, err error)) error {
	msg := &pb.ConfigMsg{}
	if err := proto.Unmarshal(dataSer, msg); err != nil {
		return fmt.Errorf("deserialization failed: %w", err)
	}

	dispatchResponse := func(respErr error) {
		if responseSink != nil {
			responseSink(msg, respErr)
		}
	}

	switch msg.Command {
	case pb.ConfigMsg_BROADCAST_SYNC:
		var parsed map[string]map[string]string
		if err := json.Unmarshal(msg.Payload, &parsed); err != nil {
			return fmt.Errorf("failed to decode JSON payload: %w", err)
		}

		ackedVer := h.lastAckedVersion.Load()
		h.mu.RLock()
		gapCb := h.onGapDetected
		liveCb := h.onLiveConfUpdate
		h.mu.RUnlock()

		expected, applied, deltaErr := h.parentConfig.ApplyRemoteDelta(parsed, msg.ServerEpoch, msg.Version, ackedVer)
		if deltaErr != nil {
			if errors.Is(deltaErr, core.ErrStaleUpdate) {
				return nil
			}
			if errors.Is(deltaErr, core.ErrVersionGap) || errors.Is(deltaErr, core.ErrEpochMismatch) {
				if gapCb != nil {
					gapCb(expected, msg.Version)
				}
				return nil
			}
			return deltaErr
		}

		if applied {
			if msg.Version > 0 {
				h.lastSeenVersion.Store(h.parentConfig.GetVersion())
				h.lastAckedVersion.Store(0)
			}
			if liveCb != nil {
				liveCb(parsed)
			}
		}

	case pb.ConfigMsg_BROADCAST_REGISTRY:
		var parsed map[string][]string
		if err := json.Unmarshal(msg.Payload, &parsed); err != nil {
			return fmt.Errorf("failed to decode Registry JSON payload: %w", err)
		}
		h.mu.RLock()
		regCb := h.onRegistryUpdate
		h.mu.RUnlock()
		if regCb != nil {
			regCb(parsed)
		}

	case pb.ConfigMsg_ACK:
		if msg.Version > 0 {
			for {
				cur := h.lastSeenVersion.Load()
				if msg.Version <= cur {
					break
				}
				if h.lastSeenVersion.CompareAndSwap(cur, msg.Version) {
					h.lastAckedVersion.Store(msg.Version)
					break
				}
			}
		}
		h.mu.RLock()
		updateCb := h.onUpdateResult
		h.mu.RUnlock()

		if updateCb != nil {
			updateCb(msg.Version, nil)
		}
		dispatchResponse(nil)

	case pb.ConfigMsg_GET_SYNC, pb.ConfigMsg_FULL_REFRESH:
		var parsed map[string]map[string]string
		if err := json.Unmarshal(msg.Payload, &parsed); err != nil {
			parseErr := fmt.Errorf("failed to decode GET_SYNC/FULL_REFRESH JSON payload: %w", err)
			dispatchResponse(parseErr)
			return parseErr
		}

		if err := h.parentConfig.ReplaceRemoteSnapshot(parsed, msg.ServerEpoch, msg.Version); err != nil {
			if errors.Is(err, core.ErrStaleSnapshot) {
				// Reject stale snapshot without firing onSyncApplied/onLiveConfUpdate.
				if msg.RequestId != "" || msg.Command == pb.ConfigMsg_GET_SYNC {
					dispatchResponse(err)
				}
				return nil
			}
			dispatchResponse(err)
			return err
		}

		h.lastSeenVersion.Store(h.parentConfig.GetVersion())
		h.lastAckedVersion.Store(0)
		h.mu.RLock()
		syncAppliedCb := h.onSyncApplied
		liveCb := h.onLiveConfUpdate
		h.mu.RUnlock()

		if syncAppliedCb != nil {
			syncAppliedCb()
		}
		if liveCb != nil {
			liveCb(parsed)
		}
		dispatchResponse(nil)

	case pb.ConfigMsg_ERROR:
		msgStr := string(msg.Payload)
		var err error
		if strings.Contains(strings.ToLower(msgStr), "version mismatch") {
			err = fmt.Errorf("%w: %s", ErrVersionConflict, msgStr)
		} else {
			err = errors.New("server reported an error: " + msgStr)
		}

		if msg.Version > 0 {
			for {
				cur := h.lastSeenVersion.Load()
				if msg.Version <= cur {
					break
				}
				if h.lastSeenVersion.CompareAndSwap(cur, msg.Version) {
					if h.parentConfig != nil {
						h.parentConfig.SetVersion(msg.Version)
					}
					break
				}
			}
		}
		h.mu.RLock()
		updateCb := h.onUpdateResult
		h.mu.RUnlock()

		if updateCb != nil {
			updateCb(msg.Version, err)
		}
		dispatchResponse(err)
		return err

	default:
		return fmt.Errorf("unknown server response command: %v", msg.Command)
	}
	return nil
}
