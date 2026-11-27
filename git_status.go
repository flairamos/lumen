package main

import (
	"sort"
	"strings"
)

func shortGitError(err error) string {
	if err == nil {
		return ""
	}
	return shortGitErrorText(err.Error())
}

func shortGitErrorText(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "fatal:") || strings.HasPrefix(low, "error:") {
			if len(line) > 240 {
				line = line[:240] + "…"
			}
			return line
		}
	}
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if v := strings.TrimSpace(lines[i]); v != "" {
			last = v
			break
		}
	}
	if len(last) > 240 {
		last = last[:240] + "…"
	}
	return last
}

// gitChange is one entry from `git status --porcelain`.
type gitChange struct {
	Index    byte // index (staged) status
	Worktree byte // working-tree status
	Path     string
}

// gitBranch is one local or remote branch shown in the source-control sidebar.
type gitBranch struct {
	Name     string
	Current  bool
	Remote   bool
	Upstream string
	Ahead    int
	Behind   int
}

func (c gitChange) Staged() bool {
	return c.Index != ' ' && c.Index != '?'
}

func (c gitChange) Unstaged() bool {
	return c.Worktree != ' ' || c.Index == '?'
}

// Code renders the short porcelain status, e.g. "M", " M", "??".
func (c gitChange) Code() string {
	code := strings.TrimSpace(string([]byte{c.Index, c.Worktree}))
	if code == "" {
		return "?"
	}
	return code
}

// gitSnapshot returns a consistent copy for the UI thread.
func (a *App) gitSnapshot() (repo bool, root, branch string, changes []gitChange, errText string) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	out := make([]gitChange, len(a.gitChanges))
	copy(out, a.gitChanges)
	return a.gitRepo, a.gitRoot, a.gitBranch, out, a.gitErr
}

// gitMeta returns the remote-tracking counters and background action state.
func (a *App) gitMeta() (ahead, behind int, busy bool, feedback string) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitAhead, a.gitBehind, a.gitBusy, a.gitFeedback
}

func (a *App) clearGitStatus() {
	a.gitMu.Lock()
	a.gitRepo = false
	a.gitRoot = ""
	a.gitBranch = ""
	a.gitAhead = 0
	a.gitBehind = 0
	a.gitChanges = nil
	a.gitLocal = nil
	a.gitRemote = nil
	a.gitErr = ""
	a.gitLoading = false
	a.gitLoaded = false
	a.gitBusy = false
	a.gitFeedback = ""
	a.gitClearPending = false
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
		repo, repoRoot, branch, ahead, behind, changes, errText := loadGitStatus(root)
		localBranches, remoteBranches := loadGitBranches(root)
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
		a.gitAhead = ahead
		a.gitBehind = behind
		a.gitChanges = changes
		a.gitLocal = localBranches
		a.gitRemote = remoteBranches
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

// gitBranches returns copies of the branch lists for the sidebar.
func (a *App) gitBranches() (local, remote []gitBranch) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	local = append(local, a.gitLocal...)
	remote = append(remote, a.gitRemote...)
	return local, remote
}

// parseBranchTrack extracts ahead/behind from a for-each-ref track string such
// as "[ahead 1, behind 2]".
func parseBranchTrack(track string) (ahead, behind int) {
	if i := strings.Index(track, "ahead "); i >= 0 {
		ahead = leadingInt(track[i+6:])
	}
	if i := strings.Index(track, "behind "); i >= 0 {
		behind = leadingInt(track[i+7:])
	}
	return ahead, behind
}

// parseGitStatus turns `git status --porcelain=v1 -b` output into a branch,
// ahead/behind counters and a file list. It deliberately stays tolerant of
// unusual/orphan branches.
func parseGitStatus(out string) (branch string, ahead, behind int, changes []gitChange) {
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			b := strings.TrimPrefix(line, "## ")
			if i := strings.LastIndex(b, "["); i >= 0 {
				sync := strings.TrimSuffix(b[i+1:], "]")
				b = strings.TrimSpace(b[:i])
				// The ahead/behind values follow their labels; parse explicitly.
				if i := strings.Index(sync, "ahead "); i >= 0 {
					ahead = leadingInt(sync[i+6:])
				}
				if i := strings.Index(sync, "behind "); i >= 0 {
					behind = leadingInt(sync[i+7:])
				}
			}
			b = strings.TrimPrefix(b, "No commits yet on ")
			if strings.HasPrefix(b, "HEAD (no branch)") {
				b = "HEAD"
			}
			if i := strings.Index(b, "..."); i >= 0 {
				b = b[:i]
			}
			if f := strings.Fields(b); len(f) > 0 && branch == "" {
				branch = f[0]
			}
			continue
		}
		if len(line) < 4 {
			continue
		}
		ch := gitChange{Index: line[0], Worktree: line[1], Path: strings.TrimSpace(line[3:])}
		if i := strings.Index(ch.Path, " -> "); i >= 0 {
			ch.Path = ch.Path[i+4:]
		}
		if ch.Path == "" {
			continue
		}
		changes = append(changes, ch)
		if len(changes) >= 500 {
			break
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return branch, ahead, behind, changes
}

func leadingInt(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
