package app

import (
	"fmt"
	"image"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// gitCommit is one row in the GitLens-style history view.
type gitCommit struct {
	Hash    string
	Short   string
	Author  string
	Email   string
	Date    time.Time
	Subject string
	Refs    string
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

const gitHistoryTTL = 3 * time.Second

func loadGitLog(root, path string, limit int) ([]gitCommit, error) {
	args := []string{"log", "--date=iso-strict",
		"--pretty=format:%H%x1f%h%x1f%an%x1f%ae%x1f%ad%x1f%s%x1f%D",
		"-n", strconv.Itoa(limit)}
	if path != "" {
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("文件不在仓库内")
		}
		args = append(args, "--follow", "--", filepath.ToSlash(rel))
	}
	out, err := runGit(root, args...)
	if err != nil {
		return nil, err
	}
	var commits []gitCommit
	for _, raw := range strings.Split(strings.TrimSpace(out), "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 7)
		if len(parts) < 7 {
			continue
		}
		c := gitCommit{
			Hash:    parts[0],
			Short:   parts[1],
			Author:  parts[2],
			Email:   strings.Trim(parts[3], "<>"),
			Subject: parts[5],
			Refs:    strings.TrimSpace(parts[6]),
		}
		if t, err := time.Parse(time.RFC3339, parts[4]); err == nil {
			c.Date = t
		}
		commits = append(commits, c)
	}
	return commits, nil
}

func loadGitBlame(root, relPath string, line int) (gitBlameInfo, error) {
	out, err := runGit(root, "blame", "--line-porcelain",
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
	out, err := runGit(root, "-c", "core.quotePath=false", "show", "--format=", "--patch", "--no-color", hash)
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

// refreshGitHistory loads the current scope's commit list. The UI calls it on
// panel open and when the user changes the scope; TTL/loading guards keep it
// cheap while the panel is visible.
func (a *App) refreshGitHistory(force bool) {
	root := a.gitRepoRoot()
	if root == "" {
		return
	}
	if !force && time.Since(a.gitHistoryAt) < gitHistoryTTL {
		return
	}
	if a.gitHistoryLoading {
		return
	}
	path := a.gitHistoryPath
	a.gitHistoryLoading = true
	a.gitHistorySeq++
	seq := a.gitHistorySeq
	go func() {
		commits, err := loadGitLog(root, path, 100)
		a.post(func() {
			if seq != a.gitHistorySeq {
				return
			}
			a.gitHistoryLoading = false
			a.gitHistoryAt = time.Now()
			if err != nil {
				a.gitHistoryErr = shortGitError(err)
				a.gitHistory = nil
			} else {
				a.gitHistoryErr = ""
				a.gitHistory = commits
			}
			a.invalidateWindow()
		})
	}()
}

// openSourceControl shows the Source Control page in "changes" mode.
func (a *App) openSourceControl() {
	a.showDrawer = true
	a.drawerTab = 1
	a.gitHistoryMode = false
	a.gitRequestRefresh()
}

func (a *App) openGitHistory(path string) {
	a.closeAllOverlays()
	a.showDrawer = true
	a.drawerTab = 1
	a.gitHistoryMode = true
	a.gitHistoryPath = path
	a.gitHistoryAt = time.Time{}
	a.gitHistoryErr = ""
	a.gitHistory = nil
	a.gitHistoryList.ScrollTo(0)
	a.refreshGitHistory(true)
}

func (a *App) openCommitDiff(hash, subject string) {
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
	a.closeAllOverlays()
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

// gitHistoryPanel is the GitLens-style commit history page in the bottom panel.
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
	a.refreshGitHistory(false)
	scope := "工作区"
	if a.gitHistoryPath != "" {
		scope = a.rel(a.gitHistoryPath)
	}
	header := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.changes", "更改", true, func() {
						a.gitHistoryMode = false
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D { return a.txt("历史", 11.5, a.ui.Text, 600).Layout(gtx) }),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(260)))
					return a.txt(scope, 10, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.workspace", "工作区", true, func() {
						a.gitHistoryPath = ""
						a.gitHistoryAt = time.Time{}
						a.gitHistory = nil
						a.refreshGitHistory(true)
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					tab := a.activeTab()
					enabled := tab != nil
					return a.gitSmallButton(gtx, "git.history.file", "当前文件", enabled, func() {
						if tab := a.activeTab(); tab != nil {
							a.gitHistoryPath = tab.Path
							a.gitHistoryAt = time.Time{}
							a.gitHistory = nil
							a.refreshGitHistory(true)
						}
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.history.refresh", "刷新", true, func() {
						a.gitHistoryAt = time.Time{}
						a.refreshGitHistory(true)
					})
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
			return layout.Center.Layout(gtx, a.txt("没有提交记录", 11.5, a.ui.TextFaint, 400).Layout)
		}
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				return a.gitHistoryList.Layout(gtx, len(a.gitHistory), func(gtx C, i int) D {
					return a.gitHistoryRow(gtx, i, a.gitHistory[i])
				})
			}),
			layout.Stacked(func(gtx C) D {
				return a.listScrollbar(gtx, &a.gitHistoryList, len(a.gitHistory), gtx.Dp(unit.Dp(46)))
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, body),
	)
}

func (a *App) gitHistoryRow(gtx C, i int, c gitCommit) D {
	clk := a.ensurePalClick(5000 + i)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.openCommitDiff(c.Hash, c.Subject)
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(46)))
		gtx.Constraints = layout.Exact(sz)
		if clk.Hovered() {
			fillMax(gtx, withAlpha(a.ui.Accent, 16))
		}
		graphX := gtx.Dp(unit.Dp(15))
		lineW := max(1, gtx.Dp(unit.Dp(1)))
		paint.FillShape(gtx.Ops, a.ui.Line, clip.Rect{Min: image.Pt(graphX, 0), Max: image.Pt(graphX+lineW, sz.Y)}.Op())
		dot := gtx.Dp(unit.Dp(7))
		paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{
			Min: image.Pt(graphX-(dot-lineW)/2, sz.Y/2-dot/2),
			Max: image.Pt(graphX-(dot-lineW)/2+dot, sz.Y/2+dot/2),
		}.Op(gtx.Ops))
		return layout.Inset{Left: unit.Dp(32), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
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
