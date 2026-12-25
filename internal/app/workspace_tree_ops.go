package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// treeListSecondary registers one pass-through secondary-button area over the
// whole virtualized list, then maps the pointer position to the visible row.
// Registering one area avoids the row-callback/local-transform ambiguity that
// can make a right click on a file open the context menu of a nearby folder.
func (a *App) treeListSecondary(gtx C, size image.Point) {
	if len(a.treeRows) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.treeListTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.treeListTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		rowH := gtx.Dp(unit.Dp(26))
		idx := a.treeRowIndexAt(int(pe.Position.Y), rowH)
		if idx < 0 {
			continue
		}
		a.openTreeMenu(a.treeRows[idx], int(pe.Position.X), int(pe.Position.Y))
		return
	}
}

// treeRowIndexAt maps a list-local Y coordinate to a treeRows index, taking
// the scrolling list's first visible row and pixel offset into account.
func (a *App) treeRowIndexAt(y, rowH int) int {
	if rowH <= 0 || len(a.treeRows) == 0 {
		return -1
	}
	pos := y + a.treeList.Position.Offset
	idx := a.treeList.Position.First + pos/rowH
	if pos < 0 || idx < 0 || idx >= len(a.treeRows) {
		return -1
	}
	return idx
}

func (a *App) openTreeMenu(r treeRow, x, y int) {
	a.showSidebar = true
	a.sidebarTab = 0
	// Like Explorer: the first right-click only selects the row. The context
	// menu appears on a right-click of the already-selected file/folder, so a
	// destructive action can never target a row the user did not select first.
	if a.treeSelected != r.Path {
		a.treeSelected = r.Path
		a.treeMenu = false
		return
	}
	a.treeMenu = true
	a.treeMenuPath = r.Path
	a.treeMenuDir = r.Dir
	a.treeMenuX = x
	a.treeMenuY = y
}

func (a *App) treeMenuParent() string {
	if a.treeMenuDir {
		return a.treeMenuPath
	}
	return filepath.Dir(a.treeMenuPath)
}

// treeMenuEntries builds the file/folder context menu out of the shared
// contextMenuEntry, so the tree menu is drawn by the same card as every other
// right-click menu in the workbench.
func (a *App) treeMenuEntries() []contextMenuEntry {
	// Snapshot the target when the menu is built. The menu is rendered inside
	// the same card as the tree rows; a pointer event from an underlying row
	// must never be able to retarget the delete action after the menu opened.
	path := a.treeMenuPath
	parent := a.treeMenuParent()
	const idPrefix = "tree.menu."
	// Like the git menus, every entry closes the menu itself: the shared card
	// leaves that to its entries.
	close := func(run func()) func() {
		return func() {
			a.treeMenu = false
			run()
		}
	}
	entries := []contextMenuEntry{
		{id: idPrefix + "newfile", label: "新建文件", run: close(func() { a.openTreePrompt("file", parent, "") })},
		{id: idPrefix + "newdir", label: "新建文件夹", run: close(func() { a.openTreePrompt("dir", parent, "") })},
	}
	if path != "" && !strings.EqualFold(path, a.root) {
		deleteLabel := "删除文件"
		if st, err := os.Lstat(path); err == nil && st.IsDir() {
			deleteLabel = "删除文件夹"
		}
		entries = append(entries,
			contextMenuEntry{id: idPrefix + "rename", label: "重命名", run: close(func() {
				a.openTreePrompt("rename", filepath.Dir(path), path)
			})},
			contextMenuEntry{id: idPrefix + "delete", label: deleteLabel, run: close(func() { a.openTreeDelete(path) })},
		)
	}
	if path != "" {
		entries = append(entries, contextMenuEntry{id: idPrefix + "copy", label: "复制路径", run: close(func() {
			a.clipboardText = path
			a.status = "已复制路径"
		})})
	}
	return entries
}

