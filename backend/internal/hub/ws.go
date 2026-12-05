package hub

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/push"
	"github.com/gorilla/websocket"
)

type clientConn struct {
	userID string
	ws     *websocket.Conn
	send   chan []byte
}

type runnerConn struct {
	nodeID string
	ws     *websocket.Conn
	mu     sync.Mutex
}

func (rc *runnerConn) sendEnvelope(typ string, payload any) error {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	env := protocol.RunnerEnvelope{Type: typ, Payload: rawPayload}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	_ = rc.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return rc.ws.WriteMessage(websocket.TextMessage, raw)
}

func (s *Server) broadcastEvent(ev *protocol.WSEvent) {
	if ev == nil {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	s.clientsMu.RLock()
	targets := make([]*clientConn, 0, len(s.clients))
	for c := range s.clients {
		targets = append(targets, c)
	}
	s.clientsMu.RUnlock()

	for _, c := range targets {
		if ev.RoomID != "" {
			ok, err := s.store.IsRoomMember(ev.RoomID, c.userID)
			if err != nil || !ok {
				continue
			}
		}
		select {
		case c.send <- raw:
		default:
			// Slow consumer will catch up via /v1/sync
		}
	}
}

func (s *Server) broadcastEvents(events []*protocol.WSEvent) {
	for _, ev := range events {
		s.broadcastEvent(ev)
	}
}

func (s *Server) dispatchToNode(nodeID string, d *protocol.AttemptDispatch) bool {
	if d == nil || nodeID == "" {
		return false
	}
	s.runnersMu.RLock()
	rc := s.runners[nodeID]
	s.runnersMu.RUnlock()
	if rc == nil {
		return false
	}
	if d.GitSync == nil {
		gcfg := s.store.GetGiteaConfig()
		if gcfg.Enabled && gcfg.AutoSyncCode && gcfg.URL != "" && gcfg.Token != "" {
			prevRepo, prevBranch := s.store.GetLastTaskGiteaBranch(d.TaskID)
			branch := "baton/" + d.TaskID
			if prevBranch != "" {
				branch = prevBranch
			}
			d.GitSync = &protocol.GitSyncContext{
				Enabled:        true,
				GiteaURL:       gcfg.URL,
				GiteaToken:     gcfg.Token,
				Owner:          gcfg.Owner,
				RepoName:       prevRepo,
				Branch:         branch,
				PreSyncBranch:  prevBranch,
				AutoCreateRepo: gcfg.AutoCreateRepo,
			}
		}
	}
	if err := rc.sendEnvelope("attempt.dispatch", d); err != nil {
		log.Printf("[hub] dispatch %s to node %s failed: %v", d.AttemptID, nodeID, err)
		return false
	}
	_, _ = s.store.UpdateAttemptState(d.AttemptID, nodeID, protocol.AttemptDispatched, "", "", 0)
	return true
}

func (s *Server) sendCancelToNode(nodeID, attemptID string) {
	s.runnersMu.RLock()
	rc := s.runners[nodeID]
	s.runnersMu.RUnlock()
	if rc != nil {
		_ = rc.sendEnvelope("attempt.cancel", protocol.AttemptCancel{AttemptID: attemptID})
	}
}

func (s *Server) sendPermissionDecisionToNode(nodeID string, d protocol.RunnerPermissionDecision) {
	s.runnersMu.RLock()
	rc := s.runners[nodeID]
	s.runnersMu.RUnlock()
	if rc != nil {
		_ = rc.sendEnvelope("permission.decision", d)
	}
}

func (s *Server) handleClientWS(w http.ResponseWriter, r *http.Request) {
	user, _, err := s.store.AuthenticateSession(extractBearer(r))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "请先登录")
		return
	}
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	cc := &clientConn{
		userID: user.ID,
		ws:     ws,
		send:   make(chan []byte, 128),
	}
	s.clientsMu.Lock()
	s.clients[cc] = struct{}{}
	s.clientsMu.Unlock()

	defer func() {
		s.clientsMu.Lock()
		delete(s.clients, cc)
		s.clientsMu.Unlock()
		_ = ws.Close()
	}()

	// Writer goroutine
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case msg, ok := <-cc.send:
				if !ok {
					return
				}
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := ws.WriteMessage(websocket.TextMessage, msg); err != nil {
					return
				}
			case <-ticker.C:
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := ws.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	ws.SetReadLimit(64 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(65 * time.Second))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(65 * time.Second))
	})

	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			break
		}
		_ = ws.SetReadDeadline(time.Now().Add(65 * time.Second))
	}
	close(cc.send)
	<-done
}

