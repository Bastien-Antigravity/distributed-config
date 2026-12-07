package network

// =============================================================================
// ESSENTIAL PROCESS:
// safe-socket network client managing TCP connection lifecycle, exponential
// backoff reconnection, and real-time bidirectional synchronization with config-server.
//
// DATA FLOW:
// 1. Input: TCP byte streams from config-server containing framed protobuf messages.
// 2. Logic: Uses safe-socket client socket; deserializes payloads through ConfigProtoHandler.
// 3. Output: Dispatches configuration updates to local atomic state and sends client update requests.
//
// KEY PARAMETERS:
// - addr: Target config-server endpoint string (host:port).
// =============================================================================

import (
	"fmt"
	"net"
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

// Client provides an interface to interact with the Config Server.
type Client struct {
	addr      string
	sock      safesocket.Socket
	Handler   *ConfigProtoHandler
	quit      chan struct{}
	closeOnce sync.Once
	backoff   *Backoff
	mu        sync.RWMutex
	watching  atomic.Bool
	syncMu    sync.Mutex
}

// -----------------------------------------------------------------------------

// NewDisconnectedClient initializes a Config Client ready for background Watch() recovery
// without requiring an immediate open TCP socket on cold startup.
func NewDisconnectedClient(addr string, config *core.Config) *Client {
	h := NewConfigHandler("ClientHandler", config)

	c := &Client{
		addr:    addr,
		Handler: h,
		quit:    make(chan struct{}),
		backoff: NewBackoff(config),
	}

	h.SetOnGapDetected(func(expected, received uint64) {
		config.Logger.Warning("Client: Sequence gap detected (expected %d, got %d). Triggering FullRefresh...", expected, received)
		go func() {
			_, _ = c.FullRefresh()
		}()
	})

	return c
}

// -----------------------------------------------------------------------------

// NewClient creates a new Config Client and connects to the server.
func NewClient(addr string, config *core.Config) (*Client, error) {
	c := NewDisconnectedClient(addr, config)
	if err := c.connect(); err != nil {
		return nil, err
	}
	return c, nil
}

// -----------------------------------------------------------------------------

// connect establishes the connection and completes the auto-hello handshake (tcp-hello local, tls-hello remote).
func (c *Client) connect() error {
	// 1. Determine Identity from Config
	identity := c.Handler.parentConfig.Common.Name
	if identity == "" {
		identity = "distributed-config-client"
	}

	// 2. Build Profile String (syntax: profile:identity)
	profile := fmt.Sprintf("auto-hello:%s", identity)

	// 3. Determine Public IP for handshake identity metadata
	publicIP := c.Handler.parentConfig.Common.PublicIP
	if publicIP == "" {
		publicIP = "127.0.0.1"
	}

	sockCfg := safesocket_models.NewHybridSocketConfig(profile, "client", publicIP, safesocket_models.IsDockerRuntime())
	sockCfg.CertFile, sockCfg.KeyFile, sockCfg.CAFile, sockCfg.TLSMode = extractLocalTLSForClient(c.Handler.parentConfig, identity)

	client, err := safesocket.CreateWithConfig(profile, c.addr, sockCfg, "client", false)
	if err != nil {
		c.Handler.parentConfig.Logger.Error("Client: Failed to create socket to %s (using safe-socket): %v", c.addr, err)
		return err
	}

	if err := client.Open(); err != nil {
		_ = client.Close()
		return err
	}

	c.mu.Lock()
	select {
	case <-c.quit:
		c.mu.Unlock()
		_ = client.Close()
		return fmt.Errorf("client closed")
	default:
	}
	if c.sock != nil {
		_ = c.sock.Close()
	}
	c.sock = client
	c.mu.Unlock()
	return nil
}

// -----------------------------------------------------------------------------

func extractLocalTLSForClient(cfg *core.Config, identity string) (certFile, keyFile, caFile, tlsMode string) {
	if cfg == nil || cfg.Local == nil {
		return "", "", "", ""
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
		return strVal("cert_file"), strVal("key_file"), strVal("ca_file"), strVal("mode")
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
	return "", "", "", ""
}

// -----------------------------------------------------------------------------

// Close closes the connection and stops the background listener.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		close(c.quit)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sock != nil {
		err := c.sock.Close()
		c.sock = nil
		return err
	}
	return nil
}

