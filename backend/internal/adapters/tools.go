package adapters

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type ToolStatus struct {
	Actor     string
	Name      string
	Path      string
	Available bool
	Note      string
}

var AgentNames = map[string]string{
	"codex":       "Codex",
	"dsh":         "DSH",
	"antigravity": "Antigravity",
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func FindTool(actor, configured string) string {
	if configured != "" {
		if fileExists(configured) {
			return configured
		}
	}
	if env := os.Getenv("BATON_" + strings.ToUpper(actor)); fileExists(env) {
		return env
	}
	if env := os.Getenv("PERSONALIM_" + strings.ToUpper(actor)); fileExists(env) {
		return env
	}

	binName := map[string]string{
		"codex":       "codex",
		"dsh":         "dsh",
		"antigravity": "agy",
	}[actor]

	if p, err := exec.LookPath(binName); err == nil {
		if runtime.GOOS != "windows" || hasWinExecExt(p) {
			return p
		}
	}

	home, _ := os.UserHomeDir()
	localAppData := os.Getenv("LOCALAPPDATA")

	if runtime.GOOS == "windows" {
		var candidates []string
		switch actor {
		case "antigravity":
			candidates = append(candidates,
				filepath.Join(localAppData, "Baton", "tools", "antigravity", "agy.exe"),
				filepath.Join(localAppData, "PersonalIM", "tools", "antigravity", "agy.exe"),
				filepath.Join(localAppData, "agy", "bin", "agy.exe"),
				filepath.Join(home, ".local", "bin", "agy.exe"),
			)
		case "codex":
			candidates = append(candidates, filepath.Join(localAppData, "Microsoft", "WindowsApps", "codex.exe"))
			cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
				"(Get-AppxPackage -Name OpenAI.Codex | Select-Object -First 1).InstallLocation")
			configureHiddenProc(cmd)
			if out, err := cmd.Output(); err == nil {
				loc := strings.TrimSpace(string(out))
				if loc != "" {
					candidates = append(candidates, filepath.Join(loc, "app", "resources", "codex.exe"))
				}
			}
		case "dsh":
			candidates = append(candidates,
				filepath.Join(localAppData, "Programs", "DeepSeek Harness", "DeepSeek Harness.exe"),
			)
			// Check Windows Uninstall registry for DeepSeek Harness
			cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
				`Get-ItemProperty HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*, HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\* -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -like '*DeepSeek Harness*' } | Select-Object -First 1 -ExpandProperty InstallLocation`)
			configureHiddenProc(cmd)
			if out, err := cmd.Output(); err == nil {
				loc := strings.TrimSpace(string(out))
				if loc != "" {
					candidates = append(candidates, filepath.Join(loc, "DeepSeek Harness.exe"))
				}
			}
		}
		for _, c := range candidates {
			if fileExists(c) {
				return c
			}
		}
	} else {
		// macOS / Linux common locations
		var candidates []string
		switch actor {
		case "antigravity":
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", "agy"),
				"/usr/local/bin/agy",
				"/opt/homebrew/bin/agy",
			)
		case "codex":
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", "codex"),
				"/usr/local/bin/codex",
				"/opt/homebrew/bin/codex",
			)
		case "dsh":
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", "dsh"),
				"/usr/local/bin/dsh",
				"/opt/homebrew/bin/dsh",
			)
		}
		for _, c := range candidates {
			if fileExists(c) {
				return c
			}
		}
	}

	return ""
}

func hasWinExecExt(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".exe" || ext == ".cmd" || ext == ".bat"
}

func LaunchSpec(actor, configured string) ([]string, []string, error) {
	file := FindTool(actor, configured)
	if file == "" {
		return nil, nil, fmt.Errorf("未在本机找到 %s 命令行入口，请在 Runner 配置中指定路径", AgentNames[actor])
	}
	env := os.Environ()
	args := map[string][]string{
		"codex":       {"app-server"},
		"dsh":         {"--profile", "acp"},
		"antigravity": {"acp"},
	}[actor]

	if runtime.GOOS == "windows" && actor == "dsh" {
		desktop := ""
		if strings.EqualFold(filepath.Base(file), "DeepSeek Harness.exe") {
			desktop = file
		} else {
			dir := filepath.Dir(file)
			for i := 0; i < 4; i++ {
				cand := filepath.Join(dir, "DeepSeek Harness.exe")
				if fileExists(cand) {
					desktop = cand
					break
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
		}
		if desktop != "" {
			script := filepath.Join(filepath.Dir(desktop), "resources", "app.asar", "dsh", "node_modules", "@deepseek-ai", "dsh-desktop-host", "lib", "cli.js")
			env = append(env, "ELECTRON_RUN_AS_NODE=1")
			cmd := append([]string{desktop, "--expose-internals", script}, args...)
			return cmd, env, nil
		}
	}

	cmd := append([]string{file}, args...)
	return cmd, env, nil
}
