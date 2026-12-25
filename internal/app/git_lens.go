package app

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// gitCommit is one row in the GitLens-style history view. Parents holds the
// full hashes of every parent so the DAG column can be derived locally without
// a second git call (S5).
type gitCommit struct {
	Hash    string
	Short   string
	Author  string
	Email   string
	Date    time.Time
	Subject string
	Refs    string
	Parents []string
}

// gitBlameInfo describes the commit that last touched one line.
type gitBlameInfo struct {
	Hash        string
	Short       string
	Author      string
	Email       string
	Date        time.Time
	Summary     string
	Uncommitted bool
}

// gitHistoryFilter is the applied history filter. Every field is passed to git
// as a single argument (never through a shell) and is validated before use.
type gitHistoryFilter struct {
	Ref    string // branch, tag or commit-ish (resolved to a hash first)
	Author string // --author=
	Grep   string // --grep=
}

func (f gitHistoryFilter) empty() bool {
	return f.Ref == "" && f.Author == "" && f.Grep == ""
}

const (
	gitHistoryTTL = 3 * time.Second
	// gitHistoryPageSize is the initial page and the size of every "加载更多"
	// page. The first page stays at 100 rows so opening the panel is cheap.
	gitHistoryPageSize = 100
	// gitHistoryFilterDebounce is how long typing pauses before a filter is
	// applied, so one keystroke does not spawn one git process.
	gitHistoryFilterDebounce = 400 * time.Millisecond
	// gitHistoryRowDp is the fixed height of one commit row.
	gitHistoryRowDp = 46
	// gitHistoryMax bounds the merged history slice (and the clickable pool)
	// so a huge repository cannot grow it without limit.
	gitHistoryMax = 5000
)

// gitLogFormat is the NUL-safe-per-line format used by loadGitLog: fields are
// separated by the ASCII unit separator (0x1f), which cannot appear in a
// person name or a one-line subject, so parsing never depends on spacing.
const gitLogFormat = "%H%x1f%P%x1f%h%x1f%an%x1f%ae%x1f%ad%x1f%s%x1f%D"

// parseGitLog turns the fixed format above into commit rows. Malformed lines
// (for example a commit subject containing a raw unit separator) are skipped
// instead of shifting every later row.
func parseGitLog(out string) []gitCommit {
	var commits []gitCommit
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 8)
		if len(parts) < 7 || parts[0] == "" {
			continue
		}
		c := gitCommit{
			Hash:    parts[0],
			Short:   parts[2],
			Author:  parts[3],
			Email:   strings.Trim(parts[4], "<>"),
			Subject: parts[6],
		}
		if len(parts) == 8 {
			c.Refs = strings.TrimSpace(parts[7])
		}
		if fields := strings.Fields(parts[1]); len(fields) > 0 {
			c.Parents = fields
		}
		if t, err := time.Parse(time.RFC3339, parts[5]); err == nil {
			c.Date = t
		}
		commits = append(commits, c)
	}
	return commits
}

