package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"sort"
	"strings"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"lumen/internal/lsp"
)

// pickerItem is one row in the generic LSP result picker.
type pickerItem struct {
	Icon   string
	Label  string
	Detail string
	Run    func()
}

func (a *App) openPicker(title string, items []pickerItem) {
	if len(items) == 0 {
		a.status = "没有可用的结果"
		return
	}
	a.closeAllOverlays()
	a.showPicker = true
	a.pickerTitle = title
	a.pickerItems = items
	a.pickerSel = 0
	a.pickerLive = false
	a.pickerErr = ""
	a.pickerInput.SetText("")
	a.focusTag = &a.pickerInput
}

func (a *App) filteredPickerItems() []pickerItem {
	q := strings.ToLower(strings.TrimSpace(a.pickerInput.Text()))
	if q == "" {
		return a.pickerItems
	}
	var out []pickerItem
	for _, it := range a.pickerItems {
		if strings.Contains(strings.ToLower(it.Label), q) || strings.Contains(strings.ToLower(it.Detail), q) {
			out = append(out, it)
		}
	}
	return out
}

func (a *App) runPickerSelection() {
	items := a.filteredPickerItems()
	if a.pickerSel < 0 || a.pickerSel >= len(items) {
		return
	}
	item := items[a.pickerSel]
	a.showPicker = false
	item.Run()
}

// --- asynchronous LSP actions ----------------------------------------------
//
// Every function below posts its request to a background goroutine and applies
// the answer from a closure queued with a.post. Running the request inline used
// to block the Gio frame loop for up to six seconds per invocation, which froze
// the whole window while gopls was busy.

// openReferences looks up every reference of the symbol at the caret.
func (a *App) openReferences() {
	tab := a.requireGoTab("查找引用")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("查找引用")
		return
	}
	path := tab.Path
	line, col := cursorSourcePos(tab)
	service := a.lsp
	a.status = "正在查找引用…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		locations, err := service.References(ctx, path, line, col, true)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("查找引用", err)
				return
			}
			if len(locations) == 0 {
				a.status = "未找到引用"
				return
			}
			items := a.referenceItems(locations)
			a.openPicker(fmt.Sprintf("引用 · %d 处", len(items)), items)
		})
	}()
}

// referenceItems builds the picker rows for reference locations. UI goroutine.
func (a *App) referenceItems(locations []lsp.Location) []pickerItem {
	items := make([]pickerItem, 0, len(locations))
	for _, loc := range locations {
		loc := loc
		path := lsp.URIToPath(loc.URI)
		lineNo := loc.Range.Start.Line + 1
		colNo := loc.Range.Start.Character + 1
		items = append(items, pickerItem{
			Icon:   "↗",
			Label:  fmt.Sprintf("%s:%d:%d", filepathBase(path), lineNo, colNo),
			Detail: a.rel(path),
			Run:    func() { a.openLocation(loc) },
		})
	}
	return items
}

// openSymbols lists the document symbols of the active tab.
func (a *App) openSymbols() {
	tab := a.requireGoTab("文件符号")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("获取符号")
		return
	}
	path := tab.Path
	service := a.lsp
	a.status = "正在获取符号…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		symbols, err := service.DocumentSymbol(ctx, path)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("获取符号", err)
				return
			}
			items := a.symbolItems(path, symbols)
			if len(items) == 0 {
				a.status = "该文件没有符号"
				return
			}
			a.openPicker("文件符号", items)
		})
	}()
}

// symbolItems flattens the hierarchical document symbols into picker rows. The
// nesting is kept visible through an indent prefix, and every row jumps back
// into the file that was asked about (a tab may have been closed since).
func (a *App) symbolItems(path string, symbols []lsp.DocumentSymbol) []pickerItem {
	var items []pickerItem
	var walk func([]lsp.DocumentSymbol, string)
	walk = func(list []lsp.DocumentSymbol, prefix string) {
		for _, sym := range list {
			sym := sym
			label := prefix + sym.Name
			if sym.Detail != "" {
				label += " " + sym.Detail
			}
			items = append(items, pickerItem{
				Icon:   lsp.SymbolKindName(sym.Kind),
				Label:  label,
				Detail: fmt.Sprintf("第 %d 行", sym.SelectionRange.Start.Line+1),
				Run:    func() { a.jumpToPosition(path, sym.SelectionRange.Start) },
			})
			walk(sym.Children, "  "+prefix)
		}
	}
	walk(symbols, "")
	return items
}

