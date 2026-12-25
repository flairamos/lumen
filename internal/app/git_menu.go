package app

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// gitListSecondary registers one pass-through secondary-button region over the
// virtualized change list. Like the file tree, the first right-click selects
// the row and the second opens the menu, so a destructive action can never
// target a row the user has not selected.
func (a *App) gitListSecondary(gtx C, size image.Point, rows []gitListRow) {
	if len(rows) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.gitListTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.gitListTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.gitMenu = false
			a.gitHunkMenu = false
			a.gitHeaderMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		idx := a.gitRowIndexAt(gtx, int(pe.Position.Y), rows)
		if idx < 0 || rows[idx].header {
			continue
		}
		ch := rows[idx].change
		// A right-click inside the expanded preview targets the hunk under the
		// pointer, not the change row. The row menu must not open there: both
		// menus would fight for the same card position.
		if a.gitInlineOpen(ch.Path, rows[idx].staged) {
			blockTop := a.gitRowTopAt(gtx, idx, rows) + gtx.Dp(unit.Dp(26))
			if int(pe.Position.Y) >= blockTop {
				a.gitMenu = false
				a.gitHeaderMenu = false
				a.gitHunkMenu = false
				hunks := a.gitInlineHunks
				hunk, ok := a.gitInlineHunkAt(gtx, int(pe.Position.Y)-blockTop, a.gitInlineStyled)
				if ok && hunk >= 0 && hunk < len(hunks) && hunks[hunk].Complete && !hunks[hunk].IsNewFile {
					a.openGitHunkMenu(buildHunkPatch(hunks[hunk]), ch.DisplayPath(),
						a.gitInlineStaged, int(pe.Position.X), int(pe.Position.Y))
				}
				return
			}
		}
		if a.gitSelectedPath != ch.Path {
			a.gitSelectedPath = ch.Path
			a.gitMenu = false
			a.gitHunkMenu = false
			return
		}
		a.gitMenu = true
		a.gitBranchMenu = false
		a.gitHunkMenu = false
		a.gitHeaderMenu = false
		a.gitStashMenu = false
		a.gitMenuChange = ch
		a.gitMenuStaged = rows[idx].staged
		a.gitMenuConflict = rows[idx].conflict
		a.gitMenuX = int(pe.Position.X)
		a.gitMenuY = int(pe.Position.Y)
		return
	}
}

func (a *App) gitRowHeight(gtx C, row gitListRow) int {
	if row.header {
		return gtx.Dp(unit.Dp(24))
	}
	h := gtx.Dp(unit.Dp(26))
	if a.gitInlineOpen(row.change.Path, row.staged) {
		h += a.gitInlineBlockHeight(gtx)
	}
	return h
}

// gitRowTopAt converts a row index into its y offset inside the change list's
// viewport. It is the inverse of gitRowIndexAt and is exact because every row
// reports its real height through gitRowHeight.
func (a *App) gitRowTopAt(gtx C, idx int, rows []gitListRow) int {
	pos := -a.gitList.Position.Offset
	for i := a.gitList.Position.First; i < idx && i < len(rows); i++ {
		pos += a.gitRowHeight(gtx, rows[i])
	}
	return pos
}

func (a *App) gitRowIndexAt(gtx C, y int, rows []gitListRow) int {
	if len(rows) == 0 {
		return -1
	}
	pos := y + a.gitList.Position.Offset
	idx := a.gitList.Position.First
	for idx >= 0 && idx < len(rows) {
		h := a.gitRowHeight(gtx, rows[idx])
		if pos < h {
			return idx
		}
		pos -= h
		idx++
	}
	return -1
}

// gitListStack draws the change list, its scrollbar, the secondary-button
// pass-through and the context menu in panel-local coordinates.
func (a *App) gitListStack(gtx C, rows []gitListRow, root string, busy bool) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return a.gitList.Layout(gtx, len(rows), func(gtx C, i int) D {
				return a.gitListRow(gtx, rows[i], root, busy)
			})
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, &a.gitList, len(rows), gtx.Dp(unit.Dp(26)))
		}),
		layout.Stacked(func(gtx C) D {
			a.gitListSecondary(gtx, gtx.Constraints.Max, rows)
			return D{}
		}),
	)
	return D{Size: sz}
}

