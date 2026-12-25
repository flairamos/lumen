package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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

	if err := writeFileAtomic(path, append(append([]byte(nil), data...), []byte(block)...)); err != nil {
		return false, "无法更新 .gitignore: " + err.Error()
	}
	return true, "已将 settings.json 加入 .gitignore"
}

// runGitQuiet runs a git query that only needs its exit status. It keeps the
// same timeout, handle and environment rules as the panel's git calls so a
// hung repository cannot pin a goroutine forever.
func runGitQuiet(root string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	full, err := gitArgs(root, args...)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", full...)
	hideToolWindow(cmd)
	cmd.WaitDelay = gitWaitDelay
	cmd.Env = gitEnv()
	wait, err := startProcess(ctx, cmd)
	if err != nil {
		return err
	}
	return wait()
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