// sanitizeGitHistoryText trims one filter value and rejects anything that must
// not reach the command line: an oversized value, control characters (newline
// injection) or a leading dash git would parse as an option.
func sanitizeGitHistoryText(s string, maxLen int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > maxLen || strings.HasPrefix(s, "-") {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

// gitRepoRel converts an absolute path inside root to the slash-separated
// repository-relative form git expects. A path outside the repository (or a
// sibling whose name merely starts with "..") is rejected.
func gitRepoRel(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", fmt.Errorf("文件不在仓库内")
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("文件不在仓库内")
	}
	return filepath.ToSlash(rel), nil
}

// gitLogArgs builds one history page's argv. ref must already be a resolved
// commit hash; the filter values are re-validated here so a caller cannot skip
// the check. --follow is only valid for a single path, which is what the panel
// passes.
func gitLogArgs(root, path string, filter gitHistoryFilter, ref string, limit, skip int) ([]string, error) {
	if limit <= 0 {
		limit = gitHistoryPageSize
	}
	args := []string{
		"--literal-pathspecs", "log", "--topo-order", "--date=iso-strict",
		"--pretty=format:" + gitLogFormat,
		"-n", strconv.Itoa(limit),
	}
	if skip > 0 {
		args = append(args, "--skip="+strconv.Itoa(skip))
	}
	author, ok := sanitizeGitHistoryText(filter.Author, 200)
	if !ok {
		return nil, fmt.Errorf("作者筛选包含无效字符")
	}
	grep, ok := sanitizeGitHistoryText(filter.Grep, 200)
	if !ok {
		return nil, fmt.Errorf("关键字筛选包含无效字符")
	}
	if author != "" || grep != "" {
		// Case-insensitive matching is what users expect from a search box.
		args = append(args, "-i")
	}
	if author != "" {
		args = append(args, "--author="+author)
	}
	if grep != "" {
		args = append(args, "--grep="+grep)
	}
	rel := ""
	if path != "" {
		var err error
		rel, err = gitRepoRel(root, path)
		if err != nil {
			return nil, err
		}
		args = append(args, "--follow")
	}
	if ref != "" {
		args = append(args, ref)
	}
	if rel != "" {
		args = append(args, "--", rel)
	}
	return args, nil
}

// loadGitLog loads one page of commit history with the applied filters. The
// branch/tag filter is resolved to a full commit hash first, so the command
// line only ever carries a validated revision.
func loadGitLog(root, path string, filter gitHistoryFilter, limit, skip int) ([]gitCommit, error) {
	ref := ""
	if raw := strings.TrimSpace(filter.Ref); raw != "" {
		hash, err := gitResolveCommitish(root, raw)
		if err != nil {
			return nil, fmt.Errorf("无效的分支或提交: %s", raw)
		}
		ref = hash
	}
	args, err := gitLogArgs(root, path, filter, ref, limit, skip)
	if err != nil {
		return nil, err
	}
	out, err := runGitTimeout(root, 20*time.Second, args...)
	if err != nil {
		return nil, err
	}
	return parseGitLog(out), nil
}

// mergeGitCommits appends a page while dropping rows that are already shown,
// then caps the result at gitHistoryMax. A commit can move into the next page
// while the list is open (new commits are created); without the hash check it
// would appear twice. The cap bounds the merged slice (and the clickable pool)
// so a huge repository cannot grow it without limit.
func mergeGitCommits(existing, page []gitCommit) []gitCommit {
	if len(page) == 0 {
		return existing
	}
	seen := make(map[string]bool, len(existing)+len(page))
	for _, c := range existing {
		if c.Hash != "" {
			seen[c.Hash] = true
		}
	}
	out := existing
	for _, c := range page {
		if c.Hash == "" || seen[c.Hash] {
			continue
		}
		seen[c.Hash] = true
		out = append(out, c)
	}
	if len(out) > gitHistoryMax {
		out = out[:gitHistoryMax]
	}
	return out
}

func loadGitBlame(root, relPath string, line int) (gitBlameInfo, error) {
	out, err := runGit(root, "--literal-pathspecs", "blame", "--line-porcelain",
		"-L", fmt.Sprintf("%d,%d", line, line), "--", filepath.ToSlash(relPath))
	if err != nil {
		return gitBlameInfo{}, err
	}
	var info gitBlameInfo
	for _, raw := range strings.Split(out, "\n") {
		lineText := strings.TrimSuffix(raw, "\r")
		switch {
		case strings.HasPrefix(lineText, "author "):
			info.Author = strings.TrimPrefix(lineText, "author ")
		case strings.HasPrefix(lineText, "author-mail "):
			info.Email = strings.Trim(strings.TrimPrefix(lineText, "author-mail "), "<>")
		case strings.HasPrefix(lineText, "author-time "):
			if sec, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(lineText, "author-time ")), 10, 64); err == nil {
				info.Date = time.Unix(sec, 0)
			}
		case strings.HasPrefix(lineText, "summary "):
			info.Summary = strings.TrimPrefix(lineText, "summary ")
		default:
			fields := strings.Fields(lineText)
			if info.Hash == "" && len(fields) > 0 && len(fields[0]) >= 7 {
				info.Hash = fields[0]
				if len(fields[0]) >= 8 {
					info.Short = fields[0][:8]
				} else {
					info.Short = fields[0]
				}
			}
		}
	}
	if info.Author == "Not Committed Yet" || strings.Trim(info.Hash, "0") == "" {
		info.Uncommitted = true
		info.Hash, info.Short = "", ""
	}
	if info.Hash == "" && !info.Uncommitted {
		return gitBlameInfo{}, fmt.Errorf("没有 blame 信息")
	}
	return info, nil
}

