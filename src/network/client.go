package network

// =============================================================================
// ESSENTIAL PROCESS:
// safe-socket network client managing a single reader loop per active TCP connection,
// request_id-correlated pending RPC multiplexing, bounded context timeouts, and
// exponential-backoff background reconnection supervision with config-server.
// Boundary Failure Policy: Bounded request timeouts (default 5s), immediate caller
// wakeup on disconnect/close, and Retry-Backoff reconnection in Watch().
//
// DATA FLOW:
// 1. Input: Framed protobuf ConfigMsg streams read exclusively by readLoop(conn).
// 2. Logic: Routes direct responses by request_id to waiting callers and dispatches
//    server-initiated broadcasts/snapshots through ConfigProtoHandler.
// 3. Output: Updated *core.Config snapshots and correlated RPC acknowledgements.
//
// KEY PARAMETERS:
// - addr: Target config-server endpoint string (host:port).
// - RequestTimeout: Default timeout applied by non-context convenience RPC wrappers.
// =============================================================================

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Bastien-Antigravity/distributed-config/src/core"
	pb "github.com/Bastien-Antigravity/distributed-config/src/schemas"

	safesocket "github.com/Bastien-Antigravity/safe-socket"
	safesocket_models "github.com/Bastien-Antigravity/safe-socket/src/models"
)

// -----------------------------------------------------------------------------

// DefaultRequestTimeout bounds RPC waits on convenience methods without an explicit context.
const (
	DefaultRequestTimeout = core.DefaultRequestTimeout
	reconnectWarnInterval = 30 * time.Second
)

// ClientState distinguishes transport connectivity from authoritative snapshot synchronization.
type ClientState uint8

const (
	StateDisconnected ClientState = iota
	StateConnected
	StateSynchronized
	StateClosing
)

// String returns the canonical string label for ClientState.
func (s ClientState) String() string {
	switch s {
	case StateConnected:
		return "CONNECTED"
	case StateSynchronized:
		return "SYNCHRONIZED"
	case StateClosing:
		return "CLOSING"
	default:
		return "DISCONNECTED"
	}
}

// Client provides a multiplexed, single-reader interface to config-server.
type Client struct {
	// Transport & Wire Codec
	addr           string
	conn           *clientConn
	Handler        *ConfigProtoHandler
	RequestTimeout time.Duration

	// Lifecycle & Reconnect Supervision
	mu                  sync.RWMutex
	quit                chan struct{}
	closeOnce           sync.Once
	backoff             *Backoff
	watching            atomic.Bool
	synchronized        atomic.Bool
	requireSync         atomic.Bool
	refreshInFlight     atomic.Bool
	wasConnected        atomic.Bool
	lastReconnectWarnNs atomic.Int64
	reconnectCh         chan struct{}
	wg                  sync.WaitGroup

	// Multiplexed RPC Request/Response Correlation
	router requestRouter
}

// -----------------------------------------------------------------------------

func resolveRequestTimeout(cfg *core.Config) time.Duration {
	if cfg != nil && strings.TrimSpace(cfg.Common.RequestTimeoutMS) != "" {
		if ms, err := strconv.Atoi(strings.TrimSpace(cfg.Common.RequestTimeoutMS)); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return DefaultRequestTimeout
}

// NewDisconnectedClient initializes a Config Client ready for background Watch() recovery
// without requiring an immediate open TCP socket on cold startup.
func NewDisconnectedClient(addr string, config *core.Config) *Client {
	h := NewConfigHandler("ClientHandler", config)

	c := &Client{
		addr:           addr,
		Handler:        h,
		RequestTimeout: resolveRequestTimeout(config),
		quit:           make(chan struct{}),
		backoff:        NewBackoff(config),
		reconnectCh:    make(chan struct{}, 1),
		router: requestRouter{
			prefix:  generateClientPrefix(),
			pending: make(map[string]*pendingRequest),
		},
	}

	h.SetOnGapDetected(func(expected, received uint64) {
		if config != nil {
			config.GetLogger().Warning("Client: Sequence gap or epoch mismatch detected (expected %d, got %d). Triggering FullRefresh...", expected, received)
		}
		c.triggerFullRefresh()
	})

	return c
}

// triggerFullRefresh schedules a single-flight bounded FullRefresh in the background.
func (c *Client) triggerFullRefresh() {
	if c.isClosing() || !c.refreshInFlight.CompareAndSwap(false, true) {
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer c.refreshInFlight.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
		defer cancel()
		_, _ = c.FullRefreshContext(ctx)
	}()
}

func (c *Client) isClosing() bool {
	if c.quit == nil {
		return false
	}
	select {
	case <-c.quit:
		return true
	default:
		return false
	}
}

// -----------------------------------------------------------------------------

// NewClient creates a new Config Client, connects to config-server, and starts its single reader loop.
func NewClient(addr string, config *core.Config) (*Client, error) {
	c := NewDisconnectedClient(addr, config)
	if err := c.connect(); err != nil {
		return nil, err
	}
	return c, nil
}

// -----------------------------------------------------------------------------

func (c *Client) effectiveTimeout() time.Duration {
	if c.RequestTimeout > 0 {
		return c.RequestTimeout
	}
	return DefaultRequestTimeout
}

func (c *Client) currentConn() *clientConn {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()
	return conn
}

func (c *Client) signalReconnect() {
	if c.reconnectCh == nil {
		return
	}
	select {
	case c.reconnectCh <- struct{}{}:
	default:
	}
}

func (c *Client) detachConn(conn *clientConn) {
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
		c.synchronized.Store(false)
	}
	c.mu.Unlock()
}

