package main

import (
	"sort"
	"strings"
)

// gitChange is one entry from `git status --porcelain`.
type gitChange struct {
	Code string
	Path string
}

// gitSnapshot returns a consistent copy for the UI thread.
func (a *App) gitSnapshot() (repo bool, root, branch string, changes []gitChange, errText string) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	out := make([]gitChange, len(a.gitChanges))
	copy(out, a.gitChanges)
	return a.gitRepo, a.gitRoot, a.gitBranch, out, a.gitErr
}

func (a *App) clearGitStatus() {
	a.gitMu.Lock()
	a.gitRepo = false
	a.gitRoot = ""
	a.gitBranch = ""
	a.gitChanges = nil
	a.gitErr = ""
	a.gitLoading = false
	a.gitLoaded = false
	a.gitMu.Unlock()
}

// ensureGitLoaded refreshes status the first time the source-control panel is
// shown, keeping git processes out of startup entirely.
func (a *App) ensureGitLoaded() {
	if a.root == "" {
		return
	}
	a.gitMu.Lock()
	need := !a.gitLoaded && !a.gitLoading
	a.gitMu.Unlock()
	if need {
		a.refreshGitStatus()
	}
}

// refreshGitStatus asks git for the repository, branch and working-tree state
// on a background goroutine so large repositories never stall a frame.
func (a *App) refreshGitStatus() {
	root := a.root
	if root == "" {
		a.clearGitStatus()
		return
	}
	a.gitMu.Lock()
	if a.gitLoading {
		a.gitMu.Unlock()
		return
	}
	a.gitLoading = true
	a.gitMu.Unlock()
	go func() {
		repo, repoRoot, branch, changes, errText := loadGitStatus(root)
		a.gitMu.Lock()
		if a.root != root {
			a.gitLoading = false
			a.gitMu.Unlock()
			return
		}
		a.gitLoading = false
		a.gitRepo = repo
		a.gitRoot = repoRoot
		a.gitBranch = branch
		a.gitChanges = changes
		a.gitErr = errText
		a.gitLoaded = true
		win := a.win
		a.gitMu.Unlock()
		// Do not hold gitMu across Invalidate: the UI thread takes the same
		// lock while painting the status bar, and Invalidate can wait on the
		// window event channel.
		if win != nil {
			win.Invalidate()
		}
	}()
}

// parseGitStatus turns `git status --porcelain=v1 -b` output into a branch and
// file list. It deliberately stays tolerant of unusual/orphan branches.
func parseGitStatus(out string) (branch string, changes []gitChange) {
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			b := strings.TrimPrefix(line, "## ")
			if strings.HasPrefix(b, "No commits yet on ") {
				b = strings.TrimPrefix(b, "No commits yet on ")
			} else if i := strings.Index(b, "..."); i >= 0 {
				b = b[:i]
			}
			if i := strings.Fields(b); len(i) > 0 && branch == "" {
				branch = i[0]
			}
			continue
		}
		if len(line) < 4 {
			continue
		}
		code := strings.TrimSpace(line[:2])
		path := strings.TrimSpace(line[3:])
		if code == "" {
			code = "?"
		}
		if i := strings.Index(path, " -> "); i >= 0 {
			path = path[i+4:]
		}
		if path == "" {
			continue
		}
		changes = append(changes, gitChange{Code: code, Path: path})
		if len(changes) >= 500 {
			break
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return branch, changes
}
