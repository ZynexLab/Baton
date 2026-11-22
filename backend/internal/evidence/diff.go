package evidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

var excludedDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "node_modules": true,
	".venv": true, "venv": true, "__pycache__": true, ".pytest_cache": true,
	".next": true, "target": true, "obj": true, ".idea": true, ".vs": true,
	"dist": true,
}

var privateFiles = map[string]bool{
	".npmrc": true, ".pypirc": true, ".netrc": true,
	"credentials.json": true, "id_rsa": true, "id_ed25519": true,
}

var privateExts = map[string]bool{
	".key": true, ".pem": true, ".pfx": true, ".p12": true,
}

type FileRecord struct {
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Text   string `json:"text,omitempty"`
	HasTxt bool   `json:"has_txt,omitempty"`
}

type Snapshot struct {
	Files   map[string]FileRecord `json:"files"`
	Skipped []string              `json:"skipped,omitempty"`
}

func eligible(rel string) bool {
	slash := filepath.ToSlash(rel)
	parts := strings.Split(slash, "/")
	for _, p := range parts {
		if p == ".git" {
			return false
		}
	}
	base := strings.ToLower(filepath.Base(rel))
	if privateFiles[base] || strings.HasPrefix(base, ".env") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	return !privateExts[ext]
}

func listWorkspaceFiles(root string) []string {
	cmd := exec.Command("git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", ".")
	if out, err := cmd.Output(); err == nil {
		seen := make(map[string]bool)
		var res []string
		for _, chunk := range bytes.Split(out, []byte{0}) {
			if len(chunk) == 0 {
				continue
			}
			rel := filepath.Clean(string(chunk))
			if !seen[rel] {
				seen[rel] = true
				res = append(res, rel)
			}
		}
		sort.Strings(res)
		return res
	}

	var res []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if excludedDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err == nil {
			res = append(res, rel)
		}
		return nil
	})
	sort.Strings(res)
	return res
}

func Capture(workspace string) (*Snapshot, error) {
	root, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err == nil {
		root = rootReal
	}

	snap := &Snapshot{Files: make(map[string]FileRecord)}
	budget := int64(12 * 1024 * 1024)

	for _, rel := range listWorkspaceFiles(root) {
		if !eligible(rel) {
			continue
		}
		full := filepath.Join(root, rel)
		linfo, err := os.Lstat(full)
		if err != nil {
			snap.Skipped = append(snap.Skipped, filepath.ToSlash(rel))
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			continue
		}
		resolved, err := filepath.EvalSymlinks(full)
		if err == nil {
			if r, err := filepath.Rel(root, resolved); err != nil || strings.HasPrefix(r, "..") {
				continue
			}
		}

		key := filepath.ToSlash(rel)
		if linfo.Size() > 32*1024*1024 {
			snap.Files[key] = FileRecord{
				Size:  linfo.Size(),
				Mtime: linfo.ModTime().UnixNano(),
			}
			continue
		}

		f, err := os.Open(full)
		if err != nil {
			snap.Skipped = append(snap.Skipped, key)
			continue
		}
		h := sha256.New()
		keep := linfo.Size() <= 256*1024 && linfo.Size() <= budget
		var buf bytes.Buffer
		var w io.Writer = h
		if keep {
			w = io.MultiWriter(h, &buf)
		}
		_, copyErr := io.Copy(w, f)
		_ = f.Close()
		if copyErr != nil {
			snap.Skipped = append(snap.Skipped, key)
			continue
		}

		rec := FileRecord{
			Size:   linfo.Size(),
			SHA256: hex.EncodeToString(h.Sum(nil)),
		}
		if keep {
			raw := buf.Bytes()
			if !bytes.ContainsRune(raw, 0) && utf8.Valid(raw) {
				rec.Text = string(raw)
				rec.HasTxt = true
				budget -= int64(len(raw))
			}
		}
		snap.Files[key] = rec
	}
	return snap, nil
}

type DiffResult struct {
	UnifiedDiff  string
	ChangedFiles int
	Summary      string
}

