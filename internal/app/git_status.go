package app

import (
	"sort"
	"strings"
	"time"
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

// gitChange is one entry from `git status --porcelain=v1 -z`.
type gitChange struct {
	Index    byte // index (staged) status
	Worktree byte // working-tree status
	Path     string
	// OrigPath is the source of a staged rename or copy. Porcelain v1 emits the
	// two paths as separate NUL-separated fields in -z mode; keeping both lets
	// "unstage" restore the original entry instead of leaving the repository
	// with a staged delete plus an untracked new file.
	OrigPath string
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

// unmergedPairs lists the porcelain v1 status pairs git reports for a path a
// merge could not reconcile. Both columns carry a conflict marker, so these
// entries must never be counted as staged work.
var unmergedPairs = map[[2]byte]bool{
	{'D', 'D'}: true, // both deleted
	{'A', 'U'}: true, // added by us, modified by them
	{'U', 'D'}: true, // modified by us, deleted by them
	{'U', 'A'}: true, // deleted by us, modified by them
	{'D', 'U'}: true, // deleted by us, modified by them
	{'A', 'A'}: true, // both added
	{'U', 'U'}: true, // both modified
}

// Conflicted reports an unmerged entry (UU/AA/DD/...), which needs a manual
// resolution before it can be committed.
func (c gitChange) Conflicted() bool {
	return unmergedPairs[[2]byte{c.Index, c.Worktree}]
}

func (c gitChange) Staged() bool {
	return c.Index != ' ' && c.Index != '?' && !c.Conflicted()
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

// DisplayPath renders a rename/copy as "source → target" so the panel shows
// where the file came from instead of silently hiding the deletion behind the
// new name.
func (c gitChange) DisplayPath() string {
	if c.OrigPath != "" && c.OrigPath != c.Path {
		return c.OrigPath + " → " + c.Path
	}
	return c.Path
}

// gitStatusResult is a finished background load. It is applied to App state in
// one closure on the UI thread so a repaint never observes a half-updated
// repository.
type gitStatusResult struct {
	repo     bool
	root     string
	repoRoot string
	branch   string
	ahead    int
	behind   int
	changes  []gitChange
	local    []gitBranch
	remote   []gitBranch
	errText  string
}

// gitSnapshot returns a consistent copy for the UI thread.
func (a *App) gitSnapshot() (repo bool, root, branch string, changes []gitChange, errText string) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	out := make([]gitChange, len(a.gitChanges))
	copy(out, a.gitChanges)
	return a.gitRepo, a.gitRoot, a.gitBranch, out, a.gitErr
}

// gitIsLoading reports whether a background status load is in flight. The
// panel uses it to show "读取中…" instead of claiming the tree is clean while
// the first load is still running.
func (a *App) gitIsLoading() bool {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitLoading
}

// gitMeta returns the remote-tracking counters and background action state.
func (a *App) gitMeta() (ahead, behind int, busy bool, feedback string) {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitAhead, a.gitBehind, a.gitBusy, a.gitFeedback
}

func (a *App) clearGitStatus() {
	a.gitMu.Lock()
	a.gitGen++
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
	a.gitTruncated = false
	a.gitClearPending = false
	a.gitRefreshPending = false
	a.gitHistory = nil
	a.gitHistoryPath = ""
	a.gitHistoryAt = time.Time{}
	a.gitHistorySeq++
	a.gitHistoryRef = ""
	a.gitHistoryAuthor = ""
	a.gitHistoryGrep = ""
	a.gitHistoryRefIn.SetText("")
	a.gitHistoryAuthorIn.SetText("")
	a.gitHistoryGrepIn.SetText("")
	a.gitHistoryDraft = gitHistoryFilter{}
	a.gitHistoryDirty = false
	a.gitHistoryMore = false
	a.gitHistoryPending = false
	a.gitHistoryLoading = false
	a.gitHistoryGraph = gitGraph{}
	a.resetGitHistorySelection()
	a.gitHistoryMenu = false
	a.showBlame = false
	a.blameTitle = ""
	a.blameRows = nil
	a.blameErr = ""
	a.blameLoading = false
	a.blameTruncated = false
	a.blameSeq++
	a.gitBlame = gitBlameInfo{}
	a.gitBlamePath = ""
	a.gitBlameLine = 0
	a.gitBlameSeq++
	a.gitMenu = false
	a.gitBranchMenu = false
	a.gitHeaderMenu = false
	a.gitHunkMenu = false
	a.gitStashMenu = false
	a.gitSelectedPath = ""
	a.gitBranchSelected = ""
	a.gitSelRows = nil
	a.gitSelAnchor, a.gitSelAnchorKey = 0, ""
	a.gitListRows = nil
	a.clearGitInline()
	a.gitStash = nil
	a.gitStashErr = ""
	a.gitStashAt = time.Time{}
	a.gitStashSeq++
	a.gitAmend = false
	a.gitAmendSeq++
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
		a.gitRequestRefresh()
	}
}

// gitRequestRefresh asks for a fresh status snapshot. It is safe to call on the
// UI thread (after a save, a workspace change or an external-file change) and
// it coalesces: if a load is already running the request is remembered in
// gitRefreshPending and runs as soon as that load finishes, so a save can no
// longer be lost just because a poll happened to be in flight.
func (a *App) gitRequestRefresh() {
	if a.root == "" {
		a.clearGitStatus()
		return
	}
	a.startGitRefresh(true)
}

// gitWorkspaceChanged drops the snapshot of the previous workspace and starts
// loading the new one. It must be called on the UI thread after a.root changes,
// otherwise the panel would keep showing the old repository's changes.
// refreshGitStatus is the explicit "刷新" entry point. It behaves like
// gitRequestRefresh but exists as the stable name the buttons already call.
func (a *App) refreshGitStatus() { a.gitRequestRefresh() }

// startGitRefresh runs one load on a background goroutine. The result is
// applied by applyGitStatus on the UI thread.
func (a *App) startGitRefresh(clearFeedback bool) {
	root := a.root
	if root == "" {
		a.clearGitStatus()
		return
	}
	a.gitMu.Lock()
	if a.gitLoading {
		a.gitRefreshPending = true
		a.gitMu.Unlock()
		return
	}
	a.gitLoading = true
	a.gitRefreshPending = false
	gen := a.gitGen
	if clearFeedback {
		// A stale "已暂存/已提交" line next to freshly loaded data is misleading.
		a.gitFeedback = ""
	}
	a.gitMu.Unlock()
	go func() {
		repo, repoRoot, branch, ahead, behind, changes, errText := loadGitStatus(root)
		local, remote := loadGitBranches(root)
		a.post(func() {
			a.applyGitStatusGen(root, gen, gitStatusResult{
				repo:     repo,
				root:     repoRoot,
				repoRoot: repoRoot,
				branch:   branch,
				ahead:    ahead,
				behind:   behind,
				changes:  changes,
				local:    local,
				remote:   remote,
				errText:  errText,
			})
		})
	}()
}

// applyGitStatus installs a finished load for the current generation.
func (a *App) applyGitStatus(root string, res gitStatusResult) {
	a.gitMu.Lock()
	gen := a.gitGen
	a.gitMu.Unlock()
	a.applyGitStatusGen(root, gen, res)
}

func (a *App) applyGitStatusGen(root string, gen uint64, res gitStatusResult) {
	a.gitMu.Lock()
	if gen != a.gitGen || a.root != root {
		// The workspace changed while git was running. Drop the stale snapshot
		// without touching the new workspace's loading/refresh flags: those
		// belong to its own generation and its own in-flight load.
		a.gitMu.Unlock()
		return
	}
	a.gitLoading = false
	a.gitRepo = res.repo
	a.gitRoot = res.root
	a.gitBranch = res.branch
	a.gitAhead = res.ahead
	a.gitBehind = res.behind
	a.gitChanges = res.changes
	a.gitTruncated = len(res.changes) >= 500
	a.gitLocal = res.local
	a.gitRemote = res.remote
	a.gitErr = res.errText
	a.gitSequencer = gitSequencerState(res.repoRoot)
	a.gitLoaded = true
	pending := a.gitRefreshPending
	a.gitRefreshPending = false
	a.gitMenu = false
	a.gitBranchMenu = false
	a.gitHeaderMenu = false
	a.gitHunkMenu = false
	a.gitStashMenu = false
	a.gitHistoryMenu = false
	a.gitMu.Unlock()
	a.dropGitInlineIfGone(res.changes)
	// A row the new status no longer lists cannot stay selected.
	a.pruneGitSel(res.changes)
	if pending {
		a.gitRequestRefresh()
	}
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

// parseGitBranchHeader parses the branch name and ahead/behind counters from
// the `## ...` header emitted by `git status --branch`.
func parseGitBranchHeader(b string) (branch string, ahead, behind int) {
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
	for _, prefix := range []string{"No commits yet on ", "Initial commit on "} {
		b = strings.TrimPrefix(b, prefix)
	}
	if strings.HasPrefix(b, "HEAD (no branch)") {
		return "HEAD", ahead, behind
	}
	// A tracking header reads "branch...upstream"; only the branch is shown.
	if i := strings.Index(b, "..."); i >= 0 {
		b = b[:i]
	}
	if f := strings.Fields(b); len(f) > 0 {
		branch = f[0]
	}
	return branch, ahead, behind
}

// parseGitStatus parses `git status --porcelain=v1 -z --branch` output.
//
// The -z form is required for correctness: without it git C-quotes and
// octal-escapes any path containing spaces, quotes or non-ASCII bytes, so the
// panel showed escaped names, clicking a row opened a nonexistent path and
// staging failed on `git add -- "\344\270\255..."`. In -z mode records are
// NUL-separated literal UTF-8 and a rename/copy takes two fields: the new path
// followed by the source path.
func parseGitStatus(out string) (branch string, ahead, behind int, changes []gitChange) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if rec == "" {
			continue
		}
		if strings.HasPrefix(rec, "## ") {
			branch, ahead, behind = parseGitBranchHeader(rec[3:])
			continue
		}
		// "XY path": two status bytes, a space, then the literal path.
		if len(rec) < 4 || rec[2] != ' ' {
			continue
		}
		ch := gitChange{Index: rec[0], Worktree: rec[1], Path: rec[3:]}
		if rec[0] == 'R' || rec[0] == 'C' || rec[1] == 'R' || rec[1] == 'C' {
			// The source path is a separate field and must be consumed here;
			// otherwise it would be parsed as another status record.
			if i+1 < len(fields) {
				i++
				ch.OrigPath = fields[i]
			}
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

// gitChangesTruncated reports whether the status snapshot hit the 500-entry
// safety cap. Callers must tell the user that "stage all" still acts on the
// whole repository, not just the visible list.
func (a *App) gitChangesTruncated() bool {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitTruncated
}