// treeMenuView is the file/folder context menu: the shared contextMenuView,
// anchored at the right-clicked row. A negative anchor (a click above the
// card's origin) falls back to the card's inset instead of the edge.
func (a *App) treeMenuView(gtx C) D {
	if !a.treeMenu || a.treeMenuPath == "" {
		return D{}
	}
	x, y := a.treeMenuX, a.treeMenuY
	if x < 0 {
		x = gtx.Dp(unit.Dp(8))
	}
	if y < 0 {
		y = gtx.Dp(unit.Dp(8))
	}
	return a.contextMenuView(gtx, a.treeMenuEntries(), x, y)
}

func (a *App) openTreePrompt(kind, parent, oldPath string) {
	if a.root == "" {
		a.status = "请先打开工作区"
		return
	}
	if !a.pathInsideRootResolved(parent) {
		a.status = "目标位置不在工作区内"
		return
	}
	name := ""
	switch kind {
	case "file":
		name = "untitled.go"
	case "dir":
		name = "新建文件夹"
	case "rename":
		name = filepath.Base(oldPath)
		if name == "." || name == string(filepath.Separator) {
			name = ""
		}
	}
	a.treeMenu = false
	a.treePrompt = true
	a.treeConfirm = false
	a.treePromptKind = kind
	a.treePromptParent = parent
	a.treePromptOld = oldPath
	a.treePromptInput.SetText(name)
	a.treePromptInput.SetCaret(len([]rune(name)), len([]rune(name)))
	a.focusTag = &a.treePromptInput
}

func (a *App) treePromptTitle() string {
	switch a.treePromptKind {
	case "dir":
		return "新建文件夹"
	case "rename":
		return "重命名"
	default:
		return "新建文件"
	}
}

func (a *App) treePromptOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(460)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(60))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10), Top: unit.Dp(11), Bottom: unit.Dp(11)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt(a.treePromptTitle(), 11.5, a.ui.TextDim, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)} }),
				layout.Flexed(1, func(gtx C) D { return a.textField(gtx, &a.treePromptInput, "名称", 30, 6) }),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, a.overlayAction("tree.prompt.ok"), "↵", 14, a.ui.Accent, a.applyTreePrompt)
				}),
			)
		})
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) ensureTreeMaps() {
	if a.treeExpanded == nil {
		a.treeExpanded = make(map[string]bool)
	}
}

func (a *App) applyTreePrompt() {
	a.ensureTreeMaps()
	name := strings.TrimSpace(a.treePromptInput.Text())
	if !validTreeName(name) {
		a.status = "名称无效：不能为空或包含路径分隔符"
		return
	}
	parent := a.treePromptParent
	if !a.pathInsideRootResolved(parent) {
		a.status = "目标位置不在工作区内"
		return
	}
	target := filepath.Join(parent, name)
	if !a.pathInsideRootResolved(target) {
		a.status = "目标位置不在工作区内"
		return
	}
	if a.treePromptKind == "rename" {
		oldPath := a.treePromptOld
		if oldPath == "" || !a.pathInsideRootResolved(oldPath) {
			a.status = "原路径无效"
			return
		}
		if filepath.Clean(oldPath) == filepath.Clean(target) {
			a.treePrompt = false
			return
		}
		if _, err := os.Stat(target); err == nil {
			a.status = "目标已存在：" + name
			return
		}
		isDir := false
		if st, err := os.Stat(oldPath); err == nil {
			isDir = st.IsDir()
		}
		if err := os.Rename(oldPath, target); err != nil {
			a.status = "重命名失败: " + err.Error()
			return
		}
		a.retargetAfterRename(oldPath, target, isDir)
		a.treePrompt = false
		a.treeExpanded[parent] = true
		a.scanTree()
		a.rebuildTreeRows()
		a.gitRequestRefresh()
		a.status = "已重命名为 " + name
		a.focusEditor()
		return
	}

	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		a.status = "父目录不存在"
		return
	}
	var err error
	if a.treePromptKind == "dir" {
		err = os.Mkdir(target, 0o755)
	} else {
		var f *os.File
		// #nosec G302 -- workspace source files are meant to be readable by go, git and other tools.
		f, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if f != nil {
			_ = f.Close()
		}
	}
	if err != nil {
		a.status = "创建失败: " + err.Error()
		return
	}
	a.treePrompt = false
	a.treeExpanded[parent] = true
	a.scanTree()
	a.rebuildTreeRows()
	a.gitRequestRefresh()
	if a.treePromptKind == "dir" {
		a.status = "已新建文件夹 " + name
		a.focusEditor()
		return
	}
	a.status = "已新建文件 " + name
	a.openFile(target)
	a.focusEditor()
}

