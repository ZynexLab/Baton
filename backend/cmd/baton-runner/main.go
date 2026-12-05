package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/adapters"
	"github.com/ZynexLab/Baton/backend/internal/bots"
	"github.com/ZynexLab/Baton/backend/internal/protocol"
	"github.com/ZynexLab/Baton/backend/internal/runner"
)

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(val string) error {
	*m = append(*m, val)
	return nil
}

func main() {
	sub := "run"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "pair":
		cmdPair(args)
	case "set-hubs":
		cmdSetHubs(args)
	case "add-workspace":
		cmdAddWorkspace(args)
	case "add-root":
		cmdAddRoot(args)
	case "notify", "send":
		cmdNotify(args)
	case "doctor":
		cmdDoctor(args)
	case "run":
		cmdRun(args)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\nUsage: baton-runner [run|pair|set-hubs|add-workspace|notify|doctor]\n", sub)
		os.Exit(1)
	}
}

func parseWorkspaceSpec(raw string) (runner.WorkspaceConfig, error) {
	if idx := strings.Index(raw, "="); idx > 0 {
		left := strings.TrimSpace(raw[:idx])
		right := strings.TrimSpace(raw[idx+1:])
		if cIdx := strings.Index(right, ":"); cIdx > 0 && !(len(right) > 2 && right[1] == ':') {
			label := strings.TrimSpace(right[:cIdx])
			p := strings.TrimSpace(right[cIdx+1:])
			abs, _ := filepath.Abs(p)
			return runner.WorkspaceConfig{ID: left, Label: label, Path: abs}, nil
		}
		abs, _ := filepath.Abs(right)
		return runner.WorkspaceConfig{ID: left, Label: left, Path: abs}, nil
	}
	abs, _ := filepath.Abs(raw)
	base := filepath.Base(abs)
	id := strings.ToLower(strings.ReplaceAll(base, " ", "-"))
	return runner.WorkspaceConfig{ID: id, Label: base, Path: abs}, nil
}

func cmdPair(args []string) {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	var hubFlags multiFlag
	fs.Var(&hubFlags, "hub", "Baton Hub URL (repeatable: LAN first, then cloud relay fallback)")
	code := fs.String("code", "", "One-time node pairing code from Baton Hub")
	name := fs.String("name", "", "Display name for this machine (e.g. 书房 Windows)")
	var wsFlags multiFlag
	fs.Var(&wsFlags, "workspace", "Workspace directory to expose (repeatable, format: Path or id=Path)")
	_ = fs.Parse(args)

	var workspaces []runner.WorkspaceConfig
	for _, raw := range wsFlags {
		ws, err := parseWorkspaceSpec(raw)
		if err != nil {
			log.Fatalf("invalid workspace %q: %v", raw, err)
		}
		workspaces = append(workspaces, ws)
	}

	cfg, err := runner.PairWithHubs(hubFlags, *code, *name, workspaces)
	if err != nil {
		log.Fatalf("[baton-runner] pair failed: %v", err)
	}
	if err := runner.SaveConfig(*cfgPath, cfg); err != nil {
		log.Fatalf("[baton-runner] save config failed: %v", err)
	}
	fmt.Printf("Paired successfully!\n  Node ID: %s\n  Name:    %s\n  Hubs:    %s\n  Config:  %s\n\nStart runner with:\n  baton-runner run --config %q\n",
		cfg.NodeID, cfg.Name, strings.Join(cfg.CandidateHubURLs(), " -> "), *cfgPath, *cfgPath)
}