// -----------------------------------------------------------------------------

// connect establishes the connection, completes the auto-hello handshake, and starts the sole per-connection reader loop.
func (c *Client) connect() error {
	identity := c.Handler.parentConfig.Common.Name
	if identity == "" {
		identity = "distributed-config-client"
	}

	profile := fmt.Sprintf("auto-hello:%s", identity)
	publicIP := strings.TrimSpace(c.Handler.parentConfig.Common.PublicIP)

	sockCfg := safesocket_models.NewHybridSocketConfig(profile, "client", publicIP, safesocket_models.IsDockerRuntime())
	sockCfg.CertFile, sockCfg.KeyFile, sockCfg.CAFile, sockCfg.TLSMode = extractLocalTLSForClient(c.Handler.parentConfig, identity)
	sockCfg.Logger = configLoggerProxy{cfg: c.Handler.parentConfig}

	client, err := safesocket.CreateWithConfig(profile, c.addr, sockCfg, "client", false)
	if err != nil {
		if c.Handler.parentConfig != nil {
			c.Handler.parentConfig.GetLogger().Error("Client: Failed to create socket to %s (using safe-socket): %v", c.addr, err)
		}
		return err
	}

	if err := client.Open(); err != nil {
		_ = client.Close()
		return err
	}

	newConn := &clientConn{
		sock: client,
		done: make(chan struct{}),
	}

	c.mu.Lock()
	if c.quit != nil {
		select {
		case <-c.quit:
			c.mu.Unlock()
			_ = client.Close()
			return errors.New("client closed")
		default:
		}
	}
	oldConn := c.conn
	c.conn = newConn
	c.synchronized.Store(false)
	c.wg.Add(1)
	c.mu.Unlock()

	if oldConn != nil {
		_ = oldConn.close()
		c.router.failForConn(oldConn, errors.New("connection replaced"))
	}

	c.wasConnected.Store(true)
	c.lastReconnectWarnNs.Store(0)
	if c.Handler.parentConfig != nil {
		c.Handler.parentConfig.GetLogger().Logon("Client: Connected to config-server at %s (profile=%s)", c.addr, profile)
	}

	go c.readLoop(newConn)
	return nil
}

// -----------------------------------------------------------------------------

func (c *Client) readLoop(conn *clientConn) {
	defer c.wg.Done()
	defer func() {
		_ = conn.close()
		c.detachConn(conn)
		c.router.failForConn(conn, fmt.Errorf("connection to %s closed", c.addr))
		shuttingDown := false
		if c.quit != nil {
			select {
			case <-c.quit:
				shuttingDown = true
			default:
			}
		}
		if !shuttingDown && c.wasConnected.Swap(false) && c.Handler != nil && c.Handler.parentConfig != nil {
			c.Handler.parentConfig.GetLogger().Logout("Client: Disconnected from config-server at %s", c.addr)
		}
		c.signalReconnect()
	}()

	for {
		if c.quit != nil {
			select {
			case <-c.quit:
				return
			case <-conn.done:
				return
			default:
			}
		}

		data, err := conn.sock.Receive()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if len(data) > 0 {
			_ = c.Handler.handleIncoming(data, func(msg *pb.ConfigMsg, respErr error) {
				matched := c.router.deliver(conn, msg, respErr)
				if !matched && msg != nil && msg.Command == pb.ConfigMsg_ACK && msg.RequestId != "" && c.requireSync.Load() {
					// Late ACK arrived after caller timed out: resync authoritative server snapshot.
					c.synchronized.Store(false)
					c.triggerFullRefresh()
				}
			})
		}
	}
}