func (s *Server) handleRunnerWS(w http.ResponseWriter, r *http.Request) {
	token := extractBearer(r)
	if token == "" {
		token = r.Header.Get("X-Node-Token")
	}
	node, err := s.store.AuthenticateNode(token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "无效的节点凭据")
		return
	}

	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	rc := &runnerConn{nodeID: node.ID, ws: ws}
	s.runnersMu.Lock()
	if old := s.runners[node.ID]; old != nil {
		_ = old.ws.Close()
	}
	s.runners[node.ID] = rc
	s.runnersMu.Unlock()

	log.Printf("[hub] runner connected: %s (%s)", node.Name, node.ID)

	// Keepalive ping goroutine
	stopPing := make(chan struct{})
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-ticker.C:
				rc.mu.Lock()
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				err := ws.WriteMessage(websocket.PingMessage, nil)
				rc.mu.Unlock()
				if err != nil {
					return
				}
				s.store.TouchNodeLastSeen(node.ID)
			}
		}
	}()

	defer func() {
		close(stopPing)
		s.runnersMu.Lock()
		if s.runners[node.ID] == rc {
			delete(s.runners, node.ID)
		}
		s.runnersMu.Unlock()
		_ = ws.Close()
		log.Printf("[hub] runner disconnected: %s (%s)", node.Name, node.ID)
		if updated, err := s.store.GetNode(node.ID, false); err == nil {
			s.broadcastEvent(&protocol.WSEvent{
				Seq:     s.store.LatestSeq(),
				Type:    "node.updated",
				Payload: updated,
			})
		}
	}()

	ws.SetReadLimit(16 * 1024 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	})

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))

		var env protocol.RunnerEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		s.handleRunnerMessage(node.ID, env)
	}
}