// -----------------------------------------------------------------------------

// Watch starts a background goroutine to handle asynchronous updates (BROADCASTs).
func (c *Client) Watch() {
	if !c.watching.CompareAndSwap(false, true) {
		return
	}

	go func() {
		defer c.watching.Store(false)
		attempt := 0
		for {
			select {
			case <-c.quit:
				return
			default:
				c.mu.RLock()
				sock := c.sock
				c.mu.RUnlock()

				if sock == nil {
					// Try to reconnect
					delay := c.backoff.GetDelay(attempt)
					c.Handler.parentConfig.Logger.Info("Client: Connection lost. Retrying in %v...", delay)
					select {
					case <-time.After(delay):
					case <-c.quit:
						return
					}
					if err := c.connect(); err == nil {
						c.Handler.parentConfig.Logger.Info("Client: Reconnected to %s", c.addr)
						attempt = 0
						// Reset session version before GET_SYNC so a restarted config-server with lower revision is accepted
						c.Handler.ResetSessionVersion()
						// Re-sync after reconnection (send GET_SYNC; the main Watch loop will receive and process it)
						c.mu.RLock()
						reconnectedSock := c.sock
						c.mu.RUnlock()
						if reconnectedSock != nil {
							if syncData, err := c.Handler.HandleOutgoing(pb.ConfigMsg_GET_SYNC, nil); err == nil {
								_ = reconnectedSock.Send(syncData)
							}
						}
					} else {
						attempt++
					}
					continue
				}

				data, err := sock.Receive()
				if err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						continue
					}
					// Connection likely closed or failed
					c.mu.Lock()
					if c.sock == sock {
						_ = c.sock.Close()
						c.sock = nil
					}
					c.mu.Unlock()
					continue
				}
				if len(data) > 0 {
					_ = c.Handler.HandleIncoming(data)
				}
			}
		}
	}()
}

// -----------------------------------------------------------------------------

// GetConfig fetches configuration from the server.
func (c *Client) GetConfig() (*core.Config, error) {
	return c.requestSync(pb.ConfigMsg_GET_SYNC)
}

// FullRefresh explicitly requests the full configuration from the server.
func (c *Client) FullRefresh() (*core.Config, error) {
	return c.requestSync(pb.ConfigMsg_FULL_REFRESH)
}

func (c *Client) requestSync(cmd pb.ConfigMsg_Cmd) (*core.Config, error) {
	// Send request via Handler
	data, err := c.Handler.HandleOutgoing(cmd, nil)
	if err != nil {
		return nil, err
	}

	c.mu.RLock()
	sock := c.sock
	c.mu.RUnlock()
	watching := c.watching.Load()

	if sock != nil {
		c.syncMu.Lock()
		defer c.syncMu.Unlock()

		if watching {
			// Watch() loop is active and is the sole reader on sock.
			// Register a sync notification channel and wait with timeout.
			syncDone := make(chan struct{}, 1)
			c.Handler.SetOnSyncReceived(func() {
				select {
				case syncDone <- struct{}{}:
				default:
				}
			})
			defer c.Handler.SetOnSyncReceived(nil)

			if err := sock.Send(data); err != nil {
				return nil, err
			}

			select {
			case <-syncDone:
				return c.Handler.parentConfig, nil
			case <-time.After(5 * time.Second):
				return c.Handler.parentConfig, fmt.Errorf("timeout waiting for sync response from %s", c.addr)
			case <-c.quit:
				return nil, fmt.Errorf("client closed during sync")
			}
		} else {
			// Boot-time initial sync (Watch has not started yet): loop until GET_SYNC/FULL_REFRESH reply is received,
			// so interleaved BROADCAST_REGISTRY or BROADCAST_SYNC frames do not cause premature return.
			syncReceived := false
			c.Handler.SetOnSyncReceived(func() {
				syncReceived = true
			})
			defer c.Handler.SetOnSyncReceived(nil)

			if err := sock.Send(data); err != nil {
				return nil, err
			}

			for !syncReceived {
				respData, err := sock.Receive()
				if err != nil {
					return nil, err
				}
				if err := c.Handler.HandleIncoming(respData); err != nil {
					return nil, err
				}
			}
		}
	} else {
		return nil, fmt.Errorf("client not connected to %s", c.addr)
	}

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
	return c.UpdateConfigMap(cfg.LiveConfig.Load())
}

