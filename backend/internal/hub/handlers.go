package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/push"
	"github.com/ZynexLab/Baton/backend/internal/store"
	"github.com/google/uuid"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	relayOK := false
	if s.cfg.RelayStatus != nil {
		relayOK = s.cfg.RelayStatus()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"version":         s.cfg.Version,
		"protocol":        protocol.Version,
		"relay_connected": relayOK,
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := s.store.NeedsSetup()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	relayOK := false
	if s.cfg.RelayStatus != nil {
		relayOK = s.cfg.RelayStatus()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instance_name":   s.cfg.InstanceName,
		"version":         s.cfg.Version,
		"protocol":        protocol.Version,
		"setup_required":  needsSetup,
		"relay_connected": relayOK,
		"latest_seq":      s.store.LatestSeq(),
	})
}

func (s *Server) handleEmojis(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"emojis": protocol.EmojiPalette})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		DeviceName  string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	user, token, sessID, err := s.store.SetupAdmin(body.Username, body.DisplayName, body.Password, body.DeviceName)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       user,
		"token":      token,
		"session_id": sessID,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	user, token, sessID, err := s.store.Login(body.Username, body.Password, body.DeviceName)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"token":      token,
		"session_id": sessID,
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InviteCode  string `json:"invite_code"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		DeviceName  string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	user, token, sessID, err := s.store.RegisterWithInvite(body.InviteCode, body.Username, body.DisplayName, body.Password, body.DeviceName)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       user,
		"token":      token,
		"session_id": sessID,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       auth.User,
		"session_id": auth.SessionID,
		"latest_seq": s.store.LatestSeq(),
	})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	list, err := s.store.ListSessions(auth.User.ID, auth.SessionID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	if err := s.store.RevokeSession(auth.User.ID, r.PathValue("id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListInvites(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListInvites()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": list})
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		Role     string `json:"role"`
		TTLHours int    `json:"ttl_hours"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	inv, err := s.store.CreateInvite(auth.User.ID, body.Role, body.TTLHours)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, inv)
}

