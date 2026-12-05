package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/adapters"
	"github.com/ZynexLab/Baton/backend/internal/bots"
	"github.com/ZynexLab/Baton/backend/internal/evidence"
	"github.com/ZynexLab/Baton/backend/internal/gitea"
	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/gorilla/websocket"
)

type Runner struct {
	cfgMu   sync.Mutex
	cfg     *Config
	cfgPath string
	state   *LocalState

	connMu       sync.Mutex
	ws           *websocket.Conn
	activeHubURL string

	activeMu sync.Mutex
	cancels  map[string]context.CancelFunc

	permMu sync.Mutex
	perms  map[string]chan protocol.RunnerPermissionDecision

	wsLocksMu sync.Mutex
	wsLocks   map[string]*sync.Mutex

	plugins map[string]bots.Manifest
}

func (r *Runner) SetConfigPath(path string) {
	r.cfgMu.Lock()
	r.cfgPath = path
	r.cfgMu.Unlock()
}

func New(cfg *Config) (*Runner, error) {
	st, err := OpenLocalState(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	_ = st.RecoverCrashedRuns()

	r := &Runner{
		cfg:     cfg,
		state:   st,
		cancels: make(map[string]context.CancelFunc),
		perms:   make(map[string]chan protocol.RunnerPermissionDecision),
		wsLocks: make(map[string]*sync.Mutex),
		plugins: make(map[string]bots.Manifest),
	}
	r.reloadPlugins()
	return r, nil
}

func (r *Runner) Close() error {
	return r.state.Close()
}

func (r *Runner) reloadPlugins() {
	r.plugins = make(map[string]bots.Manifest)
	for _, p := range bots.LoadPlugins(r.cfg.BotsDir) {
		r.plugins[p.ID] = p
	}
}

func (r *Runner) buildHello() protocol.RunnerHello {
	r.reloadPlugins()
	r.cfgMu.Lock()
	effWS := r.cfg.EffectiveWorkspaces()
	roots := append([]string(nil), r.cfg.WorkspaceRoots...)
	r.cfgMu.Unlock()

	wsSpecs := make([]protocol.WorkspaceSpec, 0, len(effWS))
	for _, w := range effWS {
		wsSpecs = append(wsSpecs, protocol.WorkspaceSpec{
			ID:             w.ID,
			Label:          w.Label,
			ReadOnly:       w.ReadOnly,
			AutoDiscovered: w.AutoDiscovered,
		})
	}

	botSpecs := []protocol.BotSpec{
		{
			ID:                "project-helper",
			Name:              "项目助手",
			Kind:              protocol.BotKindBuiltin,
			Description:       "内置连通测试与回图助手：发送「生成回执 青松」写入本地回执文件，或附带图片发送「/回图」",
			Triggers:          []string{"/回图", "青松"},
			RequiresWorkspace: false,
			Available:         true,
			AuthReady:         true,
			StatusNote:        "本地就绪",
		},
	}

	for _, actor := range []struct {
		id, name, desc, ext string
	}{
		{"codex", "Codex", "OpenAI Codex App Server（读取会话方案、编写方案与续接线程）", "OpenAI"},
		{"dsh", "DSH", "DeepSeek Harness ACP（在工作区执行代码修改与测试，支持工具授权）", "DeepSeek"},
		{"antigravity", "Antigravity", "Google Antigravity ACP（自动审核代码改动 Diff 并给出建议）", "Google"},
	} {
		path := adapters.FindTool(actor.id, r.cfg.ToolOverrides[actor.id])
		avail := path != ""
		note := "未检测到本机 CLI"
		if avail {
			note = "已检测到本机 CLI"
		}
		botSpecs = append(botSpecs, protocol.BotSpec{
			ID:                actor.id,
			Name:              actor.name,
			Kind:              actor.id,
			Description:       actor.desc,
			RequiresWorkspace: false,
			Available:         avail,
			AuthReady:         avail,
			StatusNote:        note,
			ExternalService:   actor.ext,
		})
	}

	if bots.FindLongbridgeCLI() != "" {
		botSpecs = append(botSpecs, protocol.BotSpec{
			ID:              "longbridge",
			Name:            "长桥行情",
			Kind:            protocol.BotKindBuiltin,
			Description:     "使用本机已授权的 Longbridge CLI 查询美股与港股实时行情",
			Triggers:        []string{"/quote", "行情"},
			Available:       true,
			AuthReady:       true,
			StatusNote:      "已检测到 Longbridge CLI",
			ExternalService: "Longbridge",
		})
	}

	for _, p := range r.plugins {
		botSpecs = append(botSpecs, protocol.BotSpec{
			ID:                p.ID,
			Name:              p.Name,
			Kind:              protocol.BotKindScript,
			Description:       p.Description,
			Triggers:          p.Triggers,
			RequiresWorkspace: p.RequiresWorkspace,
			Available:         true,
			AuthReady:         true,
			StatusNote:        "自定义 bot.yaml 插件",
		})
	}

	return protocol.RunnerHello{
		Name:           r.cfg.Name,
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		Workspaces:     wsSpecs,
		WorkspaceRoots: roots,
		Bots:           botSpecs,
	}
}

func wsURLForHub(hubURL string) string {
	u := strings.TrimRight(strings.TrimSpace(hubURL), "/")
	if strings.HasPrefix(u, "https://") {
		u = "wss://" + strings.TrimPrefix(u, "https://")
	} else if strings.HasPrefix(u, "http://") {
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + "/v1/ws/runner"
}

func (r *Runner) ActiveHubURL() string {
	r.connMu.Lock()
	u := r.activeHubURL
	r.connMu.Unlock()
	if u != "" {
		return u
	}
	cands := r.cfg.CandidateHubURLs()
	if len(cands) > 0 {
		return cands[0]
	}
	return strings.TrimRight(r.cfg.HubURL, "/")
}

func (r *Runner) sendEnvelope(typ string, payload any) error {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(protocol.RunnerEnvelope{Type: typ, Payload: rawPayload})
	if err != nil {
		return err
	}
	r.connMu.Lock()
	ws := r.ws
	if ws == nil {
		r.connMu.Unlock()
		return errors.New("runner disconnected")
	}
	_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	err = ws.WriteMessage(websocket.TextMessage, raw)
	r.connMu.Unlock()
	return err
}

func (r *Runner) Run(ctx context.Context) error {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		candidates := r.cfg.CandidateHubURLs()
		if len(candidates) == 0 {
			return errors.New("no hub_url configured")
		}
		anyConnected := false
		var lastErr error
		for _, hubURL := range candidates {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			connected, err := r.connectAndServe(ctx, hubURL)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if connected {
				anyConnected = true
				backoff = 2 * time.Second
				log.Printf("[runner] connection to %s closed: %v (retrying in %s)", hubURL, err, backoff)
				break
			}
			lastErr = err
			if len(candidates) > 1 {
				log.Printf("[runner] hub %s unreachable: %v (trying next candidate)", hubURL, err)
			}
		}
		if !anyConnected && lastErr != nil {
			log.Printf("[runner] all hubs unreachable: %v (retrying in %s)", lastErr, backoff)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if !anyConnected && backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (r *Runner) connectAndServe(ctx context.Context, hubURL string) (bool, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+r.cfg.NodeToken)

	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	ws, _, err := dialer.DialContext(ctx, wsURLForHub(hubURL), header)
	if err != nil {
		return false, err
	}

	r.connMu.Lock()
	r.ws = ws
	r.activeHubURL = hubURL
	r.connMu.Unlock()

	stopPing := make(chan struct{})
	defer func() {
		close(stopPing)
		r.connMu.Lock()
		if r.ws == ws {
			r.ws = nil
		}
		r.connMu.Unlock()
		_ = ws.Close()
	}()

	log.Printf("[runner] connected to hub %s as %s (%s)", hubURL, r.cfg.Name, r.cfg.NodeID)

	if err := r.sendEnvelope("runner.hello", r.buildHello()); err != nil {
		return false, err
	}

	// Flush any offline-completed results immediately upon reconnect!
	for _, pending := range r.state.PendingDeliveries() {
		if err := r.sendEnvelope("attempt."+pending.State, pending); err == nil {
			r.state.MarkDelivered(pending.AttemptID)
		}
	}

	// Self-healing read deadline & ping/pong handlers so sleep/wake or NAT drops recover within 65s
	const readTimeout = 65 * time.Second
	_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
	ws.SetPingHandler(func(appData string) error {
		_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
		r.connMu.Lock()
		defer r.connMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteMessage(websocket.PongMessage, []byte(appData))
	})
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(readTimeout))
	})

	// Proactive runner-side keepalive ping every 25s
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-ctx.Done():
				_ = ws.Close()
				return
			case <-ticker.C:
				r.connMu.Lock()
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				err := ws.WriteMessage(websocket.PingMessage, nil)
				r.connMu.Unlock()
				if err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()

	ws.SetReadLimit(16 * 1024 * 1024)
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return true, err
		}
		_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
		var env protocol.RunnerEnvelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		r.handleHubMessage(ctx, env)
	}
}

