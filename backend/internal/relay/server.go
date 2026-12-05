package relay

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

// Server runs on a public cloud VPS. Baton Hub connects outbound to /tunnel,
// and all external HTTP & WebSocket traffic is transparently proxied to Hub.
type Server struct {
	token       string
	mu          sync.RWMutex
	session     *yamux.Session
	connectedAt time.Time
	upgrader    websocket.Upgrader
	proxy       *httputil.ReverseProxy
}

func NewServer(token string) *Server {
	s := &Server{
		token: token,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}

	target, _ := url.Parse("http://baton-hub.internal")
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	proxy.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			sess := s.getSession()
			if sess == nil || sess.IsClosed() {
				return nil, errors.New("hub tunnel is offline")
			}
			return sess.Open()
		},
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    "hub_offline",
			"message": "Baton Hub is currently offline or reconnecting to relay.",
		})
	}
	s.proxy = proxy
	return s
}

func (s *Server) getSession() *yamux.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.session
}

func (s *Server) getSessionInfo() (*yamux.Session, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.session, s.connectedAt
}

func (s *Server) setSession(sess *yamux.Session) {
	s.mu.Lock()
	old := s.session
	s.session = sess
	s.connectedAt = time.Now().UTC()
	s.mu.Unlock()
	if old != nil && !old.IsClosed() {
		_ = old.Close()
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/_relay/health" {
		sess, connAt := s.getSessionInfo()
		online := sess != nil && !sess.IsClosed()
		resp := map[string]any{
			"status":     "ok",
			"hub_online": online,
		}
		if online && !connAt.IsZero() {
			resp["connected_at"] = connAt.Format(time.RFC3339)
			resp["uptime_seconds"] = int64(time.Since(connAt).Seconds())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	if r.URL.Path == "/_relay/tunnel" {
		s.handleTunnel(w, r)
		return
	}

	s.proxy.ServeHTTP(w, r)
}

func (s *Server) handleTunnel(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.token == "" || subtle.ConstantTimeCompare([]byte(auth), []byte(s.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[relay] tunnel upgrade error: %v", err)
		return
	}

	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	sess, err := yamux.Client(newWSConn(ws), cfg)
	if err != nil {
		log.Printf("[relay] yamux client error: %v", err)
		_ = ws.Close()
		return
	}

	s.setSession(sess)
	log.Printf("[relay] hub tunnel connected from %s", r.RemoteAddr)

	<-sess.CloseChan()
	log.Printf("[relay] hub tunnel disconnected (%s)", r.RemoteAddr)
}
