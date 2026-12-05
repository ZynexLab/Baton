package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/google/uuid"
)

func (s *Store) IsRoomMember(roomID, userID string) (bool, error) {
	var ok int
	err := s.db.QueryRow(`SELECT 1 FROM room_members WHERE room_id = ? AND user_id = ?`, roomID, userID).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) CreateRoom(createdBy, kind, name, description string, memberIDs []string) (*protocol.Room, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if kind != protocol.RoomKindDM && kind != protocol.RoomKindGroup && kind != protocol.RoomKindAgent {
		kind = protocol.RoomKindGroup
	}
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)

	memberSet := map[string]bool{createdBy: true}
	if kind != protocol.RoomKindAgent {
		for _, id := range memberIDs {
			if id != "" {
				memberSet[id] = true
			}
		}
	}

	var dmKey sql.NullString
	if kind == protocol.RoomKindDM {
		if len(memberSet) != 2 {
			return nil, nil, ErrInvalidInput
		}
		pair := make([]string, 0, 2)
		for id := range memberSet {
			pair = append(pair, id)
		}
		sort.Strings(pair)
		key := pair[0] + ":" + pair[1]
		// Return existing DM if already created
		var existingID string
		if err := s.db.QueryRow(`SELECT id FROM rooms WHERE dm_key = ?`, key).Scan(&existingID); err == nil && existingID != "" {
			r, err := s.getRoomUnlocked(existingID, createdBy, nil)
			return r, nil, err
		}
		dmKey = sql.NullString{String: key, Valid: true}
		if name == "" {
			name = "私聊"
		}
	} else {
		if name == "" || len(name) > 80 {
			return nil, nil, ErrInvalidInput
		}
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	roomID := "room_" + uuid.NewString()[:12]

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`INSERT INTO rooms(id, kind, name, description, created_by, created_at, dm_key) VALUES(?,?,?,?,?,?,?)`,
		roomID, kind, name, description, createdBy, nowStr, dmKey)
	if err != nil {
		return nil, nil, err
	}

	for uid := range memberSet {
		role := protocol.RoleMember
		if uid == createdBy {
			role = protocol.RoleAdmin
		}
		_, err = tx.Exec(`INSERT INTO room_members(room_id, user_id, role, last_read_seq, joined_at) VALUES(?,?,?,?,?)`,
			roomID, uid, role, 0, nowStr)
		if err != nil {
			return nil, nil, err
		}
	}

	evPayload := map[string]any{"room_id": roomID, "name": name, "kind": kind}
	seq, err := s.appendEventTx(tx, "room.updated", roomID, evPayload)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}

	room, err := s.getRoomUnlocked(roomID, createdBy, nil)
	if err != nil {
		return nil, nil, err
	}
	return room, &protocol.WSEvent{Seq: seq, Type: "room.updated", RoomID: roomID, Payload: room}, nil
}

func (s *Store) AddRoomMember(roomID, actorID, newUserID string) (*protocol.Room, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ok, err := s.IsRoomMember(roomID, actorID)
	if err != nil || !ok {
		return nil, nil, ErrForbidden
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`INSERT OR IGNORE INTO room_members(room_id, user_id, role, last_read_seq, joined_at) VALUES(?,?,?,?,?)`,
		roomID, newUserID, protocol.RoleMember, 0, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, nil, err
	}
	seq, err := s.appendEventTx(tx, "room.updated", roomID, map[string]any{"room_id": roomID})
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	room, err := s.getRoomUnlocked(roomID, actorID, nil)
	if err != nil {
		return nil, nil, err
	}
	return room, &protocol.WSEvent{Seq: seq, Type: "room.updated", RoomID: roomID, Payload: room}, nil
}