func loadCommitDiff(root, hash string) ([]diffLine, error) {
	out, err := runGit(root, "-c", "core.quotePath=false", "show", "--no-ext-diff", "--no-textconv", "--format=", "--patch", "--no-color", hash, "--")
	if err != nil {
		return nil, err
	}
	if diffLooksBinary(out) {
		return []diffLine{{Kind: ' ', Text: "二进制文件，无法显示文本差异"}}, nil
	}
	lines := parseUnifiedDiff(out)
	if len(lines) == 0 {
		return []diffLine{{Kind: ' ', Text: "该提交没有文本差异"}}, nil
	}
	return clipDiffLines(lines), nil
}

func humanTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	zh := uiLang != "en"
	switch {
	case d < time.Minute:
		if zh {
			return "刚刚"
		}
		return "just now"
	case d < time.Hour:
		n := int(d.Minutes())
		if zh {
			return fmt.Sprintf("%d 分钟前", n)
		}
		return fmt.Sprintf("%dm ago", n)
	case d < 24*time.Hour:
		n := int(d.Hours())
		if zh {
			return fmt.Sprintf("%d 小时前", n)
		}
		return fmt.Sprintf("%dh ago", n)
	case d < 7*24*time.Hour:
		n := int(d.Hours() / 24)
		if zh {
			return fmt.Sprintf("%d 天前", n)
		}
		return fmt.Sprintf("%dd ago", n)
	case d < 30*24*time.Hour:
		n := int(d.Hours() / 24 / 7)
		if zh {
			return fmt.Sprintf("%d 周前", n)
		}
		return fmt.Sprintf("%dw ago", n)
	case d < 365*24*time.Hour:
		n := int(d.Hours() / 24 / 30)
		if zh {
			return fmt.Sprintf("%d 个月前", n)
		}
		return fmt.Sprintf("%dmo ago", n)
	default:
		n := int(d.Hours() / 24 / 365)
		if zh {
			return fmt.Sprintf("%d 年前", n)
		}
		return fmt.Sprintf("%dy ago", n)
	}
}

// --- history loading and paging -------------------------------------------

// gitHistoryInputFilter reads the current text of the three filter fields.
func (a *App) gitHistoryInputFilter() gitHistoryFilter {
	return gitHistoryFilter{
		Ref:    strings.TrimSpace(a.gitHistoryRefIn.Text()),
		Author: strings.TrimSpace(a.gitHistoryAuthorIn.Text()),
		Grep:   strings.TrimSpace(a.gitHistoryGrepIn.Text()),
	}
}

// gitHistoryAppliedFilter is the filter the visible rows were loaded with.
func (a *App) gitHistoryAppliedFilter() gitHistoryFilter {
	return gitHistoryFilter{Ref: a.gitHistoryRef, Author: a.gitHistoryAuthor, Grep: a.gitHistoryGrep}
}

// gitHistoryFilterPump applies the filter fields after a typing pause. It runs
// from the history panel layout, which is the only place the fields are drawn.
// A frame is forced after the debounce so the apply does not depend on another
// input event arriving.
func (a *App) gitHistoryFilterPump() {
	draft := a.gitHistoryInputFilter()
	if draft != a.gitHistoryDraft {
		a.gitHistoryDraft = draft
		a.gitHistoryFilterAt = time.Now()
		a.gitHistoryDirty = true
		time.AfterFunc(gitHistoryFilterDebounce, a.invalidateWindow)
	}
	if !a.gitHistoryDirty || a.gitHistoryLoading {
		return
	}
	if time.Since(a.gitHistoryFilterAt) < gitHistoryFilterDebounce {
		return
	}
	a.gitHistoryDirty = false
	if draft != a.gitHistoryAppliedFilter() {
		a.applyGitHistoryFilter(draft)
	}
}

// applyGitHistoryFilter installs a filter and reloads the first page.
func (a *App) applyGitHistoryFilter(f gitHistoryFilter) {
	a.gitHistoryRef = f.Ref
	a.gitHistoryAuthor = f.Author
	a.gitHistoryGrep = f.Grep
	a.gitHistoryDraft = f
	a.gitHistoryDirty = false
	a.gitHistory = nil
	a.gitHistoryGraph = gitGraph{}
	a.gitHistoryMore = true
	a.gitHistoryErr = ""
	a.resetGitHistorySelection()
	a.gitHistoryMenu = false
	a.startGitHistoryLoad(0, true)
}

// clearGitHistoryFilter empties all three fields and applies the empty filter
// immediately, so a stuck filter can always be reset in one click.
func (a *App) clearGitHistoryFilter() {
	a.gitHistoryRefIn.SetText("")
	a.gitHistoryAuthorIn.SetText("")
	a.gitHistoryGrepIn.SetText("")
	a.gitHistoryDraft = gitHistoryFilter{}
	a.gitHistoryDirty = false
	a.applyGitHistoryFilter(gitHistoryFilter{})
}