func (s *Server) handleDeleteInvite(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteInvite(r.PathValue("code")); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleListRooms(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	rooms, err := s.store.ListRooms(auth.User.ID, s.onlineNodeMap())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rooms": rooms})
}

func (s *Server) handleCreateRoom(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		Kind        string   `json:"kind"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		MemberIDs   []string `json:"member_ids"`
		Binding     *struct {
			NodeID       string `json:"node_id"`
			BotID        string `json:"bot_id"`
			WorkspaceID  string `json:"workspace_id"`
			AccessPolicy string `json:"access_policy"`
		} `json:"binding"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	room, ev, err := s.store.CreateRoom(auth.User.ID, body.Kind, body.Name, body.Description, body.MemberIDs)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if body.Binding != nil && body.Binding.NodeID != "" && body.Binding.BotID != "" {
		if _, bEv, bErr := s.store.CreateBinding(store.CreateBindingInput{
			RoomID:       room.ID,
			NodeID:       body.Binding.NodeID,
			BotID:        body.Binding.BotID,
			WorkspaceID:  body.Binding.WorkspaceID,
			AccessPolicy: body.Binding.AccessPolicy,
		}, s.onlineNodeMap()); bErr == nil {
			if updated, gErr := s.store.GetRoom(room.ID, auth.User.ID, s.onlineNodeMap()); gErr == nil {
				room = updated
			}
			s.broadcastEvent(bEv)
		}
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusCreated, room)
}

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	room, err := s.store.GetRoom(r.PathValue("id"), auth.User.ID, s.onlineNodeMap())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (s *Server) handleAddRoomMember(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		UserID string `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.UserID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请指定要加入的成员")
		return
	}
	room, ev, err := s.store.AddRoomMember(r.PathValue("id"), auth.User.ID, body.UserID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusOK, room)
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	var body struct {
		Seq int64 `json:"seq"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ev, err := s.store.MarkRoomRead(roomID, auth.User.ID, body.Seq)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	msgs, err := s.store.ListMessages(roomID, auth.User.ID, before, limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	var body struct {
		ClientMsgID   string          `json:"client_msg_id"`
		Kind          string          `json:"kind"`
		Text          string          `json:"text"`
		ReplyToID     string          `json:"reply_to_id"`
		AttachmentIDs []string        `json:"attachment_ids"`
		Metadata      json.RawMessage `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" && len(body.AttachmentIDs) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息正文和附件不能同时为空")
		return
	}
	if len(body.AttachmentIDs) > 8 {
		writeError(w, http.StatusBadRequest, "invalid_request", "单条消息最多附带 8 个附件")
		return
	}
	msg, ev, err := s.store.PostMessage(store.PostMessageInput{
		RoomID:        roomID,
		SenderType:    protocol.SenderUser,
		SenderID:      auth.User.ID,
		SenderName:    auth.User.DisplayName,
		Kind:          body.Kind,
		Text:          text,
		ReplyToID:     body.ReplyToID,
		AttachmentIDs: body.AttachmentIDs,
		Metadata:      body.Metadata,
		ClientMsgID:   body.ClientMsgID,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	preview := text
	if preview == "" && len(body.AttachmentIDs) > 0 {
		preview = fmt.Sprintf("[发来 %d 个附件]", len(body.AttachmentIDs))
	}
	s.notifyRoomPush(roomID, auth.User.ID, push.Payload{
		Title:  fmt.Sprintf("%s · %s", auth.User.DisplayName, s.store.GetRoomName(roomID)),
		Body:   truncateRunes(preview, 100),
		RoomID: roomID,
		Tag:    "msg-" + roomID,
	})
	if msg.Kind == protocol.MsgKindPlan {
		s.archiveMessageToGitea(roomID, msg, "")
	}
	writeJSON(w, http.StatusCreated, msg)
}

func (s *Server) handleToggleReaction(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		Emoji   string `json:"emoji"`
		Present bool   `json:"present"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	msg, ev, err := s.store.ToggleReaction(r.PathValue("id"), auth.User.ID, body.Emoji, body.Present)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusOK, msg)
}

// Supports both User Bearer token and Runner Node token so Runners can upload diffs/generated images!
func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("id")
	token := extractBearer(r)
	if token == "" {
		token = r.Header.Get("X-Node-Token")
	}

	creatorID := ""
	if user, _, err := s.store.AuthenticateSession(token); err == nil {
		ok, _ := s.store.IsRoomMember(roomID, user.ID)
		if !ok {
			writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
			return
		}
		creatorID = user.ID
	} else if node, err := s.store.AuthenticateNode(token); err == nil {
		creatorID = node.ID
	} else {
		writeError(w, http.StatusUnauthorized, "unauthorized", "请先认证")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 52*1024*1024)
	if err := r.ParseMultipartForm(52 * 1024 * 1024); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "附件超过 50 MiB 限制")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "缺少 file 字段")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "读取文件失败")
		return
	}
	kind := r.FormValue("kind")
	mime := header.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = http.DetectContentType(data)
	}
	if kind == "" {
		if strings.HasPrefix(mime, "image/") {
			kind = "image"
		} else if strings.HasSuffix(strings.ToLower(header.Filename), ".diff") {
			kind = "diff"
		} else {
			kind = "file"
		}
	}

	var width, height int
	if kind == "image" {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			width, height = cfg.Width, cfg.Height
		}
	}

	att, err := s.store.SaveAttachment(roomID, creatorID, kind, header.Filename, mime, width, height, data)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, att)
}

func (s *Server) handleDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	attID := r.PathValue("id")
	token := extractBearer(r)
	if token == "" {
		token = r.Header.Get("X-Node-Token")
	}

	att, data, err := s.store.GetAttachment(attID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	authorized := false
	if user, _, err := s.store.AuthenticateSession(token); err == nil {
		if ok, _ := s.store.IsRoomMember(att.RoomID, user.ID); ok {
			authorized = true
		}
	} else if _, err := s.store.AuthenticateNode(token); err == nil {
		authorized = true
	}
	if !authorized {
		writeError(w, http.StatusForbidden, "forbidden", "无权访问该附件")
		return
	}

	w.Header().Set("Content-Type", att.Mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", att.Name, url.PathEscape(att.Name)))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, lastSeq, err := s.store.SyncEvents(auth.User.ID, since, limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if events == nil {
		events = []protocol.WSEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events":   events,
		"next_seq": lastSeq,
	})
}

