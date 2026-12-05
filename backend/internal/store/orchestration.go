package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/google/uuid"
)

// --- Nodes & Pairing ---

func (s *Store) CreateNodePairingCode(createdBy string, ttlMinutes int) (*protocol.NodePairingCode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ttlMinutes <= 0 || ttlMinutes > 1440 {
		ttlMinutes = 30
	}
	now := time.Now().UTC()
	exp := now.Add(time.Duration(ttlMinutes) * time.Minute)
	code := "PAIR-" + strings.ToUpper(randomHex(4))

	_, err := s.db.Exec(`INSERT INTO node_pairing_codes(code, created_by, created_at, expires_at) VALUES(?,?,?,?)`,
		code, createdBy, now.Format(time.RFC3339Nano), exp.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return &protocol.NodePairingCode{
		Code:      code,
		CreatedBy: createdBy,
		ExpiresAt: exp,
	}, nil
}

func (s *Store) PairNode(code, name, osName, arch string) (*protocol.Node, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	code = strings.TrimSpace(strings.ToUpper(code))
	name = strings.TrimSpace(name)
	if code == "" || name == "" {
		return nil, "", ErrInvalidInput
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	var ownerID, expStr string
	var usedBy sql.NullString
	err = tx.QueryRow(`SELECT created_by, expires_at, used_by_node FROM node_pairing_codes WHERE code = ?`, code).
		Scan(&ownerID, &expStr, &usedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrUnauthorized
	}
	if err != nil {
		return nil, "", err
	}
	if usedBy.Valid || time.Now().UTC().After(parseTime(expStr)) {
		return nil, "", ErrUnauthorized
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nodeID := "node_" + uuid.NewString()[:12]
	token := "btn_" + randomHex(28)

	_, err = tx.Exec(`
		INSERT INTO nodes(id, name, os, arch, owner_user_id, token_hash, workspaces_json, bots_json, created_at)
		VALUES(?,?,?,?,?,?,'[]','[]',?)
	`, nodeID, name, osName, arch, ownerID, hashToken(token), nowStr)
	if err != nil {
		return nil, "", err
	}

	_, err = tx.Exec(`UPDATE node_pairing_codes SET used_by_node = ? WHERE code = ?`, nodeID, code)
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}

	return &protocol.Node{
		ID:          nodeID,
		Name:        name,
		OS:          osName,
		Arch:        arch,
		OwnerUserID: ownerID,
		Workspaces:  []protocol.WorkspaceSpec{},
		Bots:        []protocol.BotSpec{},
		CreatedAt:   now,
	}, token, nil
}

func (s *Store) AuthenticateNode(token string) (*protocol.Node, error) {
	if token == "" {
		return nil, ErrUnauthorized
	}
	var n protocol.Node
	var wsJSON, botsJSON, createdAt string
	var lastSeen, revokedAt sql.NullString
	err := s.db.QueryRow(`
		SELECT id, name, os, arch, owner_user_id, workspaces_json, bots_json, last_seen_at, created_at, revoked_at
		FROM nodes WHERE token_hash = ? AND revoked_at IS NULL
	`, hashToken(token)).Scan(&n.ID, &n.Name, &n.OS, &n.Arch, &n.OwnerUserID, &wsJSON, &botsJSON, &lastSeen, &createdAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(wsJSON), &n.Workspaces)
	_ = json.Unmarshal([]byte(botsJSON), &n.Bots)
	n.LastSeenAt = parseNullTime(lastSeen)
	n.CreatedAt = parseTime(createdAt)
	n.RevokedAt = parseNullTime(revokedAt)
	return &n, nil
}

func (s *Store) UpdateNodeHello(nodeID string, hello protocol.RunnerHello) (*protocol.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	wsRaw, _ := json.Marshal(hello.Workspaces)
	rootsRaw, _ := json.Marshal(hello.WorkspaceRoots)
	botsRaw, _ := json.Marshal(hello.Bots)
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	if hello.Name != "" {
		_, err := s.db.Exec(`UPDATE nodes SET name = ?, os = ?, arch = ?, workspaces_json = ?, workspace_roots_json = ?, bots_json = ?, last_seen_at = ? WHERE id = ?`,
			hello.Name, hello.OS, hello.Arch, string(wsRaw), string(rootsRaw), string(botsRaw), nowStr, nodeID)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := s.db.Exec(`UPDATE nodes SET os = ?, arch = ?, workspaces_json = ?, workspace_roots_json = ?, bots_json = ?, last_seen_at = ? WHERE id = ?`,
			hello.OS, hello.Arch, string(wsRaw), string(rootsRaw), string(botsRaw), nowStr, nodeID)
		if err != nil {
			return nil, err
		}
	}
	return s.GetNode(nodeID, true)
}

func (s *Store) TouchNodeLastSeen(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.Exec(`UPDATE nodes SET last_seen_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339Nano), nodeID)
}

func (s *Store) GetNode(nodeID string, online bool) (*protocol.Node, error) {
	var n protocol.Node
	var wsJSON, rootsJSON, botsJSON, createdAt string
	var lastSeen, revokedAt sql.NullString
	err := s.db.QueryRow(`
		SELECT id, name, os, arch, owner_user_id, workspaces_json, COALESCE(workspace_roots_json, '[]'), bots_json, last_seen_at, created_at, revoked_at
		FROM nodes WHERE id = ?
	`, nodeID).Scan(&n.ID, &n.Name, &n.OS, &n.Arch, &n.OwnerUserID, &wsJSON, &rootsJSON, &botsJSON, &lastSeen, &createdAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(wsJSON), &n.Workspaces)
	_ = json.Unmarshal([]byte(rootsJSON), &n.WorkspaceRoots)
	_ = json.Unmarshal([]byte(botsJSON), &n.Bots)
	if n.Workspaces == nil {
		n.Workspaces = []protocol.WorkspaceSpec{}
	}
	if n.WorkspaceRoots == nil {
		n.WorkspaceRoots = []string{}
	}
	if n.Bots == nil {
		n.Bots = []protocol.BotSpec{}
	}
	n.Online = online && !revokedAt.Valid
	n.LastSeenAt = parseNullTime(lastSeen)
	n.CreatedAt = parseTime(createdAt)
	n.RevokedAt = parseNullTime(revokedAt)
	return &n, nil
}

func (s *Store) ListNodes(onlineNodes map[string]bool) ([]protocol.Node, error) {
	rows, err := s.db.Query(`
		SELECT id, name, os, arch, owner_user_id, workspaces_json, COALESCE(workspace_roots_json, '[]'), bots_json, last_seen_at, created_at, revoked_at
		FROM nodes WHERE revoked_at IS NULL ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []protocol.Node
	for rows.Next() {
		var n protocol.Node
		var wsJSON, rootsJSON, botsJSON, createdAt string
		var lastSeen, revokedAt sql.NullString
		if err := rows.Scan(&n.ID, &n.Name, &n.OS, &n.Arch, &n.OwnerUserID, &wsJSON, &rootsJSON, &botsJSON, &lastSeen, &createdAt, &revokedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(wsJSON), &n.Workspaces)
		_ = json.Unmarshal([]byte(rootsJSON), &n.WorkspaceRoots)
		_ = json.Unmarshal([]byte(botsJSON), &n.Bots)
		if n.Workspaces == nil {
			n.Workspaces = []protocol.WorkspaceSpec{}
		}
		if n.WorkspaceRoots == nil {
			n.WorkspaceRoots = []string{}
		}
		if n.Bots == nil {
			n.Bots = []protocol.BotSpec{}
		}
		n.Online = onlineNodes != nil && onlineNodes[n.ID]
		n.LastSeenAt = parseNullTime(lastSeen)
		n.CreatedAt = parseTime(createdAt)
		list = append(list, n)
	}
	return list, nil
}

func (s *Store) RenameNode(nodeID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidInput
	}
	res, err := s.db.Exec(`UPDATE nodes SET name = ? WHERE id = ? AND revoked_at IS NULL`, name, nodeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RevokeNode(nodeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE nodes SET revoked_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339Nano), nodeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Bot Bindings ---

type CreateBindingInput struct {
	RoomID              string
	NodeID              string
	BotID               string
	WorkspaceID         string
	AccessPolicy        string
	AutoReviewBindingID string
}

func (s *Store) CreateBinding(in CreateBindingInput, onlineNodes map[string]bool) (*protocol.BotBinding, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.GetNode(in.NodeID, onlineNodes != nil && onlineNodes[in.NodeID])
	if err != nil || node.RevokedAt != nil {
		return nil, nil, ErrNotFound
	}
	var botSpec *protocol.BotSpec
	for i := range node.Bots {
		if node.Bots[i].ID == in.BotID {
			botSpec = &node.Bots[i]
			break
		}
	}
	if botSpec == nil {
		return nil, nil, fmt.Errorf("%w: bot %s not advertised by node", ErrInvalidInput, in.BotID)
	}

	wsLabel := ""
	if in.WorkspaceID != "" {
		for _, ws := range node.Workspaces {
			if ws.ID == in.WorkspaceID {
				wsLabel = ws.Label
				break
			}
		}
		if wsLabel == "" {
			return nil, nil, fmt.Errorf("%w: workspace %s not found on node", ErrInvalidInput, in.WorkspaceID)
		}
	}

	policy := in.AccessPolicy
	if policy != protocol.AccessAllMembers && policy != protocol.AccessOwnerOnly {
		policy = protocol.AccessAllMembers
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	id := "bnd_" + uuid.NewString()[:12]

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		INSERT INTO bot_bindings(id, room_id, node_id, bot_id, bot_name, bot_kind, workspace_id, workspace_label, access_policy, auto_review_binding_id, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
	`, id, in.RoomID, in.NodeID, botSpec.ID, botSpec.Name, botSpec.Kind, in.WorkspaceID, wsLabel, policy, in.AutoReviewBindingID, nowStr)
	if err != nil {
		return nil, nil, err
	}

	b := &protocol.BotBinding{
		ID:                  id,
		RoomID:              in.RoomID,
		NodeID:              in.NodeID,
		NodeName:            node.Name,
		NodeOnline:          node.Online,
		BotID:               botSpec.ID,
		BotName:             botSpec.Name,
		BotKind:             botSpec.Kind,
		WorkspaceID:         in.WorkspaceID,
		WorkspaceLabel:      wsLabel,
		AccessPolicy:        policy,
		AutoReviewBindingID: in.AutoReviewBindingID,
		CreatedAt:           now,
	}
	seq, err := s.appendEventTx(tx, "room.updated", in.RoomID, map[string]any{"room_id": in.RoomID, "binding": b})
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return b, &protocol.WSEvent{Seq: seq, Type: "room.updated", RoomID: in.RoomID, Payload: map[string]any{"room_id": in.RoomID}}, nil
}

func (s *Store) DeleteBinding(roomID, bindingID string) (*protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`DELETE FROM bot_bindings WHERE id = ? AND room_id = ?`, bindingID, roomID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	seq, err := s.appendEventTx(tx, "room.updated", roomID, map[string]any{"room_id": roomID})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &protocol.WSEvent{Seq: seq, Type: "room.updated", RoomID: roomID, Payload: map[string]any{"room_id": roomID}}, nil
}

func (s *Store) GetBinding(bindingID string) (*protocol.BotBinding, string, error) {
	var b protocol.BotBinding
	var ownerID, createdAt string
	err := s.db.QueryRow(`
		SELECT b.id, b.room_id, b.node_id, n.name, n.owner_user_id, b.bot_id, b.bot_name, b.bot_kind,
		       b.workspace_id, b.workspace_label, b.access_policy, b.auto_review_binding_id, b.created_at
		FROM bot_bindings b
		JOIN nodes n ON n.id = b.node_id
		WHERE b.id = ? AND n.revoked_at IS NULL
	`, bindingID).Scan(&b.ID, &b.RoomID, &b.NodeID, &b.NodeName, &ownerID, &b.BotID, &b.BotName, &b.BotKind,
		&b.WorkspaceID, &b.WorkspaceLabel, &b.AccessPolicy, &b.AutoReviewBindingID, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	b.CreatedAt = parseTime(createdAt)
	return &b, ownerID, nil
}

// --- Tasks, Attempts & Permissions ---

type CreateTaskInput struct {
	RoomID          string
	UserID          string
	UserName        string
	RequestID       string
	BindingID       string
	SourceMessageID string
	ContinueTaskID  string
	Instruction     string
	WorkflowID      string
	AttachmentIDs   []string
}

type CreatedTaskResult struct {
	Task        *protocol.Task
	Attempt     *protocol.Attempt
	Events      []*protocol.WSEvent
	Dispatch    *protocol.AttemptDispatch
	Deduplicate bool
}

func (s *Store) CreateTask(in CreateTaskInput) (*CreatedTaskResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if in.RequestID == "" {
		in.RequestID = uuid.NewString()
	}
	binding, nodeOwnerID, err := s.GetBinding(in.BindingID)
	if err != nil || binding.RoomID != in.RoomID {
		return nil, ErrNotFound
	}
	if binding.AccessPolicy == protocol.AccessOwnerOnly && in.UserID != nodeOwnerID {
		return nil, ErrForbidden
	}

	fpRaw, _ := json.Marshal(map[string]any{
		"room": in.RoomID, "binding": in.BindingID, "src": in.SourceMessageID,
		"cont": in.ContinueTaskID, "inst": in.Instruction, "wf": in.WorkflowID,
	})
	fpSum := sha256.Sum256(fpRaw)
	fp := hex.EncodeToString(fpSum[:])

	// Check idempotency
	var existAttemptID, existFP string
	err = s.db.QueryRow(`SELECT id, request_fingerprint FROM attempts WHERE created_by = ? AND request_id = ?`,
		in.UserID, in.RequestID).Scan(&existAttemptID, &existFP)
	if err == nil {
		if existFP != fp {
			return nil, ErrConflict
		}
		att, err := s.GetAttempt(existAttemptID)
		if err != nil {
			return nil, err
		}
		task, err := s.GetTask(att.TaskID)
		if err != nil {
			return nil, err
		}
		return &CreatedTaskResult{Task: task, Attempt: att, Deduplicate: true}, nil
	}

	planText := ""
	if in.SourceMessageID != "" {
		var srcRoom, srcText string
		err := s.db.QueryRow(`SELECT room_id, text FROM messages WHERE id = ?`, in.SourceMessageID).Scan(&srcRoom, &srcText)
		if err != nil || srcRoom != in.RoomID {
			return nil, ErrNotFound
		}
		planText = srcText
	}

	stage := protocol.StageCommand
	switch binding.BotKind {
	case protocol.BotKindCodex:
		stage = protocol.StagePlan
	case protocol.BotKindDSH:
		stage = protocol.StageExecute
	case protocol.BotKindAntigravity:
		stage = protocol.StageReview
	}

	autoReviewID := ""
	if in.WorkflowID == "implement-and-review" || (in.WorkflowID == "" && stage == protocol.StageExecute && binding.AutoReviewBindingID != "") {
		autoReviewID = binding.AutoReviewBindingID
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	taskID := in.ContinueTaskID
	continueSession := false
	if taskID != "" {
		var tRoom string
		if err := tx.QueryRow(`SELECT room_id FROM tasks WHERE id = ?`, taskID).Scan(&tRoom); err != nil || tRoom != in.RoomID {
			return nil, ErrNotFound
		}
		continueSession = true
		_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, protocol.AttemptQueued, nowStr, taskID)
	} else {
		taskID = "tsk_" + uuid.NewString()[:12]
		title := strings.TrimSpace(in.Instruction)
		if title == "" {
			title = strings.TrimSpace(planText)
		}
		if idx := strings.IndexByte(title, '\n'); idx > 0 {
			title = title[:idx]
		}
		if len([]rune(title)) > 64 {
			title = string([]rune(title)[:64])
		}
		if title == "" {
			title = binding.BotName + " 任务"
		}
		wf := in.WorkflowID
		if wf == "" {
			if autoReviewID != "" {
				wf = "implement-and-review"
			} else {
				wf = "single"
			}
		}
		_, err = tx.Exec(`
			INSERT INTO tasks(id, room_id, title, created_by, source_message_id, workflow_id, status, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)
		`, taskID, in.RoomID, title, in.UserID, in.SourceMessageID, wf, protocol.AttemptQueued, nowStr, nowStr)
		if err != nil {
			return nil, err
		}
	}

	attemptID := "attm_" + uuid.NewString()[:12]
	contInt := 0
	if continueSession {
		contInt = 1
	}
	_, err = tx.Exec(`
		INSERT INTO attempts(id, task_id, room_id, stage, binding_id, node_id, bot_id, bot_name, bot_kind,
		                     workspace_id, workspace_label, request_id, request_fingerprint, state,
		                     instruction, plan_text, source_message_id, auto_review_binding_id,
		                     continue_session, created_by, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	`, attemptID, taskID, in.RoomID, stage, binding.ID, binding.NodeID, binding.BotID, binding.BotName, binding.BotKind,
		binding.WorkspaceID, binding.WorkspaceLabel, in.RequestID, fp, protocol.AttemptQueued,
		in.Instruction, planText, in.SourceMessageID, autoReviewID, contInt, in.UserID, nowStr, nowStr)
	if err != nil {
		return nil, err
	}

	var events []*protocol.WSEvent

	// Post user's dispatch message into the room timeline
	userText := strings.TrimSpace(in.Instruction)
	if userText == "" && planText != "" {
		userText = fmt.Sprintf("交给 @%s 执行已选方案", binding.BotName)
	}
	meta, _ := json.Marshal(map[string]any{
		"binding_id":      binding.ID,
		"bot_name":        binding.BotName,
		"node_name":       binding.NodeName,
		"workspace_label": binding.WorkspaceLabel,
		"stage":           stage,
		"state":           protocol.AttemptQueued,
	})
	_, msgEv, err := s.postMessageTx(tx, PostMessageInput{
		RoomID:        in.RoomID,
		SenderType:    protocol.SenderUser,
		SenderID:      in.UserID,
		SenderName:    in.UserName,
		Kind:          protocol.MsgKindText,
		Text:          userText,
		ReplyToID:     in.SourceMessageID,
		TaskID:        taskID,
		AttemptID:     attemptID,
		Metadata:      meta,
		AttachmentIDs: in.AttachmentIDs,
	})
	if err != nil {
		return nil, err
	}
	if msgEv != nil {
		events = append(events, msgEv)
	}

	attPayload := map[string]any{
		"attempt_id":      attemptID,
		"task_id":         taskID,
		"room_id":         in.RoomID,
		"stage":           stage,
		"state":           protocol.AttemptQueued,
		"bot_name":        binding.BotName,
		"node_name":       binding.NodeName,
		"workspace_label": binding.WorkspaceLabel,
	}
	attSeq, err := s.appendEventTx(tx, "attempt.updated", in.RoomID, attPayload)
	if err != nil {
		return nil, err
	}
	events = append(events, &protocol.WSEvent{Seq: attSeq, Type: "attempt.updated", RoomID: in.RoomID, Payload: attPayload})

	// Load attachment objects for dispatch
	var atts []protocol.Attachment
	for _, aid := range in.AttachmentIDs {
		var a protocol.Attachment
		var c string
		if tx.QueryRow(`SELECT id, room_id, kind, name, mime, size, width, height, sha256, created_at FROM attachments WHERE id = ?`, aid).
			Scan(&a.ID, &a.RoomID, &a.Kind, &a.Name, &a.Mime, &a.Size, &a.Width, &a.Height, &a.SHA256, &c) == nil {
			a.CreatedAt = parseTime(c)
			atts = append(atts, a)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	att, _ := s.GetAttempt(attemptID)
	task, _ := s.GetTask(taskID)
	dispatch := &protocol.AttemptDispatch{
		AttemptID:       attemptID,
		TaskID:          taskID,
		RoomID:          in.RoomID,
		Stage:           stage,
		BotID:           binding.BotID,
		BotKind:         binding.BotKind,
		WorkspaceID:     binding.WorkspaceID,
		Instruction:     in.Instruction,
		PlanText:        planText,
		ContinueSession: continueSession,
		Attachments:     atts,
	}
	return &CreatedTaskResult{
		Task:     task,
		Attempt:  att,
		Events:   events,
		Dispatch: dispatch,
	}, nil
}

func (s *Store) GetAttempt(attemptID string) (*protocol.Attempt, error) {
	var a protocol.Attempt
	var contInt int
	var c, u string
	err := s.db.QueryRow(`
		SELECT a.id, a.task_id, a.room_id, a.stage, a.binding_id, a.node_id, COALESCE(n.name, ''),
		       a.bot_id, a.bot_name, a.bot_kind, a.workspace_id, a.workspace_label, a.request_id,
		       a.state, a.instruction, a.plan_text, a.source_message_id, a.delivery_artifact_id,
		       a.auto_review_binding_id, a.continue_session, a.result_text, a.error_text, a.logs,
		       a.created_by, a.created_at, a.updated_at
		FROM attempts a
		LEFT JOIN nodes n ON n.id = a.node_id
		WHERE a.id = ?
	`, attemptID).Scan(&a.ID, &a.TaskID, &a.RoomID, &a.Stage, &a.BindingID, &a.NodeID, &a.NodeName,
		&a.BotID, &a.BotName, &a.BotKind, &a.WorkspaceID, &a.WorkspaceLabel, &a.RequestID,
		&a.State, &a.Instruction, &a.PlanText, &a.SourceMessageID, &a.DeliveryArtifactID,
		&a.AutoReviewBindingID, &contInt, &a.ResultText, &a.ErrorText, &a.Logs,
		&a.CreatedBy, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.ContinueSession = contInt == 1
	a.CreatedAt = parseTime(c)
	a.UpdatedAt = parseTime(u)
	return &a, nil
}

func (s *Store) GetTask(taskID string) (*protocol.Task, error) {
	var t protocol.Task
	var c, u string
	err := s.db.QueryRow(`SELECT id, room_id, title, created_by, source_message_id, workflow_id, status, created_at, updated_at FROM tasks WHERE id = ?`, taskID).
		Scan(&t.ID, &t.RoomID, &t.Title, &t.CreatedBy, &t.SourceMessageID, &t.WorkflowID, &t.Status, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.CreatedAt = parseTime(c)
	t.UpdatedAt = parseTime(u)

	rows, err := s.db.Query(`SELECT id FROM attempts WHERE task_id = ? ORDER BY created_at ASC`, taskID)
	if err == nil {
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if a, err := s.GetAttempt(id); err == nil {
				t.Attempts = append(t.Attempts, *a)
			}
		}
	}
	return &t, nil
}

func (s *Store) ListRoomTasks(roomID string) ([]protocol.Task, error) {
	rows, err := s.db.Query(`SELECT id FROM tasks WHERE room_id = ? ORDER BY updated_at DESC LIMIT 40`, roomID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := make([]protocol.Task, 0, len(ids))
	for _, id := range ids {
		if t, err := s.GetTask(id); err == nil {
			out = append(out, *t)
		}
	}
	return out, nil
}

func (s *Store) PendingDispatchesForNode(nodeID string) ([]protocol.AttemptDispatch, error) {
	rows, err := s.db.Query(`
		SELECT id, task_id, room_id, stage, bot_id, bot_kind, workspace_id, instruction, plan_text, delivery_artifact_id, continue_session
		FROM attempts
		WHERE node_id = ? AND state IN ('queued', 'dispatched')
		ORDER BY created_at ASC
	`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []protocol.AttemptDispatch
	for rows.Next() {
		var d protocol.AttemptDispatch
		var cont int
		if rows.Scan(&d.AttemptID, &d.TaskID, &d.RoomID, &d.Stage, &d.BotID, &d.BotKind, &d.WorkspaceID,
			&d.Instruction, &d.PlanText, &d.DeliveryArtifactID, &cont) == nil {
			d.ContinueSession = cont == 1
			list = append(list, d)
		}
	}
	return list, nil
}

func (s *Store) UpdateAttemptState(attemptID, nodeID, newState, summary, logChunk string, seq int64) (*protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var roomID, taskID, curState, curLogs, botName, wsLabel, stage string
	var lastSeq int64
	err := s.db.QueryRow(`SELECT room_id, task_id, state, logs, last_seq, bot_name, workspace_label, stage FROM attempts WHERE id = ? AND node_id = ?`,
		attemptID, nodeID).Scan(&roomID, &taskID, &curState, &curLogs, &lastSeq, &botName, &wsLabel, &stage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// Do not resurrect terminal states
	if curState == protocol.AttemptCompleted || curState == protocol.AttemptFailed || curState == protocol.AttemptCancelled {
		return nil, nil
	}
	if seq > 0 && seq <= lastSeq && newState == curState && logChunk == "" {
		return nil, nil
	}

	nextLogs := curLogs
	if summary != "" {
		if nextLogs != "" && !strings.HasSuffix(nextLogs, "\n") {
			nextLogs += "\n"
		}
		nextLogs += "• " + summary + "\n"
	}
	if logChunk != "" {
		nextLogs += logChunk
	}
	if len(nextLogs) > 200000 {
		nextLogs = nextLogs[len(nextLogs)-200000:]
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`UPDATE attempts SET state = ?, logs = ?, last_seq = MAX(last_seq, ?), updated_at = ? WHERE id = ?`,
		newState, nextLogs, seq, nowStr, attemptID)
	if err != nil {
		return nil, err
	}
	_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, newState, nowStr, taskID)

	payload := map[string]any{
		"attempt_id":      attemptID,
		"task_id":         taskID,
		"room_id":         roomID,
		"stage":           stage,
		"state":           newState,
		"bot_name":        botName,
		"workspace_label": wsLabel,
		"summary":         summary,
	}
	evSeq, err := s.appendEventTx(tx, "attempt.updated", roomID, payload)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &protocol.WSEvent{Seq: evSeq, Type: "attempt.updated", RoomID: roomID, Payload: payload}, nil
}

func (s *Store) CreatePermissionRequest(nodeID string, req protocol.RunnerPermissionRequest) (*protocol.PermissionRequest, []*protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var roomID, taskID, botName, botID string
	err := s.db.QueryRow(`SELECT room_id, task_id, bot_name, bot_id FROM attempts WHERE id = ? AND node_id = ?`,
		req.AttemptID, nodeID).Scan(&roomID, &taskID, &botName, &botID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	if req.PermissionID == "" {
		req.PermissionID = "perm_" + uuid.NewString()[:12]
	}

	msgText := fmt.Sprintf("请求工具授权：%s", req.Title)
	msg, msgEv, err := s.postMessageTx(tx, PostMessageInput{
		RoomID:     roomID,
		SenderType: protocol.SenderBot,
		SenderID:   botID,
		SenderName: botName,
		Kind:       protocol.MsgKindPermission,
		Text:       msgText,
		TaskID:     taskID,
		AttemptID:  req.AttemptID,
	})
	if err != nil {
		return nil, nil, err
	}

	optsRaw, _ := json.Marshal(req.Options)
	_, err = tx.Exec(`
		INSERT INTO permissions(id, attempt_id, room_id, message_id, tool_call_id, title, tool_name, arguments, options_json, status, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,'pending',?)
	`, req.PermissionID, req.AttemptID, roomID, msg.ID, req.ToolCallID, req.Title, req.ToolName, req.Arguments, string(optsRaw), nowStr)
	if err != nil {
		return nil, nil, err
	}

	_, _ = tx.Exec(`UPDATE attempts SET state = ?, updated_at = ? WHERE id = ?`, protocol.AttemptWaitingPermission, nowStr, req.AttemptID)
	_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, protocol.AttemptWaitingPermission, nowStr, taskID)

	perm := &protocol.PermissionRequest{
		ID:         req.PermissionID,
		AttemptID:  req.AttemptID,
		RoomID:     roomID,
		MessageID:  msg.ID,
		ToolCallID: req.ToolCallID,
		Title:      req.Title,
		ToolName:   req.ToolName,
		Arguments:  req.Arguments,
		Options:    req.Options,
		Status:     "pending",
		CreatedAt:  now,
	}
	// Re-update message event payload so it includes the permission object
	msg.Permission = perm
	rawMsg, _ := json.Marshal(msg)
	_, _ = tx.Exec(`UPDATE events SET payload_json = ? WHERE seq = ?`, string(rawMsg), msg.Seq)
	msgEv.Payload = msg

	permSeq, err := s.appendEventTx(tx, "permission.requested", roomID, perm)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return perm, []*protocol.WSEvent{
		msgEv,
		{Seq: permSeq, Type: "permission.requested", RoomID: roomID, Payload: perm},
	}, nil
}

func (s *Store) ResolvePermission(permID, userID, userName, optionID string) (*protocol.PermissionRequest, string, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", nil, err
	}
	defer tx.Rollback()

	var p protocol.PermissionRequest
	var optsJSON, createdAt, nodeID string
	err = tx.QueryRow(`
		SELECT p.id, p.attempt_id, p.room_id, p.message_id, p.tool_call_id, p.title, p.tool_name,
		       p.arguments, p.options_json, p.status, p.created_at, a.node_id
		FROM permissions p
		JOIN attempts a ON a.id = p.attempt_id
		WHERE p.id = ?
	`, permID).Scan(&p.ID, &p.AttemptID, &p.RoomID, &p.MessageID, &p.ToolCallID, &p.Title, &p.ToolName,
		&p.Arguments, &optsJSON, &p.Status, &createdAt, &nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil, ErrNotFound
	}
	if err != nil {
		return nil, "", nil, err
	}
	// First valid decision wins!
	if p.Status != "pending" {
		return nil, "", nil, ErrConflict
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	_, err = tx.Exec(`UPDATE permissions SET status = 'resolved', chosen_option_id = ?, resolved_by = ?, resolved_at = ? WHERE id = ?`,
		optionID, userID, nowStr, permID)
	if err != nil {
		return nil, "", nil, err
	}
	_, _ = tx.Exec(`UPDATE attempts SET state = ?, updated_at = ? WHERE id = ?`, protocol.AttemptRunning, nowStr, p.AttemptID)

	_ = json.Unmarshal([]byte(optsJSON), &p.Options)
	p.Status = "resolved"
	p.ChosenOptionID = optionID
	p.ResolvedBy = userID
	p.ResolvedByName = userName
	p.ResolvedAt = &now
	p.CreatedAt = parseTime(createdAt)

	evSeq, err := s.appendEventTx(tx, "permission.resolved", p.RoomID, &p)
	if err != nil {
		return nil, "", nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", nil, err
	}
	return &p, nodeID, &protocol.WSEvent{Seq: evSeq, Type: "permission.resolved", RoomID: p.RoomID, Payload: &p}, nil
}

// CompleteAttempt atomically records attempt completion, creates the bot reply message,
// and (if configured) enqueues the deduplicated auto-review stage in the same DB transaction.
func (s *Store) CompleteAttempt(nodeID string, res protocol.AttemptResult) ([]*protocol.WSEvent, *protocol.AttemptDispatch, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, "", err
	}
	defer tx.Rollback()

	var roomID, taskID, stage, botID, botName, botKind, wsLabel, curState, autoReviewID, planText, createdBy, nodeName string
	err = tx.QueryRow(`
		SELECT a.room_id, a.task_id, a.stage, a.bot_id, a.bot_name, a.bot_kind, a.workspace_label,
		       a.state, a.auto_review_binding_id, a.plan_text, a.created_by, COALESCE(n.name, '')
		FROM attempts a
		LEFT JOIN nodes n ON n.id = a.node_id
		WHERE a.id = ? AND a.node_id = ?
	`, res.AttemptID, nodeID).Scan(&roomID, &taskID, &stage, &botID, &botName, &botKind, &wsLabel,
		&curState, &autoReviewID, &planText, &createdBy, &nodeName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, "", ErrNotFound
	}
	if err != nil {
		return nil, nil, "", err
	}
	// Idempotent handling of duplicate final delivery from Runner
	if curState == protocol.AttemptCompleted || curState == protocol.AttemptCancelled {
		return nil, nil, "", nil
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	state := res.State
	if state == "" {
		state = protocol.AttemptCompleted
	}

	_, err = tx.Exec(`
		UPDATE attempts
		SET state = ?, result_text = ?, error_text = ?, logs = CASE WHEN ? != '' THEN ? ELSE logs END,
		    delivery_artifact_id = CASE WHEN ? != '' THEN ? ELSE delivery_artifact_id END,
		    last_seq = MAX(last_seq, ?), updated_at = ?
		WHERE id = ?
	`, state, res.Text, res.Error, res.Logs, res.Logs, res.DeliveryArtifactID, res.DeliveryArtifactID, res.Seq, nowStr, res.AttemptID)
	if err != nil {
		return nil, nil, "", err
	}
	_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, state, nowStr, taskID)

	// Cancel any still-pending permissions for this attempt
	_, _ = tx.Exec(`UPDATE permissions SET status = 'cancelled' WHERE attempt_id = ? AND status = 'pending'`, res.AttemptID)

	var events []*protocol.WSEvent

	// Build bot reply message
	msgKind := res.Kind
	if msgKind == "" {
		switch {
		case state == protocol.AttemptFailed || state == protocol.AttemptInterrupted || state == protocol.AttemptCancelled:
			msgKind = protocol.MsgKindStatus
		case stage == protocol.StagePlan:
			msgKind = protocol.MsgKindPlan
		case stage == protocol.StageExecute:
			msgKind = protocol.MsgKindDelivery
		case stage == protocol.StageReview:
			msgKind = protocol.MsgKindReview
		default:
			msgKind = protocol.MsgKindText
		}
	}

	msgText := res.Text
	if state != protocol.AttemptCompleted && res.Error != "" {
		if msgText != "" {
			msgText += "\n\n"
		}
		msgText += "错误：" + res.Error
	}
	if msgText == "" && state == protocol.AttemptCompleted {
		msgText = "执行完成。"
	}

	metaMap := map[string]any{
		"stage":           stage,
		"state":           state,
		"node_name":       nodeName,
		"workspace_label": wsLabel,
		"bot_kind":        botKind,
	}
	if res.DeliveryArtifactID != "" {
		metaMap["delivery_artifact_id"] = res.DeliveryArtifactID
	}
	if res.Error != "" {
		metaMap["error"] = res.Error
	}
	if len(res.Metadata) > 0 {
		var extra map[string]any
		if json.Unmarshal(res.Metadata, &extra) == nil {
			for k, v := range extra {
				metaMap[k] = v
			}
		}
	}
	metaRaw, _ := json.Marshal(metaMap)

	atts := append([]string{}, res.AttachmentIDs...)
	if res.DeliveryArtifactID != "" {
		atts = append(atts, res.DeliveryArtifactID)
	}

	_, msgEv, err := s.postMessageTx(tx, PostMessageInput{
		RoomID:        roomID,
		SenderType:    protocol.SenderBot,
		SenderID:      botID,
		SenderName:    botName,
		Kind:          msgKind,
		Text:          msgText,
		TaskID:        taskID,
		AttemptID:     res.AttemptID,
		Metadata:      metaRaw,
		AttachmentIDs: atts,
	})
	if err != nil {
		return nil, nil, "", err
	}
	if msgEv != nil {
		events = append(events, msgEv)
	}

	attPayload := map[string]any{
		"attempt_id":           res.AttemptID,
		"task_id":              taskID,
		"room_id":              roomID,
		"stage":                stage,
		"state":                state,
		"bot_name":             botName,
		"node_name":            nodeName,
		"workspace_label":      wsLabel,
		"delivery_artifact_id": res.DeliveryArtifactID,
		"error":                res.Error,
	}
	evSeq, err := s.appendEventTx(tx, "attempt.updated", roomID, attPayload)
	if err != nil {
		return nil, nil, "", err
	}
	events = append(events, &protocol.WSEvent{Seq: evSeq, Type: "attempt.updated", RoomID: roomID, Payload: attPayload})

	// Auto-enqueue review attempt atomically if execution succeeded and auto_review_binding_id is set!
	var nextDispatch *protocol.AttemptDispatch
	var nextNodeID string
	if state == protocol.AttemptCompleted && stage == protocol.StageExecute && autoReviewID != "" {
		onceKey := "auto_review:" + res.AttemptID
		var existingReview string
		if tx.QueryRow(`SELECT id FROM attempts WHERE once_key = ?`, onceKey).Scan(&existingReview) != nil {
			var rNodeID, rBotID, rBotName, rBotKind, rWsID, rWsLabel, rNodeName string
			err := tx.QueryRow(`
				SELECT b.node_id, b.bot_id, b.bot_name, b.bot_kind, b.workspace_id, b.workspace_label, n.name
				FROM bot_bindings b JOIN nodes n ON n.id = b.node_id
				WHERE b.id = ? AND n.revoked_at IS NULL
			`, autoReviewID).Scan(&rNodeID, &rBotID, &rBotName, &rBotKind, &rWsID, &rWsLabel, &rNodeName)
			if err == nil {
				reviewAttemptID := "attm_" + uuid.NewString()[:12]
				reviewInst := fmt.Sprintf("请审核这次执行交付（执行设备：%s）。对照原方案、交付说明和代码改动 diff，给出明确的审核结论与改进建议。", nodeName)
				_, err = tx.Exec(`
					INSERT INTO attempts(id, task_id, room_id, stage, binding_id, node_id, bot_id, bot_name, bot_kind,
					                     workspace_id, workspace_label, once_key, state, instruction, plan_text,
					                     delivery_artifact_id, created_by, created_at, updated_at)
					VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				`, reviewAttemptID, taskID, roomID, protocol.StageReview, autoReviewID, rNodeID, rBotID, rBotName, rBotKind,
					rWsID, rWsLabel, onceKey, protocol.AttemptQueued, reviewInst, planText+"\n\n--- 执行交付 ---\n"+res.Text,
					res.DeliveryArtifactID, createdBy, nowStr, nowStr)
				if err == nil {
					_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, protocol.AttemptQueued, nowStr, taskID)
					rPayload := map[string]any{
						"attempt_id":           reviewAttemptID,
						"task_id":              taskID,
						"room_id":              roomID,
						"stage":                protocol.StageReview,
						"state":                protocol.AttemptQueued,
						"bot_name":             rBotName,
						"node_name":            rNodeName,
						"workspace_label":      rWsLabel,
						"delivery_artifact_id": res.DeliveryArtifactID,
					}
					rSeq, _ := s.appendEventTx(tx, "attempt.updated", roomID, rPayload)
					events = append(events, &protocol.WSEvent{Seq: rSeq, Type: "attempt.updated", RoomID: roomID, Payload: rPayload})

					nextNodeID = rNodeID
					nextDispatch = &protocol.AttemptDispatch{
						AttemptID:          reviewAttemptID,
						TaskID:             taskID,
						RoomID:             roomID,
						Stage:              protocol.StageReview,
						BotID:              rBotID,
						BotKind:            rBotKind,
						WorkspaceID:        rWsID,
						Instruction:        reviewInst,
						PlanText:           planText + "\n\n--- 执行交付 ---\n" + res.Text,
						DeliveryArtifactID: res.DeliveryArtifactID,
					}
				}
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, "", err
	}
	return events, nextDispatch, nextNodeID, nil
}

func (s *Store) RetryAttempt(attemptID, userID string) (*protocol.Attempt, *protocol.AttemptDispatch, []*protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	orig, err := s.GetAttempt(attemptID)
	if err != nil {
		return nil, nil, nil, err
	}
	ok, err := s.IsRoomMember(orig.RoomID, userID)
	if err != nil || !ok {
		return nil, nil, nil, ErrForbidden
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	newID := "attm_" + uuid.NewString()[:12]

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		INSERT INTO attempts(id, task_id, room_id, stage, binding_id, node_id, bot_id, bot_name, bot_kind,
		                     workspace_id, workspace_label, state, instruction, plan_text, source_message_id,
		                     delivery_artifact_id, auto_review_binding_id, continue_session, created_by, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	`, newID, orig.TaskID, orig.RoomID, orig.Stage, orig.BindingID, orig.NodeID, orig.BotID, orig.BotName, orig.BotKind,
		orig.WorkspaceID, orig.WorkspaceLabel, protocol.AttemptQueued, orig.Instruction, orig.PlanText, orig.SourceMessageID,
		orig.DeliveryArtifactID, orig.AutoReviewBindingID, 0, userID, nowStr, nowStr)
	if err != nil {
		return nil, nil, nil, err
	}
	_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, protocol.AttemptQueued, nowStr, orig.TaskID)

	payload := map[string]any{
		"attempt_id":      newID,
		"task_id":         orig.TaskID,
		"room_id":         orig.RoomID,
		"stage":           orig.Stage,
		"state":           protocol.AttemptQueued,
		"bot_name":        orig.BotName,
		"node_name":       orig.NodeName,
		"workspace_label": orig.WorkspaceLabel,
	}
	evSeq, err := s.appendEventTx(tx, "attempt.updated", orig.RoomID, payload)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, nil, err
	}

	att, _ := s.GetAttempt(newID)
	dispatch := &protocol.AttemptDispatch{
		AttemptID:          newID,
		TaskID:             orig.TaskID,
		RoomID:             orig.RoomID,
		Stage:              orig.Stage,
		BotID:              orig.BotID,
		BotKind:            orig.BotKind,
		WorkspaceID:        orig.WorkspaceID,
		Instruction:        orig.Instruction,
		PlanText:           orig.PlanText,
		DeliveryArtifactID: orig.DeliveryArtifactID,
	}
	return att, dispatch, []*protocol.WSEvent{{Seq: evSeq, Type: "attempt.updated", RoomID: orig.RoomID, Payload: payload}}, nil
}

func (s *Store) CancelQueuedAttempt(attemptID, userID string) (nodeID string, wasRunning bool, ev *protocol.WSEvent, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	orig, err := s.GetAttempt(attemptID)
	if err != nil {
		return "", false, nil, err
	}
	ok, err := s.IsRoomMember(orig.RoomID, userID)
	if err != nil || !ok {
		return "", false, nil, ErrForbidden
	}

	if orig.State == protocol.AttemptQueued {
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		tx, err := s.db.Begin()
		if err != nil {
			return "", false, nil, err
		}
		defer tx.Rollback()
		_, _ = tx.Exec(`UPDATE attempts SET state = ?, updated_at = ? WHERE id = ?`, protocol.AttemptCancelled, nowStr, attemptID)
		_, _ = tx.Exec(`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, protocol.AttemptCancelled, nowStr, orig.TaskID)
		payload := map[string]any{"attempt_id": attemptID, "task_id": orig.TaskID, "room_id": orig.RoomID, "state": protocol.AttemptCancelled}
		seq, _ := s.appendEventTx(tx, "attempt.updated", orig.RoomID, payload)
		_ = tx.Commit()
		return orig.NodeID, false, &protocol.WSEvent{Seq: seq, Type: "attempt.updated", RoomID: orig.RoomID, Payload: payload}, nil
	}
	return orig.NodeID, true, nil, nil
}
