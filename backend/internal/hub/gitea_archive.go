package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/gitea"
	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/store"
	"github.com/google/uuid"
)

func (s *Server) handleNodeWorkspaceUpdate(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	nodeID := r.PathValue("id")

	node, err := s.store.GetNode(nodeID, s.onlineNodeMap()[nodeID])
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if auth.User.Role != protocol.RoleAdmin && node.OwnerUserID != auth.User.ID {
		writeError(w, http.StatusForbidden, "forbidden", "仅管理员或设备所有者可修改该设备的工作区")
		return
	}

	var body struct {
		Action   string `json:"action"` // add | remove | add_root | remove_root | refresh
		ID       string `json:"id"`
		Label    string `json:"label"`
		Path     string `json:"path"`
		ReadOnly bool   `json:"read_only"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	body.Action = strings.TrimSpace(body.Action)
	if body.Action == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请指定工作区操作类型")
		return
	}

	s.runnersMu.RLock()
	rc := s.runners[nodeID]
	s.runnersMu.RUnlock()
	if rc == nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "该设备当前离线，无法远程修改工作区")
		return
	}

	reqID := uuid.NewString()
	ch := make(chan protocol.RunnerWorkspaceResult, 1)
	s.wsUpdateMu.Lock()
	s.wsUpdatePending[reqID] = ch
	s.wsUpdateMu.Unlock()
	defer func() {
		s.wsUpdateMu.Lock()
		delete(s.wsUpdatePending, reqID)
		s.wsUpdateMu.Unlock()
	}()

	if err := rc.sendEnvelope("runner.workspace_update", protocol.RunnerWorkspaceUpdate{
		RequestID: reqID,
		Action:    body.Action,
		ID:        body.ID,
		Label:     body.Label,
		Path:      body.Path,
		ReadOnly:  body.ReadOnly,
	}); err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "发送工作区更新指令失败")
		return
	}

	select {
	case res := <-ch:
		if res.Error != "" {
			writeError(w, http.StatusBadRequest, "workspace_error", res.Error)
			return
		}
		updated, err := s.store.GetNode(nodeID, true)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, updated)
	case <-time.After(15 * time.Second):
		writeError(w, http.StatusGatewayTimeout, "timeout", "等待设备更新工作区超时")
	}
}

func maskGiteaConfig(cfg protocol.GiteaConfig) protocol.GiteaConfig {
	cfg.TokenSet = cfg.Token != ""
	cfg.Token = ""
	return cfg
}

func (s *Server) handleGetGiteaConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetGiteaConfig()
	writeJSON(w, http.StatusOK, maskGiteaConfig(cfg))
}

func (s *Server) handleSaveGiteaConfig(w http.ResponseWriter, r *http.Request) {
	var body protocol.GiteaConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	saved, err := s.store.SaveGiteaConfig(body)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	// Auto-detect Gitea username if Owner is blank and credentials are configured
	if saved.Enabled && saved.URL != "" && saved.Token != "" && saved.Owner == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		u, vErr := gitea.NewClient(saved.URL, saved.Token).VerifyToken(ctx)
		cancel()
		if vErr == nil && u != nil && u.Login != "" {
			saved.Owner = u.Login
			if saved2, err2 := s.store.SaveGiteaConfig(saved); err2 == nil {
				saved = saved2
			}
		}
	}
	writeJSON(w, http.StatusOK, maskGiteaConfig(saved))
}

func (s *Server) handleTestGiteaConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL         string `json:"url"`
		Token       string `json:"token"`
		Owner       string `json:"owner"`
		ArchiveRepo string `json:"archive_repo"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	cur := s.store.GetGiteaConfig()
	gURL := strings.TrimRight(strings.TrimSpace(body.URL), "/")
	if gURL == "" {
		gURL = cur.URL
	}
	token := strings.TrimSpace(body.Token)
	if token == "" {
		token = cur.Token
	}
	archiveRepo := strings.TrimSpace(body.ArchiveRepo)
	if archiveRepo == "" {
		archiveRepo = cur.ArchiveRepo
	}
	if gURL == "" || token == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请填写私有 Gitea 地址和 Access Token")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	client := gitea.NewClient(gURL, token)
	user, err := client.VerifyToken(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "gitea_connect_failed", "连接私有 Gitea 失败: "+err.Error())
		return
	}
	owner := strings.TrimSpace(body.Owner)
	if owner == "" {
		owner = user.Login
	}

	var archiveURL string
	if archiveRepo != "" {
		if repo, rErr := client.EnsurePrivateRepo(ctx, owner, archiveRepo, "Baton knowledge & delivery archive (Mode B)"); rErr == nil && repo != nil {
			archiveURL = repo.HTMLURL
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"username":    user.Login,
		"owner":       owner,
		"url":         gURL,
		"archive_url": archiveURL,
	})
}