// jumpToPosition moves the caret to an LSP position inside path, opening the
// file when its tab is gone. UI goroutine.
func (a *App) jumpToPosition(path string, pos lsp.Position) {
	tab := a.tabByPath(path)
	if tab == nil {
		tab = a.openFile(path)
	}
	if tab == nil {
		return
	}
	off := lspPositionToRuneOffset(tab.Editor.Text(), pos)
	if off < 0 {
		off = 0
	}
	tab.Editor.SetCaret(off, off)
}

// openCodeActions lists the Quick Fixes available at the caret.
func (a *App) openCodeActions() {
	tab := a.requireGoTab("代码操作")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("获取代码操作")
		return
	}
	path := tab.Path
	line, col := cursorSourcePos(tab)
	service := a.lsp
	// The response carries an unversioned `changes` map unless the server
	// supports documentChanges. Snapshot every open buffer so an edit that
	// arrives after the user typed again is rejected instead of applied to
	// shifted offsets.
	baseline := a.captureEditBaseline()
	a.status = "正在获取代码操作…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		actions, err := service.CodeAction(ctx, path, line, col)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("获取代码操作", err)
				return
			}
			items := a.codeActionItems(actions, baseline)
			if len(items) == 0 {
				a.status = "没有可用的代码操作"
				return
			}
			a.openPicker("代码操作", items)
		})
	}()
}

// codeActionItems builds the picker rows for code actions. UI goroutine.
func (a *App) codeActionItems(actions []lsp.CodeAction, baseline editBaseline) []pickerItem {
	items := make([]pickerItem, 0, len(actions))
	for _, action := range actions {
		action := action
		kind := action.Kind
		if kind == "" {
			kind = "quickfix"
		}
		items = append(items, pickerItem{
			Icon: "✦", Label: action.Title, Detail: kind,
			Run: func() {
				switch {
				case action.Edit != nil:
					a.applyWorkspaceEdit(action.Edit, baseline)
				case action.Command != nil:
					// Server-side commands (gopls.run_tests, ...) are not
					// executed yet; saying so is better than a silent no-op.
					a.status = "此代码操作需要 gopls 命令，暂不支持：" + action.Command.Title
				default:
					a.status = "该代码操作没有可用的编辑"
				}
			},
		})
	}
	return items
}

// openRename opens the rename overlay for the identifier at the caret.
func (a *App) openRename() {
	tab := a.requireGoTab("重命名")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("重命名")
		return
	}
	line, col := cursorSourcePos(tab)
	word := wordAtCaret(tab)
	if word == "" {
		a.status = "光标下没有可重命名的标识符"
		return
	}
	a.closeAllOverlays()
	a.showRename = true
	a.renameLine, a.renameCol = line, col
	a.renameBaseline = a.captureEditBaseline()
	a.renameInput.SetText(word)
	a.focusTag = &a.renameInput
}

func wordAtCaret(tab *Tab) string {
	text := []rune(tab.Editor.Text())
	line, col := tab.Editor.CaretPos()
	off, _ := tab.Editor.ConvertPos(line, col)
	if off < 0 || off > len(text) {
		return ""
	}
	start := off
	for start > 0 && isFindWordRune(text[start-1]) {
		start--
	}
	end := off
	for end < len(text) && isFindWordRune(text[end]) {
		end++
	}
	if start == end {
		return ""
	}
	return string(text[start:end])
}