func cmdSetHubs(args []string) {
	fs := flag.NewFlagSet("set-hubs", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	var hubFlags multiFlag
	fs.Var(&hubFlags, "hub", "Hub URL in priority order (repeatable: LAN first, then cloud relay)")
	_ = fs.Parse(args)

	if len(hubFlags) == 0 {
		log.Fatal("at least one --hub URL is required")
	}
	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	var cleaned []string
	for _, u := range hubFlags {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u != "" {
			cleaned = append(cleaned, u)
		}
	}
	cfg.HubURL = cleaned[0]
	cfg.HubURLs = cleaned
	if err := runner.SaveConfig(*cfgPath, cfg); err != nil {
		log.Fatalf("save config: %v", err)
	}
	fmt.Printf("Updated Hub failover chain: %s\n", strings.Join(cfg.CandidateHubURLs(), " -> "))
}

func cmdAddWorkspace(args []string) {
	fs := flag.NewFlagSet("add-workspace", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	id := fs.String("id", "", "Workspace ID (slug)")
	label := fs.String("label", "", "Display label in IM")
	dir := fs.String("path", "", "Absolute local directory path")
	readOnly := fs.Bool("readonly", false, "Mark workspace read-only")
	_ = fs.Parse(args)

	if *dir == "" {
		log.Fatal("--path is required")
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatal(err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		log.Fatalf("directory does not exist: %s", abs)
	}
	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	wsID := *id
	if wsID == "" {
		wsID = strings.ToLower(strings.ReplaceAll(filepath.Base(abs), " ", "-"))
	}
	wsLabel := *label
	if wsLabel == "" {
		wsLabel = filepath.Base(abs)
	}
	updated := false
	for i := range cfg.Workspaces {
		if cfg.Workspaces[i].ID == wsID {
			cfg.Workspaces[i].Label = wsLabel
			cfg.Workspaces[i].Path = abs
			cfg.Workspaces[i].ReadOnly = *readOnly
			updated = true
		}
	}
	if !updated {
		cfg.Workspaces = append(cfg.Workspaces, runner.WorkspaceConfig{
			ID: wsID, Label: wsLabel, Path: abs, ReadOnly: *readOnly,
		})
	}
	if err := runner.SaveConfig(*cfgPath, cfg); err != nil {
		log.Fatalf("save config: %v", err)
	}
	fmt.Printf("Saved workspace %s (%s) -> %s\n", wsID, wsLabel, abs)
}

func cmdAddRoot(args []string) {
	fs := flag.NewFlagSet("add-root", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	dir := fs.String("path", "", "Parent code directory to auto-scan (e.g. E:\\Coding)")
	_ = fs.Parse(args)

	if *dir == "" {
		log.Fatal("--path is required")
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatal(err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		log.Fatalf("directory does not exist: %s", abs)
	}
	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	for _, r := range cfg.WorkspaceRoots {
		if strings.EqualFold(r, abs) {
			fmt.Printf("Root already configured: %s\n", abs)
			return
		}
	}
	cfg.WorkspaceRoots = append(cfg.WorkspaceRoots, abs)
	if err := runner.SaveConfig(*cfgPath, cfg); err != nil {
		log.Fatalf("save config: %v", err)
	}
	fmt.Printf("Added auto-scan root: %s (%d effective workspaces)\n", abs, len(cfg.EffectiveWorkspaces()))
}

func pickReachableHub(cfg *runner.Config) string {
	client := &http.Client{Timeout: 4 * time.Second}
	cands := cfg.CandidateHubURLs()
	for _, u := range cands {
		resp, err := client.Get(u + "/v1/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return u
			}
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return strings.TrimRight(cfg.HubURL, "/")
}

func cmdNotify(args []string) {
	fs := flag.NewFlagSet("notify", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	listOnly := fs.Bool("list", false, "List rooms/bindings available for this runner")
	roomID := fs.String("room", "", "Target room ID (required unless --binding or --list)")
	bindingID := fs.String("binding", "", "Target binding ID (optional)")
	botID := fs.String("bot", "", "Bot ID bound in room (optional)")
	senderName := fs.String("name", "", "Custom display sender name (optional)")
	kind := fs.String("kind", "", "Message kind (text|status|delivery|file)")
	var fileFlags multiFlag
	fs.Var(&fileFlags, "file", "Local file or image path to upload and attach (repeatable)")
	_ = fs.Parse(args)

	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	hubURL := pickReachableHub(cfg)
	client := &http.Client{Timeout: 60 * time.Second}

	if *listOnly {
		req, _ := http.NewRequest(http.MethodGet, hubURL+"/v1/bot/bindings", nil)
		req.Header.Set("Authorization", "Bearer "+cfg.NodeToken)
		resp, err := client.Do(req)
		if err != nil {
			log.Fatalf("query bindings failed: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			log.Fatalf("query bindings HTTP %d: %s", resp.StatusCode, string(raw))
		}
		var out struct {
			NodeName string `json:"node_name"`
			Bindings []struct {
				BindingID      string `json:"binding_id"`
				RoomID         string `json:"room_id"`
				RoomName       string `json:"room_name"`
				BotID          string `json:"bot_id"`
				BotName        string `json:"bot_name"`
				WorkspaceLabel string `json:"workspace_label"`
			} `json:"bindings"`
		}
		_ = json.Unmarshal(raw, &out)
		fmt.Printf("Node %s bindings via %s:\n", out.NodeName, hubURL)
		for _, b := range out.Bindings {
			fmt.Printf("  room=%-18s binding=%-18s bot=%-14s (%s · %s)\n", b.RoomID, b.BindingID, b.BotID, b.RoomName, b.BotName)
		}
		return
	}

	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" && len(fileFlags) == 0 {
		log.Fatal("message text or --file is required (or pass --list to see available rooms)")
	}
	if *roomID == "" && *bindingID == "" {
		log.Fatal("--room or --binding is required (run `baton-runner notify --list` to inspect)")
	}

	// If files are attached and only bindingID was provided, resolve roomID first
	targetRoom := *roomID
	if len(fileFlags) > 0 && targetRoom == "" {
		req, _ := http.NewRequest(http.MethodGet, hubURL+"/v1/bot/bindings", nil)
		req.Header.Set("Authorization", "Bearer "+cfg.NodeToken)
		if resp, err := client.Do(req); err == nil {
			var out struct {
				Bindings []struct {
					BindingID string `json:"binding_id"`
					RoomID    string `json:"room_id"`
				} `json:"bindings"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
			for _, b := range out.Bindings {
				if b.BindingID == *bindingID {
					targetRoom = b.RoomID
					break
				}
			}
		}
	}

	var attachmentIDs []string
	for _, fpath := range fileFlags {
		data, err := os.ReadFile(fpath)
		if err != nil {
			log.Fatalf("read attachment %s: %v", fpath, err)
		}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, err := mw.CreateFormFile("file", filepath.Base(fpath))
		if err != nil {
			log.Fatalf("create multipart: %v", err)
		}
		_, _ = fw.Write(data)
		_ = mw.Close()

		upReq, _ := http.NewRequest(http.MethodPost, hubURL+"/v1/rooms/"+targetRoom+"/attachments", &body)
		upReq.Header.Set("Content-Type", mw.FormDataContentType())
		upReq.Header.Set("X-Node-Token", cfg.NodeToken)
		upResp, err := client.Do(upReq)
		if err != nil {
			log.Fatalf("upload %s failed: %v", fpath, err)
		}
		var att protocol.Attachment
		if upResp.StatusCode != http.StatusCreated {
			raw, _ := io.ReadAll(upResp.Body)
			upResp.Body.Close()
			log.Fatalf("upload %s HTTP %d: %s", fpath, upResp.StatusCode, string(raw))
		}
		_ = json.NewDecoder(upResp.Body).Decode(&att)
		upResp.Body.Close()
		attachmentIDs = append(attachmentIDs, att.ID)
	}

	payload, _ := json.Marshal(map[string]any{
		"binding_id":     *bindingID,
		"room_id":        targetRoom,
		"bot_id":         *botID,
		"sender_name":    *senderName,
		"kind":           *kind,
		"text":           text,
		"attachment_ids": attachmentIDs,
	})
	req, _ := http.NewRequest(http.MethodPost, hubURL+"/v1/bot/messages", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+cfg.NodeToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Fatalf("send failed: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		log.Fatalf("send HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var msg protocol.Message
	_ = json.Unmarshal(raw, &msg)
	fmt.Printf("Sent proactive message %s (seq=%d) to room %s via %s\n", msg.ID, msg.Seq, msg.RoomID, hubURL)
}

func cmdDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	_ = fs.Parse(args)

	var overrides map[string]string
	botsDir := filepath.Join(runner.DefaultConfigDir(), "bots")
	if cfg, err := runner.LoadConfig(*cfgPath); err == nil {
		overrides = cfg.ToolOverrides
		botsDir = cfg.BotsDir
		fmt.Printf("Config: %s\nNode:   %s (%s)\nHubs:   %s\n", *cfgPath, cfg.Name, cfg.NodeID, strings.Join(cfg.CandidateHubURLs(), " -> "))
		fmt.Println("Workspaces:")
		for _, w := range cfg.Workspaces {
			fmt.Printf("  - %-16s %-16s %s\n", w.ID, w.Label, w.Path)
		}
	} else {
		fmt.Printf("Config: not paired yet (%s)\n", *cfgPath)
	}

	fmt.Println("Detected CLI Tools:")
	for _, actor := range []string{"codex", "dsh", "antigravity"} {
		p := adapters.FindTool(actor, overrides[actor])
		if p == "" {
			p = "(not found)"
		}
		fmt.Printf("  - %-12s %s\n", actor, p)
	}
	lb := bots.FindLongbridgeCLI()
	if lb == "" {
		lb = "(not found)"
	}
	fmt.Printf("  - %-12s %s\n", "longbridge", lb)

	plugins := bots.LoadPlugins(botsDir)
	fmt.Printf("Custom bot.yaml plugins (%s): %d\n", botsDir, len(plugins))
	for _, p := range plugins {
		fmt.Printf("  - %-16s %s (%v)\n", p.ID, p.Name, p.Command)
	}
}

func cmdRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	_ = fs.Parse(args)

	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("[baton-runner] cannot load %s: %v\nRun `baton-runner pair --hub <URL> --code <CODE> --name <NAME>` first.", *cfgPath, err)
	}

	r, err := runner.New(cfg)
	if err != nil {
		log.Fatalf("[baton-runner] init failed: %v", err)
	}
	r.SetConfigPath(*cfgPath)
	defer r.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	log.Printf("[baton-runner] starting %s (%s) -> %s", cfg.Name, cfg.NodeID, strings.Join(cfg.CandidateHubURLs(), " -> "))
	if err := r.Run(ctx); err != nil && err != context.Canceled {
		log.Fatalf("[baton-runner] exited: %v", err)
	}
}
