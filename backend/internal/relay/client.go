package relay

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

// HubClient maintains an outbound tunnel from Baton Hub (e.g. Mac Docker) to Baton Relay (VPS).
type HubClient struct {
	relayURL  string
	token     string
	handler   http.Handler
	connected atomic.Bool
}

func NewHubClient(relayURL, token string, handler http.Handler) *HubClient {
	return &HubClient{
		relayURL: normalizeTunnelURL(relayURL),
		token:    token,
		handler:  handler,
	}
}

func (c *HubClient) Connected() bool {
	return c.connected.Load()
}

func normalizeTunnelURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasPrefix(u, "https://") {
		u = "wss://" + strings.TrimPrefix(u, "https://")
	} else if strings.HasPrefix(u, "http://") {
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	if !strings.HasSuffix(u, "/_relay/tunnel") {
		u += "/_relay/tunnel"
	}
	return u
}

func (c *HubClient) Run(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		connected, err := c.connectOnce(ctx)
		c.connected.Store(false)
		if ctx.Err() != nil {
			return
		}
		if connected {
			// Reset backoff after any healthy session so transient drops heal quickly
			backoff = 2 * time.Second
		}
		if err != nil {
			log.Printf("[hub-relay] tunnel ended: %v (retrying in %s)", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if !connected && backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (c *HubClient) connectOnce(ctx context.Context) (bool, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+c.token)

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, _, err := dialer.DialContext(ctx, c.relayURL, header)
	if err != nil {
		return false, err
	}

	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	sess, err := yamux.Server(newWSConn(ws), cfg)
	if err != nil {
		_ = ws.Close()
		return false, err
	}

	c.connected.Store(true)
	log.Printf("[hub-relay] connected outbound tunnel to %s", c.relayURL)

	srv := &http.Server{Handler: c.handler}
	go func() {
		<-ctx.Done()
		_ = sess.Close()
	}()

	err = srv.Serve(sess)
	_ = sess.Close()
	return true, err
}
