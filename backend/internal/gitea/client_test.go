package gitea

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestClientVerifyEnsureAndUpsert(t *testing.T) {
	var mu sync.Mutex
	repoCreated := false
	files := map[string]string{}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "Zynex", "email": "z@local"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/Zynex/baton-archive":
			if !repoCreated {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "baton-archive", "default_branch": "main", "private": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/repos":
			repoCreated = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "baton-archive", "default_branch": "main", "private": true})
		case strings.HasPrefix(r.URL.Path, "/api/v1/repos/Zynex/baton-archive/contents/"):
			key := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/Zynex/baton-archive/contents/")
			if r.Method == http.MethodGet {
				if _, ok := files[key]; !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"sha": "sha-v1"})
				return
			}
			var body struct {
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			dec, _ := base64.StdEncoding.DecodeString(body.Content)
			files[key] = string(dec)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": map[string]any{"html_url": "http://gitea.local/Zynex/baton-archive/src/branch/main/" + key},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	c := NewClient(ts.URL, "test-secret")
	u, err := c.VerifyToken(context.Background())
	if err != nil || u.Login != "Zynex" {
		t.Fatalf("VerifyToken failed: %+v %v", u, err)
	}
	repo, err := c.EnsurePrivateRepo(context.Background(), "Zynex", "baton-archive", "archive")
	if err != nil || !repo.Private {
		t.Fatalf("EnsurePrivateRepo failed: %+v %v", repo, err)
	}
	url1, err := c.UpsertFile(context.Background(), "Zynex", "baton-archive", "rooms/im/note.md", "main", "add note", []byte("# Hello"))
	if err != nil || !strings.Contains(url1, "rooms/im/note.md") {
		t.Fatalf("UpsertFile create failed: %s %v", url1, err)
	}
	// Update existing file (must automatically detect SHA & PUT)
	_, err = c.UpsertFile(context.Background(), "Zynex", "baton-archive", "rooms/im/note.md", "main", "update note", []byte("# Updated"))
	if err != nil {
		t.Fatalf("UpsertFile update failed: %v", err)
	}
	if files["rooms/im/note.md"] != "# Updated" {
		t.Fatalf("unexpected stored content: %q", files["rooms/im/note.md"])
	}
}