func (a *App) gitMenuEntries() []contextMenuEntry {
	ch := a.gitMenuChange
	if ch.Path == "" {
		return nil
	}
	staged := a.gitMenuStaged
	conflict := a.gitMenuConflict
	// A multi-selection that contains the clicked row acts as a batch: its
	// entries lead the menu, each labelled with the number of rows it hits.
	var entries []contextMenuEntry
	if a.gitSelCount() >= 2 && a.gitRowSelected(ch, staged) {
		entries = append(entries, a.gitSelMenuEntries()...)
	}
	entries = append(entries,
		contextMenuEntry{id: "git.menu.diff", label: "查看差异", run: func() {
			a.gitMenu = false
			a.openGitDiffFrom(ch.Path, ch.OrigPath, staged)
		}},
		contextMenuEntry{id: "git.menu.open", label: "在编辑器中打开文件", run: func() {
			a.gitMenu = false
			root := a.gitRepoRoot()
			if root == "" {
				root = a.root
			}
			if root != "" {
				a.openFile(filepath.Join(root, filepath.FromSlash(ch.Path)))
				a.showDrawer = false
			}
		}},
	)
	// File history and file-level blame (S5/S6). A path that git reports as a
	// wholly untracked directory has no file history to show.
	if !gitUntrackedDir(ch) {
		historyPath := ch.Path
		entries = append(entries,
			contextMenuEntry{id: "git.menu.fileHistory", label: "查看文件历史", run: func() {
				a.gitMenu = false
				root := a.gitRepoRoot()
				if root == "" {
					root = a.root
				}
				if root != "" {
					a.openGitHistory(filepath.Join(root, filepath.FromSlash(historyPath)))
				}
			}},
			contextMenuEntry{id: "git.menu.blame", label: "查看文件 Blame…", run: func() {
				a.gitMenu = false
				root := a.gitRepoRoot()
				if root == "" {
					root = a.root
				}
				if root != "" {
					a.openGitBlame(filepath.Join(root, filepath.FromSlash(historyPath)))
				}
			}},
		)
	}
	if conflict {
		entries = append(entries,
			contextMenuEntry{id: "git.menu.merge", label: "打开合并编辑器", run: func() {
				a.gitMenu = false
				a.openMergeEditor(ch)
			}},
			contextMenuEntry{id: "git.menu.ours", label: "采用本地版本", run: func() {
				a.gitMenu = false
				a.askGitAcceptConflict(ch, "ours")
			}},
			contextMenuEntry{id: "git.menu.theirs", label: "采用远程版本", run: func() {
				a.gitMenu = false
				a.askGitAcceptConflict(ch, "theirs")
			}},
			contextMenuEntry{id: "git.menu.resolved", label: "标记已解决", run: func() {
				a.gitMenu = false
				a.askGitMarkResolved(ch)
			}},
		)
	} else if staged {
		entries = append(entries, contextMenuEntry{id: "git.menu.unstage", label: "取消暂存", run: func() {
			a.gitMenu = false
			a.gitStage(ch.Path, ch.OrigPath, false)
		}})
	} else {
		entries = append(entries, contextMenuEntry{id: "git.menu.stage", label: "暂存更改", run: func() {
			a.gitMenu = false
			a.gitStage(ch.Path, ch.OrigPath, true)
		}})
		if !gitUntrackedDir(ch) {
			entries = append(entries, contextMenuEntry{id: "git.menu.discard", label: "丢弃工作区更改", run: func() {
				a.gitMenu = false
				a.askGitDiscard(ch)
			}})
		}
	}
	entries = append(entries, contextMenuEntry{id: "git.menu.copy", label: "复制路径", run: func() {
		a.gitMenu = false
		root := a.gitRepoRoot()
		if root != "" {
			a.clipboardText = filepath.Join(root, filepath.FromSlash(ch.Path))
		} else {
			a.clipboardText = ch.Path
		}
		a.status = "已复制路径"
	}})
	return entries
}

