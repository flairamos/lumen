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
		if a.gitSelectedPath != ch.Path {
			a.gitSelectedPath = ch.Path
			a.gitMenu = false
			return
		}
		a.gitMenu = true
		a.gitBranchMenu = false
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
	return gtx.Dp(unit.Dp(26))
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
	entries := []contextMenuEntry{
		{id: "git.menu.diff", label: "查看差异", run: func() {
			a.gitMenu = false
			a.openGitDiffFrom(ch.Path, ch.OrigPath, staged)
		}},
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

// withGitMenu draws the panel content and then the context menu above every
// sibling (commit box, hint rows), so the menu can never be painted over.
func (a *App) withGitMenu(gtx C, listTop int, content layout.Widget) D {
	sz := gtx.Constraints.Max
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(content),
		layout.Stacked(func(gtx C) D { return a.gitMenuViewAt(gtx, listTop) }),
	)
	return D{Size: sz}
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
		if _, err := runGitTimeout(repo, 5*time.Second, "check-ref-format", "--branch", newName); err != nil {
			return fmt.Errorf("无效的分支名称: %w", err)
		}
		_, err := runGitTimeout(repo, 20*time.Second, "branch", "-m", oldName, newName)
		return err
	})
}