// applyRename asks gopls for the rename edits and applies them when they
// arrive. The overlay closes immediately so the request cannot be submitted
// twice; failures surface in the status bar.
func (a *App) applyRename() {
	name := strings.TrimSpace(a.renameInput.Text())
	if name == "" {
		return
	}
	tab := a.activeTab()
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("重命名")
		return
	}
	path, line, col := tab.Path, a.renameLine, a.renameCol
	service := a.lsp
	baseline := a.renameBaseline
	a.renameBaseline = nil
	a.showRename = false
	a.status = "正在重命名…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		edit, err := service.Rename(ctx, path, line, col, name)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("重命名", err)
				return
			}
			if edit == nil {
				a.status = "重命名失败：gopls 未返回编辑结果"
				return
			}
			applied, skipped := a.applyWorkspaceEdit(edit, baseline)
			if applied > 0 && skipped == 0 {
				a.status = "已重命名为 " + name
			}
		})
	}()
}

// editBaseline records the content hash of every open buffer when an async
// LSP request was issued. The plain `changes` form of a WorkspaceEdit carries
// no document version, so this snapshot is the only way to notice that the
// user kept editing a target buffer while the request was in flight.
type editBaseline map[string][32]byte

// captureEditBaseline hashes every clean/editable open buffer. UI goroutine.
func (a *App) captureEditBaseline() editBaseline {
	base := editBaseline{}
	for _, tab := range a.allTabs() {
		if tab == nil || tab.Path == "" || tab.Editor == nil || tab.Large != nil {
			continue
		}
		base[filepath.Clean(tab.Path)] = sha256.Sum256([]byte(tab.Editor.Text()))
	}
	return base
}

// workspaceEditDocument is one document's edits collected from a
// WorkspaceEdit, together with the version the server computed them against
// (versioned is false for the plain changes map, which carries no version).
type workspaceEditDocument struct {
	uri       string
	version   int
	versioned bool
	edits     []lsp.TextEdit
}

// collectWorkspaceEdit flattens the two WorkspaceEdit forms into one list
// sorted by URI, which keeps application order deterministic.
func collectWorkspaceEdit(edit *lsp.WorkspaceEdit) []workspaceEditDocument {
	if edit == nil {
		return nil
	}
	docs := make([]workspaceEditDocument, 0, len(edit.Changes)+len(edit.DocumentChanges))
	for uri, edits := range edit.Changes {
		if uri == "" || len(edits) == 0 {
			continue
		}
		docs = append(docs, workspaceEditDocument{uri: uri, edits: edits})
	}
	for _, docEdit := range edit.DocumentChanges {
		if docEdit.TextDocument.URI == "" || len(docEdit.Edits) == 0 {
			continue
		}
		doc := workspaceEditDocument{uri: docEdit.TextDocument.URI, edits: docEdit.Edits}
		if version := docEdit.TextDocument.Version; version != nil {
			doc.version, doc.versioned = *version, true
		}
		docs = append(docs, doc)
	}
	sort.SliceStable(docs, func(i, j int) bool { return docs[i].uri < docs[j].uri })
	return docs
}

// applyWorkspaceEdit applies rename/quick-fix edits to open tabs, opening any
// additional files the server touched. It returns how many text edits were
// applied and how many documents were skipped.
//
// A versioned document edit is skipped when the buffer changed since the server
// computed it: LSP ranges describe the versioned text, so applying them to a
// newer buffer corrupts unrelated code. Every buffer that is changed is
// reported to gopls with a didChange, because a programmatic SetText bypasses
// gvcode's ChangeEvent and would otherwise desynchronise the server.
func (a *App) applyWorkspaceEdit(edit *lsp.WorkspaceEdit, baseline editBaseline) (int, int) {
	if edit == nil {
		a.status = "没有可应用的编辑"
		return 0, 0
	}
	docs := collectWorkspaceEdit(edit)
	if len(docs) == 0 {
		a.status = "没有可应用的编辑"
		a.updateProblems()
		return 0, 0
	}
	applied, skipped := 0, 0
	for _, doc := range docs {
		path := lsp.URIToPath(doc.uri)
		if path == "" {
			skipped++
			continue
		}
		// A server can name any file URI. Refuse UNC paths (Windows would
		// authenticate to the remote share) and anything outside the workspace,
		// so a hostile or hijacked server cannot read or rewrite files the user
		// never opened.
		if isNetworkPath(path) || !a.pathInsideRootResolved(path) {
			skipped++
			continue
		}
		if doc.versioned && a.lsp != nil {
			version, ok := a.lsp.DocumentVersion(path)
			if !ok || version != doc.version {
				skipped++
				continue
			}
		}
		if !doc.versioned && baseline != nil {
			// No version to compare: a buffer that was open when the request
			// started must still hold the exact text the server saw.
			if sum, wasOpen := baseline[filepath.Clean(path)]; wasOpen {
				current := a.tabByPath(path)
				if current == nil || current.Editor == nil || sha256.Sum256([]byte(current.Editor.Text())) != sum {
					skipped++
					continue
				}
			}
		}
		tab := a.tabByPath(path)
		if tab == nil {
			tab = a.openFile(path)
		}
		if tab == nil {
			skipped++
			continue
		}
		newText, first, count := applyWorkspaceTextEdits(tab.Editor.Text(), doc.edits)
		if count == 0 {
			skipped++
			continue
		}
		a.setEditorContent(tab, newText)
		tab.Dirty = true
		if first >= 0 {
			tab.Editor.SetCaret(first, first)
		}
		a.changeInLSPText(tab, newText)
		applied += count
	}
	switch {
	case applied == 0:
		a.status = "没有应用任何编辑"
	case skipped > 0:
		a.status = fmt.Sprintf("已应用 %d 处编辑，跳过 %d 个文件（内容已变化、无法打开或不在工作区内）", applied, skipped)
	}
	// The old diagnostics describe the text that was just replaced.
	a.updateProblems()
	return applied, skipped
}