// -----------------------------------------------------------------------------

func extractLocalTLSForClient(cfg *core.Config, identity string) (certFile, keyFile, caFile, tlsMode string) {
	if cfg == nil {
		return "", "", "", ""
	}
	fallbackMode := strings.TrimSpace(cfg.Common.TLSMode)
	if cfg.Local == nil {
		return "", "", "", fallbackMode
	}
	extractMap := func(raw interface{}) map[string]interface{} {
		switch m := raw.(type) {
		case map[string]interface{}:
			return m
		case map[interface{}]interface{}:
			out := make(map[string]interface{}, len(m))
			for k, v := range m {
				if ks, ok := k.(string); ok {
					out[ks] = v
				}
			}
			return out
		}
		return nil
	}
	readTLSBlock := func(m map[string]interface{}) (string, string, string, string) {
		if m == nil {
			return "", "", "", ""
		}
		strVal := func(k string) string {
			if s, ok := m[k].(string); ok {
				return strings.TrimSpace(s)
			}
			return ""
		}
		mode := strVal("mode")
		if mode == "" {
			mode = fallbackMode
		}
		return strVal("cert_file"), strVal("key_file"), strVal("ca_file"), mode
	}

	candidates := []string{identity}
	if under := strings.ReplaceAll(identity, "-", "_"); under != identity {
		candidates = append(candidates, under)
	}
	if dash := strings.ReplaceAll(identity, "_", "-"); dash != identity {
		candidates = append(candidates, dash)
	}
	for _, key := range candidates {
		if svcMap := extractMap(cfg.Local[key]); svcMap != nil {
			if tlsMap := extractMap(svcMap["tls"]); tlsMap != nil {
				cFile, kFile, ca, mode := readTLSBlock(tlsMap)
				if cFile != "" || kFile != "" || ca != "" || mode != "" {
					return cFile, kFile, ca, mode
				}
			}
		}
	}
	if tlsMap := extractMap(cfg.Local["tls"]); tlsMap != nil {
		return readTLSBlock(tlsMap)
	}
	return "", "", "", fallbackMode
}

// -----------------------------------------------------------------------------

// Close cancels pending requests, closes the active socket, and awaits reader/supervisor exit.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		if c.quit != nil {
			close(c.quit)
		}
	})

	c.mu.Lock()
	active := c.conn
	c.conn = nil
	c.synchronized.Store(false)
	c.mu.Unlock()

	var closeErr error
	if active != nil {
		closeErr = active.close()
	}
	c.router.failAll(errors.New("client closed"))
	c.wg.Wait()
	return closeErr
}

// -----------------------------------------------------------------------------

// Watch starts the connection supervisor goroutine that reconnects with exponential backoff
// and re-synchronizes authoritative state on reconnect without calling Receive() directly.
func (c *Client) Watch() {
	if c.quit != nil {
		select {
		case <-c.quit:
			return
		default:
		}
	}
	if !c.watching.CompareAndSwap(false, true) {
		return
	}
	c.RequireSync()

	c.wg.Add(1)
	go func() {
		defer func() {
			c.watching.Store(false)
			c.wg.Done()
		}()

		attempt := 0
		for {
			if c.quit != nil {
				select {
				case <-c.quit:
					return
				default:
				}
			}

			if c.currentConn() != nil {
				select {
				case <-c.quit:
					return
				case <-c.reconnectCh:
				}
				continue
			}

			delay := c.backoff.GetDelay(attempt)
			if c.Handler != nil && c.Handler.parentConfig != nil {
				nowNs := time.Now().UnixNano()
				lastWarn := c.lastReconnectWarnNs.Load()
				if attempt == 0 || lastWarn == 0 || nowNs-lastWarn >= int64(reconnectWarnInterval) {
					c.lastReconnectWarnNs.Store(nowNs)
					c.Handler.parentConfig.GetLogger().Warning("Client: Config server at %s unreachable (attempt %d, retrying in %v)...", c.addr, attempt+1, delay)
				} else {
					c.Handler.parentConfig.GetLogger().Debug("Client: Config server at %s still unreachable (attempt %d, retrying in %v)", c.addr, attempt+1, delay)
				}
			}
			select {
			case <-time.After(delay):
			case <-c.quit:
				return
			}

			if err := c.connect(); err == nil {
				syncCtx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
				_, syncErr := c.GetConfigContext(syncCtx)
				cancel()
				if syncErr == nil {
					attempt = 0
				} else {
					if c.Handler != nil && c.Handler.parentConfig != nil {
						c.Handler.parentConfig.GetLogger().Warning("Client: Post-reconnect GET_SYNC failed (%v); closing unsynchronized connection for retry", syncErr)
					}
					if unsynced := c.currentConn(); unsynced != nil {
						_ = unsynced.close()
						c.detachConn(unsynced)
					}
					attempt++
				}
			} else {
				attempt++
			}
		}
	}()
}

