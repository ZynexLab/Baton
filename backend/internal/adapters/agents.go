package adapters

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/google/uuid"
)

type LocalImage struct {
	Path string
	Mime string
	Name string
}

type RunControl struct {
	OnBindSession func(sessionID, cwd string)
	OnProgress    func(summary, chunk string)
	OnImage       func(mime string, data []byte, name string)
	OnPermission  func(ctx context.Context, req protocol.RunnerPermissionRequest) (optionID string, cancelled bool)
}

type AgentRequest struct {
	Actor          string
	ConfiguredPath string
	CWD            string
	SessionID      string
	Prompt         string
	Images         []LocalImage
}

var proposedPlanRe = regexp.MustCompile(`(?s)^\s*<proposed_plan>\s*|\s*</proposed_plan>\s*$`)

func extractPlanText(item map[string]any) string {
	typ, _ := item["type"].(string)
	phase, _ := item["phase"].(string)
	if (typ != "plan" && typ != "agentMessage") || phase == "commentary" {
		return ""
	}
	text, _ := item["text"].(string)
	return strings.TrimSpace(proposedPlanRe.ReplaceAllString(text, ""))
}

func codexInit(ctx context.Context, rpc *RPCClient) error {
	_, err := rpc.Request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "baton", "title": "Baton IM", "version": "1"},
		"capabilities": map[string]any{"experimentalApi": true},
	}, 20*time.Second)
	if err != nil {
		return err
	}
	return rpc.Notify("initialized", map[string]any{})
}

