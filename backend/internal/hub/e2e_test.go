package hub_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/evidence"
	"github.com/ZynexLab/Baton/backend/internal/hub"
	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/relay"
	"github.com/ZynexLab/Baton/backend/internal/runner"
	"github.com/ZynexLab/Baton/backend/internal/store"
)

func doJSON(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, data
}

func TestEndToEndHubRunnerAndRelay(t *testing.T) {
	hubDir := t.TempDir()
	st, err := store.Open(hubDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	srv := hub.NewServer(st, hub.Config{InstanceName: "Baton-Test"})
	hubTS := httptest.NewServer(srv)
	defer hubTS.Close()

	// 1. Verify /v1/info reports setup_required=true
	resp, raw := doJSON(t, "GET", hubTS.URL+"/v1/info", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"setup_required":true`) {
		t.Fatalf("unexpected info: %d %s", resp.StatusCode, raw)
	}

	// 2. Setup Admin
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/auth/setup", "", map[string]any{
		"username":     "alice",
		"display_name": "Alice",
		"password":     "secret123",
		"device_name":  "Mac",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup admin failed: %d %s", resp.StatusCode, raw)
	}
	var setupOut struct {
		User  protocol.User `json:"user"`
		Token string        `json:"token"`
	}
	_ = json.Unmarshal(raw, &setupOut)
	adminToken := setupOut.Token

	// 3. Create Invite & Register Bob
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/invites", adminToken, map[string]any{"role": "member"})
	if resp.StatusCode != 201 {
		t.Fatalf("create invite failed: %d %s", resp.StatusCode, raw)
	}
	var inv protocol.Invite
	_ = json.Unmarshal(raw, &inv)

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/auth/register", "", map[string]any{
		"invite_code":  inv.Code,
		"username":     "bob",
		"display_name": "Bob",
		"password":     "secret456",
		"device_name":  "Windows",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("register bob failed: %d %s", resp.StatusCode, raw)
	}
	var bobOut struct {
		User  protocol.User `json:"user"`
		Token string        `json:"token"`
	}
	_ = json.Unmarshal(raw, &bobOut)
	bobToken := bobOut.Token

	// 4. Create a private room for Alice only and upload an attachment; verify Bob gets 403
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms", adminToken, map[string]any{
		"kind": "group",
		"name": "Alice Private Lab",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create room failed: %d %s", resp.StatusCode, raw)
	}
	var room protocol.Room
	_ = json.Unmarshal(raw, &room)

	// Upload attachment as Alice
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "note.txt")
	_, _ = fw.Write([]byte("hello attachment"))
	_ = mw.Close()
	upReq, _ := http.NewRequest("POST", hubTS.URL+"/v1/rooms/"+room.ID+"/attachments", &mpBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("Authorization", "Bearer "+adminToken)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != 201 {
		t.Fatalf("upload failed: err=%v status=%v", err, upResp)
	}
	var att protocol.Attachment
	_ = json.NewDecoder(upResp.Body).Decode(&att)
	_ = upResp.Body.Close()

	// Bob is NOT a member of Alice Private Lab -> must get 403!
	dlResp, _ := doJSON(t, "GET", hubTS.URL+"/v1/attachments/"+att.ID, bobToken, nil)
	if dlResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member attachment download, got %d", dlResp.StatusCode)
	}

	// 5. Pair a real Baton Runner with a temp workspace and verify "青松" receipt end-to-end!
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/pairing-codes", adminToken, map[string]any{"ttl_minutes": 15})
	if resp.StatusCode != 201 {
		t.Fatalf("create pairing code failed: %d %s", resp.StatusCode, raw)
	}
	var pc protocol.NodePairingCode
	_ = json.Unmarshal(raw, &pc)

	workspaceDir := t.TempDir()
	runnerDataDir := t.TempDir()
	rCfg, err := runner.PairWithHub(hubTS.URL, pc.Code, "书房 Windows", []runner.WorkspaceConfig{
		{ID: "demo-ws", Label: "测试项目", Path: workspaceDir},
	})
	if err != nil {
		t.Fatalf("pair runner: %v", err)
	}
	rCfg.DataDir = runnerDataDir
	rCfg.BotsDir = filepath.Join(runnerDataDir, "bots")

	rInst, err := runner.New(rCfg)
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	defer rInst.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rInst.Run(ctx) }()

	// Wait until Hub sees runner online with project-helper bot
	var onlineNode *protocol.Node
	for i := 0; i < 40; i++ {
		_, raw = doJSON(t, "GET", hubTS.URL+"/v1/nodes", adminToken, nil)
		var nResp struct {
			Nodes []protocol.Node `json:"nodes"`
		}
		_ = json.Unmarshal(raw, &nResp)
		if len(nResp.Nodes) == 1 && nResp.Nodes[0].Online && len(nResp.Nodes[0].Bots) > 0 {
			onlineNode = &nResp.Nodes[0]
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if onlineNode == nil {
		t.Fatal("runner did not come online in time")
	}

	// Bind project-helper bot to Alice's room
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms/"+room.ID+"/bindings", adminToken, map[string]any{
		"node_id":      onlineNode.ID,
		"bot_id":       "project-helper",
		"workspace_id": "demo-ws",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("bind bot failed: %d %s", resp.StatusCode, raw)
	}
	var binding protocol.BotBinding
	_ = json.Unmarshal(raw, &binding)

	// Submit "生成回执 青松" task with explicit request_id
	reqID := "req-qingsong-001"
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms/"+room.ID+"/tasks", adminToken, map[string]any{
		"request_id":  reqID,
		"binding_id":  binding.ID,
		"instruction": "生成回执 青松",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create task failed: %d %s", resp.StatusCode, raw)
	}
	var taskOut struct {
		Attempt protocol.Attempt `json:"attempt"`
	}
	_ = json.Unmarshal(raw, &taskOut)

	// Verify idempotency: same request_id + same payload succeeds with same attempt ID
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms/"+room.ID+"/tasks", adminToken, map[string]any{
		"request_id":  reqID,
		"binding_id":  binding.ID,
		"instruction": "生成回执 青松",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("idempotent retry failed: %d %s", resp.StatusCode, raw)
	}
	// Same request_id + different instruction -> 409 Conflict!
	resp, _ = doJSON(t, "POST", hubTS.URL+"/v1/rooms/"+room.ID+"/tasks", adminToken, map[string]any{
		"request_id":  reqID,
		"binding_id":  binding.ID,
		"instruction": "不同的内容",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 conflict for reused request_id with changed payload, got %d", resp.StatusCode)
	}

	// Wait for receipt file on disk AND receipt message in room!
	receiptFile := filepath.Join(workspaceDir, "receipts", taskOut.Attempt.ID+".txt")
	var foundMsg *protocol.Message
	for i := 0; i < 50; i++ {
		_, raw = doJSON(t, "GET", hubTS.URL+"/v1/rooms/"+room.ID+"/messages", adminToken, nil)
		var mResp struct {
			Messages []protocol.Message `json:"messages"`
		}
		_ = json.Unmarshal(raw, &mResp)
		for idx := range mResp.Messages {
			if mResp.Messages[idx].Kind == protocol.MsgKindReceipt {
				foundMsg = &mResp.Messages[idx]
				break
			}
		}
		if foundMsg != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if foundMsg == nil {
		t.Fatal("did not receive receipt message from Runner")
	}
	diskBytes, err := os.ReadFile(receiptFile)
	if err != nil {
		t.Fatalf("expected receipt file on disk at %s: %v", receiptFile, err)
	}
	if !strings.Contains(string(diskBytes), "青松") || !strings.Contains(string(diskBytes), "书房 Windows") {
		t.Fatalf("unexpected receipt disk content: %s", string(diskBytes))
	}

	// 6. Test Baton Relay Reverse Tunnel End-to-End!
	relaySrv := relay.NewServer("super-secret-relay-token")
	relayTS := httptest.NewServer(relaySrv)
	defer relayTS.Close()

	hubRelayClient := relay.NewHubClient(relayTS.URL, "super-secret-relay-token", srv)
	go hubRelayClient.Run(ctx)

	for i := 0; i < 40; i++ {
		if hubRelayClient.Connected() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !hubRelayClient.Connected() {
		t.Fatal("hub did not connect to relay in time")
	}

	// Request Hub's /v1/rooms THROUGH the Cloud Relay!
	resp, raw = doJSON(t, "GET", relayTS.URL+"/v1/rooms", adminToken, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), "Alice Private Lab") {
		t.Fatalf("relay proxy request failed: %d %s", resp.StatusCode, raw)
	}
}

func TestEvidenceDiffExcludesSecrets(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("API_KEY=secret\n"), 0o644)

	before, err := evidence.Capture(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := before.Files[".env"]; ok {
		t.Fatal(".env should be excluded from snapshot")
	}

	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() { println(\"hi\") }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("created\n"), 0o644)

	after, err := evidence.Capture(dir)
	if err != nil {
		t.Fatal(err)
	}
	delta := evidence.ComputeDelta(before, after)
	if delta.ChangedFiles != 2 {
		t.Fatalf("expected 2 changed files, got %d", delta.ChangedFiles)
	}
	if !strings.Contains(delta.UnifiedDiff, `+func main() { println("hi") }`) || !strings.Contains(delta.UnifiedDiff, "+created") {
		t.Fatalf("unexpected diff:\n%s", delta.UnifiedDiff)
	}
}

func TestAgentDMProactiveBotPushAndFailover(t *testing.T) {
	hubDir := t.TempDir()
	st, err := store.Open(hubDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	srv := hub.NewServer(st, hub.Config{InstanceName: "Baton-Agent-Test"})
	hubTS := httptest.NewServer(srv)
	defer hubTS.Close()

	// 1. Setup Admin
	resp, raw := doJSON(t, "POST", hubTS.URL+"/v1/auth/setup", "", map[string]any{
		"username":     "zynex",
		"display_name": "Zynex",
		"password":     "pass1234",
		"device_name":  "Desktop",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d %s", resp.StatusCode, raw)
	}
	var setupOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &setupOut)
	token := setupOut.Token

	// 2. Register a mock Web Push endpoint & subscribe via /v1/push/subscribe
	var pushHits atomic.Int32
	mockPush := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") == "aes128gcm" && strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			pushHits.Add(1)
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer mockPush.Close()

	resp, raw = doJSON(t, "GET", hubTS.URL+"/v1/push/vapid-public-key", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"enabled":true`) {
		t.Fatalf("vapid key check failed: %d %s", resp.StatusCode, raw)
	}

	uaPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	authSec := make([]byte, 16)
	_, _ = rand.Read(authSec)
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/push/subscribe", token, map[string]any{
		"endpoint":    mockPush.URL + "/sub/1",
		"device_name": "iPhone PWA",
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(uaPriv.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(authSec),
		},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("push subscribe failed: %d %s", resp.StatusCode, raw)
	}

	// 3. Pair Runner with multi-hub failover (dead LAN URL first, live Hub URL second!)
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/pairing-codes", token, map[string]any{"ttl_minutes": 15})
	var pc protocol.NodePairingCode
	_ = json.Unmarshal(raw, &pc)

	rCfg, err := runner.PairWithHubs([]string{"http://127.0.0.1:1", hubTS.URL}, pc.Code, "NAS 常驻节点", nil)
	if err != nil {
		t.Fatalf("multi-hub pair failed: %v", err)
	}
	rCfg.DataDir = t.TempDir()
	rCfg.BotsDir = filepath.Join(rCfg.DataDir, "bots")

	rInst, err := runner.New(rCfg)
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	defer rInst.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rInst.Run(ctx) }()

	var nodeID string
	for i := 0; i < 40; i++ {
		_, raw = doJSON(t, "GET", hubTS.URL+"/v1/nodes", token, nil)
		var nResp struct {
			Nodes []protocol.Node `json:"nodes"`
		}
		_ = json.Unmarshal(raw, &nResp)
		if len(nResp.Nodes) == 1 && nResp.Nodes[0].Online && len(nResp.Nodes[0].Bots) > 0 {
			nodeID = nResp.Nodes[0].ID
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if nodeID == "" {
		t.Fatal("failover runner did not come online")
	}

	// 4. Create 1v1 Agent DM room with atomic binding
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms", token, map[string]any{
		"kind": "agent",
		"name": "NAS 助手直聊",
		"binding": map[string]any{
			"node_id": nodeID,
			"bot_id":  "project-helper",
		},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create agent dm failed: %d %s", resp.StatusCode, raw)
	}
	var agentRoom protocol.Room
	_ = json.Unmarshal(raw, &agentRoom)
	if agentRoom.Kind != protocol.RoomKindAgent || len(agentRoom.Bindings) != 1 {
		t.Fatalf("expected agent room with 1 binding, got kind=%s bindings=%d", agentRoom.Kind, len(agentRoom.Bindings))
	}

	// 5. Verify Node can query its own bindings and proactively push a message + file attachment
	resp, raw = doJSON(t, "GET", hubTS.URL+"/v1/bot/bindings", rCfg.NodeToken, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), agentRoom.ID) {
		t.Fatalf("bot list bindings failed: %d %s", resp.StatusCode, raw)
	}

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "report.log")
	_, _ = fw.Write([]byte("build succeeded in 1.2s"))
	_ = mw.Close()
	upReq, _ := http.NewRequest("POST", hubTS.URL+"/v1/rooms/"+agentRoom.ID+"/attachments", &mpBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-Node-Token", rCfg.NodeToken)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != 201 {
		t.Fatalf("bot file upload failed: err=%v resp=%v", err, upResp)
	}
	var fileAtt protocol.Attachment
	_ = json.NewDecoder(upResp.Body).Decode(&fileAtt)
	_ = upResp.Body.Close()

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/bot/messages", rCfg.NodeToken, map[string]any{
		"room_id":        agentRoom.ID,
		"text":           "书房 Windows 已唤醒上线，附带构建日志",
		"attachment_ids": []string{fileAtt.ID},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("proactive bot message failed: %d %s", resp.StatusCode, raw)
	}
	var botMsg protocol.Message
	_ = json.Unmarshal(raw, &botMsg)
	if botMsg.SenderType != protocol.SenderBot || len(botMsg.Attachments) != 1 || botMsg.Attachments[0].Kind != "file" {
		t.Fatalf("unexpected proactive message: %+v", botMsg)
	}

	// Verify native Web Push was delivered asynchronously to mock push service
	for i := 0; i < 30; i++ {
		if pushHits.Load() > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pushHits.Load() == 0 {
		t.Fatal("expected native Web Push notification to be delivered for proactive bot message")
	}
}