func (r *Runner) handleHubMessage(ctx context.Context, env protocol.RunnerEnvelope) {
	switch env.Type {
	case "attempt.dispatch":
		var d protocol.AttemptDispatch
		if json.Unmarshal(env.Payload, &d) == nil {
			go r.executeAttempt(ctx, d)
		}
	case "attempt.cancel":
		var c protocol.AttemptCancel
		if json.Unmarshal(env.Payload, &c) == nil {
			r.activeMu.Lock()
			cancel := r.cancels[c.AttemptID]
			r.activeMu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	case "permission.decision":
		var dec protocol.RunnerPermissionDecision
		if json.Unmarshal(env.Payload, &dec) == nil {
			r.permMu.Lock()
			ch := r.perms[dec.PermissionID]
			r.permMu.Unlock()
			if ch != nil {
				select {
				case ch <- dec:
				default:
				}
			}
		}
	case "codex.read_plans":
		var req protocol.CodexReadPlansRequest
		if json.Unmarshal(env.Payload, &req) == nil {
			go func() {
				readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				res, err := adapters.ReadCodexPlans(readCtx, r.cfg.ToolOverrides["codex"], req.Link, req.Cursor)
				if err != nil {
					_ = r.sendEnvelope("codex.plans_result", protocol.CodexReadPlansResult{
						RequestID: req.RequestID,
						Error:     err.Error(),
					})
					return
				}
				res.RequestID = req.RequestID
				_ = r.sendEnvelope("codex.plans_result", res)
			}()
		}
	case "runner.workspace_update":
		var req protocol.RunnerWorkspaceUpdate
		if json.Unmarshal(env.Payload, &req) == nil {
			go r.handleWorkspaceUpdate(req)
		}
	case "git.sync":
		var req protocol.GitSyncRequest
		if json.Unmarshal(env.Payload, &req) == nil {
			go r.handleGitSync(ctx, req)
		}
	}
}

func (r *Runner) handleWorkspaceUpdate(req protocol.RunnerWorkspaceUpdate) {
	errMsg := ""
	r.cfgMu.Lock()
	switch req.Action {
	case "add":
		p := strings.TrimSpace(req.Path)
		if p == "" {
			errMsg = "目录路径不能为空"
		} else if abs, err := filepath.Abs(p); err != nil {
			errMsg = err.Error()
		} else if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			errMsg = fmt.Sprintf("目录不存在或不可访问: %s", abs)
		} else {
			wsID := strings.TrimSpace(req.ID)
			if wsID == "" {
				wsID = strings.ToLower(strings.ReplaceAll(filepath.Base(abs), " ", "-"))
			}
			wsLabel := strings.TrimSpace(req.Label)
			if wsLabel == "" {
				wsLabel = filepath.Base(abs)
			}
			updated := false
			for i := range r.cfg.Workspaces {
				if r.cfg.Workspaces[i].ID == wsID {
					r.cfg.Workspaces[i].Label = wsLabel
					r.cfg.Workspaces[i].Path = abs
					r.cfg.Workspaces[i].ReadOnly = req.ReadOnly
					updated = true
				}
			}
			if !updated {
				r.cfg.Workspaces = append(r.cfg.Workspaces, WorkspaceConfig{
					ID: wsID, Label: wsLabel, Path: abs, ReadOnly: req.ReadOnly,
				})
			}
		}
	case "remove":
		targetID := strings.TrimSpace(req.ID)
		filtered := r.cfg.Workspaces[:0]
		for _, w := range r.cfg.Workspaces {
			if w.ID != targetID {
				filtered = append(filtered, w)
			}
		}
		r.cfg.Workspaces = filtered
	case "add_root":
		p := strings.TrimSpace(req.Path)
		if p == "" {
			errMsg = "扫描根目录路径不能为空"
		} else if abs, err := filepath.Abs(p); err != nil {
			errMsg = err.Error()
		} else if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			errMsg = fmt.Sprintf("根目录不存在: %s", abs)
		} else {
			exists := false
			for _, cur := range r.cfg.WorkspaceRoots {
				if strings.EqualFold(cur, abs) {
					exists = true
					break
				}
			}
			if !exists {
				r.cfg.WorkspaceRoots = append(r.cfg.WorkspaceRoots, abs)
			}
		}
	case "remove_root":
		targetPath := strings.TrimSpace(req.Path)
		filtered := r.cfg.WorkspaceRoots[:0]
		for _, cur := range r.cfg.WorkspaceRoots {
			if !strings.EqualFold(cur, targetPath) {
				filtered = append(filtered, cur)
			}
		}
		r.cfg.WorkspaceRoots = filtered
	case "refresh":
		// Just rebuild & re-send runner.hello
	default:
		errMsg = "不支持的操作类型: " + req.Action
	}

	if errMsg == "" && req.Action != "refresh" && r.cfgPath != "" {
		if err := SaveConfig(r.cfgPath, r.cfg); err != nil {
			errMsg = "保存 runner.yaml 失败: " + err.Error()
		}
	}
	r.cfgMu.Unlock()

	if errMsg == "" {
		_ = r.sendEnvelope("runner.hello", r.buildHello())
	}
	_ = r.sendEnvelope("runner.workspace_result", protocol.RunnerWorkspaceResult{
		RequestID: req.RequestID,
		Error:     errMsg,
	})
}