func (s *Server) handleCreatePairingCode(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		TTLMinutes int `json:"ttl_minutes"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	pc, err := s.store.CreateNodePairingCode(auth.User.ID, body.TTLMinutes)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, pc)
}

func (s *Server) handlePairNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
		Name string `json:"name"`
		OS   string `json:"os"`
		Arch string `json:"arch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	node, token, err := s.store.PairNode(body.Code, body.Name, body.OS, body.Arch)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(&protocol.WSEvent{
		Seq:     s.store.LatestSeq(),
		Type:    "node.updated",
		Payload: node,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"node":  node,
		"token": token,
	})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes(s.onlineNodeMap())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if nodes == nil {
		nodes = []protocol.Node{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (s *Server) handleRenameNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	nodeID := r.PathValue("id")
	if err := s.store.RenameNode(nodeID, body.Name); err != nil {
		writeStoreErr(w, err)
		return
	}
	node, _ := s.store.GetNode(nodeID, s.onlineNodeMap()[nodeID])
	s.broadcastEvent(&protocol.WSEvent{Seq: s.store.LatestSeq(), Type: "node.updated", Payload: node})
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleRevokeNode(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	if err := s.store.RevokeNode(nodeID); err != nil {
		writeStoreErr(w, err)
		return
	}
	s.runnersMu.Lock()
	if rc := s.runners[nodeID]; rc != nil {
		_ = rc.ws.Close()
		delete(s.runners, nodeID)
	}
	s.runnersMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCodexPlans(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	var body struct {
		Link   string `json:"link"`
		Cursor string `json:"cursor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Link) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请提供 Codex 会话链接")
		return
	}
	s.runnersMu.RLock()
	rc := s.runners[nodeID]
	s.runnersMu.RUnlock()
	if rc == nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "该设备当前离线，无法读取本机 Codex 会话")
		return
	}

	reqID := uuid.NewString()
	ch := make(chan protocol.CodexReadPlansResult, 1)
	s.codexMu.Lock()
	s.codexPending[reqID] = ch
	s.codexMu.Unlock()
	defer func() {
		s.codexMu.Lock()
		delete(s.codexPending, reqID)
		s.codexMu.Unlock()
	}()

	if err := rc.sendEnvelope("codex.read_plans", protocol.CodexReadPlansRequest{
		RequestID: reqID,
		Link:      body.Link,
		Cursor:    body.Cursor,
	}); err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "发送读取请求失败")
		return
	}

	select {
	case res := <-ch:
		if res.Error != "" {
			writeError(w, http.StatusBadRequest, "codex_error", res.Error)
			return
		}
		writeJSON(w, http.StatusOK, res)
	case <-time.After(25 * time.Second):
		writeError(w, http.StatusGatewayTimeout, "timeout", "读取 Codex 会话超时")
	}
}

func (s *Server) handleCreateBinding(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	var body struct {
		NodeID              string `json:"node_id"`
		BotID               string `json:"bot_id"`
		WorkspaceID         string `json:"workspace_id"`
		AccessPolicy        string `json:"access_policy"`
		AutoReviewBindingID string `json:"auto_review_binding_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	binding, ev, err := s.store.CreateBinding(store.CreateBindingInput{
		RoomID:              roomID,
		NodeID:              body.NodeID,
		BotID:               body.BotID,
		WorkspaceID:         body.WorkspaceID,
		AccessPolicy:        body.AccessPolicy,
		AutoReviewBindingID: body.AutoReviewBindingID,
	}, s.onlineNodeMap())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusCreated, binding)
}

func (s *Server) handleDeleteBinding(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	ev, err := s.store.DeleteBinding(roomID, r.PathValue("bindingId"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	var body struct {
		RequestID       string   `json:"request_id"`
		BindingID       string   `json:"binding_id"`
		SourceMessageID string   `json:"source_message_id"`
		ContinueTaskID  string   `json:"continue_task_id"`
		Instruction     string   `json:"instruction"`
		WorkflowID      string   `json:"workflow_id"`
		AttachmentIDs   []string `json:"attachment_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	res, err := s.store.CreateTask(store.CreateTaskInput{
		RoomID:          roomID,
		UserID:          auth.User.ID,
		UserName:        auth.User.DisplayName,
		RequestID:       body.RequestID,
		BindingID:       body.BindingID,
		SourceMessageID: body.SourceMessageID,
		ContinueTaskID:  body.ContinueTaskID,
		Instruction:     body.Instruction,
		WorkflowID:      body.WorkflowID,
		AttachmentIDs:   body.AttachmentIDs,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if !res.Deduplicate {
		s.broadcastEvents(res.Events)
		if res.Dispatch != nil && res.Attempt != nil {
			s.dispatchToNode(res.Attempt.NodeID, res.Dispatch)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"task":    res.Task,
		"attempt": res.Attempt,
	})
}

func (s *Server) handleListRoomTasks(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	roomID := r.PathValue("id")
	ok, _ := s.store.IsRoomMember(roomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	tasks, err := s.store.ListRoomTasks(roomID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	task, err := s.store.GetTask(r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ok, _ := s.store.IsRoomMember(task.RoomID, auth.User.ID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleCancelAttempt(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	attemptID := r.PathValue("id")
	nodeID, wasRunning, ev, err := s.store.CancelQueuedAttempt(attemptID, auth.User.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if ev != nil {
		s.broadcastEvent(ev)
	}
	if wasRunning {
		s.sendCancelToNode(nodeID, attemptID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancel_sent": wasRunning})
}

func (s *Server) handleRetryAttempt(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	att, dispatch, events, err := s.store.RetryAttempt(r.PathValue("id"), auth.User.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvents(events)
	if dispatch != nil && att != nil {
		s.dispatchToNode(att.NodeID, dispatch)
	}
	writeJSON(w, http.StatusCreated, att)
}

func (s *Server) handleDecidePermission(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		OptionID string `json:"option_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.OptionID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请选择授权操作")
		return
	}
	perm, nodeID, ev, err := s.store.ResolvePermission(r.PathValue("id"), auth.User.ID, auth.User.DisplayName, body.OptionID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	s.sendPermissionDecisionToNode(nodeID, protocol.RunnerPermissionDecision{
		PermissionID: perm.ID,
		AttemptID:    perm.AttemptID,
		OptionID:     perm.ChosenOptionID,
	})
	writeJSON(w, http.StatusOK, perm)
}

func (s *Server) handleStaticSPA(w http.ResponseWriter, r *http.Request) {
	if s.cfg.WebFS == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="font-family:-apple-system,sans-serif;padding:40px"><h2>Baton Hub</h2><p>API is running on <code>/v1</code>. Build the frontend in <code>web/</code> to serve the embedded UI.</p></body></html>`))
		return
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if cleaned == "" {
		cleaned = "index.html"
	}
	if f, err := s.cfg.WebFS.Open(cleaned); err == nil {
		_ = f.Close()
		http.FileServer(http.FS(s.cfg.WebFS)).ServeHTTP(w, r)
		return
	}
	// SPA fallback to index.html
	data, err := fs.ReadFile(s.cfg.WebFS, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="font-family:-apple-system,sans-serif;padding:40px"><h2>Baton Hub</h2><p>API is running on <code>/v1</code>. Run <code>npm --prefix web run build:embed</code> to embed the Web UI.</p></body></html>`))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func (s *Server) handleVAPIDPublicKey(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"public_key": s.vapidKeys.PublicKey,
		"enabled":    s.vapidKeys.PublicKey != "",
	})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		Endpoint   string `json:"endpoint"`
		DeviceName string `json:"device_name"`
		Keys       struct {
			P256DH string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "订阅参数格式错误")
		return
	}
	if err := s.store.SavePushSubscription(auth.User.ID, body.Endpoint, body.Keys.P256DH, body.Keys.Auth, body.DeviceName); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Endpoint) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "缺少 endpoint")
		return
	}
	if err := s.store.DeletePushSubscription(auth.User.ID, body.Endpoint); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) authenticateNodeRequest(r *http.Request) (*protocol.Node, error) {
	token := extractBearer(r)
	if token == "" {
		token = r.Header.Get("X-Node-Token")
	}
	return s.store.AuthenticateNode(token)
}

