package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Store) NeedsSetup() (bool, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return false, err
	}
	return count == 0, nil
}

func (s *Store) SetupAdmin(username, displayName, password, deviceName string) (*protocol.User, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	username = strings.TrimSpace(strings.ToLower(username))
	displayName = strings.TrimSpace(displayName)
	if len(username) < 2 || len(username) > 32 || len(password) < 6 {
		return nil, "", "", ErrInvalidInput
	}
	if displayName == "" {
		displayName = username
	}
	if deviceName == "" {
		deviceName = "Web"
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return nil, "", "", err
	}
	if count > 0 {
		return nil, "", "", ErrConflict
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", "", err
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	user := &protocol.User{
		ID:          "usr_" + uuid.NewString()[:12],
		Username:    username,
		DisplayName: displayName,
		Role:        protocol.RoleAdmin,
		AvatarColor: pickAvatarColor(username),
		CreatedAt:   now,
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", "", err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`INSERT INTO users(id, username, display_name, password_hash, role, avatar_color, created_at) VALUES(?,?,?,?,?,?,?)`,
		user.ID, user.Username, user.DisplayName, string(pwHash), user.Role, user.AvatarColor, nowStr)
	if err != nil {
		return nil, "", "", err
	}

	// Create a default General / Workbench group so the instance feels immediately welcoming
	roomID := "room_" + uuid.NewString()[:12]
	_, err = tx.Exec(`INSERT INTO rooms(id, kind, name, description, created_by, created_at) VALUES(?,?,?,?,?,?)`,
		roomID, protocol.RoomKindGroup, "工作台广场", "日常交流、测试机器人连通与跨设备任务接力", user.ID, nowStr)
	if err != nil {
		return nil, "", "", err
	}
	_, err = tx.Exec(`INSERT INTO room_members(room_id, user_id, role, last_read_seq, joined_at) VALUES(?,?,?,?,?)`,
		roomID, user.ID, protocol.RoleAdmin, 0, nowStr)
	if err != nil {
		return nil, "", "", err
	}

	token, sessID, err := createSessionTx(tx, user.ID, deviceName, nowStr)
	if err != nil {
		return nil, "", "", err
	}

	if err := tx.Commit(); err != nil {
		return nil, "", "", err
	}
	return user, token, sessID, nil
}

func createSessionTx(tx *sql.Tx, userID, deviceName, nowStr string) (string, string, error) {
	sessID := "ses_" + uuid.NewString()[:12]
	token := "btk_" + randomHex(24)
	_, err := tx.Exec(`INSERT INTO sessions(id, user_id, token_hash, device_name, created_at, last_seen_at) VALUES(?,?,?,?,?,?)`,
		sessID, userID, hashToken(token), deviceName, nowStr, nowStr)
	return token, sessID, err
}

func (s *Store) Login(username, password, deviceName string) (*protocol.User, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	username = strings.TrimSpace(strings.ToLower(username))
	if deviceName == "" {
		deviceName = "Web"
	}

	var user protocol.User
	var pwHash, createdAt string
	err := s.db.QueryRow(`SELECT id, username, display_name, password_hash, role, avatar_color, created_at FROM users WHERE username = ?`, username).
		Scan(&user.ID, &user.Username, &user.DisplayName, &pwHash, &user.Role, &user.AvatarColor, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", ErrUnauthorized
	}
	if err != nil {
		return nil, "", "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(pwHash), []byte(password)) != nil {
		return nil, "", "", ErrUnauthorized
	}
	user.CreatedAt = parseTime(createdAt)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", "", err
	}
	defer tx.Rollback()

	token, sessID, err := createSessionTx(tx, user.ID, deviceName, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, "", "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", "", err
	}
	return &user, token, sessID, nil
}

func (s *Store) RegisterWithInvite(inviteCode, username, displayName, password, deviceName string) (*protocol.User, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	inviteCode = strings.TrimSpace(strings.ToUpper(inviteCode))
	username = strings.TrimSpace(strings.ToLower(username))
	displayName = strings.TrimSpace(displayName)
	if len(username) < 2 || len(username) > 32 || len(password) < 6 || inviteCode == "" {
		return nil, "", "", ErrInvalidInput
	}
	if displayName == "" {
		displayName = username
	}
	if deviceName == "" {
		deviceName = "Web"
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", "", err
	}
	defer tx.Rollback()

	var role, expiresAt string
	var usedBy sql.NullString
	err = tx.QueryRow(`SELECT role, expires_at, used_by FROM invites WHERE code = ?`, inviteCode).
		Scan(&role, &expiresAt, &usedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", ErrUnauthorized
	}
	if err != nil {
		return nil, "", "", err
	}
	if usedBy.Valid || time.Now().UTC().After(parseTime(expiresAt)) {
		return nil, "", "", ErrUnauthorized
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", "", err
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	user := &protocol.User{
		ID:          "usr_" + uuid.NewString()[:12],
		Username:    username,
		DisplayName: displayName,
		Role:        role,
		AvatarColor: pickAvatarColor(username),
		CreatedAt:   now,
	}

	_, err = tx.Exec(`INSERT INTO users(id, username, display_name, password_hash, role, avatar_color, created_at) VALUES(?,?,?,?,?,?,?)`,
		user.ID, user.Username, user.DisplayName, string(pwHash), user.Role, user.AvatarColor, nowStr)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, "", "", ErrConflict
		}
		return nil, "", "", err
	}

	_, err = tx.Exec(`UPDATE invites SET used_by = ?, used_at = ? WHERE code = ?`, user.ID, nowStr, inviteCode)
	if err != nil {
		return nil, "", "", err
	}

	// Automatically join the default group room if present
	var defaultRoomID string
	if err := tx.QueryRow(`SELECT id FROM rooms WHERE kind = 'group' ORDER BY rowid ASC LIMIT 1`).Scan(&defaultRoomID); err == nil && defaultRoomID != "" {
		_, _ = tx.Exec(`INSERT OR IGNORE INTO room_members(room_id, user_id, role, last_read_seq, joined_at) VALUES(?,?,?,?,?)`,
			defaultRoomID, user.ID, protocol.RoleMember, 0, nowStr)
	}

	token, sessID, err := createSessionTx(tx, user.ID, deviceName, nowStr)
	if err != nil {
		return nil, "", "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", "", err
	}
	return user, token, sessID, nil
}

