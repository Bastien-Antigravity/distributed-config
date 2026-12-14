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

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	"google.golang.org/protobuf/proto"
)

// -----------------------------------------------------------------------------

// ErrVersionConflict is returned when an OCC update or delete fails due to a version mismatch.
var ErrVersionConflict = errors.New("concurrent modification detected (version mismatch)")

// -----------------------------------------------------------------------------

type ConfigProtoHandler struct {
	Name         string
	parentConfig *core.Config

	// Callbacks
	onLiveConfUpdate func(map[string]map[string]string)
	onRegistryUpdate func(map[string][]string)
	onSyncReceived   func()
	onSyncApplied    func()
	onUpdateResult   func(newVersion uint64, err error)
	onGapDetected    func(expected, received uint64)
	onResponse       func(msg *pb.ConfigMsg, err error)
	lastSeenVersion  uint64
	lastAckedVersion uint64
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

func (h *ConfigProtoHandler) SetOnSyncReceived(cb func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onSyncReceived = cb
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

func (h *ConfigProtoHandler) SetOnResponse(cb func(msg *pb.ConfigMsg, err error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onResponse = cb
}

func (h *ConfigProtoHandler) GetLastSeenVersion() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.lastSeenVersion
}

// ResetSessionVersion clears session-local version tracking so a restarted server
// without server_epoch support can be resynchronized via GET_SYNC.
func (h *ConfigProtoHandler) ResetSessionVersion() {
	h.mu.Lock()
	h.lastSeenVersion = 0
	h.lastAckedVersion = 0
	h.mu.Unlock()
	if h.parentConfig != nil {
		h.parentConfig.ResetRuntimeRevision()
	}
}

// -----------------------------------------------------------------------------

// HandleOutgoing builds a protobuf ConfigMsg envelope without OCC version or request ID.
func (h *ConfigProtoHandler) HandleOutgoing(cmd pb.ConfigMsg_Cmd, payload interface{}) ([]byte, error) {
	return h.HandleOutgoingWithRequestID(cmd, payload, 0, "")
}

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
	} else if cmd == pb.ConfigMsg_PUT_SYNC && h.parentConfig != nil && h.parentConfig.LiveConfig.Load() != nil {
		payloadBytes, err = json.Marshal(h.parentConfig.LiveConfig.Load())
		if err != nil {
			return nil, err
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
		h.mu.RLock()
		respCb := h.onResponse
		h.mu.RUnlock()
		if respCb != nil {
			respCb(msg, respErr)
		}
	}

	switch msg.Command {
	case pb.ConfigMsg_BROADCAST_SYNC:
		var parsed map[string]map[string]string
		if err := json.Unmarshal(msg.Payload, &parsed); err != nil {
			return fmt.Errorf("failed to decode JSON payload: %w", err)
		}

		h.mu.RLock()
		ackedVer := h.lastAckedVersion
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
			h.mu.Lock()
			if msg.Version > 0 {
				h.lastSeenVersion = h.parentConfig.GetVersion()
				h.lastAckedVersion = 0
			}
			h.mu.Unlock()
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
		h.mu.Lock()
		if msg.Version > 0 && msg.Version > h.lastSeenVersion {
			h.lastSeenVersion = msg.Version
			h.lastAckedVersion = msg.Version
		}
		updateCb := h.onUpdateResult
		h.mu.Unlock()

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
				// Reject stale snapshot without firing onSyncReceived/onSyncApplied/onLiveConfUpdate.
				if msg.RequestId != "" || msg.Command == pb.ConfigMsg_GET_SYNC {
					dispatchResponse(err)
				}
				return nil
			}
			dispatchResponse(err)
			return err
		}

		h.mu.Lock()
		h.lastSeenVersion = h.parentConfig.GetVersion()
		h.lastAckedVersion = 0
		syncAppliedCb := h.onSyncApplied
		liveCb := h.onLiveConfUpdate
		syncCb := h.onSyncReceived
		h.mu.Unlock()

		if syncAppliedCb != nil {
			syncAppliedCb()
		}
		if liveCb != nil {
			liveCb(parsed)
		}
		if syncCb != nil {
			syncCb()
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

		h.mu.Lock()
		if msg.Version > 0 && msg.Version > h.lastSeenVersion {
			h.lastSeenVersion = msg.Version
			if h.parentConfig != nil {
				h.parentConfig.SetVersion(msg.Version)
			}
		}
		updateCb := h.onUpdateResult
		h.mu.Unlock()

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
