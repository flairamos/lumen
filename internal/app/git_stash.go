package app

import (
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// Stash panel (S4).
//
// `git stash list` is a reflog; `--format=%gd%x1f%gs%x1f%ci` gives the selector
// (stash@{0}), the reflog subject ("WIP on main: abc123 msg") and the date in
// one parseable line. The panel reuses the same gitBegin/gitGo/gitAction write
// pipeline as the rest of the source-control UI, and the command-palette stash
// actions call these functions instead of building their own commands.

// gitStashEntry is one stored stash.
type gitStashEntry struct {
	Ref     string // stash@{0}
	Subject string // reflog subject
	Branch  string // parsed from the subject, may be empty
	Date    string // ISO date, display only
}

const gitStashTTL = 2 * time.Second

// gitStashRowDp is the fixed row height of the stash list.
const gitStashRowDp = 44

func (e gitStashEntry) message() string {
	if e.Subject == "" {
		return e.Ref
	}
	return e.Subject
}

// parseStashSubjectBranch extracts the branch name from a stash reflog subject
// ("WIP on main: abc1234 msg", "On main: msg").
func parseStashSubjectBranch(subject string) string {
	for _, prefix := range []string{"WIP on ", "On "} {
		if !strings.HasPrefix(subject, prefix) {
			continue
		}
		rest := strings.TrimPrefix(subject, prefix)
		if i := strings.IndexByte(rest, ':'); i > 0 {
			return strings.TrimSpace(rest[:i])
		}
	}
	return ""
}

// parseGitStashList parses `git stash list --format=%gd%x1f%gs%x1f%ci`.
func parseGitStashList(out string) []gitStashEntry {
	var entries []gitStashEntry
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) < 2 {
			continue
		}
		e := gitStashEntry{
			Ref:     strings.TrimSpace(parts[0]),
			Subject: strings.TrimSpace(parts[1]),
		}
		if len(parts) == 3 {
			e.Date = strings.TrimSpace(parts[2])
		}
		e.Branch = parseStashSubjectBranch(e.Subject)
		if e.Ref == "" {
			continue
		}
		entries = append(entries, e)
	}
	return entries
}

// validStashRef accepts only the selector form git itself prints. Stash
// selectors are passed to git as arguments, never through a shell, but an
// unvalidated value from a corrupted reflog must still not become an option.
func validStashRef(ref string) bool {
	if !strings.HasPrefix(ref, "stash@{") || !strings.HasSuffix(ref, "}") {
		return false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(ref, "stash@{"), "}")
	if digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// loadGitStashList reads the stash reflog. It is a read-only query, so it goes
// through the sanitized gitArgs path like status/diff.
func loadGitStashList(root string) ([]gitStashEntry, error) {
	out, err := runGitTimeout(root, 8*time.Second, "stash", "list", "--format=%gd%x1f%gs%x1f%ci")
	if err != nil {
		return nil, err
	}
	return parseGitStashList(out), nil
}

// refreshGitStash reloads the list. TTL and loading guards keep it cheap while
// the panel is visible.
func (a *App) refreshGitStash(force bool) {
	root := a.gitRepoRoot()
	if root == "" {
		return
	}
	if !force && time.Since(a.gitStashAt) < gitStashTTL {
		return
	}
	if a.gitStashLoading {
		return
	}
	a.gitStashLoading = true
	a.gitStashAt = time.Now()
	a.gitStashSeq++
	seq := a.gitStashSeq
	go func() {
		entries, err := loadGitStashList(root)
		a.post(func() {
			if seq != a.gitStashSeq {
				return
			}
			a.gitStashLoading = false
			if err != nil {
				a.gitStashErr = shortGitError(err)
				a.gitStash = nil
			} else {
				a.gitStashErr = ""
				a.gitStash = entries
			}
			a.invalidateWindow()
		})
	}()
}

// --- panel ----------------------------------------------------------------

func (a *App) gitStashPanel(gtx C) D {
	a.ensureGitLoaded()
	root := a.gitRepoRoot()
	if root == "" {
		msg := "未检测到 Git 仓库"
		if a.gitIsLoading() {
			msg = "正在读取 Git 状态…"
		}
		return layout.Center.Layout(gtx, a.txt(msg, 12, a.ui.TextDim, 400).Layout)
	}
	a.refreshGitStash(false)
	header := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.txt("贮藏", 11.5, a.ui.Text, 600).Layout(gtx) }),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.txt(itoa(len(a.gitStash))+" 条", 10, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.stash.push", "贮藏当前更改", !a.gitIsBusy(), a.gitStashPush)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.stash.refresh", "刷新", !a.gitIsBusy(), func() {
						a.gitStashAt = time.Time{}
						a.refreshGitStash(true)
					})
				}),
			)
		})
	}
	body := func(gtx C) D {
		if a.gitStashLoading && len(a.gitStash) == 0 {
			return layout.Center.Layout(gtx, a.txt("正在读取贮藏…", 11.5, a.ui.TextDim, 400).Layout)
		}
		if a.gitStashErr != "" && len(a.gitStash) == 0 {
			return layout.Center.Layout(gtx, a.txt(a.gitStashErr, 11.5, a.ui.Err, 400).Layout)
		}
		if len(a.gitStash) == 0 {
			return a.emptyState(gtx, "check", "没有贮藏", "把当前更改暂时收起来，稍后再恢复", "贮藏当前更改", a.gitStashPush)
		}
		rows := a.gitStash
		rowH := gtx.Dp(unit.Dp(gitStashRowDp))
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				return a.gitStashList.Layout(gtx, len(rows), func(gtx C, i int) D {
					return a.gitStashRow(gtx, i, rows[i])
				})
			}),
			layout.Stacked(func(gtx C) D {
				return a.listScrollbar(gtx, &a.gitStashList, len(rows), rowH)
			}),
			layout.Stacked(func(gtx C) D {
				a.gitStashSecondary(gtx, gtx.Constraints.Max, rows)
				return D{}
			}),
			layout.Stacked(func(gtx C) D { return a.gitStashMenuView(gtx) }),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, body),
	)
}

