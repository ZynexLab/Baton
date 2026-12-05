package bots

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"gopkg.in/yaml.v3"
)

type Manifest struct {
	ID                string   `yaml:"id"`
	Name              string   `yaml:"name"`
	Description       string   `yaml:"description"`
	Triggers          []string `yaml:"triggers"`
	Command           []string `yaml:"command"`
	InputMode         string   `yaml:"input_mode"`  // json-stdin | args
	OutputMode        string   `yaml:"output_mode"` // json | text
	TimeoutSeconds    int      `yaml:"timeout_seconds"`
	RequiresWorkspace bool     `yaml:"requires_workspace"`
	Dir               string   `yaml:"-"`
}

type OutputImage struct {
	Name string
	Mime string
	Data []byte
}

type OutputFile struct {
	Name string
	Mime string
	Kind string // file | image | diff | log
	Data []byte
}

type ExecutionResult struct {
	Kind     string
	Text     string
	Metadata json.RawMessage
	Images   []OutputImage
	Files    []OutputFile
}

type InputPayload struct {
	AttemptID   string   `json:"attempt_id"`
	RoomID      string   `json:"room_id"`
	Instruction string   `json:"instruction"`
	Workspace   string   `json:"workspace,omitempty"`
	ImagePaths  []string `json:"image_paths,omitempty"`
	FilePaths   []string `json:"file_paths,omitempty"`
}

func LoadPlugins(botsDir string) []Manifest {
	if botsDir == "" {
		return nil
	}
	entries, err := os.ReadDir(botsDir)
	if err != nil {
		return nil
	}
	var list []Manifest
	for _, e := range entries {
		var yamlPath string
		if e.IsDir() {
			yamlPath = filepath.Join(botsDir, e.Name(), "bot.yaml")
		} else if strings.HasSuffix(strings.ToLower(e.Name()), ".yaml") || strings.HasSuffix(strings.ToLower(e.Name()), ".yml") {
			yamlPath = filepath.Join(botsDir, e.Name())
		}
		if yamlPath == "" {
			continue
		}
		raw, err := os.ReadFile(yamlPath)
		if err != nil {
			continue
		}
		var m Manifest
		if err := yaml.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.ID == "" || m.Name == "" || len(m.Command) == 0 {
			continue
		}
		if m.InputMode == "" {
			m.InputMode = "json-stdin"
		}
		if m.OutputMode == "" {
			m.OutputMode = "json"
		}
		if m.TimeoutSeconds <= 0 {
			m.TimeoutSeconds = 120
		}
		m.Dir = filepath.Dir(yamlPath)
		list = append(list, m)
	}
	return list
}

func RunPlugin(ctx context.Context, m Manifest, in InputPayload) (*ExecutionResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(m.TimeoutSeconds)*time.Second)
	defer cancel()

	args := append([]string{}, m.Command[1:]...)
	if m.InputMode == "args" && in.Instruction != "" {
		args = append(args, in.Instruction)
	}
	cmd := exec.CommandContext(runCtx, m.Command[0], args...)
	if in.Workspace != "" {
		cmd.Dir = in.Workspace
	} else if m.Dir != "" {
		cmd.Dir = m.Dir
	}
	cmd.Env = append(os.Environ(),
		"BATON_BOT_DIR="+m.Dir,
		"BATON_ATTEMPT_ID="+in.AttemptID,
		"BATON_WORKSPACE="+in.Workspace,
	)

	if m.InputMode == "json-stdin" {
		rawIn, _ := json.Marshal(in)
		cmd.Stdin = bytes.NewReader(rawIn)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("插件 %s 执行失败: %s", m.Name, detail)
	}

	outStr := strings.TrimSpace(stdout.String())
	if m.OutputMode == "text" {
		return &ExecutionResult{Kind: protocol.MsgKindText, Text: outStr}, nil
	}

	var resp struct {
		Kind     string          `json:"kind"`
		Text     string          `json:"text"`
		Metadata json.RawMessage `json:"metadata"`
		Images   []struct {
			Name       string `json:"name"`
			Mime       string `json:"mime"`
			Base64Data string `json:"base64"`
			Path       string `json:"path"`
		} `json:"images"`
		Files []struct {
			Name       string `json:"name"`
			Mime       string `json:"mime"`
			Kind       string `json:"kind"`
			Base64Data string `json:"base64"`
			Path       string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(outStr), &resp); err != nil {
		return &ExecutionResult{Kind: protocol.MsgKindText, Text: outStr}, nil
	}
	if resp.Kind == "" {
		if len(resp.Images) > 0 {
			resp.Kind = protocol.MsgKindImage
		} else {
			resp.Kind = protocol.MsgKindText
		}
	}
	res := &ExecutionResult{
		Kind:     resp.Kind,
		Text:     resp.Text,
		Metadata: resp.Metadata,
	}
	for _, img := range resp.Images {
		var data []byte
		var err error
		if img.Base64Data != "" {
			data, err = base64.StdEncoding.DecodeString(img.Base64Data)
		} else if img.Path != "" {
			data, err = os.ReadFile(img.Path)
		}
		if err != nil || len(data) == 0 {
			continue
		}
		name := img.Name
		if name == "" {
			name = "generated.png"
		}
		mime := img.Mime
		if mime == "" {
			mime = "image/png"
		}
		res.Images = append(res.Images, OutputImage{Name: name, Mime: mime, Data: data})
	}
	for _, f := range resp.Files {
		var data []byte
		var err error
		if f.Base64Data != "" {
			data, err = base64.StdEncoding.DecodeString(f.Base64Data)
		} else if f.Path != "" {
			data, err = os.ReadFile(f.Path)
		}
		if err != nil || len(data) == 0 {
			continue
		}
		name := f.Name
		if name == "" && f.Path != "" {
			name = filepath.Base(f.Path)
		}
		if name == "" {
			name = "artifact.bin"
		}
		kind := f.Kind
		if kind == "" {
			kind = "file"
		}
		mime := f.Mime
		if mime == "" {
			mime = "application/octet-stream"
		}
		res.Files = append(res.Files, OutputFile{Name: name, Mime: mime, Kind: kind, Data: data})
	}
	return res, nil
}