func (s *Server) handleBotListBindings(w http.ResponseWriter, r *http.Request) {
	node, err := s.authenticateNodeRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "无效的节点凭据")
		return
	}
	list, err := s.store.ListBindingsForNode(node.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":   node.ID,
		"node_name": node.Name,
		"bindings":  list,
	})
}

func (s *Server) handleBotPostMessage(w http.ResponseWriter, r *http.Request) {
	node, err := s.authenticateNodeRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "无效的节点凭据")
		return
	}
	var body struct {
		BindingID     string          `json:"binding_id"`
		RoomID        string          `json:"room_id"`
		BotID         string          `json:"bot_id"`
		SenderName    string          `json:"sender_name"`
		Kind          string          `json:"kind"`
		Text          string          `json:"text"`
		AttachmentIDs []string        `json:"attachment_ids"`
		Metadata      json.RawMessage `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if strings.TrimSpace(body.Text) == "" && len(body.AttachmentIDs) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息正文和附件不能同时为空")
		return
	}
	msg, ev, err := s.store.PostBotMessage(node.ID, store.PostBotMessageInput{
		BindingID:     body.BindingID,
		RoomID:        body.RoomID,
		BotID:         body.BotID,
		SenderName:    body.SenderName,
		Kind:          body.Kind,
		Text:          body.Text,
		AttachmentIDs: body.AttachmentIDs,
		Metadata:      body.Metadata,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.broadcastEvent(ev)
	preview := msg.Text
	if preview == "" && len(msg.Attachments) > 0 {
		preview = fmt.Sprintf("[发送了 %d 个附件]", len(msg.Attachments))
	}
	s.notifyRoomPush(msg.RoomID, "", push.Payload{
		Title:   fmt.Sprintf("%s · %s", msg.SenderName, s.store.GetRoomName(msg.RoomID)),
		Body:    truncateRunes(preview, 110),
		RoomID:  msg.RoomID,
		Tag:     "bot-" + msg.RoomID,
		Urgency: "normal",
	})
	s.archiveMessageToGitea(msg.RoomID, msg, "")
	writeJSON(w, http.StatusCreated, msg)
}
