package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	settingsIgnoreMarker  = "# Lumen workspace settings (auto-added)"
	settingsIgnorePattern = "/settings.json"
)

// ensureWorkspaceSettingsIgnored makes the per-workspace settings.json invisible
// to Git. settings.json contains personal state (theme, tool paths, recent
// files), so it should not be committed.
//
// The helper is deliberately conservative:
//   - only runs inside a Git work tree (check-ignore succeeds/fails cleanly);
//   - never ignores a tracked settings.json;
//   - respects any existing ignore rule (including *.json / global excludes);
//   - appends a marked root-only pattern and never rewrites existing content;
//   - skips if the marker is present, so removing the pattern manually is not
//     fought on every launch.
func ensureWorkspaceSettingsIgnored(root string) (changed bool, note string) {
	root = strings.TrimSpace(root)
	if root == "" {
		return false, ""
	}
	if _, err := exec.LookPath("git"); err != nil {
		return false, ""
	}

	// A tracked file cannot be ignored; silently leave that decision alone.
	if runGitQuiet(root, "ls-files", "--error-unmatch", "--", "settings.json") == nil {
		return false, ""
	}
	// check-ignore exits 0 when already ignored, 1 when not ignored and 128
	// when root is not a work tree (or git failed); only act on the clear "not
	// ignored" case.
	err := runGitQuiet(root, "check-ignore", "-q", "--", "settings.json")
	if err == nil {
		return false, ""
	}
	if !gitExitCode(err, 1) {
		return false, ""
	}

	path := filepath.Join(root, ".gitignore")
	data, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return false, "无法读取 .gitignore: " + readErr.Error()
	}
	if bytes.Contains(data, []byte("Lumen workspace settings")) {
		// The user may have removed just the pattern; respect that edit.
		return false, ""
	}

	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}
	prefix := ""
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		prefix = nl
	}
	block := prefix + settingsIgnoreMarker + nl + settingsIgnorePattern + nl

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return false, "无法更新 .gitignore: " + err.Error()
	}
	if _, err := f.WriteString(block); err != nil {
		_ = f.Close()
		return false, "无法更新 .gitignore: " + err.Error()
	}
	if err := f.Close(); err != nil {
		return false, "无法更新 .gitignore: " + err.Error()
	}
	return true, "已将 settings.json 加入 .gitignore"
}

func runGitQuiet(root string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	hideToolWindow(cmd)
	return cmd.Run()
}

func gitExitCode(err error, code int) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode() == code
	}
	return false
}

// ignoreWorkspaceSettings is the command-palette action for workspaces whose
// .gitignore the automatic pass skipped (for example because a marker was left
// behind after a manual edit, or because the file was read-only).
func (a *App) ignoreWorkspaceSettings() {
	if a.root == "" {
		a.status = "请先打开一个工作区"
		return
	}
	changed, note := ensureWorkspaceSettingsIgnored(a.root)
	if changed {
		a.status = note
		a.gitRequestRefresh()
		return
	}
	if note != "" {
		a.status = note
		return
	}
	a.status = "没有需要修改的忽略项（settings.json 已被忽略或已被 Git 跟踪）"
}
