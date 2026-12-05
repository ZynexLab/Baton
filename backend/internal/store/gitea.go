package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
)

const giteaMetaKey = "gitea_config"

func (s *Store) GetGiteaConfig() protocol.GiteaConfig {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, giteaMetaKey).Scan(&raw)
	cfg := protocol.GiteaConfig{
		AutoCreateRepo: true,
		AutoSyncCode:   true,
		AutoArchive:    true,
		ArchiveRepo:    "baton-archive",
	}
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if cfg.ArchiveRepo == "" {
		cfg.ArchiveRepo = "baton-archive"
	}
	cfg.TokenSet = cfg.Token != ""
	return cfg
}

func (s *Store) SaveGiteaConfig(in protocol.GiteaConfig) (protocol.GiteaConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cur := s.GetGiteaConfig()
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	in.Owner = strings.TrimSpace(in.Owner)
	in.ArchiveRepo = strings.TrimSpace(in.ArchiveRepo)
	if in.ArchiveRepo == "" {
		in.ArchiveRepo = "baton-archive"
	}
	// Preserve existing token if caller left Token blank while updating toggles
	if strings.TrimSpace(in.Token) == "" {
		in.Token = cur.Token
	} else {
		in.Token = strings.TrimSpace(in.Token)
	}
	in.TokenSet = in.Token != ""

	raw, err := json.Marshal(in)
	if err != nil {
		return protocol.GiteaConfig{}, err
	}
	if _, err := s.db.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)`, giteaMetaKey, string(raw)); err != nil {
		return protocol.GiteaConfig{}, err
	}
	return in, nil
}

// GetLastTaskGiteaBranch returns the latest pushed Gitea branch & repo recorded in messages for a task.
func (s *Store) GetLastTaskGiteaBranch(taskID string) (repoName, branch string) {
	if taskID == "" {
		return "", ""
	}
	rows, err := s.db.Query(`SELECT metadata_json FROM messages WHERE task_id = ? ORDER BY seq DESC LIMIT 12`, taskID)
	if err != nil {
		return "", ""
	}
	defer rows.Close()
	for rows.Next() {
		var raw sql.NullString
		if rows.Scan(&raw) == nil && raw.Valid && raw.String != "" {
			var m map[string]any
			if json.Unmarshal([]byte(raw.String), &m) == nil {
				b, _ := m["gitea_branch"].(string)
				r, _ := m["gitea_repo"].(string)
				if b != "" {
					return r, b
				}
			}
		}
	}
	return "", ""
}