func (r *Runner) handleGitSync(ctx context.Context, req protocol.GitSyncRequest) {
	r.cfgMu.Lock()
	eff := r.cfg.EffectiveWorkspaces()
	r.cfgMu.Unlock()

	var target *WorkspaceConfig
	if req.WorkspaceID != "" {
		for i := range eff {
			if eff[i].ID == req.WorkspaceID {
				target = &eff[i]
				break
			}
		}
	}
	if target == nil && req.RepoName != "" {
		for i := range eff {
			if strings.EqualFold(inferRepoName(eff[i].Path, eff[i].ID), req.RepoName) ||
				strings.EqualFold(eff[i].ID, req.RepoName) ||
				strings.EqualFold(filepath.Base(eff[i].Path), req.RepoName) {
				target = &eff[i]
				break
			}
		}
	}
	if target == nil {
		r.cfgMu.Lock()
		var firstRoot string
		if len(r.cfg.WorkspaceRoots) > 0 {
			firstRoot = r.cfg.WorkspaceRoots[0]
		}
		r.cfgMu.Unlock()

		if firstRoot != "" && req.RepoName != "" {
			destDir := filepath.Join(firstRoot, gitea.SafeRepoSlug(req.RepoName))
			if _, statErr := os.Stat(destDir); os.IsNotExist(statErr) {
				sha, sum, err := CloneBranchFromGitea(ctx, destDir, req.GiteaURL, req.GiteaToken, req.Owner, req.RepoName, req.Branch)
				if err != nil {
					_ = r.sendEnvelope("git.sync_result", protocol.GitSyncResult{
						RequestID: req.RequestID,
						Error:     "自动克隆仓库失败: " + err.Error(),
					})
					return
				}
				_ = r.sendEnvelope("runner.hello", r.buildHello())
				_ = r.sendEnvelope("git.sync_result", protocol.GitSyncResult{
					RequestID:   req.RequestID,
					WorkspaceID: gitea.SafeRepoSlug(req.RepoName),
					Branch:      req.Branch,
					Commit:      sha,
					Summary:     sum,
				})
				return
			}
		}

		_ = r.sendEnvelope("git.sync_result", protocol.GitSyncResult{
			RequestID: req.RequestID,
			Error:     fmt.Sprintf("设备 %s 上未找到匹配仓库 %q 的本地工作区（可先在设备页添加对应目录或代码根目录）", r.cfg.Name, req.RepoName),
		})
		return
	}

	mu := r.workspaceLock(target.ID)
	mu.Lock()
	defer mu.Unlock()

	sha, sum, err := SyncFromGitea(ctx, target.Path, req.GiteaURL, req.GiteaToken, req.Owner, req.RepoName, req.Branch)
	if err != nil {
		_ = r.sendEnvelope("git.sync_result", protocol.GitSyncResult{
			RequestID:   req.RequestID,
			WorkspaceID: target.ID,
			Error:       err.Error(),
		})
		return
	}
	_ = r.sendEnvelope("git.sync_result", protocol.GitSyncResult{
		RequestID:   req.RequestID,
		WorkspaceID: target.ID,
		Branch:      req.Branch,
		Commit:      sha,
		Summary:     sum,
	})
}

