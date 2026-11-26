package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"lumen/internal/searchfiles"

	"github.com/oligo/gvcode/textstyle/syntax"
)

// --- workspace tree -------------------------------------------------------

func (a *App) scanTree() {
	a.workspaceFiles = a.workspaceFiles[:0]
	a.workspaceFileCount = 0
	if a.root != "" {
		_ = filepath.WalkDir(a.root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if name == ".git" || name == ".scratch" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".gitattributes" && name != ".env" {
				return nil
			}
			a.workspaceFileCount++
			if len(a.workspaceFiles) < 5000 {
				a.workspaceFiles = append(a.workspaceFiles, path)
			}
			if a.workspaceFileCount >= 5000 {
				// Large workspaces should not delay startup or keep growing the
				// palette index; the first 5000 files are plenty for quick-open.
				return filepath.SkipAll
			}
			return nil
		})
	}
	a.rebuildTreeRows()
}

func (a *App) rebuildTreeRows() {
	rows := make([]treeRow, 0, 256)
	query := strings.ToLower(strings.TrimSpace(a.treeQuery))
	if query != "" {
		for _, f := range a.workspaceFiles {
			if strings.Contains(strings.ToLower(f), query) {
				rel, _ := filepath.Rel(a.root, f)
				rows = append(rows, treeRow{Path: f, Name: filepath.ToSlash(rel), Dir: false})
				if len(rows) >= 400 {
					break
				}
			}
		}
		a.treeRows = rows
		return
	}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
		})
		if len(rows) >= 5000 {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if name == ".git" || name == ".scratch" || name == "node_modules" {
				continue
			}
			if strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".gitattributes" && name != ".env" {
				continue
			}
			p := filepath.Join(dir, name)
			row := treeRow{Path: p, Name: name, Depth: depth, Dir: e.IsDir(), Expanded: a.treeExpanded[p]}
			rows = append(rows, row)
			if e.IsDir() {
				if a.treeExpanded[p] {
					walk(p, depth+1)
				}
				continue
			}
		}
	}
	walk(a.root, 0)
	a.treeRows = rows
	if dbg := os.Getenv("LUMEN_TREE_DEBUG"); dbg != "" {
		names := make([]string, 0, len(rows))
		for i, r := range rows {
			if i > 20 {
				break
			}
			names = append(names, r.Name)
		}
		_ = os.WriteFile(dbg, []byte(fmt.Sprintf("root=%s rows=%d files=%d names=%v\n", a.root, len(rows), len(a.workspaceFiles), names)), 0o644)
	}
}

// treeRowClicked handles a click on a tree row.
func (a *App) treeRowClicked(r treeRow) {
	if r.Dir {
		a.treeExpanded[r.Path] = !a.treeExpanded[r.Path]
		a.rebuildTreeRows()
		return
	}
	a.openFile(r.Path)
	a.showTree = false
}

// --- files and tabs -------------------------------------------------------

func (a *App) openFirstFile() {
	candidates := []string{"main.go", "go.mod", "README.md"}
	for _, c := range candidates {
		p := filepath.Join(a.root, c)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			a.openFile(p)
			return
		}
	}
	for _, f := range a.workspaceFiles {
		if strings.HasSuffix(f, ".go") || strings.HasSuffix(f, ".md") || strings.HasSuffix(f, ".json") {
			a.openFile(f)
			return
		}
	}
}

func (a *App) openFile(path string) *Tab {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	for i, t := range a.tabs {
		if t.Path == path {
			a.active = i
			a.focusTag = nil
			return t
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		a.status = err.Error()
		return nil
	}
	tab := &Tab{Path: path}
	if st, statErr := os.Stat(path); statErr == nil {
		tab.loadedMtime = st.ModTime()
	}
	tab.Editor = a.newTabEditor(tab)
	a.setEditorContent(tab, string(data))
	a.openInLSP(tab)
	a.tabs = append(a.tabs, tab)
	a.active = len(a.tabs) - 1
	a.status = "已打开 " + tab.Name()
	a.rememberRecent(path)
	a.updateProblems()
	return tab
}

func (a *App) setEditorContent(tab *Tab, text string) {
	tab.Editor.SetText(text)
	tab.Dirty = false
	tab.Scan = goScanDiagnostics(text)
	a.updateTabSyntax(tab)
	a.applyDiagnostics(tab)
}

func (a *App) updateTabSyntax(tab *Tab) {
	text := tab.Editor.Text()
	tab.Markers = runMarkers(text)
	tokens := goSyntaxTokens(text)
	tab.Editor.SetSyntaxTokens(tokens...)
}

func (a *App) anyDirty() bool {
	for _, tab := range a.tabs {
		if tab.Dirty {
			return true
		}
	}
	return false
}

func (a *App) onEditorChange(tab *Tab) {
	if tab.FoldFull != "" {
		return
	}
	tab.Dirty = true
	a.invalidateQuality()
	a.updateTabSyntax(tab)
	a.changeInLSP(tab)
	a.updateProblems()
}

// updateProblems aggregates parse diagnostics from every open tab. LSP
// diagnostics are merged into the same list when the service is connected.
func (a *App) updateProblems() {
	out := a.problems[:0]
	for _, tab := range a.tabs {
		usedLSP := false
		if a.lsp != nil {
			if diags := a.lsp.Diagnostics(tab.Path); len(diags) > 0 {
				usedLSP = true
				for _, d := range diags {
					sev := "warning"
					if d.Severity == 1 {
						sev = "error"
					}
					msg := d.Message
					if d.Source != "" {
						msg = d.Source + ": " + msg
					}
					out = append(out, problem{Path: tab.Path, Line: d.Range.Start.Line + 1, Col: d.Range.Start.Character + 1, Severity: sev, Message: msg})
				}
			}
		}
		if usedLSP {
			continue
		}
		for _, d := range tab.Scan {
			out = append(out, problem{Path: tab.Path, Line: d.Line, Col: d.Col, Severity: "error", Message: d.Message})
		}
	}
	out = a.mergeQualityProblems(out)
	a.problems = out
}

func (a *App) newFile() {
	a.closeAllOverlays()
	if a.root == "" {
		a.showWorkspace = true
		a.focusTag = &a.wsInput
		return
	}
	for i := 1; i < 1000; i++ {
		name := "untitled.go"
		if i > 1 {
			name = fmt.Sprintf("untitled-%d.go", i)
		}
		path := filepath.Join(a.root, name)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			a.status = "保存失败: " + err.Error()
			return
		}
		a.scanTree()
		if tab := a.openFile(path); tab != nil {
			a.status = "已新建 " + tab.Name()
		}
		return
	}
}