// applyWorkspaceTextEdits applies LSP text edits to text and returns the new
// text, the rune offset of the earliest edit, and how many edits were applied.
// Edits are applied from the end so earlier offsets stay valid.
func applyWorkspaceTextEdits(text string, edits []lsp.TextEdit) (string, int, int) {
	runes := []rune(text)
	type runeEdit struct {
		start, end int
		text       string
	}
	converted := make([]runeEdit, 0, len(edits))
	for _, e := range edits {
		start := lspPositionToRuneOffset(text, e.Range.Start)
		end := lspPositionToRuneOffset(text, e.Range.End)
		if start < 0 || end < start || end > len(runes) {
			continue
		}
		converted = append(converted, runeEdit{start: start, end: end, text: e.NewText})
	}
	sort.Slice(converted, func(i, j int) bool { return converted[i].start > converted[j].start })
	first := -1
	for _, e := range converted {
		if first < 0 || e.start < first {
			first = e.start
		}
		next := make([]rune, 0, len(runes)-(e.end-e.start)+len([]rune(e.text)))
		next = append(next, runes[:e.start]...)
		next = append(next, []rune(e.text)...)
		next = append(next, runes[e.end:]...)
		runes = next
	}
	return string(runes), first, len(converted)
}

func (a *App) tabByPath(path string) *Tab {
	return a.tabByPathAll(path)
}