func (r *Runner) workspaceLock(wsID string) *sync.Mutex {
	key := wsID
	if key == "" {
		key = "__default__"
	}
	r.wsLocksMu.Lock()
	defer r.wsLocksMu.Unlock()
	m := r.wsLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		r.wsLocks[key] = m
	}
	return m
}

func (r *Runner) resolveWorkspace(wsID string) (*WorkspaceConfig, error) {
	if wsID == "" {
		return nil, nil
	}
	r.cfgMu.Lock()
	eff := r.cfg.EffectiveWorkspaces()
	r.cfgMu.Unlock()
	for i := range eff {
		if eff[i].ID == wsID {
			w := eff[i]
			return &w, nil
		}
	}
	return nil, fmt.Errorf("未在 Runner 中找到工作区 %s", wsID)
}

func (r *Runner) executeAttempt(parentCtx context.Context, d protocol.AttemptDispatch) {
	// Idempotency: if already completed/failed locally, simply re-deliver saved result!
	if exists, state, saved := r.state.GetSavedRun(d.AttemptID); exists {
		if saved != nil && state != "running" {
			if err := r.sendEnvelope("attempt."+saved.State, saved); err == nil {
				r.state.MarkDelivered(d.AttemptID)
			}
		}
		return
	}

	if err := r.state.RecordAccepted(d.AttemptID, d.TaskID, d.RoomID); err != nil {
		log.Printf("[runner] record accepted failed: %v", err)
		return
	}

	var seq atomic.Int64
	_ = r.sendEnvelope("attempt.ack", protocol.AttemptAck{AttemptID: d.AttemptID, Seq: seq.Add(1)})

	// Serialize tasks targeting the same workspace
	if d.WorkspaceID != "" {
		mu := r.workspaceLock(d.WorkspaceID)
		mu.Lock()
		defer mu.Unlock()
	}

	runCtx, cancel := context.WithCancel(parentCtx)
	r.activeMu.Lock()
	r.cancels[d.AttemptID] = cancel
	r.activeMu.Unlock()
	defer func() {
		r.activeMu.Lock()
		delete(r.cancels, d.AttemptID)
		r.activeMu.Unlock()
		cancel()
	}()

	wsCfg, err := r.resolveWorkspace(d.WorkspaceID)
	if err != nil {
		r.finishAttempt(protocol.AttemptResult{AttemptID: d.AttemptID, Seq: seq.Add(1), State: protocol.AttemptFailed, Error: err.Error()})
		return
	}
	wsPath := ""
	if wsCfg != nil {
		wsPath = wsCfg.Path
	}

	// Download any attached images or files to a temp dir for local bot/agent consumption
	tmpDir, _ := os.MkdirTemp("", "baton-run-*")
	defer os.RemoveAll(tmpDir)

	var localImages []adapters.LocalImage
	var imagePaths []string
	var filePaths []string
	for _, att := range d.Attachments {
		p, err := r.downloadAttachment(att.ID, filepath.Join(tmpDir, att.ID+"_"+filepath.Base(att.Name)))
		if err != nil {
			continue
		}
		filePaths = append(filePaths, p)
		if att.Kind == "image" {
			localImages = append(localImages, adapters.LocalImage{Path: p, Mime: att.Mime, Name: att.Name})
			imagePaths = append(imagePaths, p)
		}
	}

	var logBuf strings.Builder
	var logMu sync.Mutex
	appendLog := func(summary, chunk string) {
		logMu.Lock()
		if summary != "" {
			logBuf.WriteString("• " + summary + "\n")
		}
		if chunk != "" {
			logBuf.WriteString(chunk)
		}
		logMu.Unlock()
		_ = r.sendEnvelope("attempt.progress", protocol.AttemptProgress{
			AttemptID: d.AttemptID,
			Seq:       seq.Add(1),
			Summary:   summary,
			Chunk:     chunk,
		})
	}

	// Built-in Project Helper
	if d.BotID == "project-helper" {
		res, err := bots.RunProjectHelper(d.AttemptID, r.cfg.Name, wsPath, d.Instruction, imagePaths)
		if err != nil {
			r.finishAttempt(protocol.AttemptResult{AttemptID: d.AttemptID, Seq: seq.Add(1), State: protocol.AttemptFailed, Error: err.Error()})
			return
		}
		var uploadedIDs []string
		for _, img := range res.Images {
			if attID, err := r.uploadAttachment(d.RoomID, "image", img.Name, img.Mime, img.Data); err == nil {
				uploadedIDs = append(uploadedIDs, attID)
			}
		}
		r.finishAttempt(protocol.AttemptResult{
			AttemptID:     d.AttemptID,
			Seq:           seq.Add(1),
			State:         protocol.AttemptCompleted,
			Kind:          res.Kind,
			Text:          res.Text,
			Metadata:      res.Metadata,
			AttachmentIDs: uploadedIDs,
		})
		return
	}

	// Built-in Longbridge quote bot
	if d.BotID == "longbridge" {
		res, err := bots.RunLongbridge(runCtx, d.Instruction)
		if err != nil {
			r.finishAttempt(protocol.AttemptResult{AttemptID: d.AttemptID, Seq: seq.Add(1), State: protocol.AttemptFailed, Error: err.Error()})
			return
		}
		r.finishAttempt(protocol.AttemptResult{
			AttemptID: d.AttemptID,
			Seq:       seq.Add(1),
			State:     protocol.AttemptCompleted,
			Kind:      res.Kind,
			Text:      res.Text,
			Metadata:  res.Metadata,
		})
		return
	}

	// Custom bot.yaml plugin
	if plugin, ok := r.plugins[d.BotID]; ok {
		res, err := bots.RunPlugin(runCtx, plugin, bots.InputPayload{
			AttemptID:   d.AttemptID,
			RoomID:      d.RoomID,
			Instruction: d.Instruction,
			Workspace:   wsPath,
			ImagePaths:  imagePaths,
			FilePaths:   filePaths,
		})
		if err != nil {
			r.finishAttempt(protocol.AttemptResult{AttemptID: d.AttemptID, Seq: seq.Add(1), State: protocol.AttemptFailed, Error: err.Error()})
			return
		}
		var uploadedIDs []string
		for _, img := range res.Images {
			if attID, err := r.uploadAttachment(d.RoomID, "image", img.Name, img.Mime, img.Data); err == nil {
				uploadedIDs = append(uploadedIDs, attID)
			}
		}
		for _, f := range res.Files {
			if attID, err := r.uploadAttachment(d.RoomID, f.Kind, f.Name, f.Mime, f.Data); err == nil {
				uploadedIDs = append(uploadedIDs, attID)
			}
		}
		r.finishAttempt(protocol.AttemptResult{
			AttemptID:     d.AttemptID,
			Seq:           seq.Add(1),
			State:         protocol.AttemptCompleted,
			Kind:          res.Kind,
			Text:          res.Text,
			Metadata:      res.Metadata,
			AttachmentIDs: uploadedIDs,
		})
		return
	}

	// Native AI Agent Execution (codex / dsh / antigravity)
	// Allow workspace-free direct chat by falling back to an isolated per-runner scratch directory
	realWorkspace := wsPath != ""
	if wsPath == "" {
		scratchDir := filepath.Join(r.cfg.DataDir, "scratch")
		_ = os.MkdirAll(scratchDir, 0o755)
		wsPath = scratchDir
	}

	// Pre-run Git sync from private Gitea when continuing/handing off across devices
	if realWorkspace && d.GitSync != nil && d.GitSync.Enabled && d.GitSync.PreSyncBranch != "" {
		repoName := d.GitSync.RepoName
		if repoName == "" {
			repoName = inferRepoName(wsPath, d.WorkspaceID)
		}
		if note, syncErr := PreSyncBranch(runCtx, wsPath, d.GitSync.GiteaURL, d.GitSync.GiteaToken, d.GitSync.Owner, repoName, d.GitSync.PreSyncBranch); syncErr == nil && note != "" {
			appendLog(note, "")
		}
	}

	var beforeSnap *evidence.Snapshot
	if realWorkspace && d.Stage == protocol.StageExecute {
		appendLog("正在建立执行前工作区快照", "")
		beforeSnap, _ = evidence.Capture(wsPath)
	}

	// Build rich prompt combining plan, delivery diff (for review), and user instruction
	prompt := r.buildAgentPrompt(d, tmpDir)
	existingSession := ""
	if d.ContinueSession {
		existingSession, _ = r.state.GetNativeSession(d.TaskID, d.BotID)
	}

	var outImgIDs []string
	var outImgMu sync.Mutex
	sessionBound := false

	ctrl := adapters.RunControl{
		OnBindSession: func(sid, cwd string) {
			r.state.SaveNativeSession(d.TaskID, d.BotID, sid, cwd)
			sessionBound = true
		},
		OnProgress: appendLog,
		OnImage: func(mime string, data []byte, name string) {
			if attID, err := r.uploadAttachment(d.RoomID, "image", name, mime, data); err == nil {
				outImgMu.Lock()
				outImgIDs = append(outImgIDs, attID)
				outImgMu.Unlock()
			}
		},
		OnPermission: func(pCtx context.Context, permReq protocol.RunnerPermissionRequest) (string, bool) {
			permReq.AttemptID = d.AttemptID
			ch := make(chan protocol.RunnerPermissionDecision, 1)
			r.permMu.Lock()
			r.perms[permReq.PermissionID] = ch
			r.permMu.Unlock()
			defer func() {
				r.permMu.Lock()
				delete(r.perms, permReq.PermissionID)
				r.permMu.Unlock()
			}()

			_ = r.sendEnvelope("attempt.permission_request", permReq)
			select {
			case <-runCtx.Done():
				return "", true
			case dec := <-ch:
				return dec.OptionID, dec.Cancelled
			}
		},
	}

	agentReq := adapters.AgentRequest{
		Actor:          d.BotID,
		ConfiguredPath: r.cfg.ToolOverrides[d.BotID],
		CWD:            wsPath,
		SessionID:      existingSession,
		Prompt:         prompt,
		Images:         localImages,
	}

	var replyText string
	if d.BotID == "codex" {
		replyText, err = adapters.RunCodex(runCtx, agentReq, ctrl)
	} else {
		replyText, err = adapters.RunACP(runCtx, agentReq, ctrl)
	}

	// Capture diff artifact if this was an execution stage
	deliveryArtifactID := ""
	var diffSummary string
	if beforeSnap != nil {
		if afterSnap, snapErr := evidence.Capture(wsPath); snapErr == nil {
			delta := evidence.ComputeDelta(beforeSnap, afterSnap)
			diffSummary = delta.Summary
			if attID, upErr := r.uploadAttachment(d.RoomID, "diff", fmt.Sprintf("changes-%s.diff", d.AttemptID), "text/plain; charset=utf-8", []byte(delta.UnifiedDiff)); upErr == nil {
				deliveryArtifactID = attID
			}
		}
	}

	// Post-run automatic sync of workspace changes to private Gitea on isolated baton/<task_id> branch
	var gitOutcome *GitPushOutcome
	if err == nil && realWorkspace && d.GitSync != nil && d.GitSync.Enabled {
		repoName := d.GitSync.RepoName
		if repoName == "" {
			repoName = inferRepoName(wsPath, d.WorkspaceID)
		}
		branch := d.GitSync.Branch
		if branch == "" {
			branch = "baton/" + d.TaskID
		}
		commitMsg := fmt.Sprintf("baton(%s): %s [%s]", d.BotID, truncateCommitTitle(d.Instruction), r.cfg.Name)
		appendLog("正在同步代码变更至私有 Gitea ("+branch+")", "")
		if out, gErr := PostSyncPush(runCtx, wsPath, d.GitSync.GiteaURL, d.GitSync.GiteaToken, d.GitSync.Owner, repoName, branch, commitMsg, d.GitSync.AutoCreateRepo); gErr == nil {
			gitOutcome = out
			if !out.Skipped && out.HTMLURL != "" {
				appendLog(fmt.Sprintf("已推送到私有 Gitea: %s@%s (%s)", out.RepoName, out.Branch, out.CommitSHA), "")
			}
		} else {
			appendLog("私有 Gitea 代码推送失败（不影响本地交付）: "+gErr.Error(), "")
		}
	}

	logMu.Lock()
	finalLogs := logBuf.String()
	logMu.Unlock()

	if err != nil {
		state := protocol.AttemptFailed
		if errors.Is(err, context.Canceled) {
			state = protocol.AttemptCancelled
		}
		r.finishAttempt(protocol.AttemptResult{
			AttemptID:          d.AttemptID,
			Seq:                seq.Add(1),
			State:              state,
			Text:               replyText,
			Error:              err.Error(),
			Logs:               finalLogs,
			DeliveryArtifactID: deliveryArtifactID,
			AttachmentIDs:      outImgIDs,
			SessionBound:       sessionBound,
		})
		return
	}

	metaMap := map[string]any{
		"diff_summary": diffSummary,
	}
	if gitOutcome != nil && !gitOutcome.Skipped && gitOutcome.Branch != "" {
		metaMap["gitea_repo"] = gitOutcome.RepoName
		metaMap["gitea_branch"] = gitOutcome.Branch
		metaMap["gitea_commit"] = gitOutcome.CommitSHA
		metaMap["gitea_url"] = gitOutcome.HTMLURL
	}
	meta, _ := json.Marshal(metaMap)
	r.finishAttempt(protocol.AttemptResult{
		AttemptID:          d.AttemptID,
		Seq:                seq.Add(1),
		State:              protocol.AttemptCompleted,
		Text:               replyText,
		Logs:               finalLogs,
		DeliveryArtifactID: deliveryArtifactID,
		AttachmentIDs:      outImgIDs,
		Metadata:           meta,
		SessionBound:       sessionBound,
	})
}