func ComputeDelta(before, after *Snapshot) DiffResult {
	all := make(map[string]bool)
	for k := range before.Files {
		all[k] = true
	}
	for k := range after.Files {
		all[k] = true
	}
	names := make([]string, 0, len(all))
	for k := range all {
		names = append(names, k)
	}
	sort.Strings(names)

	var out strings.Builder
	var changedList []string

	for _, name := range names {
		oldRec, hasOld := before.Files[name]
		newRec, hasNew := after.Files[name]
		if hasOld && hasNew {
			if oldRec.SHA256 != "" && newRec.SHA256 != "" && oldRec.SHA256 == newRec.SHA256 {
				continue
			}
			if oldRec.SHA256 == "" && newRec.SHA256 == "" && oldRec.Size == newRec.Size && oldRec.Mtime == newRec.Mtime {
				continue
			}
		}
		changedList = append(changedList, name)

		fmt.Fprintf(&out, "diff --git a/%s b/%s\n", name, name)
		oldIsText := !hasOld || oldRec.HasTxt
		newIsText := !hasNew || newRec.HasTxt
		if oldIsText && newIsText {
			oldName := "a/" + name
			if !hasOld {
				oldName = "/dev/null"
			}
			newName := "b/" + name
			if !hasNew {
				newName = "/dev/null"
			}
			writeUnifiedDiff(&out, oldName, newName, oldRec.Text, newRec.Text)
		} else {
			if hasOld {
				fmt.Fprintf(&out, "before: %d bytes; sha256=%s\n", oldRec.Size, oldRec.SHA256)
			}
			if hasNew {
				fmt.Fprintf(&out, "after: %d bytes; sha256=%s\n", newRec.Size, newRec.SHA256)
			}
		}
		out.WriteString("\n")
	}

	if len(changedList) == 0 {
		out.WriteString("未在工作区记录范围内发现文件改动。\n")
	}

	summary := "无文件改动"
	if len(changedList) > 0 {
		preview := changedList
		if len(preview) > 5 {
			preview = preview[:5]
		}
		summary = fmt.Sprintf("改动 %d 个文件: %s", len(changedList), strings.Join(preview, ", "))
		if len(changedList) > 5 {
			summary += fmt.Sprintf(" 等")
		}
	}

	return DiffResult{
		UnifiedDiff:  out.String(),
		ChangedFiles: len(changedList),
		Summary:      summary,
	}
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// computeOps uses LCS for reasonably sized files and falls back to whole-file replace for very large files.
func computeOps(a, b []string) []diffOp {
	if len(a)*len(b) > 2_000_000 {
		ops := make([]diffOp, 0, len(a)+len(b))
		for _, l := range a {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range b {
			ops = append(ops, diffOp{'+', l})
		}
		return ops
	}

	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{'-', a[i]})
			i++
		} else {
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

func writeUnifiedDiff(out *strings.Builder, oldName, newName, oldText, newText string) {
	a := splitLines(strings.ReplaceAll(oldText, "\r\n", "\n"))
	b := splitLines(strings.ReplaceAll(newText, "\r\n", "\n"))
	ops := computeOps(a, b)

	fmt.Fprintf(out, "--- %s\n+++ %s\n", oldName, newName)

	const ctxLines = 3
	type changeRange struct{ start, end int }
	var ranges []changeRange
	for idx, op := range ops {
		if op.kind != ' ' {
			s := idx - ctxLines
			if s < 0 {
				s = 0
			}
			e := idx + ctxLines + 1
			if e > len(ops) {
				e = len(ops)
			}
			if len(ranges) > 0 && s <= ranges[len(ranges)-1].end {
				ranges[len(ranges)-1].end = e
			} else {
				ranges = append(ranges, changeRange{s, e})
			}
		}
	}

	for _, r := range ranges {
		oldStart, newStart := 1, 1
		for k := 0; k < r.start; k++ {
			if ops[k].kind != '+' {
				oldStart++
			}
			if ops[k].kind != '-' {
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for k := r.start; k < r.end; k++ {
			if ops[k].kind != '+' {
				oldCount++
			}
			if ops[k].kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := r.start; k < r.end; k++ {
			fmt.Fprintf(out, "%c%s\n", ops[k].kind, ops[k].line)
		}
	}
}