// -----------------------------------------------------------------------------

func (c *Client) request(ctx context.Context, cmd pb.ConfigMsg_Cmd, payload interface{}, version uint64) (*pb.ConfigMsg, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	conn := c.currentConn()
	if conn == nil {
		return nil, fmt.Errorf("%w: client not connected to %s", core.ErrConfigServerOffline, c.addr)
	}

	reqID := c.router.nextID()
	respCh := c.router.register(reqID, cmd, conn)

	data, err := c.Handler.HandleOutgoingWithRequestID(cmd, payload, version, reqID)
	if err != nil {
		c.router.remove(reqID)
		return nil, err
	}

	if err := conn.sock.Send(data); err != nil {
		c.router.remove(reqID)
		_ = conn.close()
		return nil, err
	}

	select {
	case res := <-respCh:
		if res.Err != nil {
			return res.Message, res.Err
		}
		return res.Message, nil
	case <-ctx.Done():
		c.router.remove(reqID)
		if cmd == pb.ConfigMsg_PUT_SYNC || cmd == pb.ConfigMsg_DELETE_SYNC {
			// Ambiguous write outcome: server may have committed while ACK was delayed/lost.
			// Mark unsynchronized and, in managed sync mode, trigger single-flight FullRefresh.
			c.synchronized.Store(false)
			if c.requireSync.Load() {
				c.triggerFullRefresh()
			}
		}
		return nil, ctx.Err()
	case <-conn.done:
		c.router.remove(reqID)
		return nil, fmt.Errorf("connection to %s closed during request", c.addr)
	case <-c.quit:
		c.router.remove(reqID)
		return nil, errors.New("client closed")
	}
}

// -----------------------------------------------------------------------------

// GetConfigContext fetches a full configuration snapshot bounded by ctx.
func (c *Client) GetConfigContext(ctx context.Context) (*core.Config, error) {
	return c.requestSyncContext(ctx, pb.ConfigMsg_GET_SYNC)
}

// GetConfig fetches configuration from the server within DefaultRequestTimeout.
func (c *Client) GetConfig() (*core.Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	return c.GetConfigContext(ctx)
}

// FullRefreshContext explicitly requests the full configuration snapshot bounded by ctx.
func (c *Client) FullRefreshContext(ctx context.Context) (*core.Config, error) {
	return c.requestSyncContext(ctx, pb.ConfigMsg_FULL_REFRESH)
}

// FullRefresh explicitly requests the full configuration from the server within DefaultRequestTimeout.
func (c *Client) FullRefresh() (*core.Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	return c.FullRefreshContext(ctx)
}

func (c *Client) requestSyncContext(ctx context.Context, cmd pb.ConfigMsg_Cmd) (*core.Config, error) {
	_, err := c.request(ctx, cmd, nil, 0)
	if errors.Is(err, core.ErrStaleSnapshot) && ctx.Err() == nil {
		_, err = c.request(ctx, cmd, nil, 0)
	}
	if err != nil {
		return nil, err
	}
	c.synchronized.Store(true)
	return c.Handler.parentConfig, nil
}

// -----------------------------------------------------------------------------

// GetVersion returns the last seen server configuration version.
func (c *Client) GetVersion() uint64 {
	if c.Handler != nil {
		return c.Handler.GetLastSeenVersion()
	}
	return 0
}

// -----------------------------------------------------------------------------

// UpdateConfig sends the entire current live configuration to the server.
func (c *Client) UpdateConfig(cfg *core.Config) error {
	snap := cfg.GetRuntimeSnapshot().Sections
	return c.UpdateConfigMap(&snap)
}