func (a *App) gitStashRow(gtx C, i int, e gitStashEntry) D {
	rowH := gtx.Dp(unit.Dp(gitStashRowDp))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
	clk := a.overlayAction("git.stash." + e.Ref)
	return clickable(gtx, clk, 0, func(gtx C) D {
		if clickedState(clk) {
			a.gitStashMenu = false
		}
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(5, 1, gtx.Constraints.Max.X-6, rowH-1), a.ui.Surface3,
				float32(gtx.Dp(unit.Dp(5))))
		}
		return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return a.mono(e.Ref, 10, a.ui.Accent).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							return a.txt(e.message(), 11, a.ui.Text, 400).Layout(gtx)
						}),
					)
				}),
				layout.Rigid(func(gtx C) D {
					detail := ""
					if e.Branch != "" {
						detail = "分支 " + e.Branch
					}
					if e.Date != "" {
						if detail != "" {
							detail += " · "
						}
						detail += e.Date
					}
					if detail == "" {
						return D{}
					}
					return a.txt(detail, 9.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
			)
		})
	})
}

// gitStashRowIndexAt maps a y offset inside the list viewport to a row.
func (a *App) gitStashRowIndexAt(gtx C, y int, rows []gitStashEntry) int {
	if len(rows) == 0 {
		return -1
	}
	rowH := gtx.Dp(unit.Dp(gitStashRowDp))
	pos := y + a.gitStashList.Position.Offset
	idx := a.gitStashList.Position.First
	for idx >= 0 && idx < len(rows) {
		if pos < rowH {
			return idx
		}
		pos -= rowH
		idx++
	}
	return -1
}

// gitStashSecondary opens the row menu on right-click. The entry is snapshotted
// here: the list may scroll before the user picks an action.
func (a *App) gitStashSecondary(gtx C, size image.Point, rows []gitStashEntry) {
	if len(rows) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.gitStashListTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.gitStashListTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.gitStashMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		idx := a.gitStashRowIndexAt(gtx, int(pe.Position.Y), rows)
		if idx < 0 {
			continue
		}
		// Like the change list: the first right-click only selects the entry,
		// the menu appears on a right-click of the already selected one.
		if a.gitStashSel != rows[idx].Ref {
			a.gitStashSel = rows[idx].Ref
			a.gitStashMenu = false
			return
		}
		a.gitStashMenu = true
		a.gitStashMenuVal = rows[idx]
		a.gitStashMenuX = int(pe.Position.X)
		a.gitStashMenuY = int(pe.Position.Y)
		a.gitMenu = false
		a.gitHeaderMenu = false
		a.gitHunkMenu = false
		return
	}
}

func (a *App) gitStashMenuView(gtx C) D {
	if !a.gitStashMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitStashMenuEntries(), a.gitStashMenuX, a.gitStashMenuY)
}

