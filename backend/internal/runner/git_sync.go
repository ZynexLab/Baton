package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/gitea"
)

type GitPushOutcome struct {
	RepoName  string
	Branch    string
	CommitSHA string
	HTMLURL   string
	Skipped   bool
	Note      string
}

func isGitRepo(dir string) bool {
	if dir == "" {
		return false
	}
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return strings.TrimSpace(stdout.String()), fmt.Errorf("git %s: %s (%w)", strings.Join(args, " "), msg, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func runGitAuth(ctx context.Context, dir, token string, args ...string) (string, error) {
	// Pass Gitea token via transient git -c extraHeader so credentials are NEVER written to .git/config!
	full := append([]string{"-c", "http.extraHeader=Authorization: token " + token}, args...)
	return runGit(ctx, dir, full...)
}

func isSecretPath(rel string) bool {
	low := strings.ToLower(filepath.ToSlash(strings.TrimSpace(rel)))
	base := filepath.Base(low)
	if base == ".env" || strings.HasPrefix(base, ".env.") && !strings.HasSuffix(base, ".example") {
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	if strings.Contains(base, "id_rsa") || strings.Contains(base, "id_ed25519") || strings.Contains(base, "credentials") {
		return true
	}
	return false
}

func inferRepoName(wsPath, fallbackID string) string {
	if fallbackID != "" && fallbackID != "im" {
		return gitea.SafeRepoSlug(fallbackID)
	}
	base := filepath.Base(wsPath)
	if base != "" && base != "." && base != string(filepath.Separator) {
		return gitea.SafeRepoSlug(base)
	}
	return gitea.SafeRepoSlug(fallbackID)
}

func ensureBatonRemote(ctx context.Context, wsPath, cloneURL string) error {
	cur, err := runGit(ctx, wsPath, "remote", "get-url", "baton")
	if err != nil {
		_, err = runGit(ctx, wsPath, "remote", "add", "baton", cloneURL)
		return err
	}
	if strings.TrimSpace(cur) != cloneURL {
		_, err = runGit(ctx, wsPath, "remote", "set-url", "baton", cloneURL)
		return err
	}
	return nil
}

func stashIfDirty(ctx context.Context, wsPath, reason string) (bool, error) {
	st, err := runGit(ctx, wsPath, "status", "--porcelain")
	if err != nil || st == "" {
		return false, err
	}
	_, err = runGit(ctx, wsPath, "stash", "push", "-u", "-m", "baton-auto-stash: "+reason)
	return err == nil, err
}

// PreSyncBranch fetches an existing task handoff branch from private Gitea into the local workspace
// before running an Agent, auto-stashing any dirty user work to avoid data loss.
func PreSyncBranch(ctx context.Context, wsPath, giteaURL, token, owner, repoName, branch string) (string, error) {
	if !isGitRepo(wsPath) || giteaURL == "" || token == "" || branch == "" {
		return "", nil
	}
	repoName = gitea.SafeRepoSlug(repoName)
	cloneURL := fmt.Sprintf("%s/%s/%s.git", strings.TrimRight(giteaURL, "/"), owner, repoName)
	if err := ensureBatonRemote(ctx, wsPath, cloneURL); err != nil {
		return "", err
	}
	stashed, err := stashIfDirty(ctx, wsPath, "before pre-sync "+branch)
	if err != nil {
		return "", err
	}
	if _, err := runGitAuth(ctx, wsPath, token, "fetch", "baton", branch); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, wsPath, "checkout", "-B", branch, "FETCH_HEAD"); err != nil {
		return "", err
	}
	note := fmt.Sprintf("已从私有 Gitea 拉取接力分支 `%s`", branch)
	if stashed {
		note += "（原未提交改动已自动 stash 保护）"
	}
	return note, nil
}

// PostSyncPush safely commits Agent workspace modifications onto an isolated `baton/<task_id>` branch
// (never touching main!) and pushes it to the private Gitea server.
func PostSyncPush(ctx context.Context, wsPath, giteaURL, token, owner, repoName, branch, commitMsg string, autoCreate bool) (*GitPushOutcome, error) {
	if !isGitRepo(wsPath) {
		return &GitPushOutcome{Skipped: true, Note: "当前工作区非 Git 仓库，跳过代码分支同步"}, nil
	}
	if giteaURL == "" || token == "" {
		return &GitPushOutcome{Skipped: true}, nil
	}
	client := gitea.NewClient(giteaURL, token)
	if owner == "" {
		u, err := client.VerifyToken(ctx)
		if err != nil {
			return nil, err
		}
		owner = u.Login
	}
	repoName = gitea.SafeRepoSlug(repoName)
	if autoCreate {
		if _, err := client.EnsurePrivateRepo(ctx, owner, repoName, "Auto-synced by Baton cross-device workbench"); err != nil {
			return nil, err
		}
	}

	cloneURL := fmt.Sprintf("%s/%s/%s.git", strings.TrimRight(giteaURL, "/"), owner, repoName)
	if err := ensureBatonRemote(ctx, wsPath, cloneURL); err != nil {
		return nil, err
	}

	status, err := runGit(ctx, wsPath, "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(status) == "" {
		// Nothing modified; if already on the target branch, still push current HEAD so other devices can pull
		sha, _ := runGit(ctx, wsPath, "rev-parse", "--short", "HEAD")
		return &GitPushOutcome{Skipped: true, RepoName: repoName, Branch: branch, CommitSHA: sha, Note: "无新增代码变更"}, nil
	}

	// Switch/create isolated baton task branch WITHOUT altering main
	curBranch, _ := runGit(ctx, wsPath, "rev-parse", "--abbrev-ref", "HEAD")
	if curBranch != branch {
		if _, err := runGit(ctx, wsPath, "checkout", "-B", branch); err != nil {
			return nil, err
		}
	}

	// Stage changes, then explicitly unstage any sensitive files (.env, private keys, credentials)
	if _, err := runGit(ctx, wsPath, "add", "-A"); err != nil {
		return nil, err
	}
	stagedRaw, _ := runGit(ctx, wsPath, "diff", "--cached", "--name-only")
	stagedCount := 0
	for _, line := range strings.Split(stagedRaw, "\n") {
		f := strings.TrimSpace(line)
		if f == "" {
			continue
		}
		if isSecretPath(f) {
			_, _ = runGit(ctx, wsPath, "reset", "HEAD", "--", f)
			continue
		}
		stagedCount++
	}
	if stagedCount == 0 {
		return &GitPushOutcome{Skipped: true, RepoName: repoName, Branch: branch, Note: "变更均为敏感/忽略文件，已跳过提交"}, nil
	}

	// Ensure git author identity exists for automated commits
	if _, err := runGit(ctx, wsPath, "-c", "user.name=Baton Runner", "-c", "user.email=baton@local", "commit", "-m", commitMsg); err != nil {
		return nil, err
	}

	sha, _ := runGit(ctx, wsPath, "rev-parse", "--short", "HEAD")
	if _, err := runGitAuth(ctx, wsPath, token, "push", "-u", "baton", "HEAD:refs/heads/"+branch); err != nil {
		// Retry with force-with-lease for isolated baton/* task branch if re-attempted
		if strings.HasPrefix(branch, "baton/") {
			if _, err2 := runGitAuth(ctx, wsPath, token, "push", "--force-with-lease", "baton", "HEAD:refs/heads/"+branch); err2 != nil {
				return nil, err2
			}
		} else {
			return nil, err
		}
	}

	htmlURL := fmt.Sprintf("%s/%s/%s/src/branch/%s", strings.TrimRight(giteaURL, "/"), owner, repoName, branch)
	return &GitPushOutcome{
		RepoName:  repoName,
		Branch:    branch,
		CommitSHA: sha,
		HTMLURL:   htmlURL,
	}, nil
}

// SyncFromGitea pulls a pushed Baton branch from NAS Gitea into a target machine's workspace.
func SyncFromGitea(ctx context.Context, wsPath, giteaURL, token, owner, repoName, branch string) (commitSHA, summary string, err error) {
	if wsPath == "" {
		return "", "", errors.New("目标设备上未找到匹配的项目工作区")
	}
	if !isGitRepo(wsPath) {
		return "", "", fmt.Errorf("目录 %s 不是 Git 仓库，无法拉取分支", wsPath)
	}
	repoName = gitea.SafeRepoSlug(repoName)
	cloneURL := fmt.Sprintf("%s/%s/%s.git", strings.TrimRight(giteaURL, "/"), owner, repoName)
	if err := ensureBatonRemote(ctx, wsPath, cloneURL); err != nil {
		return "", "", err
	}
	stashed, err := stashIfDirty(ctx, wsPath, "sync "+branch)
	if err != nil {
		return "", "", err
	}
	if _, err := runGitAuth(ctx, wsPath, token, "fetch", "baton", branch); err != nil {
		return "", "", err
	}
	if _, err := runGit(ctx, wsPath, "checkout", "-B", branch, "FETCH_HEAD"); err != nil {
		return "", "", err
	}
	sha, _ := runGit(ctx, wsPath, "rev-parse", "--short", "HEAD")
	stat, _ := runGit(ctx, wsPath, "log", "-1", "--pretty=format:%s")
	sum := fmt.Sprintf("已切换至分支 `%s` (`%s`)：%s", branch, sha, stat)
	if stashed {
		sum += "\n> 注：同步前本机原有未提交改动已自动通过 `git stash` 保留，随时可用 `git stash pop` 恢复。"
	}
	return sha, sum, nil
}

// CloneBranchFromGitea clones a private Gitea repo branch into destDir (without storing credentials in .git/config).
func CloneBranchFromGitea(ctx context.Context, destDir, giteaURL, token, owner, repoName, branch string) (commitSHA, summary string, err error) {
	if _, statErr := os.Stat(destDir); statErr == nil {
		return "", "", fmt.Errorf("目标路径 %s 已存在", destDir)
	}
	repoName = gitea.SafeRepoSlug(repoName)
	cloneURL := fmt.Sprintf("%s/%s/%s.git", strings.TrimRight(giteaURL, "/"), owner, repoName)
	parent := filepath.Dir(destDir)
	if _, err := runGitAuth(ctx, parent, token, "clone", "--origin", "baton", "-b", branch, cloneURL, destDir); err != nil {
		return "", "", err
	}
	sha, _ := runGit(ctx, destDir, "rev-parse", "--short", "HEAD")
	stat, _ := runGit(ctx, destDir, "log", "-1", "--pretty=format:%s")
	sum := fmt.Sprintf("已自动克隆至 `%s` 并检出分支 `%s` (`%s`)：%s", destDir, branch, sha, stat)
	return sha, sum, nil
}