func TestRemoteWorkspacesAndGiteaModeB(t *testing.T) {
	hubDir := t.TempDir()
	st, err := store.Open(hubDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	srv := hub.NewServer(st, hub.Config{InstanceName: "Baton-Gitea-Test"})
	hubTS := httptest.NewServer(srv)
	defer hubTS.Close()

	// 1. Setup Admin
	resp, raw := doJSON(t, "POST", hubTS.URL+"/v1/auth/setup", "", map[string]any{
		"username":     "zynex",
		"display_name": "Zynex",
		"password":     "pass1234",
		"device_name":  "Mac",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d %s", resp.StatusCode, raw)
	}
	var setupOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &setupOut)
	token := setupOut.Token

	// 2. Pair a Runner with 0 initial workspaces & a real config file path
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/pairing-codes", token, map[string]any{"ttl_minutes": 15})
	var pc protocol.NodePairingCode
	_ = json.Unmarshal(raw, &pc)

	rCfg, err := runner.PairWithHub(hubTS.URL, pc.Code, "书房 Windows", nil)
	if err != nil {
		t.Fatalf("pair runner: %v", err)
	}
	runnerDir := t.TempDir()
	rCfg.DataDir = runnerDir
	rCfg.BotsDir = filepath.Join(runnerDir, "bots")
	cfgPath := filepath.Join(runnerDir, "runner.yaml")
	if err := runner.SaveConfig(cfgPath, rCfg); err != nil {
		t.Fatalf("save runner config: %v", err)
	}

	rInst, err := runner.New(rCfg)
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	rInst.SetConfigPath(cfgPath)
	defer rInst.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rInst.Run(ctx) }()

	var nodeID string
	for i := 0; i < 40; i++ {
		_, raw = doJSON(t, "GET", hubTS.URL+"/v1/nodes", token, nil)
		var nResp struct {
			Nodes []protocol.Node `json:"nodes"`
		}
		_ = json.Unmarshal(raw, &nResp)
		if len(nResp.Nodes) == 1 && nResp.Nodes[0].Online && len(nResp.Nodes[0].Bots) > 0 {
			nodeID = nResp.Nodes[0].ID
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if nodeID == "" {
		t.Fatal("runner did not come online")
	}

	// 3. Remotely add a workspace AND a workspace_root with 2 subprojects via HTTP -> WS -> Runner!
	projA := t.TempDir()
	codeRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(codeRoot, "alpha-app"), 0o755)
	_ = os.MkdirAll(filepath.Join(codeRoot, "beta-tool"), 0o755)
	_ = os.MkdirAll(filepath.Join(codeRoot, ".hidden-dir"), 0o755)

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/"+nodeID+"/workspaces", token, map[string]any{
		"action": "add",
		"id":     "proj-a",
		"label":  "项目A",
		"path":   projA,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("remote add workspace failed: %d %s", resp.StatusCode, raw)
	}
	var updatedNode protocol.Node
	_ = json.Unmarshal(raw, &updatedNode)
	if len(updatedNode.Workspaces) != 1 || updatedNode.Workspaces[0].ID != "proj-a" {
		t.Fatalf("expected proj-a workspace, got %+v", updatedNode.Workspaces)
	}

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/"+nodeID+"/workspaces", token, map[string]any{
		"action": "add_root",
		"path":   codeRoot,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("remote add_root failed: %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal(raw, &updatedNode)
	if len(updatedNode.WorkspaceRoots) != 1 || len(updatedNode.Workspaces) != 3 {
		t.Fatalf("expected 1 root + 3 workspaces (1 pinned + 2 auto-discovered, excluding .hidden-dir), got roots=%v ws=%+v", updatedNode.WorkspaceRoots, updatedNode.Workspaces)
	}

	// Remove pinned workspace and verify auto-discovered ones remain
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/nodes/"+nodeID+"/workspaces", token, map[string]any{
		"action": "remove",
		"id":     "proj-a",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("remote remove workspace failed: %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal(raw, &updatedNode)
	if len(updatedNode.Workspaces) != 2 {
		t.Fatalf("expected 2 auto-discovered workspaces remaining, got %+v", updatedNode.Workspaces)
	}

	// 4. Mock Private Gitea Server & Verify Mode B Auto-Archive!
	var archivedPaths atomic.Value
	archivedPaths.Store([]string{})
	repoCreated := false
	mockGitea := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token gitea-secret-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "Zynex"})
		case r.Method == "GET" && r.URL.Path == "/api/v1/repos/Zynex/baton-archive":
			if !repoCreated {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "baton-archive", "full_name": "Zynex/baton-archive",
				"default_branch": "main", "private": true,
				"html_url": "http://gitea.local/Zynex/baton-archive",
			})
		case r.Method == "POST" && r.URL.Path == "/api/v1/user/repos":
			repoCreated = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "baton-archive", "full_name": "Zynex/baton-archive",
				"default_branch": "main", "private": true,
				"html_url": "http://gitea.local/Zynex/baton-archive",
			})
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/contents/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "POST" && strings.Contains(r.URL.Path, "/contents/"):
			cur := archivedPaths.Load().([]string)
			next := append(append([]string{}, cur...), r.URL.Path)
			archivedPaths.Store(next)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": map[string]any{"html_url": "http://gitea.local" + r.URL.Path},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGitea.Close()

	// Save & test Gitea config via Hub API
	resp, raw = doJSON(t, "PUT", hubTS.URL+"/v1/gitea/config", token, map[string]any{
		"enabled":          true,
		"url":              mockGitea.URL,
		"token":            "gitea-secret-tok",
		"auto_create_repo": true,
		"auto_sync_code":   true,
		"auto_archive":     true,
		"archive_repo":     "baton-archive",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("save gitea config failed: %d %s", resp.StatusCode, raw)
	}
	var savedCfg protocol.GiteaConfig
	_ = json.Unmarshal(raw, &savedCfg)
	if !savedCfg.TokenSet || savedCfg.Token != "" || savedCfg.Owner != "Zynex" {
		t.Fatalf("expected masked token + auto-detected owner Zynex, got %+v", savedCfg)
	}

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/gitea/test", token, map[string]any{})
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"username":"Zynex"`) {
		t.Fatalf("test gitea config failed: %d %s", resp.StatusCode, raw)
	}

	// Post a plan message in a room and confirm Mode B asynchronously archives it to baton-archive!
	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms", token, map[string]any{
		"kind": "group",
		"name": "跨设备方案讨论",
	})
	var giteaRoom protocol.Room
	_ = json.Unmarshal(raw, &giteaRoom)

	resp, raw = doJSON(t, "POST", hubTS.URL+"/v1/rooms/"+giteaRoom.ID+"/messages", token, map[string]any{
		"kind": "plan",
		"text": "## 跨设备方案\n1. Windows 跑编码\n2. Mac 验收同步分支",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("post plan failed: %d %s", resp.StatusCode, raw)
	}

	var gotPaths []string
	for i := 0; i < 40; i++ {
		gotPaths = archivedPaths.Load().([]string)
		if len(gotPaths) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(gotPaths) == 0 || !strings.HasSuffix(gotPaths[0], ".md") {
		t.Fatalf("expected Mode B archiver to commit .md file to baton-archive, got %v", gotPaths)
	}
}
