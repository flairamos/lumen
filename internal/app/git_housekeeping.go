package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// localExcludePatterns are files Lumen may create transiently in a workspace.
// They are written to .git/info/exclude (local to the clone) instead of the
// user's .gitignore, so a crash between create and rename cannot leave untracked
// garbage that `git add -A` commits.
var localExcludePatterns = []string{
	".lumen-save-*",
	"settings.json.*.tmp",
}

// ensureLocalGitExcludes adds Lumen's transient file patterns to the repository's
// .git/info/exclude. The function is intentionally best effort: no git, no
// repository, or a read-only git directory simply means no change.
func ensureLocalGitExcludes(root string) (changed bool) {
	root = strings.TrimSpace(root)
	if root == "" {
		return false
	}
	path, err := runGitTimeout(root, 5*time.Second, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return false
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false
	}
	content := string(data)
	var missing []string
	for _, pattern := range localExcludePatterns {
		if !strings.Contains(content, pattern) {
			missing = append(missing, pattern)
		}
	}
	if len(missing) == 0 {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	nl := "\n"
	if strings.Contains(content, "\r\n") {
		nl = "\r\n"
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += nl
	}
	content += "# Lumen transient files (auto-added)" + nl
	for _, pattern := range missing {
		content += pattern + nl
	}
	if err := writeFileAtomic(path, []byte(content)); err != nil {
		return false
	}
	return true
}

// cleanupStaleSaveTemps removes old atomic-save temp files left by a killed
// process. Only files older than an hour are touched so another running Lumen
// instance cannot lose an in-flight save.
func cleanupStaleSaveTemps(root string) {
	root = strings.TrimSpace(root)
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".lumen-save-") {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(root, entry.Name()))
		}
	}
}

// setupWorkspaceGitIgnore runs the two best-effort Git housekeeping steps after
// a workspace opens: hide settings.json from Git and register Lumen's transient
// temp patterns locally. It runs in the background because it shells out to git.
func (a *App) setupWorkspaceGitIgnore(root string) {
	if root == "" {
		return
	}
	go func() {
		cleanupStaleSaveTemps(root)
		// Opening a workspace must not rewrite files inside a repository the
		// user has not trusted yet: `.git/info/exclude` and `.gitignore` are
		// both contents of that checkout.
		if top, err := runGitTimeout(root, 5*time.Second, "rev-parse", "--show-toplevel"); err == nil {
			if repo := strings.TrimSpace(top); repo != "" && !gitRepoTrustedPath(repo) {
				return
			}
		}
		if changed := ensureLocalGitExcludes(root); changed {
			a.post(func() {
				if a.root == root {
					a.status = "已将 Lumen 临时文件加入 .git/info/exclude"
				}
			})
		}
		if changed, note := ensureWorkspaceSettingsIgnored(root); changed || note != "" {
			a.post(func() {
				if a.root == root {
					if note != "" {
						a.status = note
					} else {
						a.status = "已将 settings.json 加入 .gitignore"
					}
				}
			})
		}
	}()
}

// ignoreWorkspaceSettings is the explicit command-palette action for cases the
// automatic pass skipped (tracked settings.json, unreadable .gitignore, etc.).
func (a *App) ignoreWorkspaceSettings() {
	if !a.gitTrustGate() {
		return
	}
	root := a.root
	if root == "" {
		a.status = "请先打开工作区"
		return
	}
	go func() {
		changed, note := ensureWorkspaceSettingsIgnored(root)
		a.post(func() {
			switch {
			case note != "":
				a.status = note
			case changed:
				a.status = "已将 settings.json 加入 .gitignore"
			default:
				a.status = "settings.json 已被 Git 忽略或无法自动忽略"
			}
		})
	}()
}
