package gitea

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) do(ctx context.Context, method, apiPath string, body any) (*http.Response, []byte, error) {
	if c.BaseURL == "" || c.Token == "" {
		return nil, nil, errors.New("gitea url and token are required")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+"/api/v1"+apiPath, reader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "token "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return resp, data, nil
}

type UserInfo struct {
	Login    string `json:"login"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

func (c *Client) VerifyToken(ctx context.Context) (*UserInfo, error) {
	resp, data, err := c.do(ctx, http.MethodGet, "/user", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gitea auth failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var u UserInfo
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, err
	}
	if u.Login == "" {
		u.Login = u.Username
	}
	if u.Login == "" {
		return nil, errors.New("gitea returned empty username")
	}
	return &u, nil
}

type RepoInfo struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	CloneURL      string `json:"clone_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

// EnsurePrivateRepo checks whether owner/repo exists, and creates a private repo if missing.
func (c *Client) EnsurePrivateRepo(ctx context.Context, owner, repoName, description string) (*RepoInfo, error) {
	repoName = SafeRepoSlug(repoName)
	owner = strings.TrimSpace(owner)
	if owner == "" {
		u, err := c.VerifyToken(ctx)
		if err != nil {
			return nil, err
		}
		owner = u.Login
	}

	resp, data, err := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repoName), nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		var r RepoInfo
		if err := json.Unmarshal(data, &r); err == nil {
			return &r, nil
		}
	}
	if resp.StatusCode != http.StatusNotFound {
		return nil, fmt.Errorf("check repo %s/%s HTTP %d: %s", owner, repoName, resp.StatusCode, strings.TrimSpace(string(data)))
	}

	resp, data, err = c.do(ctx, http.MethodPost, "/user/repos", map[string]any{
		"name":           repoName,
		"description":    description,
		"private":        true,
		"auto_init":      true,
		"default_branch": "main",
	})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		// Handle benign race where another goroutine created it simultaneously
		if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusUnprocessableEntity {
			r2, d2, e2 := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repoName), nil)
			if e2 == nil && r2.StatusCode == http.StatusOK {
				var r RepoInfo
				if json.Unmarshal(d2, &r) == nil {
					return &r, nil
				}
			}
		}
		return nil, fmt.Errorf("create repo %s/%s HTTP %d: %s", owner, repoName, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var created RepoInfo
	if err := json.Unmarshal(data, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// UpsertFile creates or updates a file in Gitea via REST Contents API (no local git binary needed).
func (c *Client) UpsertFile(ctx context.Context, owner, repoName, filePath, branch, commitMsg string, content []byte) (string, error) {
	repoName = SafeRepoSlug(repoName)
	filePath = strings.TrimLeft(strings.ReplaceAll(filePath, "\\", "/"), "/")
	encodedPath := escapePathSegments(filePath)
	apiBase := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repoName) + "/contents/" + encodedPath

	// Check if file already exists to obtain SHA
	q := ""
	if branch != "" {
		q = "?ref=" + url.QueryEscape(branch)
	}
	existingSHA := ""
	if resp, data, err := c.do(ctx, http.MethodGet, apiBase+q, nil); err == nil && resp.StatusCode == http.StatusOK {
		var cur struct {
			SHA string `json:"sha"`
		}
		if json.Unmarshal(data, &cur) == nil {
			existingSHA = cur.SHA
		}
	}

	payload := map[string]any{
		"content": base64.StdEncoding.EncodeToString(content),
		"message": commitMsg,
	}
	if branch != "" {
		payload["branch"] = branch
	}
	method := http.MethodPost
	if existingSHA != "" {
		method = http.MethodPut
		payload["sha"] = existingSHA
	}

	resp, data, err := c.do(ctx, method, apiBase, payload)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upsert %s HTTP %d: %s", filePath, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out struct {
		Content struct {
			HTMLURL string `json:"html_url"`
		} `json:"content"`
	}
	_ = json.Unmarshal(data, &out)
	if out.Content.HTMLURL != "" {
		return out.Content.HTMLURL, nil
	}
	return fmt.Sprintf("%s/%s/%s/src/branch/%s/%s", c.BaseURL, url.PathEscape(owner), url.PathEscape(repoName), url.PathEscape(branch), encodedPath), nil
}

var nonSlugRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func SafeRepoSlug(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".git")
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if s == "" {
		return "baton-project"
	}
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.ToLower(s)
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
