package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/push"
	"github.com/ZynexLab/Baton/backend/internal/store"
	"github.com/gorilla/websocket"
)

type Config struct {
	InstanceName string
	Version      string
	RelayStatus  func() bool
	WebFS        fs.FS
}

type Server struct {
	store *store.Store
	cfg   Config
	mux   *http.ServeMux

	upgrader websocket.Upgrader

	clientsMu sync.RWMutex
	clients   map[*clientConn]struct{}

	runnersMu sync.RWMutex
	runners   map[string]*runnerConn

	codexMu      sync.Mutex
	codexPending map[string]chan protocol.CodexReadPlansResult

	wsUpdateMu      sync.Mutex
	wsUpdatePending map[string]chan protocol.RunnerWorkspaceResult

	gitSyncMu      sync.Mutex
	gitSyncPending map[string]chan protocol.GitSyncResult

	vapidKeys  push.VAPIDKeys
	pushClient *http.Client
}

func NewServer(st *store.Store, cfg Config) *Server {
	if cfg.InstanceName == "" {
		cfg.InstanceName = "Baton"
	}
	if cfg.Version == "" {
		cfg.Version = "1.0.0"
	}
	vapidKeys, err := st.GetOrCreateVAPIDKeys()
	if err != nil {
		log.Printf("[hub] init VAPID keys failed (web push disabled): %v", err)
	}
	s := &Server{
		store: st,
		cfg:   cfg,
		mux:   http.NewServeMux(),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
		clients:         make(map[*clientConn]struct{}),
		runners:         make(map[string]*runnerConn),
		codexPending:    make(map[string]chan protocol.CodexReadPlansResult),
		wsUpdatePending: make(map[string]chan protocol.RunnerWorkspaceResult),
		gitSyncPending:  make(map[string]chan protocol.GitSyncResult),
		vapidKeys:       vapidKeys,
		pushClient:      &http.Client{Timeout: 12 * time.Second},
	}
	s.registerRoutes()
	return s
}

