package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"gopkg.in/yaml.v3"
)

type WorkspaceConfig struct {
	ID             string `yaml:"id"`
	Label          string `yaml:"label"`
	Path           string `yaml:"path"`
	ReadOnly       bool   `yaml:"read_only,omitempty"`
	AutoDiscovered bool   `yaml:"-"`
}

type Config struct {
	HubURL         string            `yaml:"hub_url"`
	HubURLs        []string          `yaml:"hub_urls,omitempty"`
	NodeID         string            `yaml:"node_id"`
	NodeToken      string            `yaml:"node_token"`
	Name           string            `yaml:"name"`
	DataDir        string            `yaml:"data_dir,omitempty"`
	BotsDir        string            `yaml:"bots_dir,omitempty"`
	Workspaces     []WorkspaceConfig `yaml:"workspaces"`
	WorkspaceRoots []string          `yaml:"workspace_roots,omitempty"`
	ToolOverrides  map[string]string `yaml:"tool_overrides,omitempty"`
}

// EffectiveWorkspaces merges manually configured workspaces with 1-level subdirectories
// auto-discovered under WorkspaceRoots (e.g. E:\Coding or ~/Code).
func (c *Config) EffectiveWorkspaces() []WorkspaceConfig {
	out := make([]WorkspaceConfig, 0, len(c.Workspaces))
	seenPath := map[string]bool{}
	seenID := map[string]bool{}

	norm := func(p string) string {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		if runtime.GOOS == "windows" {
			return strings.ToLower(abs)
		}
		return abs
	}

	for _, w := range c.Workspaces {
		if w.Path == "" {
			continue
		}
		np := norm(w.Path)
		seenPath[np] = true
		seenID[strings.ToLower(w.ID)] = true
		out = append(out, w)
	}

	skipNames := map[string]bool{
		"node_modules": true, "$recycle.bin": true, "system volume information": true, "__pycache__": true,
	}
	for _, root := range c.WorkspaceRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".") || skipNames[strings.ToLower(name)] {
				continue
			}
			full := filepath.Join(root, name)
			np := norm(full)
			if seenPath[np] {
				continue
			}
			baseID := strings.ToLower(strings.ReplaceAll(name, " ", "-"))
			id := baseID
			for idx := 2; seenID[id]; idx++ {
				id = fmt.Sprintf("%s-%d", baseID, idx)
			}
			seenPath[np] = true
			seenID[id] = true
			out = append(out, WorkspaceConfig{
				ID:             id,
				Label:          name,
				Path:           full,
				AutoDiscovered: true,
			})
		}
	}
	return out
}

// CandidateHubURLs returns deduplicated Hub URLs in priority order (LAN first, then cloud relay fallback).
func (c *Config) CandidateHubURLs() []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		u := strings.TrimRight(strings.TrimSpace(raw), "/")
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, u := range c.HubURLs {
		add(u)
	}
	add(c.HubURL)
	return out
}

func DefaultConfigDir() string {
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "Baton", "runner")
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".baton", "runner")
}

func DefaultConfigPath() string {
	return filepath.Join(DefaultConfigDir(), "runner.yaml")
}

func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.DataDir == "" {
		cfg.DataDir = filepath.Dir(path)
	}
	if cfg.BotsDir == "" {
		cfg.BotsDir = filepath.Join(cfg.DataDir, "bots")
	}
	return &cfg, nil
}

func SaveConfig(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func PairWithHub(hubURL, code, name string, workspaces []WorkspaceConfig) (*Config, error) {
	return PairWithHubs([]string{hubURL}, code, name, workspaces)
}

func PairWithHubs(hubURLs []string, code, name string, workspaces []WorkspaceConfig) (*Config, error) {
	var cleaned []string
	seen := map[string]bool{}
	for _, raw := range hubURLs {
		u := strings.TrimRight(strings.TrimSpace(raw), "/")
		if u != "" && !seen[u] {
			seen[u] = true
			cleaned = append(cleaned, u)
		}
	}
	if len(cleaned) == 0 || code == "" {
		return nil, errors.New("hub_url and pairing code are required")
	}
	if name == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = runtime.GOOS + "-runner"
		}
		name = host
	}

	payload, _ := json.Marshal(map[string]any{
		"code": code,
		"name": name,
		"os":   runtime.GOOS,
		"arch": runtime.GOARCH,
	})
	client := &http.Client{Timeout: 15 * time.Second}

	var lastErr error
	for _, hubURL := range cleaned {
		resp, err := client.Post(hubURL+"/v1/nodes/pair", "application/json", bytes.NewReader(payload))
		if err != nil {
			lastErr = fmt.Errorf("connect to hub %s: %w", hubURL, err)
			continue
		}
		if resp.StatusCode != http.StatusCreated {
			var errBody map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&errBody)
			resp.Body.Close()
			return nil, fmt.Errorf("pairing failed (%d): %v", resp.StatusCode, errBody["message"])
		}

		var out struct {
			Node  protocol.Node `json:"node"`
			Token string        `json:"token"`
		}
		err = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		return &Config{
			HubURL:        cleaned[0],
			HubURLs:       cleaned,
			NodeID:        out.Node.ID,
			NodeToken:     out.Token,
			Name:          out.Node.Name,
			Workspaces:    workspaces,
			ToolOverrides: map[string]string{},
		}, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("pairing failed: no reachable hub")
}