// RunProjectHelper is a zero-dependency built-in bot for verifying LAN/cloud connectivity,
// local workspace write permissions (receipt file), and image round-trip (/回图).
func RunProjectHelper(attemptID, nodeName, workspacePath, instruction string, localImages []string) (*ExecutionResult, error) {
	trimmed := strings.TrimSpace(instruction)
	if strings.HasPrefix(trimmed, "/回图") || strings.Contains(trimmed, "回图") {
		if len(localImages) == 0 {
			return &ExecutionResult{
				Kind: protocol.MsgKindText,
				Text: "请附带至少一张图片再发送「/回图」，我会把原图回传到当前群聊。",
			}, nil
		}
		var imgs []OutputImage
		for i, p := range localImages {
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			ext := strings.ToLower(filepath.Ext(p))
			mime := "image/png"
			if ext == ".jpg" || ext == ".jpeg" {
				mime = "image/jpeg"
			} else if ext == ".gif" {
				mime = "image/gif"
			} else if ext == ".webp" {
				mime = "image/webp"
			}
			imgs = append(imgs, OutputImage{
				Name: fmt.Sprintf("echo-%d%s", i+1, ext),
				Mime: mime,
				Data: data,
			})
		}
		return &ExecutionResult{
			Kind:   protocol.MsgKindImage,
			Text:   fmt.Sprintf("已由 %s 回传 %d 张原图。", nodeName, len(imgs)),
			Images: imgs,
		}, nil
	}

	// Receipt connectivity test (e.g. "生成回执「青松」" or any text)
	if workspacePath == "" {
		return &ExecutionResult{
			Kind: protocol.MsgKindText,
			Text: fmt.Sprintf("来自 %s 的在线回应：%s（当前绑定未选择工作区，因此未写入本地文件）", nodeName, trimmed),
		}, nil
	}

	receiptDir := filepath.Join(workspacePath, "receipts")
	if err := os.MkdirAll(receiptDir, 0o755); err != nil {
		return nil, fmt.Errorf("无法创建回执目录: %w", err)
	}
	safeID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, attemptID)
	fileName := fmt.Sprintf("%s.txt", safeID)
	relPath := filepath.ToSlash(filepath.Join("receipts", fileName))
	fullPath := filepath.Join(receiptDir, fileName)

	nowStr := time.Now().Format(time.RFC3339)
	content := fmt.Sprintf("Baton Receipt\nRun: %s\nDevice: %s (%s/%s)\nTime: %s\nMessage: %s\n",
		attemptID, nodeName, runtime.GOOS, runtime.GOARCH, nowStr, trimmed)
	if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("写入回执文件失败: %w", err)
	}
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])

	meta, _ := json.Marshal(map[string]any{
		"device":    nodeName,
		"file_path": relPath,
		"sha256":    digest,
		"content":   content,
		"created":   nowStr,
	})
	return &ExecutionResult{
		Kind:     protocol.MsgKindReceipt,
		Text:     fmt.Sprintf("已在 %s 写入 `%s`\nSHA-256: `%s`", nodeName, relPath, digest[:16]+"…"),
		Metadata: meta,
	}, nil
}