func (a *App) saveAll() {
	saved := 0
	for _, tab := range a.tabs {
		if tab == nil || !tab.Dirty || tab.Path == "" {
			continue
		}
		text := tab.Editor.Text()
		if tab.FoldFull != "" {
			text = tab.FoldFull
		}
		if err := os.WriteFile(tab.Path, []byte(text), 0o644); err != nil {
			a.status = "保存失败: " + err.Error()
			return
		}
		tab.Dirty = false
		a.invalidateQuality()
		a.saveInLSP(tab)
		if st, err := os.Stat(tab.Path); err == nil {
			tab.loadedMtime = st.ModTime()
		}
		saved++
	}
	a.updateProblems()
	if saved == 0 {
		a.status = "没有需要保存的文件"
		return
	}
	a.status = fmt.Sprintf("已保存 %d 个文件", saved)
}

func (a *App) saveActive() {
	tab := a.activeTab()
	if tab == nil {
		return
	}
	if a.settings.FormatOnSave && a.lspReady() {
		a.formatActive()
	}
	text := tab.Editor.Text()
	if tab.FoldFull != "" {
		text = tab.FoldFull
	}
	if err := os.WriteFile(tab.Path, []byte(text), 0o644); err != nil {
		a.status = "保存失败: " + err.Error()
		return
	}
	tab.Dirty = false
	a.invalidateQuality()
	a.saveInLSP(tab)
	a.updateProblems()
	a.qualityOnSave()
	if st, err := os.Stat(tab.Path); err == nil {
		tab.loadedMtime = st.ModTime()
	}
	a.status = "已保存 " + tab.Name()
}

func (a *App) closeActiveTab() { a.closeTab(a.active) }

func (a *App) closeTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.closeInLSP(a.tabs[i])
	delete(a.tabClicks, a.tabs[i].Path)
	delete(a.tabClose, a.tabs[i].Path)
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	if a.active >= len(a.tabs) {
		a.active = len(a.tabs) - 1
	}
	if a.active < 0 {
		a.active = 0
	}
}

func (a *App) rememberRecent(path string) {
	next := []string{path}
	for _, p := range a.settings.RecentFiles {
		if p != path && len(next) < 12 {
			next = append(next, p)
		}
	}
	a.settings.RecentFiles = next
	_ = saveSettings(a.setPath, a.settings)
}

// --- command palette ------------------------------------------------------