// UpdateConfigMap sends a specific configuration map to the server and waits for ACK.
func (c *Client) UpdateConfigMap(m *map[string]map[string]string) error {
	if m == nil {
		return nil
	}
	return c.UpdateConfigMapWithOCC(m, 0)
}

// UpdateConfigMapWithOCC sends updates to the server with an expected version for Optimistic Concurrency Control.
func (c *Client) UpdateConfigMapWithOCC(updates interface{}, expectedVersion uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	_, _, err := c.UpdateConfigMapWithOCCContext(ctx, updates, expectedVersion)
	return err
}

// UpdateConfigMapWithOCCMeta sends OCC updates within DefaultRequestTimeout and returns committed version and epoch.
func (c *Client) UpdateConfigMapWithOCCMeta(updates interface{}, expectedVersion uint64) (uint64, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	return c.UpdateConfigMapWithOCCContext(ctx, updates, expectedVersion)
}

// UpdateConfigMapWithOCCContext sends OCC updates bounded by ctx and returns the ACKed version and server epoch.
func (c *Client) UpdateConfigMapWithOCCContext(ctx context.Context, updates interface{}, expectedVersion uint64) (uint64, string, error) {
	var payloadMap map[string]map[string]string
	var err error

	switch v := updates.(type) {
	case *map[string]map[string]string:
		if v != nil {
			payloadMap = *v
		}
	case map[string]map[string]string:
		payloadMap = v
	default:
		payloadMap, err = core.ParseSharePayload(updates)
		if err != nil {
			return 0, "", fmt.Errorf("invalid OCC updates payload: %w", err)
		}
	}

	resp, err := c.request(ctx, pb.ConfigMsg_PUT_SYNC, payloadMap, expectedVersion)
	if err != nil {
		return 0, "", err
	}
	if resp == nil {
		return 0, "", nil
	}
	return resp.Version, resp.ServerEpoch, nil
}

// -----------------------------------------------------------------------------

// DeleteKeys sends a deletion request for specific section keys to the server and waits for ACK.
func (c *Client) DeleteKeys(deletions map[string][]string) error {
	return c.DeleteKeysWithOCC(deletions, 0)
}

// DeleteKeysWithOCC sends a deletion request with expected version for OCC validation.
func (c *Client) DeleteKeysWithOCC(deletions map[string][]string, expectedVersion uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	_, _, err := c.DeleteKeysWithOCCContext(ctx, deletions, expectedVersion)
	return err
}

// DeleteKeysWithOCCMeta sends OCC deletions within DefaultRequestTimeout and returns committed version and epoch.
func (c *Client) DeleteKeysWithOCCMeta(deletions map[string][]string, expectedVersion uint64) (uint64, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveTimeout())
	defer cancel()
	return c.DeleteKeysWithOCCContext(ctx, deletions, expectedVersion)
}

// DeleteKeysWithOCCContext sends OCC deletions bounded by ctx and returns the ACKed version and server epoch.
func (c *Client) DeleteKeysWithOCCContext(ctx context.Context, deletions map[string][]string, expectedVersion uint64) (uint64, string, error) {
	if len(deletions) == 0 {
		return 0, "", nil
	}
	resp, err := c.request(ctx, pb.ConfigMsg_DELETE_SYNC, deletions, expectedVersion)
	if err != nil {
		return 0, "", err
	}
	if resp == nil {
		return 0, "", nil
	}
	return resp.Version, resp.ServerEpoch, nil
}

// -----------------------------------------------------------------------------

// IsConnected returns true if the client currently has an active socket connection.
func (c *Client) IsConnected() bool {
	return c.currentConn() != nil
}

// IsSynchronized returns true when the active connection has completed authoritative snapshot sync.
func (c *Client) IsSynchronized() bool {
	return c.currentConn() != nil && c.synchronized.Load()
}

// RequireSync enforces that remote mutations require an active synchronized snapshot.
func (c *Client) RequireSync() {
	c.requireSync.Store(true)
}

// IsReadyForMutation returns true when connected and (if sync is required) synchronized with server state.
func (c *Client) IsReadyForMutation() bool {
	if c.currentConn() == nil {
		return false
	}
	if c.requireSync.Load() && !c.synchronized.Load() {
		return false
	}
	return true
}

// State returns the explicit connection/synchronization lifecycle state.
func (c *Client) State() ClientState {
	if c.isClosing() {
		return StateClosing
	}
	if c.currentConn() == nil {
		return StateDisconnected
	}
	if c.synchronized.Load() {
		return StateSynchronized
	}
	return StateConnected
}