// refreshGitHistory reloads history: force starts at the first page, the
// periodic poll reloads the currently paged window so paging is not truncated
// back to 100 rows while the panel stays open.
func (a *App) refreshGitHistory(force bool) {
	if a.gitRepoRoot() == "" {
		return
	}
	if !force && time.Since(a.gitHistoryAt) < gitHistoryTTL {
		return
	}
	a.startGitHistoryLoad(0, force)
}

// loadMoreGitHistory appends the next page.
func (a *App) loadMoreGitHistory() {
	if !a.gitHistoryMore || a.gitHistoryLoading {
		return
	}
	a.startGitHistoryLoad(len(a.gitHistory), false)
}

// startGitHistoryLoad runs one page load off the UI thread. skip > 0 appends;
// the rows are merged by hash so a moving history cannot duplicate a commit.
func (a *App) startGitHistoryLoad(skip int, force bool) {
	root := a.gitRepoRoot()
	if root == "" {
		return
	}
	if a.gitHistoryLoading {
		if force {
			a.gitHistoryPending = true
		}
		return
	}
	appendPage := skip > 0
	limit := gitHistoryPageSize
	if !force && !appendPage {
		if n := len(a.gitHistory); n > limit {
			limit = n
		}
	}
	path := a.gitHistoryPath
	filter := a.gitHistoryAppliedFilter()
	scrollTop := force && !appendPage
	a.gitHistoryLoading = true
	a.gitHistoryAt = time.Now()
	a.gitHistorySeq++
	seq := a.gitHistorySeq
	go func() {
		commits, err := loadGitLog(root, path, filter, limit, skip)
		a.post(func() {
			if seq != a.gitHistorySeq {
				return
			}
			a.gitHistoryLoading = false
			if err != nil {
				a.gitHistoryErr = shortGitError(err)
				if !appendPage && len(a.gitHistory) == 0 {
					a.gitHistory = nil
					a.gitHistoryGraph = gitGraph{}
				}
			} else {
				a.gitHistoryErr = ""
				if appendPage {
					a.gitHistory = mergeGitCommits(a.gitHistory, commits)

					// Bound the merged list: a huge repository would otherwise grow the history
					// slice (and the clickable pool) without limit. When the cap is hit there is
					// nothing more to load, so the footer must not advertise another page.
					if len(a.gitHistory) > gitHistoryMax {
						a.gitHistory = a.gitHistory[:gitHistoryMax]
						a.gitHistoryMore = false
					}

				} else {
					a.gitHistory = commits
				}
				a.gitHistoryGraph = buildGitGraph(a.gitHistory)
				// A full page means there may be another one. A poll reloads the
				// already visible window, so the same rule keeps the footer
				// honest without truncating pagination.
				a.gitHistoryMore = len(commits) >= limit
				if scrollTop {
					a.gitHistoryList.ScrollTo(0)
				}
			}
			a.gitHistoryAt = time.Now()
			if a.gitHistoryPending {
				a.gitHistoryPending = false
				a.startGitHistoryLoad(0, true)
			}
			a.invalidateWindow()
		})
	}()
}

// openSourceControl shows the Source Control page on the changes sub-view.
func (a *App) openSourceControl() {
	a.showDrawer = true
	a.drawerTab = 1
	a.gitView = gitViewChanges
	a.gitRequestRefresh()
}

// openGitHistory shows the Source Control page on the history sub-view. It
// clears any previous filter so a palette command always starts from a known
// state; filter edits inside the panel survive refreshes.
func (a *App) openGitHistory(path string) {
	a.closeAllOverlays()
	a.showDrawer = true
	a.drawerTab = 1
	a.gitView = gitViewHistory
	a.gitHistoryPath = path
	a.gitHistoryRef = ""
	a.gitHistoryAuthor = ""
	a.gitHistoryGrep = ""
	a.gitHistoryRefIn.SetText("")
	a.gitHistoryAuthorIn.SetText("")
	a.gitHistoryGrepIn.SetText("")
	a.gitHistoryDraft = gitHistoryFilter{}
	a.gitHistoryDirty = false
	a.gitHistoryErr = ""
	a.gitHistory = nil
	a.gitHistoryGraph = gitGraph{}
	a.gitHistoryMore = true
	a.gitHistoryPending = false
	a.gitHistoryMenu = false
	a.resetGitHistorySelection()
	a.gitHistoryAt = time.Time{}
	a.gitHistoryList.ScrollTo(0)
	a.startGitHistoryLoad(0, true)
}