// pickerOverlay draws the shared result list.
func (a *App) pickerOverlay(gtx C) D {
	if a.pickerLive {
		if q := strings.TrimSpace(a.pickerInput.Text()); q != a.pickerQuery {
			a.requestWorkspaceSymbols(q)
		}
	}
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(720)), sz.X-gtx.Dp(unit.Dp(48)))
	h := min(gtx.Dp(unit.Dp(460)), sz.Y-gtx.Dp(unit.Dp(120)))
	x, y := (sz.X-w)/2, gtx.Dp(unit.Dp(80))
	items := a.filteredPickerItems()
	if a.pickerSel >= len(items) {
		a.pickerSel = len(items) - 1
	}
	if a.pickerSel < 0 {
		a.pickerSel = 0
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(8), Top: unit.Dp(9), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt(a.pickerTitle, 12, a.ui.TextDim, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("picker.close"), "×", 14, a.ui.TextFaint, func() { a.showPicker = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
					return a.textField(gtx, &a.pickerInput, "过滤结果…", 30, 6)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				if len(items) == 0 {
					switch {
					case a.pickerErr != "":
						return a.emptyState(gtx, "warn", "符号搜索失败", a.pickerErr, "", nil)
					case a.pickerLoading:
						return a.emptyState(gtx, "dots", "正在搜索符号…", "gopls 正在扫描工作区", "", nil)
					case a.pickerLive:
						return a.emptyState(gtx, "search", "没有匹配的符号", "换个名称试试", "", nil)
					}
				}
				return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Stack{Alignment: layout.NW}.Layout(gtx,
						layout.Stacked(func(gtx C) D {
							return a.pickerList.Layout(gtx, len(items), func(gtx C, i int) D {
								item := items[i]
								clk := a.overlayAction(fmt.Sprintf("picker.item.%d", i))
								return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
									if clickedState(clk) {
										a.pickerSel = i
										a.runPickerSelection()
									}
									bg := color.NRGBA{}
									if i == a.pickerSel {
										bg = a.ui.AccentSoft
									} else if clk.Hovered() {
										bg = a.ui.Surface3
									}
									sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(30)))
									gtx.Constraints = layout.Exact(sz)
									fillRRect(gtx, image.Rect(2, 0, sz.X-2, sz.Y), bg, float32(gtx.Dp(unit.Dp(5))))
									return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx C) D {
												return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, a.txt(item.Icon, 10.5, a.ui.Accent, 500).Layout)
											}),
											layout.Rigid(func(gtx C) D { return a.txt(item.Label, 12, a.ui.Text, 400).Layout(gtx) }),
											layout.Flexed(1, flexFill),
											layout.Rigid(func(gtx C) D { return a.txt(item.Detail, 10.5, a.ui.TextFaint, 400).Layout(gtx) }),
										)
									})
								})
							})
						}),
						layout.Stacked(func(gtx C) D {
							return a.listScrollbar(gtx, &a.pickerList, len(items), gtx.Dp(unit.Dp(30)))
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// renameOverlay is a small input card for F2.
func (a *App) renameOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(420)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(56))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10), Top: unit.Dp(11), Bottom: unit.Dp(11)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt("重命名", 11.5, a.ui.TextDim, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)} }),
				layout.Flexed(1, func(gtx C) D { return a.textField(gtx, &a.renameInput, "新名称", 30, 6) }),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, a.overlayAction("rename.ok"), "↵", 14, a.ui.Accent, a.applyRename)
				}),
			)
		})
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// openWorkspaceSymbols opens a live picker backed by workspace/symbol.
func (a *App) openWorkspaceSymbols() {
	if a.lsp == nil {
		a.status = "语言服务器不可用"
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("搜索工作区符号")
		return
	}
	a.closeAllOverlays()
	a.showPicker = true
	a.pickerTitle = "工作区符号"
	a.pickerItems = nil
	a.pickerSel = 0
	a.pickerLive = true
	a.pickerQuery = ""
	a.pickerErr = ""
	a.pickerLoading = true
	a.pickerInput.SetText("")
	a.focusTag = &a.pickerInput
	a.requestWorkspaceSymbols("")
}

func (a *App) requestWorkspaceSymbols(query string) {
	if a.lsp == nil {
		return
	}
	a.pickerQuery = query
	a.pickerSeq++
	seq := a.pickerSeq
	a.pickerLoading = true
	service := a.lsp
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		symbols, err := service.WorkspaceSymbol(ctx, query)
		a.post(func() {
			if seq != a.pickerSeq {
				return
			}
			a.pickerLoading = false
			if err != nil {
				a.pickerErr = lspErrorStatus("搜索工作区符号", err)
				a.status = a.pickerErr
				return
			}
			a.pickerErr = ""
			items := make([]pickerItem, 0, len(symbols))
			for _, sym := range symbols {
				sym := sym
				path := lsp.URIToPath(sym.Location.URI)
				lineNo := sym.Location.Range.Start.Line + 1
				detail := a.rel(path) + ":" + itoa(lineNo)
				if sym.ContainerName != "" {
					detail = sym.ContainerName + " · " + detail
				}
				items = append(items, pickerItem{
					Icon:   "↗",
					Label:  sym.Name,
					Detail: detail,
					Run:    func() { a.openLocation(sym.Location) },
				})
			}
			a.pickerItems = items
			a.pickerSel = 0
			if len(items) == 0 && query != "" {
				a.status = "没有匹配的工作区符号"
			}
		})
	}()
}
