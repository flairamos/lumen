package app

import (
	"fmt"
	"strings"

	"gioui.org/io/key"
)

// Multi-selection of the change list. Ctrl+Click toggles a row, Shift+Click
// selects the range from the last clicked row, and the row menu of a selected
// row offers batch stage / unstage / discard. A row is identified by its path
// and the side it is listed on (staged index or working tree), the same
// identity its clickable uses, so a path shown on both sides ("MM") is two rows
// and "unstage" can never hit the working-tree side.
//
// Every helper runs on the UI goroutine. The batch actions snapshot the
// selection before they start and hand that copy to the action goroutine: the
// status refresh that follows the first `git add` reorders the list, and the
// loop must keep targeting what the user picked.

// gitSelRow is one selected change-list row.
type gitSelRow struct {
	change   gitChange
	staged   bool // listed on the staged (index) side
	conflict bool
}

// gitRowKey is the identity of one change-list row.
func gitRowKey(ch gitChange, staged bool) string {
	return fmt.Sprintf("git.row.%s\x00%t", ch.Path, staged)
}

// gitRowSelected reports whether the row is part of the multi-selection.
func (a *App) gitRowSelected(ch gitChange, staged bool) bool {
	return a.gitSelRows[gitRowKey(ch, staged)]
}

// gitSelCount returns the number of selected rows.
func (a *App) gitSelCount() int { return len(a.gitSelRows) }

// gitRowClicked applies one primary click on a change row. A plain click keeps
// the single-row behaviour: it expands the row's preview and drops the
// multi-selection. Ctrl+Click toggles the row without touching the preview,
// Shift+Click replaces the selection with the range from the anchor row.
func (a *App) gitRowClicked(idx int, ch gitChange, staged bool, mods key.Modifiers) {
	k := gitRowKey(ch, staged)
	ctrl := mods.Contain(key.ModCtrl) || mods.Contain(key.ModShortcut)
	switch {
	case ctrl:
		a.toggleGitSelRow(k)
		a.gitSelAnchor, a.gitSelAnchorKey = idx, k
	case mods.Contain(key.ModShift) && a.gitSelAnchorKey != "":
		a.gitSelRange(idx)
	default:
		a.clearGitSel()
		a.gitSelAnchor, a.gitSelAnchorKey = idx, k
		a.toggleGitInline(ch, staged)
	}
}

func (a *App) toggleGitSelRow(k string) {
	sel := a.gitSelRows
	if sel == nil {
		sel = make(map[string]bool)
	}
	if sel[k] {
		delete(sel, k)
	} else {
		sel[k] = true
	}
	a.gitSelRows = sel
}

// gitSelRange replaces the multi-selection with every change row between the
// anchor and index; header rows are skipped. The range is computed from row
// indexes, so rows that are scrolled out of the virtualized list take part
// just the same.
func (a *App) gitSelRange(idx int) {
	sel := make(map[string]bool)
	lo, hi := min(a.gitSelAnchor, idx), max(a.gitSelAnchor, idx)
	for i := max(0, lo); i <= hi && i < len(a.gitListRows); i++ {
		row := a.gitListRows[i]
		if row.header || row.change.Path == "" {
			continue
		}
		sel[gitRowKey(row.change, row.staged)] = true
	}
	if len(sel) == 0 {
		a.gitSelRows = nil
		return
	}
	a.gitSelRows = sel
}

// clearGitSel drops the multi-selection and its anchor.
func (a *App) clearGitSel() {
	a.gitSelRows = nil
	a.gitSelAnchor, a.gitSelAnchorKey = 0, ""
}

// pruneGitSel drops selected rows that a status refresh no longer lists (a
// staged row vanishes once it is committed, an unstaged row once it is staged)
// and the anchor with them.
func (a *App) pruneGitSel(changes []gitChange) {
	if len(a.gitSelRows) == 0 {
		return
	}
	live := make(map[string]bool, len(changes)*2)
	for _, ch := range changes {
		switch {
		case ch.Conflicted():
			live[gitRowKey(ch, false)] = true
		default:
			if ch.Staged() {
				live[gitRowKey(ch, true)] = true
			}
			if ch.Unstaged() {
				live[gitRowKey(ch, false)] = true
			}
		}
	}
	sel := make(map[string]bool, len(a.gitSelRows))
	for k := range a.gitSelRows {
		if live[k] {
			sel[k] = true
		}
	}
	if len(sel) == 0 {
		a.clearGitSel()
		return
	}
	a.gitSelRows = sel
	if !sel[a.gitSelAnchorKey] {
		a.gitSelAnchorKey = ""
	}
}

// gitSelSnapshot lists the selected rows in status order. It is built from the
// selection keys and the current status, not from the laid-out rows, so it is
// the same before and after a frame.
func (a *App) gitSelSnapshot() []gitSelRow {
	if len(a.gitSelRows) == 0 {
		return nil
	}
	a.gitMu.Lock()
	changes := append([]gitChange(nil), a.gitChanges...)
	a.gitMu.Unlock()
	var out []gitSelRow
	for _, ch := range changes {
		if ch.Conflicted() {
			if a.gitSelRows[gitRowKey(ch, false)] {
				out = append(out, gitSelRow{change: ch, conflict: true})
			}
			continue
		}
		if ch.Staged() && a.gitSelRows[gitRowKey(ch, true)] {
			out = append(out, gitSelRow{change: ch, staged: true})
		}
		if ch.Unstaged() && a.gitSelRows[gitRowKey(ch, false)] {
			out = append(out, gitSelRow{change: ch})
		}
	}
	return out
}