// setGitHistoryPath switches the scope (whole repository or one file).
func (a *App) setGitHistoryPath(path string) {
	if a.gitHistoryPath == path {
		return
	}
	a.gitHistoryPath = path
	a.gitHistory = nil
	a.gitHistoryGraph = gitGraph{}
	a.gitHistoryMore = true
	a.gitHistoryErr = ""
	a.resetGitHistorySelection()
	a.gitHistoryMenu = false
	a.startGitHistoryLoad(0, true)
}

// openGitStash shows the Source Control page on the stash sub-view.
func (a *App) openGitStash() {
	a.closeAllOverlays()
	a.showDrawer = true
	a.drawerTab = 1
	a.gitView = gitViewStash
	a.gitStashAt = time.Time{}
	a.refreshGitStash(true)
}

// openCommitDiff opens a commit's patch in the floating diff overlay and closes
// every other overlay first.
func (a *App) openCommitDiff(hash, subject string) {
	a.openCommitDiffInternal(hash, subject, true)
}

// openCommitDiffFromBlame opens the diff on top of the blame view so closing the
// diff returns to the blame list instead of the editor.
func (a *App) openCommitDiffFromBlame(hash, subject string) {
	a.openCommitDiffInternal(hash, subject, false)
}

func (a *App) openCommitDiffInternal(hash, subject string, closeOthers bool) {
	if hash == "" {
		return
	}
	root := a.gitRepoRoot()
	if root == "" {
		a.status = "当前工作区不是 Git 仓库"
		return
	}
	short := hash
	if len(short) > 8 {
		short = short[:8]
	}
	title := "提交 · " + short
	if subject != "" {
		title += " · " + subject
	}
	if closeOthers {
		a.closeAllOverlays()
	}
	a.showDiff = true
	a.diffTitle = title
	a.diffLines = []diffLine{{Kind: ' ', Text: " 读取提交差异…"}}
	a.diffList.ScrollTo(0)
	go func() {
		lines, err := loadCommitDiff(root, hash)
		a.post(func() {
			if !a.showDiff || a.diffTitle != title {
				return
			}
			if err != nil {
				lines = []diffLine{{Kind: ' ', Text: "读取失败: " + shortGitError(err)}}
			}
			a.diffLines = lines
			a.invalidateWindow()
		})
	}()
}