func (a *App) gitMenuViewAt(gtx C, top int) D {
	if !a.gitMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitMenuEntries(), a.gitMenuX, a.gitMenuY+top)
}

// withGitMenu draws the panel content and then the context menus above every
// sibling (commit box, hint rows), so a menu can never be painted over.
func (a *App) withGitMenu(gtx C, listTop int, content layout.Widget) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(content),
		layout.Stacked(func(gtx C) D { return a.gitMenuViewAt(gtx, listTop) }),
		layout.Stacked(func(gtx C) D { return a.gitHunkMenuViewAt(gtx, listTop) }),
		layout.Stacked(func(gtx C) D { return a.gitHeaderMenuViewAt(gtx) }),
	)
	return D{Size: sz}
}

// gitHeaderSecondary opens the advanced header menu on right-click (S0). The
// header keeps only the high-frequency fetch/pull/push buttons; force push,
// pull strategy and "stash current changes" live here instead of taking row
// space. The region is a pass-through, so the header buttons keep working.
func (a *App) gitHeaderSecondary(gtx C, content layout.Widget) D {
	macro := op.Record(gtx.Ops)
	dims := content(gtx)
	call := macro.Stop()
	call.Add(gtx.Ops)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return dims
	}
	func() {
		defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.gitHeaderTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.gitHeaderTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.gitHeaderMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		a.gitHeaderMenu = true
		a.gitMenu = false
		a.gitHunkMenu = false
		a.gitBranchMenu = false
		a.gitStashMenu = false
		a.gitHeaderMenuX = int(pe.Position.X)
		a.gitHeaderMenuY = int(pe.Position.Y)
		return dims
	}
	return dims
}

// gitHeaderMenuEntries are the advanced remote/stash actions. Force push is
// always --force-with-lease and goes through the confirmation card; plain
// --force is never offered.
func (a *App) gitHeaderMenuEntries() []contextMenuEntry {
	return []contextMenuEntry{
		{id: "git.header.stash", label: "贮藏当前更改", run: func() {
			a.gitHeaderMenu = false
			a.gitStashPush()
		}},
		{id: "git.header.pull.ff", label: "拉取：仅快进（--ff-only）", run: func() {
			a.gitHeaderMenu = false
			a.gitPullWith("--ff-only")
		}},
		{id: "git.header.pull.rebase", label: "拉取：变基（--rebase）", run: func() {
			a.gitHeaderMenu = false
			a.gitPullWith("--rebase")
		}},
		{id: "git.header.pull.merge", label: "拉取：合并（--no-ff）", run: func() {
			a.gitHeaderMenu = false
			a.gitPullWith("--no-ff")
		}},
		{id: "git.header.forcePush", label: "强制推送（--force-with-lease）…", run: func() {
			a.gitHeaderMenu = false
			a.gitPushForce()
		}},
		{id: "git.header.tag", label: "新建标签（当前提交）…", run: func() {
			a.gitHeaderMenu = false
			a.openGitCreateTagAt("")
		}},
		{id: "git.header.tagDelete", label: "删除标签…", run: func() {
			a.gitHeaderMenu = false
			a.pickGitDeleteTag()
		}},
		{id: "git.header.remotes", label: "管理远端…", run: func() {
			a.gitHeaderMenu = false
			a.openGitRemoteManager()
		}},
	}
}

func (a *App) gitHeaderMenuViewAt(gtx C) D {
	if !a.gitHeaderMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitHeaderMenuEntries(), a.gitHeaderMenuX, a.gitHeaderMenuY)
}