func (a *App) openTreeDelete(path string) {
	a.treeConfirm = false
	a.treeConfirmPath = ""
	a.treeConfirmDir = false
	if path == "" || !a.pathInsideRootResolved(path) || strings.EqualFold(path, a.root) {
		a.status = "不能删除工作区根目录"
		return
	}
	st, err := os.Lstat(path)
	if err != nil {
		a.status = "删除失败: " + err.Error()
		return
	}
	dir := st.IsDir()
	if a.treeHasDirty(path, dir) {
		a.status = "有未保存的文件，无法删除"
		return
	}
	a.treeMenu = false
	a.treeConfirm = true
	a.treeConfirmPath = path
	a.treeConfirmDir = dir
}

func (a *App) treeConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(480)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(92))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	name := filepath.Base(a.treeConfirmPath)
	// Re-check the target on every frame. A previous folder confirmation must
	// never leak its wording into a later file deletion (and vice versa).
	dir := a.treeConfirmDir
	if st, err := os.Lstat(a.treeConfirmPath); err == nil {
		dir = st.IsDir()
		a.treeConfirmDir = dir
	}
	msg := "确定要删除文件「" + name + "」吗？此操作不可撤销。"
	if dir {
		msg = "确定要删除文件夹「" + name + "」及其全部内容吗？此操作不可撤销。"
	}
	content := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(14), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.txt(msg, 11, a.ui.Text, 500).Layout(gtx) }),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(12)))} }),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.treeDialogButton(gtx, "取消", "tree.confirm.cancel", func() { a.treeConfirm = false })
						}),
						layout.Rigid(func(gtx C) D {
							return a.treeDialogButton(gtx, "删除", "tree.confirm.delete", a.applyTreeDelete)
						}),
					)
				}),
			)
		})
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) treeDialogButton(gtx C, label, id string, run func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && run != nil {
			run()
		}
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
		}
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return a.txt(label, 10.5, a.ui.Text, 500).Layout(gtx)
		})
	})
}

func (a *App) applyTreeDelete() {
	path := a.treeConfirmPath
	if path == "" || !a.pathInsideRootResolved(path) || strings.EqualFold(path, a.root) {
		a.status = "不能删除工作区根目录"
		a.treeConfirm = false
		return
	}
	st, err := os.Lstat(path)
	if err != nil {
		a.status = "删除失败: " + err.Error()
		a.treeConfirm = false
		return
	}
	dir := st.IsDir()
	a.treeConfirmDir = dir
	if a.treeHasDirty(path, dir) {
		a.status = "有未保存的文件，无法删除"
		a.treeConfirm = false
		return
	}
	for i := len(a.tabs) - 1; i >= 0; i-- {
		if pathUnder(a.tabs[i].Path, path, dir) {
			a.forceCloseTab(i)
		}
	}
	if dir {
		err = os.RemoveAll(path)
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		a.status = "删除失败: " + err.Error()
		a.treeConfirm = false
		return
	}
	for p := range a.treeExpanded {
		if pathUnder(p, path, dir) {
			delete(a.treeExpanded, p)
		}
	}
	if a.treeSelected != "" && pathUnder(a.treeSelected, path, dir) {
		a.treeSelected = ""
	}
	a.treeConfirm = false
	a.scanTree()
	a.rebuildTreeRows()
	a.gitRequestRefresh()
	a.status = "已删除 " + filepath.Base(path)
	a.focusEditor()
}