func (s *Server) handleRunnerMessage(nodeID string, env protocol.RunnerEnvelope) {
	switch env.Type {
	case "runner.hello":
		var hello protocol.RunnerHello
		if json.Unmarshal(env.Payload, &hello) != nil {
			return
		}
		updated, err := s.store.UpdateNodeHello(nodeID, hello)
		if err == nil {
			s.broadcastEvent(&protocol.WSEvent{
				Seq:     s.store.LatestSeq(),
				Type:    "node.updated",
				Payload: updated,
			})
		}
		// Flush queued attempts waiting for this node
		if pending, err := s.store.PendingDispatchesForNode(nodeID); err == nil {
			for i := range pending {
				d := pending[i]
				s.dispatchToNode(nodeID, &d)
			}
		}

	case "attempt.ack":
		var ack protocol.AttemptAck
		if json.Unmarshal(env.Payload, &ack) == nil {
			if ev, err := s.store.UpdateAttemptState(ack.AttemptID, nodeID, protocol.AttemptRunning, "已接单，准备执行", "", ack.Seq); err == nil {
				s.broadcastEvent(ev)
			}
		}

	case "attempt.progress":
		var prog protocol.AttemptProgress
		if json.Unmarshal(env.Payload, &prog) == nil {
			if ev, err := s.store.UpdateAttemptState(prog.AttemptID, nodeID, protocol.AttemptRunning, prog.Summary, prog.Chunk, prog.Seq); err == nil {
				s.broadcastEvent(ev)
			}
		}

	case "attempt.permission_request":
		var req protocol.RunnerPermissionRequest
		if json.Unmarshal(env.Payload, &req) == nil {
			if perm, events, err := s.store.CreatePermissionRequest(nodeID, req); err == nil {
				s.broadcastEvents(events)
				if perm != nil {
					s.notifyRoomPush(perm.RoomID, "", push.Payload{
						Title:   "需要工具授权 · " + s.store.GetRoomName(perm.RoomID),
						Body:    truncateRunes(perm.Title+" "+perm.ToolName, 110),
						RoomID:  perm.RoomID,
						Tag:     "perm-" + perm.ID,
						Urgency: "high",
					})
				}
			}
		}

	case "attempt.completed", "attempt.failed", "attempt.interrupted", "attempt.cancelled":
		var res protocol.AttemptResult
		if json.Unmarshal(env.Payload, &res) != nil {
			return
		}
		if res.State == "" {
			switch env.Type {
			case "attempt.completed":
				res.State = protocol.AttemptCompleted
			case "attempt.failed":
				res.State = protocol.AttemptFailed
			case "attempt.interrupted":
				res.State = protocol.AttemptInterrupted
			case "attempt.cancelled":
				res.State = protocol.AttemptCancelled
			}
		}
		events, nextDispatch, nextNodeID, err := s.store.CompleteAttempt(nodeID, res)
		if err != nil {
			log.Printf("[hub] complete attempt %s failed: %v", res.AttemptID, err)
			return
		}
		s.broadcastEvents(events)
		for _, ev := range events {
			if ev != nil && ev.Type == "message.created" && ev.RoomID != "" {
				if msg, ok := ev.Payload.(*protocol.Message); ok && msg != nil {
					titlePrefix := msg.SenderName
					urgency := "normal"
					if res.State == protocol.AttemptFailed || res.State == protocol.AttemptInterrupted {
						titlePrefix = "执行异常 · " + msg.SenderName
						urgency = "high"
					}
					bodyText := msg.Text
					if bodyText == "" {
						bodyText = res.Error
					}
					s.notifyRoomPush(ev.RoomID, "", push.Payload{
						Title:   titlePrefix + " · " + s.store.GetRoomName(ev.RoomID),
						Body:    truncateRunes(bodyText, 110),
						RoomID:  ev.RoomID,
						Tag:     "attempt-" + res.AttemptID,
						Urgency: urgency,
					})
					s.archiveMessageToGitea(ev.RoomID, msg, res.DeliveryArtifactID)
				}
			}
		}
		if nextDispatch != nil && nextNodeID != "" {
			s.dispatchToNode(nextNodeID, nextDispatch)
		}

	case "codex.plans_result":
		var res protocol.CodexReadPlansResult
		if json.Unmarshal(env.Payload, &res) == nil && res.RequestID != "" {
			s.codexMu.Lock()
			ch := s.codexPending[res.RequestID]
			delete(s.codexPending, res.RequestID)
			s.codexMu.Unlock()
			if ch != nil {
				ch <- res
			}
		}

	case "runner.workspace_result":
		var res protocol.RunnerWorkspaceResult
		if json.Unmarshal(env.Payload, &res) == nil && res.RequestID != "" {
			s.wsUpdateMu.Lock()
			ch := s.wsUpdatePending[res.RequestID]
			delete(s.wsUpdatePending, res.RequestID)
			s.wsUpdateMu.Unlock()
			if ch != nil {
				ch <- res
			}
		}

	case "git.sync_result":
		var res protocol.GitSyncResult
		if json.Unmarshal(env.Payload, &res) == nil && res.RequestID != "" {
			s.gitSyncMu.Lock()
			ch := s.gitSyncPending[res.RequestID]
			delete(s.gitSyncPending, res.RequestID)
			s.gitSyncMu.Unlock()
			if ch != nil {
				ch <- res
			}
		}
	}
}