func (s *Server) notifyRoomPush(roomID, excludeUserID string, payload push.Payload) {
	if s.vapidKeys.PublicKey == "" || roomID == "" {
		return
	}
	subs, err := s.store.ListPushSubscriptionsForRoom(roomID, excludeUserID)
	if err != nil || len(subs) == 0 {
		return
	}
	if payload.RoomID == "" {
		payload.RoomID = roomID
	}
	if payload.URL == "" {
		payload.URL = "/?room=" + roomID
	}
	go func() {
		for _, rec := range subs {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			err := push.Send(ctx, s.pushClient, s.vapidKeys, push.Subscription{
				Endpoint: rec.Endpoint,
				P256DH:   rec.P256DH,
				Auth:     rec.Auth,
			}, payload)
			cancel()
			if errors.Is(err, push.ErrSubscriptionExpired) {
				_ = s.store.DeletePushSubscription("", rec.Endpoint)
			}
		}
	}()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// CORS headers for Tauri desktop clients and cross-origin web dev
	origin := r.Header.Get("Origin")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Node-Token")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	// System & Info
	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/info", s.handleInfo)
	s.mux.HandleFunc("GET /v1/emojis", s.handleEmojis)

	// Auth & Invites
	s.mux.HandleFunc("POST /v1/auth/setup", s.handleSetup)
	s.mux.HandleFunc("POST /v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /v1/auth/register", s.handleRegister)
	s.mux.HandleFunc("GET /v1/auth/me", s.requireUser(s.handleMe))
	s.mux.HandleFunc("GET /v1/auth/sessions", s.requireUser(s.handleListSessions))
	s.mux.HandleFunc("DELETE /v1/auth/sessions/{id}", s.requireUser(s.handleRevokeSession))

	s.mux.HandleFunc("GET /v1/invites", s.requireAdmin(s.handleListInvites))
	s.mux.HandleFunc("POST /v1/invites", s.requireAdmin(s.handleCreateInvite))
	s.mux.HandleFunc("DELETE /v1/invites/{code}", s.requireAdmin(s.handleDeleteInvite))
	s.mux.HandleFunc("GET /v1/users", s.requireUser(s.handleListUsers))

	// Rooms, Messages, Reactions, Attachments, Sync
	s.mux.HandleFunc("GET /v1/rooms", s.requireUser(s.handleListRooms))
	s.mux.HandleFunc("POST /v1/rooms", s.requireUser(s.handleCreateRoom))
	s.mux.HandleFunc("GET /v1/rooms/{id}", s.requireUser(s.handleGetRoom))
	s.mux.HandleFunc("POST /v1/rooms/{id}/members", s.requireUser(s.handleAddRoomMember))
	s.mux.HandleFunc("POST /v1/rooms/{id}/read", s.requireUser(s.handleMarkRead))
	s.mux.HandleFunc("GET /v1/rooms/{id}/messages", s.requireUser(s.handleListMessages))
	s.mux.HandleFunc("POST /v1/rooms/{id}/messages", s.requireUser(s.handlePostMessage))
	s.mux.HandleFunc("POST /v1/messages/{id}/reactions", s.requireUser(s.handleToggleReaction))

	s.mux.HandleFunc("POST /v1/rooms/{id}/attachments", s.handleUploadAttachment)
	s.mux.HandleFunc("GET /v1/attachments/{id}", s.handleDownloadAttachment)
	s.mux.HandleFunc("GET /v1/sync", s.requireUser(s.handleSync))

	// Nodes, Bindings, Tasks, Permissions
	s.mux.HandleFunc("POST /v1/nodes/pairing-codes", s.requireAdmin(s.handleCreatePairingCode))
	s.mux.HandleFunc("POST /v1/nodes/pair", s.handlePairNode)
	s.mux.HandleFunc("GET /v1/nodes", s.requireUser(s.handleListNodes))
	s.mux.HandleFunc("PATCH /v1/nodes/{id}", s.requireUser(s.handleRenameNode))
	s.mux.HandleFunc("DELETE /v1/nodes/{id}", s.requireAdmin(s.handleRevokeNode))
	s.mux.HandleFunc("POST /v1/nodes/{id}/workspaces", s.requireUser(s.handleNodeWorkspaceUpdate))
	s.mux.HandleFunc("POST /v1/nodes/{id}/codex-plans", s.requireUser(s.handleCodexPlans))

	// Private Gitea Auto-Sync & Mode B Knowledge Archive
	s.mux.HandleFunc("GET /v1/gitea/config", s.requireUser(s.handleGetGiteaConfig))
	s.mux.HandleFunc("PUT /v1/gitea/config", s.requireAdmin(s.handleSaveGiteaConfig))
	s.mux.HandleFunc("POST /v1/gitea/test", s.requireAdmin(s.handleTestGiteaConfig))
	s.mux.HandleFunc("POST /v1/gitea/sync-to-node", s.requireUser(s.handleGiteaSyncToNode))

	s.mux.HandleFunc("POST /v1/rooms/{id}/bindings", s.requireUser(s.handleCreateBinding))
	s.mux.HandleFunc("DELETE /v1/rooms/{id}/bindings/{bindingId}", s.requireUser(s.handleDeleteBinding))

	s.mux.HandleFunc("POST /v1/rooms/{id}/tasks", s.requireUser(s.handleCreateTask))
	s.mux.HandleFunc("GET /v1/rooms/{id}/tasks", s.requireUser(s.handleListRoomTasks))
	s.mux.HandleFunc("GET /v1/tasks/{id}", s.requireUser(s.handleGetTask))
	s.mux.HandleFunc("POST /v1/attempts/{id}/cancel", s.requireUser(s.handleCancelAttempt))
	s.mux.HandleFunc("POST /v1/attempts/{id}/retry", s.requireUser(s.handleRetryAttempt))
	s.mux.HandleFunc("POST /v1/permissions/{id}/decide", s.requireUser(s.handleDecidePermission))

	// Native Web Push (VAPID)
	s.mux.HandleFunc("GET /v1/push/vapid-public-key", s.handleVAPIDPublicKey)
	s.mux.HandleFunc("POST /v1/push/subscribe", s.requireUser(s.handlePushSubscribe))
	s.mux.HandleFunc("DELETE /v1/push/subscribe", s.requireUser(s.handlePushUnsubscribe))

	// Proactive Bot Messaging (authenticated via Runner Node Token)
	s.mux.HandleFunc("GET /v1/bot/bindings", s.handleBotListBindings)
	s.mux.HandleFunc("POST /v1/bot/messages", s.handleBotPostMessage)

	// WebSockets
	s.mux.HandleFunc("GET /v1/ws/client", s.handleClientWS)
	s.mux.HandleFunc("GET /v1/ws/runner", s.handleRunnerWS)

	// Embedded Web SPA fallback
	s.mux.HandleFunc("/", s.handleStaticSPA)
}

type authContext struct {
	User      *protocol.User
	SessionID string
}

type ctxKey string

const authKey ctxKey = "auth"

func getAuth(ctx context.Context) authContext {
	v, _ := ctx.Value(authKey).(authContext)
	return v
}

func extractBearer(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if q := r.URL.Query().Get("token"); q != "" {
		return q
	}
	return ""
}

func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, sessID, err := s.store.AuthenticateSession(extractBearer(r))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		ctx := context.WithValue(r.Context(), authKey, authContext{User: user, SessionID: sessID})
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if getAuth(r.Context()).User.Role != protocol.RoleAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "仅管理员可执行此操作")
			return
		}
		next(w, r)
	})
}

func (s *Server) onlineNodeMap() map[string]bool {
	s.runnersMu.RLock()
	defer s.runnersMu.RUnlock()
	m := make(map[string]bool, len(s.runners))
	for id := range s.runners {
		m[id] = true
	}
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"code":    code,
		"message": msg,
	})
}

func writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized", "认证失败或凭据无效")
	case errors.Is(err, store.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "没有执行该操作的权限")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "目标资源不存在")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "请求冲突或已被处理")
	case errors.Is(err, store.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