// refreshBlame keeps the status-bar blame chip in sync with the caret. It runs
// from the status bar layout but skips work when the path/line has not moved.
func (a *App) refreshBlame(tab *Tab) {
	root := a.gitRepoRoot()
	if tab == nil || tab.Editor == nil || tab.Large != nil || tab.Path == "" {
		return
	}
	if root == "" {
		a.ensureGitLoaded()
		return
	}
	if a.gitBlameLoading {
		return
	}
	line := sourceLineOf(tab, tab.CursorLine)
	line++ // git blame is 1-based
	if a.gitBlamePath == tab.Path && a.gitBlameLine == line {
		// A failed blame (untracked file) is retried only after the debounce,
		// not on every frame. A negative cache stops a permanently untracked
		// path from spawning one git process every two seconds forever.
		if a.gitBlameLoading || a.gitBlame.Hash != "" || a.gitBlame.Uncommitted || time.Since(a.gitBlameAt) < 2*time.Second {
			return
		}
		if time.Now().Before(a.gitBlameRetryAt) {
			return
		}
	}
	rel, err := filepath.Rel(root, tab.Path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	a.gitBlamePath = tab.Path
	a.gitBlameLine = line
	a.gitBlame = gitBlameInfo{}
	a.gitBlameLoading = true
	a.gitBlameAt = time.Now()
	a.gitBlameSeq++
	seq := a.gitBlameSeq
	go func() {
		info, err := loadGitBlame(root, filepath.ToSlash(rel), line)
		a.post(func() {
			if seq != a.gitBlameSeq {
				return
			}
			a.gitBlameLoading = false
			if err == nil {
				a.gitBlame = info
				a.gitBlameRetryAt = time.Time{}
			} else {
				// Negative cache: untracked files usually stay untracked.
				a.gitBlameRetryAt = time.Now().Add(5 * time.Minute)
			}
			a.invalidateWindow()
		})
	}()
}

// --- history panel --------------------------------------------------------

// gitHistoryPanel is the GitLens-style history page: filtered, paged commits
// with a real DAG column.
func (a *App) gitHistoryPanel(gtx C) D {
	a.ensureGitLoaded()
	root := a.gitRepoRoot()
	if root == "" {
		msg := "未检测到 Git 仓库"
		if a.gitIsLoading() {
			msg = "正在读取 Git 状态…"
		}
		return layout.Center.Layout(gtx, a.txt(msg, 12, a.ui.TextDim, 400).Layout)
	}
	a.gitHistoryFilterPump()
	a.refreshGitHistory(false)
	scope := "工作区"
	if a.gitHistoryPath != "" {
		scope = a.rel(a.gitHistoryPath)
	}
	header := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.txt("历史", 11.5, a.ui.Text, 600).Layout(gtx) }),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(260)))
					return a.txt(scope, 10, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.workspace", "工作区", true, func() {
						a.setGitHistoryPath("")
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					tab := a.activeTab()
					enabled := tab != nil
					return a.gitSmallButton(gtx, "git.history.file", "当前文件", enabled, func() {
						if tab := a.activeTab(); tab != nil {
							a.setGitHistoryPath(tab.Path)
						}
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.refresh", "刷新", true, func() {
						a.refreshGitHistory(true)
					})
				}),
			)
		})
	}
	filterBar := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(2), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(140)))
					return a.textField(gtx, &a.gitHistoryRefIn, "分支 / 标签", 24, 6)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(110)))
					return a.textField(gtx, &a.gitHistoryAuthorIn, "作者", 24, 6)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					return a.textField(gtx, &a.gitHistoryGrepIn, "提交关键字", 24, 6)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.filter.clear", "清除", true, a.clearGitHistoryFilter)
				}),
			)
		})
	}
	body := func(gtx C) D {
		if a.gitHistoryLoading && len(a.gitHistory) == 0 {
			return layout.Center.Layout(gtx, a.txt("正在读取历史…", 11.5, a.ui.TextDim, 400).Layout)
		}
		if a.gitHistoryErr != "" && len(a.gitHistory) == 0 {
			return layout.Center.Layout(gtx, a.txt(a.gitHistoryErr, 11.5, a.ui.Err, 400).Layout)
		}
		if len(a.gitHistory) == 0 {
			msg := "没有提交记录"
			if !a.gitHistoryAppliedFilter().empty() || a.gitHistoryPath != "" {
				msg = "没有匹配筛选条件的提交"
			}
			return layout.Center.Layout(gtx, a.txt(msg, 11.5, a.ui.TextFaint, 400).Layout)
		}
		if a.gitCommitDetail.hash == "" {
			return a.gitHistoryListStack(gtx)
		}
		// Master/detail: the commit list keeps the upper part and the selected
		// commit's patch fills the rest, so every other row stays one click
		// away instead of hiding behind a floating overlay.
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(2, a.gitHistoryListStack),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(3, a.gitCommitDetailView),
		)
	}
	footer := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					msg := fmt.Sprintf("%d 条提交", len(a.gitHistory))
					col := a.ui.TextFaint
					switch {
					case a.gitHistoryErr != "":
						msg, col = a.gitHistoryErr, a.ui.Err
					case a.gitHistoryLoading:
						msg, col = "读取中…", a.ui.Accent
					case !a.gitHistoryMore && len(a.gitHistory) > 0:
						msg = msg + " · 已全部加载"
					case a.gitHistoryMore && len(a.gitHistory) > 0:
						msg = msg + " · 还有更多"
					}
					return a.txt(msg, 9.5, col, 400).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if !a.gitHistoryMore || len(a.gitHistory) == 0 {
						return D{}
					}
					return a.gitSmallButton(gtx, "git.history.more", "加载更多", !a.gitHistoryLoading, a.loadMoreGitHistory)
				}),
			)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Rigid(filterBar),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, body),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(footer),
	)
}

// gitHistoryListStack draws the commit list, its scrollbar, the secondary-button
// pass-through and the context menu in list-local coordinates.
func (a *App) gitHistoryListStack(gtx C) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return a.gitHistoryList.Layout(gtx, len(a.gitHistory), func(gtx C, i int) D {
				return a.gitHistoryRow(gtx, i, a.gitHistory[i])
			})
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, &a.gitHistoryList, len(a.gitHistory), gtx.Dp(unit.Dp(gitHistoryRowDp)))
		}),
		layout.Stacked(func(gtx C) D {
			a.gitHistorySecondary(gtx, gtx.Constraints.Max)
			return D{}
		}),
		layout.Stacked(func(gtx C) D { return a.gitHistoryMenuView(gtx) }),
	)
	return D{Size: sz}
}