// Built-in Longbridge quote bot (auto-enabled when longbridge CLI exists on Runner)
var symbolRe = regexp.MustCompile(`(?i)\b([A-Z0-9][A-Z0-9.-]{0,18}\.(?:US|HK))\b`)

type instrument struct {
	Name     string
	Currency string
	Aliases  []string
}

var knownInstruments = map[string]instrument{
	"AAPL.US": {Name: "苹果", Currency: "USD", Aliases: []string{"苹果", "apple", "aapl"}},
	"700.HK":  {Name: "腾讯", Currency: "HKD", Aliases: []string{"腾讯", "腾讯控股", "tencent"}},
	"NVDA.US": {Name: "英伟达", Currency: "USD", Aliases: []string{"英伟达", "nvidia", "nvda"}},
	"MSFT.US": {Name: "微软", Currency: "USD", Aliases: []string{"微软", "microsoft", "msft"}},
	"TSLA.US": {Name: "特斯拉", Currency: "USD", Aliases: []string{"特斯拉", "tesla", "tsla"}},
}

func FindLongbridgeCLI() string {
	if p, err := exec.LookPath("longbridge"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		cand := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "longbridge", "longbridge.exe")
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func RunLongbridge(ctx context.Context, text string) (*ExecutionResult, error) {
	cli := FindLongbridgeCLI()
	if cli == "" {
		return nil, errors.New("当前 Runner 未检测到 longbridge CLI")
	}

	codes := map[string]bool{}
	for _, m := range symbolRe.FindAllStringSubmatch(strings.ToUpper(text), -1) {
		cand := m[1]
		parts := strings.Split(cand, ".")
		if len(parts) == 2 && parts[1] == "HK" {
			if n, err := strconv.Atoi(parts[0]); err == nil {
				cand = fmt.Sprintf("%d.HK", n)
			}
		}
		codes[cand] = true
	}
	lower := strings.ToLower(text)
	for sym, inst := range knownInstruments {
		for _, a := range inst.Aliases {
			if strings.Contains(lower, strings.ToLower(a)) {
				codes[sym] = true
				break
			}
		}
	}
	if len(codes) != 1 {
		return &ExecutionResult{
			Kind: protocol.MsgKindText,
			Text: "想查哪一只？可以发「苹果行情」「腾讯行情」，或指定美股/港股代码，例如 `700.HK`、`AAPL.US`。",
		}, nil
	}
	var symbol string
	for k := range codes {
		symbol = k
	}

	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, cli, "quote", symbol, "--format", "json")
	out, err := cmd.CombinedOutput()
	if err != nil {
		low := strings.ToLower(string(out))
		if strings.Contains(low, "unauthorized") || strings.Contains(low, "login") || strings.Contains(low, "401") {
			return nil, errors.New("长桥登录已失效，请在执行端重新授权")
		}
		return nil, fmt.Errorf("长桥查询失败: %s", strings.TrimSpace(string(out)))
	}

	var rows []map[string]any
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New("长桥返回数据无法解析")
	}
	var found map[string]any
	for _, r := range rows {
		if s, _ := r["symbol"].(string); strings.EqualFold(s, symbol) && r["last"] != nil {
			found = r
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("未返回 %s 的有效报价", symbol)
	}

	inst, ok := knownInstruments[symbol]
	name := symbol
	currency := ""
	if ok {
		name = inst.Name
		currency = inst.Currency
	}

	metaObj := map[string]any{
		"symbol":     symbol,
		"name":       name,
		"currency":   currency,
		"last":       found["last"],
		"prev_close": found["prev_close"],
		"change":     found["change_value"],
		"percent":    found["change_percentage"],
		"queried_at": time.Now().UTC().Format(time.RFC3339),
		"command":    fmt.Sprintf("longbridge quote %s --format json", symbol),
	}
	meta, _ := json.Marshal(metaObj)
	return &ExecutionResult{
		Kind:     protocol.MsgKindQuote,
		Text:     fmt.Sprintf("%s (%s) 最新价 %v %s", name, symbol, found["last"], currency),
		Metadata: meta,
	}, nil
}