func ReadCodexPlans(ctx context.Context, configuredPath, link, cursor string) (*protocol.CodexReadPlansResult, error) {
	cleaned := strings.Trim(strings.TrimPrefix(strings.TrimSpace(link), "codex://threads/"), "/")
	parsed, err := uuid.Parse(cleaned)
	if err != nil {
		return nil, errors.New("请粘贴有效的 Codex 会话链接（codex://threads/...）或线程编号")
	}
	threadID := parsed.String()

	cmd, env, err := LaunchSpec("codex", configuredPath)
	if err != nil {
		return nil, err
	}
	rpc, err := StartRPC(cmd, env, "", false, nil)
	if err != nil {
		return nil, err
	}
	defer rpc.Close()

	if err := codexInit(ctx, rpc); err != nil {
		return nil, err
	}

	infoRaw, err := rpc.Request(ctx, "thread/read", map[string]any{
		"threadId":     threadID,
		"includeTurns": false,
	}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var infoResp struct {
		Thread struct {
			CWD string `json:"cwd"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(infoRaw, &infoResp)

	listParams := map[string]any{
		"threadId":      threadID,
		"sortDirection": "desc",
		"itemsView":     "full",
		"limit":         8,
	}
	if cursor != "" {
		listParams["cursor"] = cursor
	}
	pageRaw, err := rpc.Request(ctx, "thread/turns/list", listParams, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var pageResp struct {
		Data       []struct {
			Status string           `json:"status"`
			Items  []map[string]any `json:"items"`
		} `json:"data"`
		NextCursor string `json:"nextCursor"`
	}
	if err := json.Unmarshal(pageRaw, &pageResp); err != nil {
		return nil, err
	}

	var items []protocol.CodexPlanItem
	for _, turn := range pageResp.Data {
		if turn.Status != "completed" {
			continue
		}
		for i := len(turn.Items) - 1; i >= 0; i-- {
			txt := extractPlanText(turn.Items[i])
			if txt != "" {
				id, _ := turn.Items[i]["id"].(string)
				items = append(items, protocol.CodexPlanItem{ID: id, Text: txt})
			}
		}
	}
	return &protocol.CodexReadPlansResult{
		Thread:    threadID,
		Workspace: infoResp.Thread.CWD,
		Items:     items,
		Cursor:    pageResp.NextCursor,
	}, nil
}

func RunCodex(ctx context.Context, req AgentRequest, ctrl RunControl) (string, error) {
	cmd, env, err := LaunchSpec("codex", req.ConfiguredPath)
	if err != nil {
		return "", err
	}

	var mu sync.Mutex
	sessionID := req.SessionID
	items := make(map[string][]string)
	doneCh := make(chan map[string]any, 4)

	rpc, err := StartRPC(cmd, env, req.CWD, false, func(_ context.Context, method string, paramsRaw json.RawMessage) (any, error) {
		var params map[string]any
		if json.Unmarshal(paramsRaw, &params) != nil {
			return nil, nil
		}
		mu.Lock()
		curSession := sessionID
		mu.Unlock()
		if tid, ok := params["threadId"].(string); ok && curSession != "" && tid != curSession {
			return nil, nil
		}
		switch method {
		case "item/completed":
			if item, ok := params["item"].(map[string]any); ok {
				if txt := extractPlanText(item); txt != "" {
					turnID, _ := params["turnId"].(string)
					mu.Lock()
					items[turnID] = append(items[turnID], txt)
					mu.Unlock()
					if ctrl.OnProgress != nil {
						ctrl.OnProgress("Codex 输出了一段方案", "")
					}
				}
			}
		case "turn/completed":
			if turn, ok := params["turn"].(map[string]any); ok {
				select {
				case doneCh <- turn:
				default:
				}
			}
		}
		return nil, nil
	})
	if err != nil {
		return "", err
	}
	defer rpc.Close()

	if err := codexInit(ctx, rpc); err != nil {
		return "", err
	}

	baseParams := map[string]any{
		"cwd":            req.CWD,
		"sandbox":        "read-only",
		"approvalPolicy": "never",
	}
	if sessionID != "" {
		baseParams["threadId"] = sessionID
		if _, err := rpc.Request(ctx, "thread/resume", baseParams, 45*time.Second); err != nil {
			return "", err
		}
	} else {
		raw, err := rpc.Request(ctx, "thread/start", baseParams, 45*time.Second)
		if err != nil {
			return "", err
		}
		var startResp struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if err := json.Unmarshal(raw, &startResp); err != nil || startResp.Thread.ID == "" {
			return "", errors.New("Codex 未返回会话编号")
		}
		mu.Lock()
		sessionID = startResp.Thread.ID
		mu.Unlock()
		if ctrl.OnBindSession != nil {
			ctrl.OnBindSession(sessionID, req.CWD)
		}
	}

	inputs := []map[string]any{{"type": "text", "text": req.Prompt}}
	for _, img := range req.Images {
		inputs = append(inputs, map[string]any{"type": "localImage", "path": img.Path})
	}
	turnRaw, err := rpc.Request(ctx, "turn/start", map[string]any{
		"threadId": sessionID,
		"input":    inputs,
	}, 45*time.Second)
	if err != nil {
		return "", err
	}
	var turnStart struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(turnRaw, &turnStart)
	turnID := turnStart.Turn.ID

	for {
		select {
		case <-ctx.Done():
			_ = rpc.Notify("turn/interrupt", map[string]any{"threadId": sessionID, "turnId": turnID})
			return "", ctx.Err()
		case <-rpc.Closed():
			return "", errors.New("Codex 进程提前退出")
		case turn := <-doneCh:
			if id, _ := turn["id"].(string); turnID != "" && id != "" && id != turnID {
				continue
			}
			status, _ := turn["status"].(string)
			if status != "completed" {
				msg := status
				if errObj, ok := turn["error"].(map[string]any); ok {
					if m, ok := errObj["message"].(string); ok && m != "" {
						msg = m
					}
				}
				return "", fmt.Errorf("Codex 规划未完成: %s", msg)
			}
			mu.Lock()
			collected := items[turnID]
			mu.Unlock()
			if len(collected) > 0 {
				return collected[len(collected)-1], nil
			}
			if rawItems, ok := turn["items"].([]any); ok {
				var last string
				for _, ri := range rawItems {
					if m, ok := ri.(map[string]any); ok {
						if t := extractPlanText(m); t != "" {
							last = t
						}
					}
				}
				return last, nil
			}
			return "", nil
		}
	}
}

func RunACP(ctx context.Context, req AgentRequest, ctrl RunControl) (string, error) {
	cmd, env, err := LaunchSpec(req.Actor, req.ConfiguredPath)
	if err != nil {
		return "", err
	}

	var mu sync.Mutex
	sessionID := req.SessionID
	replay := true
	var chunks strings.Builder
	calls := make(map[string]map[string]any)

	rpc, err := StartRPC(cmd, env, req.CWD, true, func(_ context.Context, method string, paramsRaw json.RawMessage) (any, error) {
		var params map[string]any
		if json.Unmarshal(paramsRaw, &params) != nil {
			return nil, nil
		}
		mu.Lock()
		curSession := sessionID
		isReplay := replay
		mu.Unlock()
		if sid, ok := params["sessionId"].(string); ok && curSession != "" && sid != curSession {
			return nil, nil
		}

		switch method {
		case "session/update":
			update, _ := params["update"].(map[string]any)
			kind, _ := update["sessionUpdate"].(string)
			if kind == "tool_call" || kind == "tool_call_update" {
				if cid, _ := update["toolCallId"].(string); cid != "" {
					mu.Lock()
					if calls[cid] == nil {
						calls[cid] = make(map[string]any)
					}
					for k, v := range update {
						calls[cid][k] = v
					}
					title, _ := calls[cid]["title"].(string)
					mu.Unlock()
					if ctrl.OnProgress != nil && title != "" {
						ctrl.OnProgress("调用工具: "+title, "")
					}
				}
			}
			if kind == "agent_message_chunk" && !isReplay {
				content, _ := update["content"].(map[string]any)
				ctype, _ := content["type"].(string)
				if ctype == "text" {
					if txt, _ := content["text"].(string); txt != "" {
						mu.Lock()
						chunks.WriteString(txt)
						mu.Unlock()
						if ctrl.OnProgress != nil {
							ctrl.OnProgress("", txt)
						}
					}
				} else if ctype == "image" && ctrl.OnImage != nil {
					mime, _ := content["mimeType"].(string)
					b64, _ := content["data"].(string)
					if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
						ctrl.OnImage(mime, raw, "agent-image.png")
					}
				}
			}
			return nil, nil

		case "session/request_permission":
			if ctrl.OnPermission == nil {
				return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
			}
			toolCall, _ := params["toolCall"].(map[string]any)
			cid, _ := toolCall["toolCallId"].(string)
			merged := make(map[string]any)
			mu.Lock()
			if prev, ok := calls[cid]; ok {
				for k, v := range prev {
					merged[k] = v
				}
			}
			mu.Unlock()
			for k, v := range toolCall {
				merged[k] = v
			}

			title, _ := merged["title"].(string)
			if title == "" {
				title = "请求工具授权"
			}
			toolName, _ := merged["kind"].(string)
			if rawName, _ := merged["name"].(string); rawName != "" {
				toolName = rawName
			}
			argBytes, _ := json.MarshalIndent(merged["rawInput"], "", "  ")
			argStr := string(argBytes)
			if argStr == "null" {
				argStr = ""
			}

			var opts []protocol.PermissionOption
			if rawOpts, ok := params["options"].([]any); ok {
				for _, ro := range rawOpts {
					if om, ok := ro.(map[string]any); ok {
						oid, _ := om["optionId"].(string)
						name, _ := om["name"].(string)
						okind, _ := om["kind"].(string)
						opts = append(opts, protocol.PermissionOption{
							OptionID: oid,
							Name:     name,
							Kind:     okind,
						})
					}
				}
			}

			permReq := protocol.RunnerPermissionRequest{
				PermissionID: uuid.NewString(),
				ToolCallID:   cid,
				Title:        title,
				ToolName:     toolName,
				Arguments:    argStr,
				Options:      opts,
			}
			chosen, cancelled := ctrl.OnPermission(ctx, permReq)
			if cancelled || chosen == "" {
				return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
			}
			return map[string]any{
				"outcome": map[string]any{
					"outcome":  "selected",
					"optionId": chosen,
				},
			}, nil
		}
		return nil, nil
	})
	if err != nil {
		return "", err
	}
	defer rpc.Close()

	initRaw, err := rpc.Request(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "baton", "title": "Baton IM", "version": "1"},
	}, 30*time.Second)
	if err != nil {
		return "", err
	}
	var initResp struct {
		AgentCapabilities struct {
			LoadSession         bool           `json:"loadSession"`
			SessionCapabilities map[string]any `json:"sessionCapabilities"`
			PromptCapabilities  map[string]any `json:"promptCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRaw, &initResp)

	sessParams := map[string]any{
		"cwd":        req.CWD,
		"mcpServers": []any{},
	}
	if sessionID != "" {
		sessParams["sessionId"] = sessionID
		if _, hasResume := initResp.AgentCapabilities.SessionCapabilities["resume"]; hasResume {
			if _, err := rpc.Request(ctx, "session/resume", sessParams, 45*time.Second); err != nil {
				return "", err
			}
		} else if initResp.AgentCapabilities.LoadSession {
			if _, err := rpc.Request(ctx, "session/load", sessParams, 45*time.Second); err != nil {
				return "", err
			}
		} else {
			return "", errors.New("当前机器人版本不支持续接已有会话")
		}
	} else {
		newRaw, err := rpc.Request(ctx, "session/new", sessParams, 55*time.Second)
		if err != nil {
			return "", err
		}
		var newResp struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(newRaw, &newResp); err != nil || newResp.SessionID == "" {
			return "", errors.New("机器人未返回有效的 ACP sessionId")
		}
		mu.Lock()
		sessionID = newResp.SessionID
		mu.Unlock()
		if ctrl.OnBindSession != nil {
			ctrl.OnBindSession(sessionID, req.CWD)
		}
	}

	mu.Lock()
	replay = false
	mu.Unlock()

	supportsImg, _ := initResp.AgentCapabilities.PromptCapabilities["image"].(bool)
	blocks := []map[string]any{{"type": "text", "text": req.Prompt}}
	for _, img := range req.Images {
		if supportsImg {
			if raw, err := os.ReadFile(img.Path); err == nil {
				blocks = append(blocks, map[string]any{
					"type":     "image",
					"mimeType": img.Mime,
					"data":     base64.StdEncoding.EncodeToString(raw),
				})
				continue
			}
		}
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": "用户附图的本机路径：" + img.Path,
		})
	}

	promptRaw, err := rpc.Request(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    blocks,
	}, 0)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			_ = rpc.Notify("session/cancel", map[string]any{"sessionId": sessionID})
		}
		return "", err
	}
	var promptResp struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(promptRaw, &promptResp)
	if promptResp.StopReason != "" && promptResp.StopReason != "end_turn" {
		return "", fmt.Errorf("机器人本轮结束状态为 %s", promptResp.StopReason)
	}

	mu.Lock()
	defer mu.Unlock()
	return strings.TrimSpace(chunks.String()), nil
}