func (s *Store) ListRooms(userID string, onlineNodes map[string]bool) ([]protocol.Room, error) {
	rows, err := s.db.Query(`
		SELECT r.id
		FROM rooms r
		JOIN room_members rm ON rm.room_id = r.id
		WHERE rm.user_id = ?
		ORDER BY COALESCE((SELECT MAX(seq) FROM messages m WHERE m.room_id = r.id), 0) DESC, r.created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	rooms := make([]protocol.Room, 0, len(ids))
	for _, id := range ids {
		r, err := s.getRoomUnlocked(id, userID, onlineNodes)
		if err == nil && r != nil {
			rooms = append(rooms, *r)
		}
	}
	return rooms, nil
}

func (s *Store) GetRoom(roomID, userID string, onlineNodes map[string]bool) (*protocol.Room, error) {
	return s.getRoomUnlocked(roomID, userID, onlineNodes)
}

func (s *Store) getRoomUnlocked(roomID, userID string, onlineNodes map[string]bool) (*protocol.Room, error) {
	var r protocol.Room
	var createdAt string
	err := s.db.QueryRow(`
		SELECT r.id, r.kind, r.name, r.description, r.created_by, r.created_at, rm.last_read_seq
		FROM rooms r
		JOIN room_members rm ON rm.room_id = r.id AND rm.user_id = ?
		WHERE r.id = ?
	`, userID, roomID).Scan(&r.ID, &r.Kind, &r.Name, &r.Description, &r.CreatedBy, &createdAt, &r.LastReadSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.CreatedAt = parseTime(createdAt)

	// Unread count & last message preview
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE room_id = ? AND seq > ? AND sender_id != ?`,
		roomID, r.LastReadSeq, userID).Scan(&r.UnreadCount)

	var lastText, lastAt string
	if err := s.db.QueryRow(`SELECT text, created_at FROM messages WHERE room_id = ? ORDER BY seq DESC LIMIT 1`, roomID).
		Scan(&lastText, &lastAt); err == nil {
		t := parseTime(lastAt)
		r.LastMessageAt = &t
		if len([]rune(lastText)) > 64 {
			r.LastPreview = string([]rune(lastText)[:64]) + "…"
		} else {
			r.LastPreview = lastText
		}
	}

	// Members
	mRows, err := s.db.Query(`
		SELECT u.id, u.username, u.display_name, u.avatar_color, rm.role
		FROM room_members rm
		JOIN users u ON u.id = rm.user_id
		WHERE rm.room_id = ?
		ORDER BY rm.joined_at ASC
	`, roomID)
	if err == nil {
		defer mRows.Close()
		for mRows.Next() {
			var m protocol.RoomMember
			if mRows.Scan(&m.UserID, &m.Username, &m.DisplayName, &m.AvatarColor, &m.Role) == nil {
				r.Members = append(r.Members, m)
			}
		}
	}
	if r.Members == nil {
		r.Members = []protocol.RoomMember{}
	}
	// For DM rooms, display the other person's display name
	if r.Kind == protocol.RoomKindDM {
		for _, m := range r.Members {
			if m.UserID != userID {
				r.Name = m.DisplayName
				break
			}
		}
	}

	// Bot bindings
	bRows, err := s.db.Query(`
		SELECT b.id, b.room_id, b.node_id, n.name, b.bot_id, b.bot_name, b.bot_kind,
		       b.workspace_id, b.workspace_label, b.access_policy, b.auto_review_binding_id, b.created_at
		FROM bot_bindings b
		JOIN nodes n ON n.id = b.node_id
		WHERE b.room_id = ? AND n.revoked_at IS NULL
		ORDER BY b.created_at ASC
	`, roomID)
	if err == nil {
		defer bRows.Close()
		for bRows.Next() {
			var b protocol.BotBinding
			var c string
			if bRows.Scan(&b.ID, &b.RoomID, &b.NodeID, &b.NodeName, &b.BotID, &b.BotName, &b.BotKind,
				&b.WorkspaceID, &b.WorkspaceLabel, &b.AccessPolicy, &b.AutoReviewBindingID, &c) == nil {
				b.CreatedAt = parseTime(c)
				if onlineNodes != nil {
					b.NodeOnline = onlineNodes[b.NodeID]
				}
				r.Bindings = append(r.Bindings, b)
			}
		}
	}
	if r.Bindings == nil {
		r.Bindings = []protocol.BotBinding{}
	}
	return &r, nil
}

