package runner

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	_ "modernc.org/sqlite"
)

type LocalState struct {
	db *sql.DB
	mu sync.Mutex
}

func OpenLocalState(dataDir string) (*LocalState, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, "runner_state.sqlite3")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	schema := `
CREATE TABLE IF NOT EXISTS runs (
    attempt_id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL,
    room_id TEXT NOT NULL,
    state TEXT NOT NULL,
    result_json TEXT NOT NULL DEFAULT '',
    delivered INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS native_sessions (
    task_id TEXT NOT NULL,
    bot_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    cwd TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (task_id, bot_id)
);
`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &LocalState{db: db}, nil
}

func (ls *LocalState) Close() error {
	return ls.db.Close()
}

// RecoverCrashedRuns converts any attempts left in 'running' state after a Runner crash
// into 'interrupted' and marks them undelivered so Hub & users are informed on reconnect.
func (ls *LocalState) RecoverCrashedRuns() error {
	ls.mu.Lock()
	defer ls.mu.Unlock()

	rows, err := ls.db.Query(`SELECT attempt_id FROM runs WHERE state = 'running'`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	for _, id := range ids {
		res := protocol.AttemptResult{
			AttemptID: id,
			State:     protocol.AttemptInterrupted,
			Error:     "执行端进程在任务运行期间意外退出，请核对工作区改动后决定是否重试。",
		}
		raw, _ := json.Marshal(res)
		_, _ = ls.db.Exec(`UPDATE runs SET state = 'interrupted', result_json = ?, delivered = 0, updated_at = ? WHERE attempt_id = ?`,
			string(raw), nowStr, id)
	}
	return nil
}

// GetSavedRun returns (exists, state, savedResult). Used to guarantee idempotency if Hub re-dispatches.
func (ls *LocalState) GetSavedRun(attemptID string) (bool, string, *protocol.AttemptResult) {
	ls.mu.Lock()
	defer ls.mu.Unlock()

	var state, resJSON string
	err := ls.db.QueryRow(`SELECT state, result_json FROM runs WHERE attempt_id = ?`, attemptID).Scan(&state, &resJSON)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return false, "", nil
	}
	if resJSON != "" {
		var res protocol.AttemptResult
		if json.Unmarshal([]byte(resJSON), &res) == nil {
			return true, state, &res
		}
	}
	return true, state, nil
}

func (ls *LocalState) RecordAccepted(attemptID, taskID, roomID string) error {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	_, err := ls.db.Exec(`
		INSERT OR IGNORE INTO runs(attempt_id, task_id, room_id, state, result_json, delivered, updated_at)
		VALUES(?,?,?,'running','',0,?)
	`, attemptID, taskID, roomID, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (ls *LocalState) RecordFinished(res protocol.AttemptResult) error {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	raw, _ := json.Marshal(res)
	_, err := ls.db.Exec(`
		UPDATE runs SET state = ?, result_json = ?, delivered = 0, updated_at = ? WHERE attempt_id = ?
	`, res.State, string(raw), time.Now().UTC().Format(time.RFC3339Nano), res.AttemptID)
	return err
}

func (ls *LocalState) MarkDelivered(attemptID string) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	_, _ = ls.db.Exec(`UPDATE runs SET delivered = 1, updated_at = ? WHERE attempt_id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), attemptID)
}

func (ls *LocalState) PendingDeliveries() []protocol.AttemptResult {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	rows, err := ls.db.Query(`SELECT result_json FROM runs WHERE delivered = 0 AND result_json != '' ORDER BY updated_at ASC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []protocol.AttemptResult
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var res protocol.AttemptResult
			if json.Unmarshal([]byte(raw), &res) == nil {
				list = append(list, res)
			}
		}
	}
	return list
}

func (ls *LocalState) GetNativeSession(taskID, botID string) (string, string) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	var sid, cwd string
	_ = ls.db.QueryRow(`SELECT session_id, cwd FROM native_sessions WHERE task_id = ? AND bot_id = ?`, taskID, botID).Scan(&sid, &cwd)
	return sid, cwd
}

func (ls *LocalState) SaveNativeSession(taskID, botID, sessionID, cwd string) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	_, _ = ls.db.Exec(`
		INSERT INTO native_sessions(task_id, bot_id, session_id, cwd, updated_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(task_id, bot_id) DO UPDATE SET session_id = excluded.session_id, cwd = excluded.cwd, updated_at = excluded.updated_at
	`, taskID, botID, sessionID, cwd, time.Now().UTC().Format(time.RFC3339Nano))
}