func (a *App) treeHasDirty(path string, dir bool) bool {
	for _, tab := range a.allTabs() {
		if tab.Dirty && pathUnder(tab.Path, path, dir) {
			return true
		}
	}
	return false
}

func (a *App) retargetAfterRename(oldPath, newPath string, dir bool) {
	a.ensureTreeMaps()
	for p := range a.treeExpanded {
		if pathUnder(p, oldPath, dir) {
			suffix := strings.TrimPrefix(p, oldPath)
			delete(a.treeExpanded, p)
			a.treeExpanded[newPath+suffix] = true
		}
	}
	for _, tab := range a.allTabs() {
		if !pathUnder(tab.Path, oldPath, dir) {
			continue
		}
		oldTabPath := tab.Path
		suffix := strings.TrimPrefix(oldTabPath, oldPath)
		a.closeInLSP(tab)
		tab.Path = newPath + suffix
		if oldClk, ok := a.tabClicks[oldTabPath]; ok {
			delete(a.tabClicks, oldTabPath)
			a.tabClicks[tab.Path] = oldClk
		}
		if oldClose, ok := a.tabClose[oldTabPath]; ok {
			delete(a.tabClose, oldTabPath)
			a.tabClose[tab.Path] = oldClose
		}
		a.openInLSP(tab)
	}
	if a.treeSelected != "" && pathUnder(a.treeSelected, oldPath, dir) {
		a.treeSelected = newPath + strings.TrimPrefix(a.treeSelected, oldPath)
	}
	a.updateProblems()
}

func pathUnder(path, base string, dir bool) bool {
	if path == "" || base == "" {
		return false
	}
	if strings.EqualFold(path, base) {
		return true
	}
	if !dir {
		return false
	}
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (a *App) pathInsideRoot(path string) bool {
	if a.root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(a.root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// pathInsideRootResolved is pathInsideRoot with symlinks resolved on both
// sides: a link inside the workspace must not redirect an operation to a file
// outside it. Paths whose parent cannot be resolved are rejected, because the
// operation would fail anyway.
func (a *App) pathInsideRootResolved(path string) bool {
	if !a.pathInsideRoot(path) {
		return false
	}
	root, err := filepath.EvalSymlinks(a.root)
	if err != nil {
		return false
	}
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	} else {
		dir, derr := filepath.EvalSymlinks(filepath.Dir(path))
		if derr != nil {
			return false
		}
		target = filepath.Join(dir, filepath.Base(path))
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// isNetworkPath reports a UNC path. Opening one makes Windows authenticate to
// the remote share, so callers that act on a server- or document-supplied path
// must refuse it.
func isNetworkPath(path string) bool {
	return strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//")
}

func validTreeName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	if strings.ContainsAny(name, `<>:"|?*`) {
		return false
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if isReservedDeviceName(name) {
		return false
	}
	return true
}

// isReservedDeviceName reports the Windows device names that resolve to a
// device instead of a file in every directory, with or without an extension.
func isReservedDeviceName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	switch strings.ToUpper(strings.TrimSpace(base)) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

func (a *App) closeTreeSubOverlays() {
	hadFocus := a.treePrompt || a.treeConfirm
	a.treeMenu = false
	a.treePrompt = false
	a.treeConfirm = false
	if hadFocus {
		a.focusTag = nil
		a.focusEditor()
	}
}

// applyTreeRebuildPending commits an expand/collapse toggled by a row callback
// once the virtualized list has finished iterating. Mutating treeRows from
// inside the row callback made the tree look unexpandable (and could panic the
// list when its slice length changed mid-layout).
func (a *App) applyTreeRebuildPending() {
	if !a.treeRebuildPending {
		return
	}
	a.treeRebuildPending = false
	a.rebuildTreeRows()
	a.invalidateWindow()
}