func (s *Store) MarkRoomRead(roomID, userID string, seq int64) (*protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if seq <= 0 {
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM messages WHERE room_id = ?`, roomID).Scan(&seq)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`UPDATE room_members SET last_read_seq = MAX(last_read_seq, ?) WHERE room_id = ? AND user_id = ?`,
		seq, roomID, userID)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"room_id": roomID, "user_id": userID, "last_read_seq": seq}
	evSeq, err := s.appendEventTx(tx, "read.updated", roomID, payload)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &protocol.WSEvent{Seq: evSeq, Type: "read.updated", RoomID: roomID, Payload: payload}, nil
}

func (s *Store) SaveAttachment(roomID, createdBy, kind, name, mime string, width, height int, data []byte) (*protocol.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(data) == 0 {
		return nil, ErrInvalidInput
	}
	if len(data) > 20*1024*1024 {
		return nil, fmt.Errorf("attachment too large")
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	diskPath := filepath.Join(s.attDir, digest)
	if _, err := os.Stat(diskPath); os.IsNotExist(err) {
		tmp := diskPath + ".tmp." + randomHex(4)
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, diskPath); err != nil {
			_ = os.Remove(tmp)
			return nil, err
		}
	}

	now := time.Now().UTC()
	att := &protocol.Attachment{
		ID:        "att_" + uuid.NewString()[:12],
		RoomID:    roomID,
		Kind:      kind,
		Name:      name,
		Mime:      mime,
		Size:      int64(len(data)),
		Width:     width,
		Height:    height,
		SHA256:    digest,
		CreatedAt: now,
	}
	_, err := s.db.Exec(`INSERT INTO attachments(id, room_id, kind, name, mime, size, width, height, sha256, created_by, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		att.ID, att.RoomID, att.Kind, att.Name, att.Mime, att.Size, att.Width, att.Height, att.SHA256, createdBy, now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return att, nil
}

func (s *Store) GetAttachment(attID string) (*protocol.Attachment, []byte, error) {
	var att protocol.Attachment
	var createdAt string
	err := s.db.QueryRow(`SELECT id, room_id, kind, name, mime, size, width, height, sha256, created_at FROM attachments WHERE id = ?`, attID).
		Scan(&att.ID, &att.RoomID, &att.Kind, &att.Name, &att.Mime, &att.Size, &att.Width, &att.Height, &att.SHA256, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	att.CreatedAt = parseTime(createdAt)
	data, err := os.ReadFile(filepath.Join(s.attDir, att.SHA256))
	if err != nil {
		return nil, nil, err
	}
	return &att, data, nil
}

type PostMessageInput struct {
	RoomID        string
	SenderType    string
	SenderID      string
	SenderName    string
	Kind          string
	Text          string
	ReplyToID     string
	TaskID        string
	AttemptID     string
	Metadata      json.RawMessage
	AttachmentIDs []string
	ClientMsgID   string
}

func (s *Store) PostMessage(in PostMessageInput) (*protocol.Message, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	msg, ev, err := s.postMessageTx(tx, in)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return msg, ev, nil
}

func (s *Store) postMessageTx(tx *sql.Tx, in PostMessageInput) (*protocol.Message, *protocol.WSEvent, error) {
	if in.Kind == "" {
		in.Kind = protocol.MsgKindText
	}
	metaStr := "{}"
	if len(in.Metadata) > 0 {
		metaStr = string(in.Metadata)
	}
	fpRaw, _ := json.Marshal(map[string]any{
		"room": in.RoomID, "kind": in.Kind, "text": in.Text, "atts": in.AttachmentIDs,
	})
	fpSum := sha256.Sum256(fpRaw)
	fp := hex.EncodeToString(fpSum[:])

	// Idempotency check for client_msg_id
	if in.ClientMsgID != "" {
		var existingID, existingFP string
		err := tx.QueryRow(`SELECT id, client_fingerprint FROM messages WHERE sender_id = ? AND client_msg_id = ?`,
			in.SenderID, in.ClientMsgID).Scan(&existingID, &existingFP)
		if err == nil {
			if existingFP != fp {
				return nil, nil, ErrConflict
			}
			msg, err := s.hydrateSingleMessageTx(tx, existingID, in.SenderID)
			return msg, nil, err
		}
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	msgID := "msg_" + uuid.NewString()[:12]

	// Reserve monotonic sequence via events table
	placeholder := map[string]any{"id": msgID}
	seq, err := s.appendEventTx(tx, "message.created", in.RoomID, placeholder)
	if err != nil {
		return nil, nil, err
	}

	_, err = tx.Exec(`
		INSERT INTO messages(id, seq, room_id, sender_type, sender_id, sender_name, kind, text,
		                     reply_to_id, task_id, attempt_id, metadata_json, client_msg_id, client_fingerprint, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	`, msgID, seq, in.RoomID, in.SenderType, in.SenderID, in.SenderName, in.Kind, in.Text,
		in.ReplyToID, in.TaskID, in.AttemptID, metaStr, in.ClientMsgID, fp, nowStr)
	if err != nil {
		return nil, nil, err
	}

	for idx, attID := range in.AttachmentIDs {
		_, err = tx.Exec(`INSERT OR IGNORE INTO message_attachments(message_id, position, attachment_id) VALUES(?,?,?)`,
			msgID, idx, attID)
		if err != nil {
			return nil, nil, err
		}
	}

	// Mark sender's own read cursor up to this message
	if in.SenderType == protocol.SenderUser {
		_, _ = tx.Exec(`UPDATE room_members SET last_read_seq = MAX(last_read_seq, ?) WHERE room_id = ? AND user_id = ?`,
			seq, in.RoomID, in.SenderID)
	}

	msg, err := s.hydrateSingleMessageTx(tx, msgID, in.SenderID)
	if err != nil {
		return nil, nil, err
	}

	rawMsg, _ := json.Marshal(msg)
	_, _ = tx.Exec(`UPDATE events SET payload_json = ? WHERE seq = ?`, string(rawMsg), seq)

	ev := &protocol.WSEvent{
		Seq:     seq,
		Type:    "message.created",
		RoomID:  in.RoomID,
		Payload: msg,
	}
	return msg, ev, nil
}

func (s *Store) ListMessages(roomID, viewerUserID string, beforeSeq int64, limit int) ([]protocol.Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	var rows *sql.Rows
	var err error
	if beforeSeq > 0 {
		rows, err = s.db.Query(`
			SELECT id FROM messages WHERE room_id = ? AND seq < ? ORDER BY seq DESC LIMIT ?
		`, roomID, beforeSeq, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id FROM messages WHERE room_id = ? ORDER BY seq DESC LIMIT ?
		`, roomID, limit)
	}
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

	// Reverse to chronological order
	for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
		ids[i], ids[j] = ids[j], ids[i]
	}

	out := make([]protocol.Message, 0, len(ids))
	for _, id := range ids {
		m, err := s.hydrateSingleMessageDB(s.db, id, viewerUserID)
		if err == nil && m != nil {
			out = append(out, *m)
		}
	}
	return out, nil
}

func (s *Store) GetMessage(msgID, viewerUserID string) (*protocol.Message, error) {
	return s.hydrateSingleMessageDB(s.db, msgID, viewerUserID)
}

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s *Store) hydrateSingleMessageTx(tx *sql.Tx, msgID, viewerUserID string) (*protocol.Message, error) {
	return s.hydrateSingleMessageDB(tx, msgID, viewerUserID)
}

func (s *Store) hydrateSingleMessageDB(q rowQuerier, msgID, viewerUserID string) (*protocol.Message, error) {
	var m protocol.Message
	var metaStr, createdAt string
	err := q.QueryRow(`
		SELECT id, seq, room_id, sender_type, sender_id, sender_name, kind, text,
		       reply_to_id, task_id, attempt_id, metadata_json, created_at
		FROM messages WHERE id = ?
	`, msgID).Scan(&m.ID, &m.Seq, &m.RoomID, &m.SenderType, &m.SenderID, &m.SenderName,
		&m.Kind, &m.Text, &m.ReplyToID, &m.TaskID, &m.AttemptID, &metaStr, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.CreatedAt = parseTime(createdAt)
	if metaStr != "" && metaStr != "{}" {
		m.Metadata = json.RawMessage(metaStr)
	}
	if m.SenderType == protocol.SenderUser {
		_ = q.QueryRow(`SELECT avatar_color FROM users WHERE id = ?`, m.SenderID).Scan(&m.AvatarColor)
	}

	// Attachments
	aRows, err := q.Query(`
		SELECT a.id, a.room_id, a.kind, a.name, a.mime, a.size, a.width, a.height, a.sha256, a.created_at
		FROM message_attachments ma
		JOIN attachments a ON a.id = ma.attachment_id
		WHERE ma.message_id = ?
		ORDER BY ma.position ASC
	`, msgID)
	if err == nil {
		defer aRows.Close()
		for aRows.Next() {
			var att protocol.Attachment
			var c string
			if aRows.Scan(&att.ID, &att.RoomID, &att.Kind, &att.Name, &att.Mime, &att.Size, &att.Width, &att.Height, &att.SHA256, &c) == nil {
				att.CreatedAt = parseTime(c)
				m.Attachments = append(m.Attachments, att)
			}
		}
	}
	if m.Attachments == nil {
		m.Attachments = []protocol.Attachment{}
	}

	// Reactions
	rRows, err := q.Query(`
		SELECT emoji, COUNT(*) AS cnt, MAX(CASE WHEN user_id = ? THEN 1 ELSE 0 END) AS mine
		FROM reactions
		WHERE message_id = ?
		GROUP BY emoji
		ORDER BY MIN(rowid) ASC
	`, viewerUserID, msgID)
	if err == nil {
		defer rRows.Close()
		for rRows.Next() {
			var rs protocol.ReactionSummary
			var mineInt int
			if rRows.Scan(&rs.Emoji, &rs.Count, &mineInt) == nil {
				rs.Mine = mineInt == 1
				m.Reactions = append(m.Reactions, rs)
			}
		}
	}
	if m.Reactions == nil {
		m.Reactions = []protocol.ReactionSummary{}
	}

	// Permission request if attached
	if m.Kind == protocol.MsgKindPermission {
		var p protocol.PermissionRequest
		var optsJSON, pCreated string
		var resolvedAt sql.NullString
		err := q.QueryRow(`
			SELECT p.id, p.attempt_id, p.room_id, p.message_id, p.tool_call_id, p.title, p.tool_name,
			       p.arguments, p.options_json, p.status, p.chosen_option_id, p.resolved_by, p.resolved_at, p.created_at,
			       COALESCE(u.display_name, '')
			FROM permissions p
			LEFT JOIN users u ON u.id = p.resolved_by
			WHERE p.message_id = ?
		`, msgID).Scan(&p.ID, &p.AttemptID, &p.RoomID, &p.MessageID, &p.ToolCallID, &p.Title, &p.ToolName,
			&p.Arguments, &optsJSON, &p.Status, &p.ChosenOptionID, &p.ResolvedBy, &resolvedAt, &pCreated, &p.ResolvedByName)
		if err == nil {
			_ = json.Unmarshal([]byte(optsJSON), &p.Options)
			p.CreatedAt = parseTime(pCreated)
			p.ResolvedAt = parseNullTime(resolvedAt)
			m.Permission = &p
		}
	}

	return &m, nil
}

func (s *Store) ToggleReaction(messageID, userID, emoji string, present bool) (*protocol.Message, *protocol.WSEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !protocol.IsValidEmoji(emoji) {
		return nil, nil, ErrInvalidInput
	}

	var roomID string
	err := s.db.QueryRow(`SELECT room_id FROM messages WHERE id = ?`, messageID).Scan(&roomID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	ok, err := s.IsRoomMember(roomID, userID)
	if err != nil || !ok {
		return nil, nil, ErrForbidden
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	if present {
		_, err = tx.Exec(`INSERT OR IGNORE INTO reactions(message_id, user_id, emoji, created_at) VALUES(?,?,?,?)`,
			messageID, userID, emoji, time.Now().UTC().Format(time.RFC3339Nano))
	} else {
		_, err = tx.Exec(`DELETE FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?`,
			messageID, userID, emoji)
	}
	if err != nil {
		return nil, nil, err
	}

	msg, err := s.hydrateSingleMessageTx(tx, messageID, userID)
	if err != nil {
		return nil, nil, err
	}
	payload := map[string]any{
		"message_id": messageID,
		"room_id":    roomID,
		"reactions":  msg.Reactions,
		"user_id":    userID,
		"emoji":      emoji,
		"present":    present,
	}
	seq, err := s.appendEventTx(tx, "reaction.updated", roomID, payload)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return msg, &protocol.WSEvent{Seq: seq, Type: "reaction.updated", RoomID: roomID, Payload: payload}, nil
}
