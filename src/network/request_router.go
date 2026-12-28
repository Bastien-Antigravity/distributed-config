package network

// =============================================================================
// ESSENTIAL PROCESS:
// Correlates multiplexed RPC requests and responses by request_id across a single
// per-connection reader loop, managing active connection lifecycles and immediate
// caller wakeup on disconnect or shutdown.
// Boundary Failure Policy: Fails all pending requests tied to a closed connection
// immediately and ignores unmatched/late responses.
//
// DATA FLOW:
// 1. Input: Outgoing RPC command registrations and incoming decoded ConfigMsg replies.
// 2. Logic: Issues lock-free <prefix>-<seq> request IDs, registers per-request channels,
//    and delivers correlated responses (with legacy single-flight fallback).
// 3. Output: Correlated requestResult deliveries to waiting RPC callers.
//
// KEY PARAMETERS:
// - prefix: One-time 16-hex-char random client instance identifier.
// - pending: Map of active request_id -> pendingRequest channel.
// =============================================================================

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	safesocket "github.com/Bastien-Antigravity/safe-socket"
)

// -----------------------------------------------------------------------------

type requestResult struct {
	Message *pb.ConfigMsg
	Err     error
}

type pendingRequest struct {
	id   string
	cmd  pb.ConfigMsg_Cmd
	conn *clientConn
	ch   chan requestResult
}

type clientConn struct {
	sock       safesocket.Socket
	done       chan struct{}
	closeOnce  sync.Once
	correlated atomic.Bool
}

func (cc *clientConn) close() error {
	var err error
	cc.closeOnce.Do(func() {
		close(cc.done)
		if cc.sock != nil {
			err = cc.sock.Close()
		}
	})
	return err
}

// -----------------------------------------------------------------------------

// requestRouter correlates in-flight RPC callers by request_id across the single reader loop.
type requestRouter struct {
	prefix  string
	seq     atomic.Uint64
	mu      sync.Mutex
	pending map[string]*pendingRequest
}

// generateClientPrefix creates a random 8-byte (16-hex-char) client instance prefix once at startup.
// Pairing this prefix with an atomic uint64 sequence counter produces globally unique request_id values
// on every RPC without invoking crypto/rand syscalls on the hot path.
func generateClientPrefix() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

// -----------------------------------------------------------------------------

func (r *requestRouter) nextID() string {
	prefix := r.prefix
	if prefix == "" {
		prefix = "req"
	}
	buf := make([]byte, 0, len(prefix)+21)
	buf = append(buf, prefix...)
	buf = append(buf, '-')
	buf = strconv.AppendUint(buf, r.seq.Add(1), 10)
	return string(buf)
}

func (r *requestRouter) register(id string, cmd pb.ConfigMsg_Cmd, conn *clientConn) chan requestResult {
	ch := make(chan requestResult, 1)
	r.mu.Lock()
	if r.pending == nil {
		r.pending = make(map[string]*pendingRequest)
	}
	r.pending[id] = &pendingRequest{
		id:   id,
		cmd:  cmd,
		conn: conn,
		ch:   ch,
	}
	r.mu.Unlock()
	return ch
}

func (r *requestRouter) remove(id string) {
	r.mu.Lock()
	delete(r.pending, id)
	r.mu.Unlock()
}

func (r *requestRouter) failForConn(conn *clientConn, err error) {
	r.mu.Lock()
	var victims []*pendingRequest
	for id, req := range r.pending {
		if req.conn == conn {
			victims = append(victims, req)
			delete(r.pending, id)
		}
	}
	r.mu.Unlock()

	for _, req := range victims {
		select {
		case req.ch <- requestResult{Err: err}:
		default:
		}
	}
}

func (r *requestRouter) failAll(err error) {
	r.mu.Lock()
	victims := make([]*pendingRequest, 0, len(r.pending))
	for id, req := range r.pending {
		victims = append(victims, req)
		delete(r.pending, id)
	}
	r.mu.Unlock()

	for _, req := range victims {
		select {
		case req.ch <- requestResult{Err: err}:
		default:
		}
	}
}

func responseMatchesLegacyCmd(reqCmd, respCmd pb.ConfigMsg_Cmd) bool {
	switch respCmd {
	case pb.ConfigMsg_GET_SYNC, pb.ConfigMsg_FULL_REFRESH:
		return reqCmd == pb.ConfigMsg_GET_SYNC || reqCmd == pb.ConfigMsg_FULL_REFRESH
	case pb.ConfigMsg_ACK, pb.ConfigMsg_ERROR:
		return reqCmd == pb.ConfigMsg_PUT_SYNC || reqCmd == pb.ConfigMsg_DELETE_SYNC
	default:
		return false
	}
}

func (r *requestRouter) deliver(conn *clientConn, msg *pb.ConfigMsg, err error) bool {
	if msg == nil {
		return false
	}
	if msg.RequestId != "" || msg.ServerEpoch != "" {
		conn.correlated.Store(true)
	}

	if msg.RequestId != "" {
		r.mu.Lock()
		req, exists := r.pending[msg.RequestId]
		if exists {
			delete(r.pending, msg.RequestId)
		}
		r.mu.Unlock()

		if exists {
			select {
			case req.ch <- requestResult{Message: msg, Err: err}:
			default:
			}
			return true
		}
		return false
	}

	// Empty request_id from a correlation-capable server belongs exclusively to broadcasts.
	if conn.correlated.Load() {
		return false
	}

	// Legacy/mock-server fallback when server does not echo request_id or server_epoch.
	r.mu.Lock()
	var matched *pendingRequest
	matches := 0
	for _, req := range r.pending {
		if req.conn == conn && responseMatchesLegacyCmd(req.cmd, msg.Command) {
			matched = req
			matches++
		}
	}
	if matches == 1 && matched != nil {
		delete(r.pending, matched.id)
	} else {
		matched = nil
	}
	r.mu.Unlock()

	if matched != nil {
		select {
		case matched.ch <- requestResult{Message: msg, Err: err}:
		default:
		}
		return true
	}
	return false
}
