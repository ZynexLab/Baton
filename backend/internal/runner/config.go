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
	ID       string `yaml:"id"`
	Label    string `yaml:"label"`
	Path     string `yaml:"path"`
	ReadOnly bool   `yaml:"read_only,omitempty"`
}

type Config struct {
	HubURL        string            `yaml:"hub_url"`
	NodeID        string            `yaml:"node_id"`
	NodeToken     string            `yaml:"node_token"`
	Name          string            `yaml:"name"`
	DataDir       string            `yaml:"data_dir,omitempty"`
	BotsDir       string            `yaml:"bots_dir,omitempty"`
	Workspaces    []WorkspaceConfig `yaml:"workspaces"`
	ToolOverrides map[string]string `yaml:"tool_overrides,omitempty"`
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
	hubURL = strings.TrimRight(strings.TrimSpace(hubURL), "/")
	if hubURL == "" || code == "" {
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
	resp, err := client.Post(hubURL+"/v1/nodes/pair", "application/json", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("connect to hub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		var errBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		return nil, fmt.Errorf("pairing failed (%d): %v", resp.StatusCode, errBody["message"])
	}

	var out struct {
		Node  protocol.Node `json:"node"`
		Token string        `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}

	return &Config{
		HubURL:        hubURL,
		NodeID:        out.Node.ID,
		NodeToken:     out.Token,
		Name:          out.Node.Name,
		Workspaces:    workspaces,
		ToolOverrides: map[string]string{},
	}, nil
}