// UpdateConfigMap sends a specific configuration map to the server and waits for ACK.
func (c *Client) UpdateConfigMap(m *map[string]map[string]string) error {
	if m == nil {
		return nil
	}
	return c.UpdateConfigMapWithOCC(m, 0)
}

// UpdateConfigMapWithOCC sends updates to the server with an expected version for Optimistic Concurrency Control.
// Returns ErrVersionConflict if the server version does not match expectedVersion.
func (c *Client) UpdateConfigMapWithOCC(updates interface{}, expectedVersion uint64) error {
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
			return fmt.Errorf("invalid OCC updates payload: %w", err)
		}
	}

	data, err := c.Handler.HandleOutgoingWithVersion(pb.ConfigMsg_PUT_SYNC, payloadMap, expectedVersion)
	if err != nil {
		return err
	}

	return c.sendWithUpdateAck(data)
}

// -----------------------------------------------------------------------------

// DeleteKeys sends a deletion request for specific section keys to the server and waits for ACK.
func (c *Client) DeleteKeys(deletions map[string][]string) error {
	return c.DeleteKeysWithOCC(deletions, 0)
}

// DeleteKeysWithOCC sends a deletion request with expected version for OCC validation.
// Returns ErrVersionConflict if the server version does not match expectedVersion.
func (c *Client) DeleteKeysWithOCC(deletions map[string][]string, expectedVersion uint64) error {
	if len(deletions) == 0 {
		return nil
	}
	data, err := c.Handler.HandleOutgoingWithVersion(pb.ConfigMsg_DELETE_SYNC, deletions, expectedVersion)
	if err != nil {
		return err
	}

	return c.sendWithUpdateAck(data)
}

// sendWithUpdateAck transmits a payload and waits for the server ACK or ERROR response.
func (c *Client) sendWithUpdateAck(data []byte) error {
	c.mu.RLock()
	sock := c.sock
	c.mu.RUnlock()
	watching := c.watching.Load()

	if sock == nil {
		return fmt.Errorf("client not connected to %s", c.addr)
	}

	c.syncMu.Lock()
	defer c.syncMu.Unlock()

	if watching {
		resChan := make(chan error, 1)
		c.Handler.SetOnUpdateResult(func(ver uint64, err error) {
			select {
			case resChan <- err:
			default:
			}
		})
		defer c.Handler.SetOnUpdateResult(nil)

		if err := sock.Send(data); err != nil {
			return err
		}

		select {
		case err := <-resChan:
			return err
		case <-time.After(5 * time.Second):
			return fmt.Errorf("timeout waiting for server response from %s", c.addr)
		case <-c.quit:
			return fmt.Errorf("client closed during update")
		}
	} else {
		resReceived := false
		var resErr error
		c.Handler.SetOnUpdateResult(func(ver uint64, err error) {
			resReceived = true
			resErr = err
		})
		defer c.Handler.SetOnUpdateResult(nil)

		if err := sock.Send(data); err != nil {
			return err
		}

		for !resReceived {
			respData, err := sock.Receive()
			if err != nil {
				return err
			}
			_ = c.Handler.HandleIncoming(respData)
		}
		return resErr
	}
}

// IsConnected returns true if the client is currently connected.
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sock != nil
}