func (s *Store) AuthenticateSession(token string) (*protocol.User, string, error) {
	if token == "" {
		return nil, "", ErrUnauthorized
	}
	var user protocol.User
	var sessID, createdAt string
	err := s.db.QueryRow(`
		SELECT s.id, u.id, u.username, u.display_name, u.role, u.avatar_color, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.revoked_at IS NULL
	`, hashToken(token)).Scan(&sessID, &user.ID, &user.Username, &user.DisplayName, &user.Role, &user.AvatarColor, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrUnauthorized
	}
	if err != nil {
		return nil, "", err
	}
	user.CreatedAt = parseTime(createdAt)
	// Best-effort touch last_seen_at
	go func(id string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, _ = s.db.Exec(`UPDATE sessions SET last_seen_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339Nano), id)
	}(sessID)
	return &user, sessID, nil
}

func (s *Store) ListSessions(userID, currentSessID string) ([]protocol.SessionInfo, error) {
	rows, err := s.db.Query(`SELECT id, device_name, created_at, last_seen_at FROM sessions WHERE user_id = ? AND revoked_at IS NULL ORDER BY last_seen_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []protocol.SessionInfo
	for rows.Next() {
		var item protocol.SessionInfo
		var c, l string
		if err := rows.Scan(&item.ID, &item.DeviceName, &c, &l); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(c)
		item.LastSeenAt = parseTime(l)
		item.Current = item.ID == currentSessID
		list = append(list, item)
	}
	return list, nil
}

func (s *Store) RevokeSession(userID, sessID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE id = ? AND user_id = ?`, time.Now().UTC().Format(time.RFC3339Nano), sessID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateInvite(createdBy, role string, ttlHours int) (*protocol.Invite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if role != protocol.RoleAdmin && role != protocol.RoleMember {
		role = protocol.RoleMember
	}
	if ttlHours <= 0 || ttlHours > 720 {
		ttlHours = 72
	}
	now := time.Now().UTC()
	exp := now.Add(time.Duration(ttlHours) * time.Hour)
	code := strings.ToUpper(randomHex(4))
	code = code[:4] + "-" + code[4:]

	_, err := s.db.Exec(`INSERT INTO invites(code, role, created_by, created_at, expires_at) VALUES(?,?,?,?,?)`,
		code, role, createdBy, now.Format(time.RFC3339Nano), exp.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return &protocol.Invite{
		Code:      code,
		Role:      role,
		CreatedBy: createdBy,
		CreatedAt: now,
		ExpiresAt: exp,
	}, nil
}

func (s *Store) ListInvites() ([]protocol.Invite, error) {
	rows, err := s.db.Query(`SELECT code, role, created_by, created_at, expires_at, used_by, used_at FROM invites ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []protocol.Invite
	for rows.Next() {
		var inv protocol.Invite
		var c, e string
		var ub, ua sql.NullString
		if err := rows.Scan(&inv.Code, &inv.Role, &inv.CreatedBy, &c, &e, &ub, &ua); err != nil {
			return nil, err
		}
		inv.CreatedAt = parseTime(c)
		inv.ExpiresAt = parseTime(e)
		if ub.Valid {
			inv.UsedBy = ub.String
		}
		inv.UsedAt = parseNullTime(ua)
		list = append(list, inv)
	}
	return list, nil
}

func (s *Store) DeleteInvite(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM invites WHERE code = ?`, strings.TrimSpace(strings.ToUpper(code)))
	return err
}

func (s *Store) ListUsers() ([]protocol.User, error) {
	rows, err := s.db.Query(`SELECT id, username, display_name, role, avatar_color, created_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []protocol.User
	for rows.Next() {
		var u protocol.User
		var c string
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.AvatarColor, &c); err != nil {
			return nil, err
		}
		u.CreatedAt = parseTime(c)
		list = append(list, u)
	}
	return list, nil
}

func (s *Store) GetUserByUsername(username string) (*protocol.User, error) {
	var u protocol.User
	var c string
	err := s.db.QueryRow(`SELECT id, username, display_name, role, avatar_color, created_at FROM users WHERE username = ?`, strings.ToLower(strings.TrimSpace(username))).
		Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.AvatarColor, &c)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = parseTime(c)
	return &u, nil
}