// gitSelMenuEntries are the batch actions of the row menu. Each is offered only
// when the selection has a row it can act on, and the label carries that count.
func (a *App) gitSelMenuEntries() []contextMenuEntry {
	var stage, unstage, discard int
	for _, r := range a.gitSelSnapshot() {
		switch {
		case r.conflict:
			// Conflicts are resolved through their own menu entries.
		case r.staged:
			unstage++
		default:
			stage++
			if !gitUntrackedDir(r.change) {
				discard++
			}
		}
	}
	var entries []contextMenuEntry
	if stage > 0 {
		entries = append(entries, contextMenuEntry{id: "git.menu.selStage",
			label: fmt.Sprintf("暂存所选（%d）", stage), run: func() {
				a.gitMenu = false
				a.gitStageSelected(true)
			}})
	}
	if unstage > 0 {
		entries = append(entries, contextMenuEntry{id: "git.menu.selUnstage",
			label: fmt.Sprintf("取消暂存所选（%d）", unstage), run: func() {
				a.gitMenu = false
				a.gitStageSelected(false)
			}})
	}
	if discard > 0 {
		entries = append(entries, contextMenuEntry{id: "git.menu.selDiscard",
			label: fmt.Sprintf("丢弃所选更改（%d）", discard), run: func() {
				a.gitMenu = false
				a.askGitDiscardSelected()
			}})
	}
	return entries
}

// gitStageSelected stages, or with stage false unstages, every selected row of
// that side in one serialized action. Conflicted rows and rows already on the
// target side are left alone; one failing path does not stop the others.
func (a *App) gitStageSelected(stage bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	var rows []gitSelRow
	for _, r := range a.gitSelSnapshot() {
		if !r.conflict && r.staged != stage {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		if stage {
			a.gitNotify("所选更改都已暂存")
		} else {
			a.gitNotify("所选更改都不在暂存区")
		}
		return
	}
	label, success := fmt.Sprintf("正在取消暂存 %d 项…", len(rows)), fmt.Sprintf("已取消暂存 %d 项", len(rows))
	if stage {
		label, success = fmt.Sprintf("正在暂存 %d 项…", len(rows)), fmt.Sprintf("已暂存 %d 项", len(rows))
	}
	a.gitAction(label, success, false, func() error {
		var failed []string
		for _, r := range rows {
			if err := gitStagePath(repo, r.change.Path, r.change.OrigPath, stage); err != nil {
				failed = append(failed, r.change.DisplayPath()+": "+shortGitError(err))
			}
		}
		return gitBatchError(len(rows), failed)
	})
}

// askGitDiscardSelected confirms and then discards the working-tree changes of
// every selected unstaged row. Untracked files are deleted; untracked
// directories and conflicted rows are skipped (the single-row rules apply to
// the batch as well) and the card spells out every count.
func (a *App) askGitDiscardSelected() {
	var tracked, untracked []gitChange
	skipped := 0
	for _, r := range a.gitSelSnapshot() {
		if r.conflict || r.staged {
			continue
		}
		switch {
		case gitUntrackedDir(r.change):
			skipped++
		case r.change.Index == '?' && r.change.Worktree == '?':
			untracked = append(untracked, r.change)
		default:
			tracked = append(tracked, r.change)
		}
	}
	if len(tracked)+len(untracked) == 0 {
		a.gitNotify("所选更改中没有可丢弃的工作区更改")
		return
	}
	msg := fmt.Sprintf("还原 %d 个所选文件的本地更改？此操作不可撤销。", len(tracked))
	if len(untracked) > 0 {
		msg = fmt.Sprintf("还原 %d 个文件并删除 %d 个未跟踪文件？此操作不可撤销。", len(tracked), len(untracked))
	}
	if skipped > 0 {
		msg += fmt.Sprintf("（%d 个未跟踪目录不会被删除）", skipped)
	}
	changes := append(tracked, untracked...)
	label := fmt.Sprintf("正在放弃 %d 项更改…", len(changes))
	success := fmt.Sprintf("已放弃 %d 项更改", len(changes))
	a.openGitConfirm("放弃所选更改", msg, true, func() {
		a.gitDiscardChanges(changes, label, success)
	})
}

// gitBatchError summarizes a batch in which some paths failed. The first few
// failures are quoted so the feedback line stays one readable line.
func gitBatchError(total int, failed []string) error {
	if len(failed) == 0 {
		return nil
	}
	const shown = 3
	head := failed[:min(shown, len(failed))]
	msg := fmt.Sprintf("%d/%d 项失败: %s", len(failed), total, strings.Join(head, "; "))
	if len(failed) > shown {
		msg += "…"
	}
	return fmt.Errorf("%s", msg)
}