func (a *App) gitStashMenuEntries() []contextMenuEntry {
	e := a.gitStashMenuVal
	if e.Ref == "" {
		return nil
	}
	return []contextMenuEntry{
		{id: "git.stash.menu.apply", label: "应用（保留贮藏）", run: func() {
			a.gitStashMenu = false
			a.gitStashApply(e)
		}},
		{id: "git.stash.menu.pop", label: "弹出（应用并删除）", run: func() {
			a.gitStashMenu = false
			a.gitStashPop(e)
		}},
		{id: "git.stash.menu.branch", label: "从贮藏创建分支…", run: func() {
			a.gitStashMenu = false
			a.openGitPrompt("从贮藏创建分支", "新分支名", stashBranchSuggestion(e), func(name string) {
				a.gitStashBranch(e, name)
			})
		}},
		{id: "git.stash.menu.copy", label: "复制贮藏引用", run: func() {
			a.gitStashMenu = false
			a.clipboardText = e.Ref
			a.status = "已复制 " + e.Ref
		}},
		{id: "git.stash.menu.drop", label: "丢弃贮藏…", run: func() {
			a.gitStashMenu = false
			a.askGitStashDrop(e)
		}},
	}
}

func stashBranchSuggestion(e gitStashEntry) string {
	if e.Branch != "" {
		return e.Branch + "-stash"
	}
	return ""
}

// --- actions --------------------------------------------------------------

// gitStashPush stashes the working tree. It is also the command-palette entry
// ("Git: 贮藏当前更改"), so both surfaces share one implementation.
//
// -u also stashes the untracked files: without it a "stash the current
// changes" left the new files behind, which is not what the label promises.
// -m gives the entry a readable name: every automatic stash used to be called
// "WIP on <branch>", so the list could not tell them apart.
func (a *App) gitStashPush() {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitAction("贮藏中…", "已贮藏当前更改", false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "stash", "push", "-u",
			"-m", "Lumen "+time.Now().Format("2006-01-02 15:04:05"))
		return err
	})
}

// gitStashApply restores a stash without deleting it.
func (a *App) gitStashApply(e gitStashEntry) {
	repo, ok := a.stashRepoAndRef(e)
	if !ok {
		return
	}
	ref := e.Ref
	a.gitAction("应用贮藏…", "已应用 "+ref, false, func() error {
		_, err := runGitTimeout(repo, 30*time.Second, "stash", "apply", ref)
		return err
	})
}

// gitStashPop restores a stash and removes it from the list.
func (a *App) gitStashPop(e gitStashEntry) {
	repo, ok := a.stashRepoAndRef(e)
	if !ok {
		return
	}
	ref := e.Ref
	a.gitAction("弹出贮藏…", "已弹出 "+ref, false, func() error {
		_, err := runGitTimeout(repo, 30*time.Second, "stash", "pop", ref)
		return err
	})
}

// gitStashPopLatest is the command-palette "restore the latest stash" action.
func (a *App) gitStashPopLatest() {
	ref := "stash@{0}"
	if len(a.gitStash) > 0 && a.gitStash[0].Ref != "" {
		ref = a.gitStash[0].Ref
	}
	a.gitStashPop(gitStashEntry{Ref: ref})
}

// askGitStashDrop confirms and then discards a stash entry permanently.
func (a *App) askGitStashDrop(e gitStashEntry) {
	if !validStashRef(e.Ref) {
		a.gitNotify("无效的贮藏引用")
		return
	}
	a.openGitConfirm("丢弃贮藏", "丢弃 "+e.Ref+"？此操作不可撤销。", true, func() {
		repo := a.gitRepoRoot()
		if repo == "" {
			return
		}
		ref := e.Ref
		a.gitAction("丢弃贮藏…", "已丢弃 "+ref, false, func() error {
			_, err := runGitTimeout(repo, 20*time.Second, "stash", "drop", ref)
			return err
		})
	})
}

// gitStashBranch creates a branch from a stash and checks it out, dropping the
// stash on success (git does that as part of `stash branch`).
func (a *App) gitStashBranch(e gitStashEntry, name string) {
	name = strings.TrimSpace(name)
	repo, ok := a.stashRepoAndRef(e)
	if !ok {
		return
	}
	if name == "" {
		a.gitNotify("分支名称不能为空")
		return
	}
	ref := e.Ref
	a.gitAction("从贮藏创建分支…", "已创建分支 "+name, false, func() error {
		if !gitBranchNameValid(repo, name) {
			return fmt.Errorf("无效的分支名称")
		}
		_, err := runGitTimeout(repo, 60*time.Second, "stash", "branch", name, ref)
		return err
	})
}

// stashRepoAndRef validates the repo and the stash selector before any command
// line is built.
func (a *App) stashRepoAndRef(e gitStashEntry) (string, bool) {
	if !validStashRef(e.Ref) {
		a.gitNotify("无效的贮藏引用")
		return "", false
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return "", false
	}
	return repo, true
}