func (r *Runner) buildAgentPrompt(d protocol.AttemptDispatch, tmpDir string) string {
	var b strings.Builder
	if d.Stage == protocol.StageExecute && d.PlanText != "" {
		b.WriteString("以下是选定的实施方案，请严格基于此方案在当前项目目录完成实现并验证：\n\n")
		b.WriteString(d.PlanText)
		b.WriteString("\n\n---\n补充指令：\n")
	}
	if d.Stage == protocol.StageReview {
		b.WriteString("请你作为严格的代码审核者，审阅本次交付。\n\n")
		if d.PlanText != "" {
			b.WriteString("【原方案与执行交付说明】\n")
			b.WriteString(d.PlanText)
			b.WriteString("\n\n")
		}
		if d.DeliveryArtifactID != "" {
			diffPath := filepath.Join(tmpDir, "delivery.diff")
			if p, err := r.downloadAttachment(d.DeliveryArtifactID, diffPath); err == nil {
				if raw, err := os.ReadFile(p); err == nil {
					diffStr := string(raw)
					if len(diffStr) > 60000 {
						diffStr = diffStr[:60000] + "\n... (diff 已截断，完整文件保存在: " + p + ")"
					}
					b.WriteString("【本次实际改动 Unified Diff】\n```diff\n")
					b.WriteString(diffStr)
					b.WriteString("\n```\n\n")
				}
			}
		}
	}
	b.WriteString(d.Instruction)
	return strings.TrimSpace(b.String())
}

