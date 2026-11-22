package hub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
