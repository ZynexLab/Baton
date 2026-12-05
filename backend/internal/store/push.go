package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/push"
	"github.com/google/uuid"
)

type PushSubscriptionRecord struct {
	ID         string
	UserID     string
	Endpoint   string
	P256DH     string
	Auth       string
	DeviceName string
}

func (s *Store) GetOrCreateVAPIDKeys() (push.VAPIDKeys, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var pub, priv string
	errPub := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'vapid_public_key'`).Scan(&pub)
	errPriv := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'vapid_private_key'`).Scan(&priv)
	if errPub == nil && errPriv == nil && pub != "" && priv != "" {
		return push.VAPIDKeys{PublicKey: pub, PrivateKey: priv}, nil
	}

	keys, err := push.GenerateVAPIDKeys()
	if err != nil {
		return push.VAPIDKeys{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return push.VAPIDKeys{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES('vapid_public_key', ?)`, keys.PublicKey); err != nil {
		return push.VAPIDKeys{}, err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES('vapid_private_key', ?)`, keys.PrivateKey); err != nil {
		return push.VAPIDKeys{}, err
	}
	if err := tx.Commit(); err != nil {
		return push.VAPIDKeys{}, err
	}
	return keys, nil
}

func (s *Store) SavePushSubscription(userID, endpoint, p256dh, auth, deviceName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	endpoint = strings.TrimSpace(endpoint)
	p256dh = strings.TrimSpace(p256dh)
	auth = strings.TrimSpace(auth)
	if endpoint == "" || p256dh == "" || auth == "" {
		return ErrInvalidInput
	}
	if deviceName == "" {
		deviceName = "Browser"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	id := "psub_" + uuid.NewString()[:12]
	_, err := s.db.Exec(`
		INSERT INTO push_subscriptions(id, user_id, endpoint, p256dh, auth, device_name, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(endpoint) DO UPDATE SET
			user_id = excluded.user_id,
			p256dh = excluded.p256dh,
			auth = excluded.auth,
			device_name = excluded.device_name,
			updated_at = excluded.updated_at
	`, id, userID, endpoint, p256dh, auth, deviceName, nowStr, nowStr)
	return err
}

func (s *Store) DeletePushSubscription(userID, endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID == "" {
		_, err := s.db.Exec(`DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM push_subscriptions WHERE user_id = ? AND endpoint = ?`, userID, endpoint)
	return err
}

func (s *Store) ListPushSubscriptionsForRoom(roomID, excludeUserID string) ([]PushSubscriptionRecord, error) {
	rows, err := s.db.Query(`
		SELECT ps.id, ps.user_id, ps.endpoint, ps.p256dh, ps.auth, ps.device_name
		FROM push_subscriptions ps
		JOIN room_members rm ON rm.user_id = ps.user_id
		WHERE rm.room_id = ? AND ps.user_id != ?
	`, roomID, excludeUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PushSubscriptionRecord
	for rows.Next() {
		var r PushSubscriptionRecord
		if rows.Scan(&r.ID, &r.UserID, &r.Endpoint, &r.P256DH, &r.Auth, &r.DeviceName) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

type NodeBindingSummary struct {
	BindingID      string `json:"binding_id"`
	RoomID         string `json:"room_id"`
	RoomName       string `json:"room_name"`
	RoomKind       string `json:"room_kind"`
	BotID          string `json:"bot_id"`
	BotName        string `json:"bot_name"`
	WorkspaceID    string `json:"workspace_id,omitempty"`
	WorkspaceLabel string `json:"workspace_label,omitempty"`
}

func (s *Store) ListBindingsForNode(nodeID string) ([]NodeBindingSummary, error) {
	rows, err := s.db.Query(`
		SELECT b.id, b.room_id, r.name, r.kind, b.bot_id, b.bot_name, b.workspace_id, b.workspace_label
		FROM bot_bindings b
		JOIN rooms r ON r.id = b.room_id
		WHERE b.node_id = ?
		ORDER BY r.created_at DESC, b.created_at ASC
	`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []NodeBindingSummary
	for rows.Next() {
		var item NodeBindingSummary
		if rows.Scan(&item.BindingID, &item.RoomID, &item.RoomName, &item.RoomKind, &item.BotID, &item.BotName, &item.WorkspaceID, &item.WorkspaceLabel) == nil {
			out = append(out, item)
		}
	}
	if out == nil {
		out = []NodeBindingSummary{}
	}
	return out, nil
}

type PostBotMessageInput struct {
	BindingID     string
	RoomID        string
	BotID         string
	SenderName    string
	Kind          string
	Text          string
	AttachmentIDs []string
	Metadata      json.RawMessage
}

// PostBotMessage allows an authenticated Runner/Agent to proactively send a message
// into a room where the node holds an authorized binding.
func (s *Store) PostBotMessage(nodeID string, in PostBotMessageInput) (*protocol.Message, *protocol.WSEvent, error) {
	var bindingID, roomID, botID, botName, wsLabel, nodeName string
	if in.BindingID != "" {
		err := s.db.QueryRow(`
			SELECT b.id, b.room_id, b.bot_id, b.bot_name, b.workspace_label, n.name
			FROM bot_bindings b
			JOIN nodes n ON n.id = b.node_id
			WHERE b.id = ? AND b.node_id = ? AND n.revoked_at IS NULL
		`, in.BindingID, nodeID).Scan(&bindingID, &roomID, &botID, &botName, &wsLabel, &nodeName)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrForbidden
		}
		if err != nil {
			return nil, nil, err
		}
	} else {
		if in.RoomID == "" {
			return nil, nil, ErrInvalidInput
		}
		var err error
		if in.BotID != "" {
			err = s.db.QueryRow(`
				SELECT b.id, b.room_id, b.bot_id, b.bot_name, b.workspace_label, n.name
				FROM bot_bindings b
				JOIN nodes n ON n.id = b.node_id
				WHERE b.room_id = ? AND b.node_id = ? AND b.bot_id = ? AND n.revoked_at IS NULL
				LIMIT 1
			`, in.RoomID, nodeID, in.BotID).Scan(&bindingID, &roomID, &botID, &botName, &wsLabel, &nodeName)
		} else {
			err = s.db.QueryRow(`
				SELECT b.id, b.room_id, b.bot_id, b.bot_name, b.workspace_label, n.name
				FROM bot_bindings b
				JOIN nodes n ON n.id = b.node_id
				WHERE b.room_id = ? AND b.node_id = ? AND n.revoked_at IS NULL
				ORDER BY b.created_at ASC
				LIMIT 1
			`, in.RoomID, nodeID).Scan(&bindingID, &roomID, &botID, &botName, &wsLabel, &nodeName)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrForbidden
		}
		if err != nil {
			return nil, nil, err
		}
	}

	senderName := strings.TrimSpace(in.SenderName)
	if senderName == "" {
		senderName = botName
	}
	metaMap := map[string]any{
		"node_id":         nodeID,
		"node_name":       nodeName,
		"bot_id":          botID,
		"bot_name":        botName,
		"binding_id":      bindingID,
		"workspace_label": wsLabel,
		"proactive":       true,
	}
	if len(in.Metadata) > 0 {
		var extra map[string]any
		if json.Unmarshal(in.Metadata, &extra) == nil {
			for k, v := range extra {
				metaMap[k] = v
			}
		}
	}
	metaRaw, _ := json.Marshal(metaMap)

	kind := in.Kind
	if kind == "" {
		kind = protocol.MsgKindText
	}
	return s.PostMessage(PostMessageInput{
		RoomID:        roomID,
		SenderType:    protocol.SenderBot,
		SenderID:      botID,
		SenderName:    senderName,
		Kind:          kind,
		Text:          strings.TrimSpace(in.Text),
		AttachmentIDs: in.AttachmentIDs,
		Metadata:      metaRaw,
	})
}

func (s *Store) GetRoomName(roomID string) string {
	var name string
	_ = s.db.QueryRow(`SELECT name FROM rooms WHERE id = ?`, roomID).Scan(&name)
	return name
}