// gitGraphWidth is the width reserved for the DAG column.
func (a *App) gitGraphWidth(gtx C, lanes int) int {
	lanes = max(1, min(lanes, gitGraphMaxLanes))
	return gtx.Dp(unit.Dp(6))*2 + lanes*gtx.Dp(unit.Dp(11))
}

// gitLaneColor assigns a stable colour to a lane so a branch keeps its colour
// while scrolling.
func gitLaneColor(a *App, lane int) color.NRGBA {
	switch lane % 5 {
	case 0:
		return a.ui.Accent
	case 1:
		return a.ui.Ok
	case 2:
		return a.ui.Info
	case 3:
		return a.ui.Warn
	default:
		return a.ui.Err
	}
}

// gitGraphLine strokes one graph segment.
func gitGraphLine(gtx C, from, to image.Point, col color.NRGBA) {
	if from == to {
		return
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(float32(from.X), float32(from.Y)))
	p.LineTo(f32.Pt(float32(to.X), float32(to.Y)))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: float32(max(1, gtx.Dp(unit.Dp(1.2))))}.Op())
}

// drawGitGraphRow paints one row's DAG segments and node.
func (a *App) drawGitGraphRow(gtx C, g gitGraphRow, sz image.Point) {
	laneW := gtx.Dp(unit.Dp(11))
	pad := gtx.Dp(unit.Dp(6))
	x := func(lane int) int { return pad + lane*laneW + laneW/2 }
	mid := sz.Y / 2
	nodeCol := gitLaneColor(a, g.Lane)
	for _, lane := range g.Through {
		lx := x(lane)
		gitGraphLine(gtx, image.Pt(lx, 0), image.Pt(lx, sz.Y), gitLaneColor(a, lane))
	}
	for _, lane := range g.In {
		gitGraphLine(gtx, image.Pt(x(lane), 0), image.Pt(x(g.Lane), mid), gitLaneColor(a, lane))
	}
	if g.FromTop {
		nx := x(g.Lane)
		gitGraphLine(gtx, image.Pt(nx, 0), image.Pt(nx, mid), nodeCol)
	}
	if g.Continue {
		nx := x(g.Lane)
		gitGraphLine(gtx, image.Pt(nx, mid), image.Pt(nx, sz.Y), nodeCol)
	}
	for _, lane := range g.Out {
		gitGraphLine(gtx, image.Pt(x(g.Lane), mid), image.Pt(x(lane), sz.Y), gitLaneColor(a, lane))
	}
	dot := gtx.Dp(unit.Dp(7))
	nx := x(g.Lane)
	paint.FillShape(gtx.Ops, nodeCol, clip.Ellipse{
		Min: image.Pt(nx-dot/2, mid-dot/2),
		Max: image.Pt(nx-dot/2+dot, mid-dot/2+dot),
	}.Op(gtx.Ops))
}

func (a *App) gitHistoryRow(gtx C, i int, c gitCommit) D {
	clk := a.overlayAction("git.hist." + c.Hash)
	lanes := a.gitHistoryGraph.Lanes
	var row gitGraphRow
	if i < len(a.gitHistoryGraph.Rows) {
		row = a.gitHistoryGraph.Rows[i]
	}
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.gitHistoryMenu = false
			// The patch opens in the panel's own detail pane, so the commit
			// list stays visible; the floating overlay is a menu action.
			a.openCommitDetail(c)
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(gitHistoryRowDp)))
		gtx.Constraints = layout.Exact(sz)
		if a.gitHistorySel == c.Hash {
			fillMax(gtx, a.ui.Surface2)
		} else if clk.Hovered() {
			fillMax(gtx, withAlpha(a.ui.Accent, 16))
		}
		a.drawGitGraphRow(gtx, row, sz)
		// The commit text starts after the graph column. Graph width is in
		// pixels, so convert it back to dp for the layout inset.
		left := unit.Dp(10)
		if gw := a.gitGraphWidth(gtx, lanes); gw > 0 {
			pxPerDp := gtx.Metric.PxPerDp
			if pxPerDp <= 0 {
				pxPerDp = 1
			}
			left = unit.Dp(float32(gw)/pxPerDp + 4)
		}
		return layout.Inset{Left: left, Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.mono(c.Short, 10, a.ui.Accent).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							return a.txt(c.Subject, 11.5, a.ui.Text, 400).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if c.Refs == "" {
								return D{}
							}
							gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(220)))
							return a.txt(c.Refs, 9, a.ui.Accent, 400).Layout(gtx)
						}),
					)
				}),
				layout.Rigid(func(gtx C) D {
					return a.txt(c.Author+" · "+humanTime(c.Date), 9.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
			)
		})
	})
}