func (a *App) refreshPalette() {
	query := strings.ToLower(strings.TrimSpace(a.palInput.Text()))
	items := make([]palItem, 0, 32)
	for _, c := range a.commands() {
		label := c.Label
		if query != "" && !strings.Contains(strings.ToLower(label), query) && !strings.Contains(strings.ToLower(c.Detail), query) {
			continue
		}
		items = append(items, c)
	}
	if len(items) < 40 {
		for _, f := range a.workspaceFiles {
			rel := a.rel(f)
			if query != "" && !strings.Contains(strings.ToLower(rel), query) {
				continue
			}
			p := f
			items = append(items, palItem{Label: filepath.Base(p), Detail: filepath.ToSlash(rel), Category: "文件", Run: func() { a.openFile(p); a.showPalette = false }})
			if len(items) >= 80 {
				break
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		return paletteCategoryRank(items[i].Category) < paletteCategoryRank(items[j].Category)
	})
	a.palItems = items
	if a.palSel >= len(items) {
		a.palSel = max(0, len(items)-1)
	}
	if a.palSel < 0 {
		a.palSel = 0
	}
}

func (a *App) runPaletteSelection() {
	if a.palSel >= 0 && a.palSel < len(a.palItems) {
		if fn := a.palItems[a.palSel].Run; fn != nil {
			fn()
		}
	}
}

// --- workspace search -----------------------------------------------------

type searchHit struct {
	Path      string
	Line, Col int
	Text      string
}

func (a *App) runSearch() {
	q := strings.TrimSpace(a.searchInput.Text())
	a.searchQuery = q
	a.searchHits = a.searchHits[:0]
	if q == "" {
		a.searchEngine = ""
		return
	}
	opts := searchfiles.Options{MaxHits: 300}
	res, err := searchfiles.SearchWith(a.root, q, a.settings.RipgrepPath, opts)
	if err != nil {
		a.status = "搜索失败: " + err.Error()
		return
	}
	a.searchEngine = res.Engine
	for _, h := range res.Hits {
		a.searchHits = append(a.searchHits, searchHit{Path: h.Path, Line: h.Line, Col: h.Col, Text: h.LineText})
	}
}

func (a *App) openSearchHit(h searchHit) {
	tab := a.openFile(h.Path)
	if tab == nil {
		return
	}
	off, _ := tab.Editor.ConvertPos(h.Line-1, h.Col-1)
	tab.Editor.SetCaret(off, off)
	a.showSearch = false
}

// --- command model --------------------------------------------------------

func (a *App) commands() []palItem {
	return []palItem{
		{Label: "关闭当前标签页", Detail: "Ctrl+W", Category: "编辑", Run: a.closeActiveTab},
		{Label: "新建文件…", Detail: "", Category: "编辑", Run: a.newFile},
		{Label: "保存文件", Detail: "Ctrl+S", Category: "编辑", Run: a.saveActive},
		{Label: "命令面板", Detail: "F1", Category: "编辑", Run: func() { a.openPalette() }},
		{Label: "格式化文档", Detail: "Shift+Alt+F", Category: "编辑", Run: a.formatActive},
		{Label: "折叠代码块", Detail: "Ctrl+Shift+[", Category: "编辑", Run: a.foldAtCaret},
		{Label: "展开所有代码折叠", Detail: "Ctrl+Shift+]", Category: "编辑", Run: a.unfoldAllFolds},
		{Label: "工作区文件树", Detail: "Ctrl+Shift+E", Category: "视图", Run: func() {
			a.showTree = !a.showTree
			a.treeQuery = ""
			a.treeInput.SetText("")
			a.rebuildTreeRows()
		}},
		{Label: "跨文件搜索", Detail: "Ctrl+Shift+F", Category: "视图", Run: func() { a.showSearch = true; a.searchInput.SetText(""); a.focusTag = &a.searchInput }},
		{Label: "打开设置", Detail: "Ctrl+,", Category: "视图", Run: func() { a.showSettings = true }},
		{Label: "键盘快捷键", Detail: "Ctrl+Alt+K", Category: "视图", Run: func() { a.showKeys = true }},
		{Label: "工作区菜单", Detail: "", Category: "工作区", Run: func() { a.showWorkspace = true }},
		{Label: "打开文件夹…", Detail: "Ctrl+O", Category: "工作区", Run: a.pickFolderAsync},
		{Label: "切换工作区…", Detail: "Ctrl+Shift+O", Category: "工作区", Run: a.openWorkspacePicker},
		{Label: "关闭工作区", Detail: "", Category: "工作区", Run: a.closeWorkspace},
		{Label: "切换深色/浅色主题", Detail: "", Category: "外观", Run: func() {
			if a.settings.Theme == "light" {
				a.settings.Theme = "dark"
			} else {
				a.settings.Theme = "light"
			}
			a.applyTheme()
			_ = saveSettings(a.setPath, a.settings)
		}},
		{Label: "问题面板", Detail: "Ctrl+Shift+J", Category: "视图", Run: func() { a.showDrawer = true; a.drawerTab = 0 }},
		{Label: "Go 质量检测", Detail: "Ctrl+Shift+Q", Category: "工具", Run: func() { a.runQualityCheck(); a.showDrawer = true; a.drawerTab = 0 }},
		{Label: "悬停信息", Detail: "Alt+H", Category: "工具", Run: a.requestHover},
		{Label: "转到定义", Detail: "F12", Category: "工具", Run: a.goToDefinition},
		{Label: "终端", Detail: "Ctrl+`", Category: "视图", Run: func() {
			a.showDrawer = true
			a.drawerTab = 2
			if a.terminalPane != nil {
				a.terminalPane.Focus()
			}
		}},
		{Label: "关于 Lumen", Detail: "", Category: "帮助", Run: func() {
			a.closeAllOverlays()
			a.showAbout = true
		}},
	}
}

// --- editor presentation --------------------------------------------------

func (a *App) applyDiagnostics(tab *Tab) {
	// Later: draw squiggles through gvcode decorations. For now diagnostics
	// live in the problems drawer.
	_ = syntax.Token{}
}