func truncateCommitTitle(s string) string {
	line := strings.TrimSpace(strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")[0])
	r := []rune(line)
	if len(r) == 0 {
		return "agent update"
	}
	if len(r) > 64 {
		return string(r[:64]) + "…"
	}
	return string(r)
}

func (r *Runner) finishAttempt(res protocol.AttemptResult) {
	_ = r.state.RecordFinished(res)
	if err := r.sendEnvelope("attempt."+res.State, res); err == nil {
		r.state.MarkDelivered(res.AttemptID)
	} else {
		log.Printf("[runner] hub offline while reporting %s; saved locally for retry on reconnect", res.AttemptID)
	}
}

func (r *Runner) uploadAttachment(roomID, kind, name, mime string, data []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("kind", kind)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	_, _ = fw.Write(data)
	_ = mw.Close()

	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(r.ActiveHubURL(), "/")+"/v1/rooms/"+roomID+"/attachments", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Node-Token", r.cfg.NodeToken)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("upload failed: %d", resp.StatusCode)
	}
	var att protocol.Attachment
	if err := json.NewDecoder(resp.Body).Decode(&att); err != nil {
		return "", err
	}
	return att.ID, nil
}

func (r *Runner) downloadAttachment(attID, destPath string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(r.ActiveHubURL(), "/")+"/v1/attachments/"+attID, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Node-Token", r.cfg.NodeToken)
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %d", resp.StatusCode)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return "", err
	}
	return destPath, nil
}
