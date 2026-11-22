package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ZynexLab/Baton/backend/internal/adapters"
	"github.com/ZynexLab/Baton/backend/internal/bots"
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
	case "add-workspace":
		cmdAddWorkspace(args)
	case "doctor":
		cmdDoctor(args)
	case "run":
		cmdRun(args)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\nUsage: baton-runner [run|pair|add-workspace|doctor]\n", sub)
		os.Exit(1)
	}
}

func parseWorkspaceSpec(raw string) (runner.WorkspaceConfig, error) {
	// Format: id=Label:Path  OR  Label=Path  OR  Path
	if idx := strings.Index(raw, "="); idx > 0 {
		left := strings.TrimSpace(raw[:idx])
		right := strings.TrimSpace(raw[idx+1:])
		if cIdx := strings.Index(right, ":"); cIdx > 0 && !(len(right) > 2 && right[1] == ':') {
			// id=Label:Path (be careful not to split Windows drive letter C:\)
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
	hubURL := fs.String("hub", "", "Baton Hub URL (e.g. http://192.168.1.10:8870 or https://im.example.com)")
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

	cfg, err := runner.PairWithHub(*hubURL, *code, *name, workspaces)
	if err != nil {
		log.Fatalf("[baton-runner] pair failed: %v", err)
	}
	if err := runner.SaveConfig(*cfgPath, cfg); err != nil {
		log.Fatalf("[baton-runner] save config failed: %v", err)
	}
	fmt.Printf("Paired successfully!\n  Node ID: %s\n  Name:    %s\n  Config:  %s\n\nStart runner with:\n  baton-runner run --config %q\n",
		cfg.NodeID, cfg.Name, *cfgPath, *cfgPath)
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

func cmdDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", runner.DefaultConfigPath(), "Path to runner.yaml")
	_ = fs.Parse(args)

	var overrides map[string]string
	botsDir := filepath.Join(runner.DefaultConfigDir(), "bots")
	if cfg, err := runner.LoadConfig(*cfgPath); err == nil {
		overrides = cfg.ToolOverrides
		botsDir = cfg.BotsDir
		fmt.Printf("Config: %s\nNode:   %s (%s)\nHub:    %s\n", *cfgPath, cfg.Name, cfg.NodeID, cfg.HubURL)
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
	defer r.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	log.Printf("[baton-runner] starting %s (%s) -> %s", cfg.Name, cfg.NodeID, cfg.HubURL)
	if err := r.Run(ctx); err != nil && err != context.Canceled {
		log.Fatalf("[baton-runner] exited: %v", err)
	}
}