func (s *Server) handleGiteaSyncToNode(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r.Context())
	var body struct {
		RoomID      string `json:"room_id"`
		NodeID      string `json:"node_id"`
		WorkspaceID string `json:"workspace_id"`
		RepoName    string `json:"repo_name"`
		Branch      string `json:"branch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	body.RoomID = strings.TrimSpace(body.RoomID)
	body.NodeID = strings.TrimSpace(body.NodeID)
	body.RepoName = strings.TrimSpace(body.RepoName)
	body.Branch = strings.TrimSpace(body.Branch)

	if body.NodeID == "" || body.RepoName == "" || body.Branch == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "缺少目标设备、仓库名或分支名")
		return
	}
	if body.RoomID != "" {
		ok, _ := s.store.IsRoomMember(body.RoomID, auth.User.ID)
		if !ok {
			writeError(w, http.StatusForbidden, "forbidden", "非该会话成员")
			return
		}
	}

	gcfg := s.store.GetGiteaConfig()
	if !gcfg.Enabled || gcfg.URL == "" || gcfg.Token == "" {
		writeError(w, http.StatusBadRequest, "gitea_disabled", "尚未启用私有 Gitea 同步，请先在「管理」页面配置")
		return
	}

	node, err := s.store.GetNode(body.NodeID, s.onlineNodeMap()[body.NodeID])
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	s.runnersMu.RLock()
	rc := s.runners[body.NodeID]
	s.runnersMu.RUnlock()
	if rc == nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", fmt.Sprintf("目标设备「%s」当前离线，无法同步代码", node.Name))
		return
	}

	owner := gcfg.Owner
	if owner == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		if u, uErr := gitea.NewClient(gcfg.URL, gcfg.Token).VerifyToken(ctx); uErr == nil && u != nil {
			owner = u.Login
		}
		cancel()
	}

	reqID := uuid.NewString()
	ch := make(chan protocol.GitSyncResult, 1)
	s.gitSyncMu.Lock()
	s.gitSyncPending[reqID] = ch
	s.gitSyncMu.Unlock()
	defer func() {
		s.gitSyncMu.Lock()
		delete(s.gitSyncPending, reqID)
		s.gitSyncMu.Unlock()
	}()

	if err := rc.sendEnvelope("git.sync", protocol.GitSyncRequest{
		RequestID:   reqID,
		WorkspaceID: body.WorkspaceID,
		RepoName:    body.RepoName,
		Branch:      body.Branch,
		GiteaURL:    gcfg.URL,
		GiteaToken:  gcfg.Token,
		Owner:       owner,
	}); err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "下发 Gitea 同步指令失败")
		return
	}

	select {
	case res := <-ch:
		if res.Error != "" {
			writeError(w, http.StatusBadRequest, "git_sync_failed", res.Error)
			return
		}
		// Post a clear receipt into the chat room so both Windows and Mac see the handoff!
		if body.RoomID != "" {
			metaRaw, _ := json.Marshal(map[string]any{
				"gitea_repo":   body.RepoName,
				"gitea_branch": body.Branch,
				"gitea_commit": res.Commit,
				"gitea_url":    fmt.Sprintf("%s/%s/%s/src/branch/%s", strings.TrimRight(gcfg.URL, "/"), owner, gitea.SafeRepoSlug(body.RepoName), body.Branch),
				"synced_node":  node.Name,
			})
			text := fmt.Sprintf("🔄 **%s** 已从私有 Gitea 同步仓库 `%s`：\n\n%s", node.Name, body.RepoName, res.Summary)
			if _, ev, pErr := s.store.PostMessage(store.PostMessageInput{
				RoomID:     body.RoomID,
				SenderType: protocol.SenderSystem,
				SenderID:   "gitea_sync",
				SenderName: "Gitea 同步",
				Kind:       protocol.MsgKindReceipt,
				Text:       text,
				Metadata:   metaRaw,
			}); pErr == nil {
				s.broadcastEvent(ev)
			}
		}
		writeJSON(w, http.StatusOK, res)
	case <-time.After(45 * time.Second):
		writeError(w, http.StatusGatewayTimeout, "timeout", "等待设备从 Gitea 拉取代码超时")
	}
}

func archiveRoomFolder(roomName, roomID string) string {
	slug := gitea.SafeRepoSlug(roomName)
	shortID := roomID
	if len(shortID) > 8 {
		shortID = shortID[len(shortID)-8:]
	}
	if slug == "" || slug == "baton-project" {
		return "room-" + gitea.SafeRepoSlug(shortID)
	}
	return slug + "-" + gitea.SafeRepoSlug(shortID)
}

// archiveMessageToGitea implements Mode B: asynchronously archives plans, deliveries,
// reviews, receipts, and proactive bot outputs (+ .diff artifacts) to the private archive repo.
func (s *Server) archiveMessageToGitea(roomID string, msg *protocol.Message, diffArtifactID string) {
	if msg == nil || roomID == "" {
		return
	}
	switch msg.Kind {
	case protocol.MsgKindPlan, protocol.MsgKindDelivery, protocol.MsgKindReview, protocol.MsgKindReceipt:
		// archive!
	default:
		if msg.SenderType != protocol.SenderBot {
			return
		}
	}

	gcfg := s.store.GetGiteaConfig()
	if !gcfg.Enabled || !gcfg.AutoArchive || gcfg.URL == "" || gcfg.Token == "" {
		return
	}

	msgCopy := *msg
	roomName := s.store.GetRoomName(roomID)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		client := gitea.NewClient(gcfg.URL, gcfg.Token)
		owner := gcfg.Owner
		if owner == "" {
			u, err := client.VerifyToken(ctx)
			if err != nil {
				log.Printf("[gitea-archive] verify token failed: %v", err)
				return
			}
			owner = u.Login
		}
		repoName := gcfg.ArchiveRepo
		if repoName == "" {
			repoName = "baton-archive"
		}
		repo, err := client.EnsurePrivateRepo(ctx, owner, repoName, "Baton knowledge & delivery archive (Mode B)")
		if err != nil {
			log.Printf("[gitea-archive] ensure archive repo %s/%s failed: %v", owner, repoName, err)
			return
		}
		branch := "main"
		if repo != nil && repo.DefaultBranch != "" {
			branch = repo.DefaultBranch
		}

		ts := msgCopy.CreatedAt.UTC()
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		dateDir := ts.Format("2006-01-02")
		roomDir := archiveRoomFolder(roomName, roomID)
		kindSlug := gitea.SafeRepoSlug(msgCopy.Kind)
		senderSlug := gitea.SafeRepoSlug(msgCopy.SenderName)
		baseName := fmt.Sprintf("rooms/%s/%s/%06d-%s-%s", roomDir, dateDir, msgCopy.Seq, kindSlug, senderSlug)

		var metaMap map[string]any
		if len(msgCopy.Metadata) > 0 {
			_ = json.Unmarshal(msgCopy.Metadata, &metaMap)
		}

		var md strings.Builder
		md.WriteString("---\n")
		md.WriteString(fmt.Sprintf("room: %q\n", roomName))
		md.WriteString(fmt.Sprintf("room_id: %q\n", roomID))
		md.WriteString(fmt.Sprintf("seq: %d\n", msgCopy.Seq))
		md.WriteString(fmt.Sprintf("kind: %q\n", msgCopy.Kind))
		md.WriteString(fmt.Sprintf("sender: %q\n", msgCopy.SenderName))
		if msgCopy.TaskID != "" {
			md.WriteString(fmt.Sprintf("task_id: %q\n", msgCopy.TaskID))
		}
		md.WriteString(fmt.Sprintf("created_at: %q\n", ts.Format(time.RFC3339)))
		if gURL, _ := metaMap["gitea_url"].(string); gURL != "" {
			md.WriteString(fmt.Sprintf("gitea_code_url: %q\n", gURL))
		}
		if gBranch, _ := metaMap["gitea_branch"].(string); gBranch != "" {
			md.WriteString(fmt.Sprintf("gitea_branch: %q\n", gBranch))
		}
		md.WriteString("---\n\n")
		md.WriteString(fmt.Sprintf("# %s · %s (#%d)\n\n", msgCopy.SenderName, strings.ToUpper(msgCopy.Kind), msgCopy.Seq))
		if gURL, _ := metaMap["gitea_url"].(string); gURL != "" {
			gRepo, _ := metaMap["gitea_repo"].(string)
			gBranch, _ := metaMap["gitea_branch"].(string)
			md.WriteString(fmt.Sprintf("> 关联代码分支: [`%s@%s`](%s)\n\n", gRepo, gBranch, gURL))
		}
		md.WriteString(strings.TrimSpace(msgCopy.Text))
		md.WriteString("\n")

		commitMsg := fmt.Sprintf("archive(%s): #%d %s by %s", roomDir, msgCopy.Seq, msgCopy.Kind, msgCopy.SenderName)
		if _, err := client.UpsertFile(ctx, owner, repoName, baseName+".md", branch, commitMsg, []byte(md.String())); err != nil {
			log.Printf("[gitea-archive] upsert %s.md failed: %v", baseName, err)
		}

		// Also archive delivery .diff artifact if present!
		if diffArtifactID != "" {
			if _, diffBytes, err := s.store.GetAttachment(diffArtifactID); err == nil && len(diffBytes) > 0 {
				diffPath := fmt.Sprintf("rooms/%s/%s/%06d-changes.diff", roomDir, dateDir, msgCopy.Seq)
				if _, err := client.UpsertFile(ctx, owner, repoName, diffPath, branch, commitMsg+" (diff)", diffBytes); err != nil {
					log.Printf("[gitea-archive] upsert %s failed: %v", diffPath, err)
				}
			}
		}
	}()
}