// gitHistoryRowIndexAt maps a y offset inside the list viewport to a row index.
// History rows have a fixed height, so the mapping is exact.
func (a *App) gitHistoryRowIndexAt(gtx C, y int) int {
	n := len(a.gitHistory)
	if n == 0 {
		return -1
	}
	rowH := gtx.Dp(unit.Dp(gitHistoryRowDp))
	pos := y + a.gitHistoryList.Position.Offset
	idx := a.gitHistoryList.Position.First
	for idx >= 0 && idx < n {
		if pos < rowH {
			return idx
		}
		pos -= rowH
		idx++
	}
	return -1
}

// gitHistorySecondary opens the commit context menu on right-click. The commit
// is snapshotted here: the list may be refreshed before an entry runs.
func (a *App) gitHistorySecondary(gtx C, size image.Point) {
	if len(a.gitHistory) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.gitHistoryListTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.gitHistoryListTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.gitHistoryMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		idx := a.gitHistoryRowIndexAt(gtx, int(pe.Position.Y))
		if idx < 0 {
			continue
		}
		c := a.gitHistory[idx]
		// Like the change list and the branch list: the first right-click only
		// selects the commit, the menu appears on a right-click of the already
		// selected one. A destructive action can then never target a commit
		// the user did not pick first.
		if a.gitHistorySel != c.Hash {
			a.gitHistorySel = c.Hash
			a.gitHistoryMenu = false
			return
		}
		a.gitHistoryMenu = true
		a.gitHistoryMenuVal = c
		a.gitHistoryMenuX = int(pe.Position.X)
		a.gitHistoryMenuY = int(pe.Position.Y)
		a.gitMenu = false
		a.gitBranchMenu = false
		a.gitHeaderMenu = false
		a.gitHunkMenu = false
		a.gitStashMenu = false
		return
	}
}

func (a *App) gitHistoryMenuView(gtx C) D {
	if !a.gitHistoryMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitHistoryMenuEntries(), a.gitHistoryMenuX, a.gitHistoryMenuY)
}

// gitHistoryMenuEntries is the advanced command group for one commit (S7).
// Every target is the snapshot taken when the menu opened.
func (a *App) gitHistoryMenuEntries() []contextMenuEntry {
	c := a.gitHistoryMenuVal
	if c.Hash == "" {
		return nil
	}
	short := c.Short
	if short == "" && len(c.Hash) >= 8 {
		short = c.Hash[:8]
	}
	return []contextMenuEntry{
		{id: "git.history.menu.diff", label: "查看提交差异", run: func() {
			a.gitHistoryMenu = false
			a.openCommitDiff(c.Hash, c.Subject)
		}},
		{id: "git.history.menu.tag", label: "在此提交新建标签…", run: func() {
			a.gitHistoryMenu = false
			a.openGitCreateTagAt(c.Hash)
		}},
		{id: "git.history.menu.reset", label: "重置当前分支到此提交…", run: func() {
			a.gitHistoryMenu = false
			a.askGitReset(c.Hash, c.Subject)
		}},
		{id: "git.history.menu.revert", label: "回退此提交（revert）…", run: func() {
			a.gitHistoryMenu = false
			a.askGitRevert(c.Hash, c.Subject)
		}},
		{id: "git.history.menu.cherry", label: "拣选此提交（cherry-pick）…", run: func() {
			a.gitHistoryMenu = false
			a.askGitCherryPick(c.Hash, c.Subject)
		}},
		{id: "git.history.menu.copy", label: "复制提交哈希", run: func() {
			a.gitHistoryMenu = false
			a.clipboardText = c.Hash
			a.status = "已复制提交哈希 " + short
		}},
	}
}

func (a *App) blameHashAtCaret() string {
	tab := a.activeTab()
	if tab == nil || tab.Editor == nil || a.gitBlamePath != tab.Path || a.gitBlame.Hash == "" {
		return ""
	}
	line := sourceLineOf(tab, tab.CursorLine)
	if a.gitBlameLine != line+1 {
		return ""
	}
	return a.gitBlame.Hash
}
