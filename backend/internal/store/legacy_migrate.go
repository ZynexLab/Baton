package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	_ "modernc.org/sqlite"
)

type MigrationReport struct {
	RoomsCreated    int
	MessagesCreated int
	ImagesImported  int
	Skipped         int
}

// MigrateLegacyPersonalIM imports chat history, images, and reactions from the legacy
// PersonalIM SQLite database into Baton Hub idempotently (safe to re-run).
func (s *Store) MigrateLegacyPersonalIM(legacyPath, ownerUsername string) (*MigrationReport, error) {
	owner, err := s.GetUserByUsername(ownerUsername)
	if err != nil {
		return nil, fmt.Errorf("owner user %q not found (create admin first): %w", ownerUsername, err)
	}

	dsn := fmt.Sprintf("file:%s?mode=ro", filepath.ToSlash(legacyPath))
	src, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	report := &MigrationReport{}

	// Map legacy rooms ("dm", "project", plus any agent_groups) to Baton rooms
	roomMap := map[string]string{}
	ensureLegacyRoom := func(legacyRoomID, displayName, desc string) (string, error) {
		if id, ok := roomMap[legacyRoomID]; ok {
			return id, nil
		}
		key := "room:" + legacyRoomID
		var existing string
		if s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, "legacy_"+key).Scan(&existing) == nil && existing != "" {
			roomMap[legacyRoomID] = existing
			return existing, nil
		}
		room, _, err := s.CreateRoom(owner.ID, protocol.RoomKindGroup, displayName, desc, []string{owner.ID})
		if err != nil {
			return "", err
		}
		_, _ = s.db.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)`, "legacy_"+key, room.ID)
		roomMap[legacyRoomID] = room.ID
		report.RoomsCreated++
		return room.ID, nil
	}

	// Read legacy agent_groups names if table exists
	groupNames := map[string]string{
		"dm":      "长桥行情（历史导入）",
		"project": "行情看板（历史导入）",
	}
	if rows, err := src.Query(`SELECT id, name FROM agent_groups`); err == nil {
		for rows.Next() {
			var gid, gname string
			if rows.Scan(&gid, &gname) == nil {
				groupNames[gid] = gname + "（历史导入）"
			}
		}
		rows.Close()
	}

	rows, err := src.Query(`SELECT id, room, text, sent_at, answer FROM messages ORDER BY sent_at ASC, rowid ASC`)
	if err != nil {
		return nil, fmt.Errorf("read legacy messages: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var oldID, oldRoom, text, sentAt, answerJSON string
		if err := rows.Scan(&oldID, &oldRoom, &text, &sentAt, &answerJSON); err != nil {
			continue
		}
		sourceKey := "msg:" + oldID
		var already string
		if s.db.QueryRow(`SELECT source_key FROM legacy_imports WHERE source_key = ?`, sourceKey).Scan(&already) == nil {
			report.Skipped++
			continue
		}

		rName := groupNames[oldRoom]
		if rName == "" {
			rName = "历史会话 " + oldRoom
		}
		newRoomID, err := ensureLegacyRoom(oldRoom, rName, "从旧版 PersonalIM 导入")
		if err != nil {
			return report, err
		}

		// Import images for user side and bot side
		loadSideImages := func(side string) []string {
			var ids []string
			imgRows, err := src.Query(`
				SELECT m.mime, m.width, m.height, m.body, i.name
				FROM message_images i JOIN media m ON i.media_id = m.id
				WHERE i.message_id = ? AND i.side = ?
				ORDER BY i.position ASC
			`, oldID, side)
			if err != nil {
				return nil
			}
			defer imgRows.Close()
			for imgRows.Next() {
				var mime, name string
				var w, h int
				var body []byte
				if imgRows.Scan(&mime, &w, &h, &body, &name) == nil {
					if att, err := s.SaveAttachment(newRoomID, owner.ID, "image", name, mime, w, h, body); err == nil {
						ids = append(ids, att.ID)
						report.ImagesImported++
					}
				}
			}
			return ids
		}

		userAtts := loadSideImages("user")
		_, _, err = s.PostMessage(PostMessageInput{
			RoomID:        newRoomID,
			SenderType:    protocol.SenderUser,
			SenderID:      owner.ID,
			SenderName:    owner.DisplayName,
			Kind:          protocol.MsgKindText,
			Text:          text,
			AttachmentIDs: userAtts,
		})
		if err != nil {
			return report, err
		}
		report.MessagesCreated++

		// Import bot answer if present
		if answerJSON != "" && answerJSON != "null" {
			var ans map[string]any
			if json.Unmarshal([]byte(answerJSON), &ans) == nil && ans != nil {
				sender, _ := ans["sender"].(string)
				if sender == "" {
					sender = "长桥行情"
				}
				kind, _ := ans["kind"].(string)
				if kind == "" {
					kind = protocol.MsgKindText
				}
				ansText, _ := ans["text"].(string)
				if kind == "quote" && ansText == "" {
					ansText = fmt.Sprintf("%v (%v) 最新价 %v", ans["name"], ans["symbol"], ans["last"])
				}
				metaRaw, _ := json.Marshal(ans)
				botAtts := loadSideImages("bot")
				_, _, err = s.PostMessage(PostMessageInput{
					RoomID:        newRoomID,
					SenderType:    protocol.SenderBot,
					SenderID:      "legacy-bot",
					SenderName:    sender,
					Kind:          kind,
					Text:          ansText,
					Metadata:      metaRaw,
					AttachmentIDs: botAtts,
				})
				if err == nil {
					report.MessagesCreated++
				}
			}
		}

		_, _ = s.db.Exec(`INSERT OR IGNORE INTO legacy_imports(source_key, imported_at) VALUES(?, ?)`, sourceKey, sentAt)
	}

	return report, nil
}