// gitBranchListSecondary is the branch-sidebar counterpart.
func (a *App) gitBranchListSecondary(gtx C, size image.Point, rows []gitBranchRow) {
	if len(rows) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.gitBranchListTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.gitBranchListTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.gitBranchMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		idx := a.gitBranchRowIndexAt(gtx, int(pe.Position.Y), rows)
		if idx < 0 || rows[idx].header || rows[idx].branch.Name == "" {
			continue
		}
		b := rows[idx].branch
		if a.gitBranchSelected != b.Name {
			a.gitBranchSelected = b.Name
			a.gitBranchMenu = false
			return
		}
		a.gitBranchMenu = true
		a.gitMenu = false
		a.gitBranchMenuValue = b
		a.gitBranchMenuX = int(pe.Position.X)
		a.gitBranchMenuY = int(pe.Position.Y)
		return
	}
}

func (a *App) gitBranchRowIndexAt(gtx C, y int, rows []gitBranchRow) int {
	if len(rows) == 0 {
		return -1
	}
	pos := y + a.gitBranchList.Position.Offset
	idx := a.gitBranchList.Position.First
	for idx >= 0 && idx < len(rows) {
		h := gtx.Dp(unit.Dp(26))
		if rows[idx].header {
			h = gtx.Dp(unit.Dp(24))
		}
		if pos < h {
			return idx
		}
		pos -= h
		idx++
	}
	return -1
}

func (a *App) gitBranchListStack(gtx C, rows []gitBranchRow) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return a.gitBranchList.Layout(gtx, len(rows), func(gtx C, i int) D {
				return a.gitBranchRow(gtx, rows[i])
			})
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, &a.gitBranchList, len(rows), gtx.Dp(unit.Dp(26)))
		}),
		layout.Stacked(func(gtx C) D {
			a.gitBranchListSecondary(gtx, gtx.Constraints.Max, rows)
			return D{}
		}),
	)
	return D{Size: sz}
}

func (a *App) gitBranchMenuEntries() []contextMenuEntry {
	b := a.gitBranchMenuValue
	if b.Name == "" {
		return nil
	}
	var entries []contextMenuEntry
	if !b.Remote && !b.Current {
		entries = append(entries,
			contextMenuEntry{id: "git.branch.menu.checkout", label: "检出分支", run: func() {
				a.gitBranchMenu = false
				a.gitCheckout(b.Name)
			}},
			contextMenuEntry{id: "git.branch.menu.delete", label: "删除本地分支", run: func() {
				a.gitBranchMenu = false
				a.askGitDeleteBranch(b.Name)
			}},
		)
	}
	if !b.Remote {
		entries = append(entries, contextMenuEntry{id: "git.branch.menu.rename", label: "重命名分支", run: func() {
			a.gitBranchMenu = false
			a.openGitPrompt("重命名分支", "新分支名", b.Name, func(name string) {
				a.gitRenameBranch(b.Name, name)
			})
		}})
	}
	entries = append(entries, contextMenuEntry{id: "git.branch.menu.tag", label: "在此分支创建标签…", run: func() {
		a.gitBranchMenu = false
		a.openGitCreateTagAt(b.Name)
	}})
	entries = append(entries, contextMenuEntry{id: "git.branch.menu.copy", label: "复制分支名", run: func() {
		a.gitBranchMenu = false
		a.clipboardText = b.Name
		a.status = "已复制分支名"
	}})
	return entries
}

func (a *App) gitBranchMenuViewAt(gtx C, top int) D {
	if !a.gitBranchMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitBranchMenuEntries(), a.gitBranchMenuX, a.gitBranchMenuY+top)
}

func (a *App) withGitBranchMenu(gtx C, listTop int, content layout.Widget) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(content),
		layout.Stacked(func(gtx C) D { return a.gitBranchMenuViewAt(gtx, listTop) }),
	)
	return D{Size: sz}
}

// gitRenameBranch renames a local branch with the user-provided name.
func (a *App) gitRenameBranch(oldName, newName string) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.gitBegin("重命名分支…") {
		return
	}
	a.gitGo("已重命名分支为 "+newName, false, func() error {
		if !gitBranchNameValid(repo, oldName) || !gitBranchNameValid(repo, newName) {
			return fmt.Errorf("无效的分支名称")
		}
		_, err := runGitTimeout(repo, 20*time.Second, "branch", "-m", oldName, newName)
		return err
	})
}
