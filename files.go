package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lumen/internal/lsp"
	"lumen/internal/searchfiles"

	"gioui.org/layout"
	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

// --- workspace tree -------------------------------------------------------

// workspaceScan is the result of the background file enumeration.
type workspaceScan struct {
	seq   int
	root  string
	files []string
	count int
}

// scanTree enumerates the workspace in the background. Walking a large folder
// (or a network share) on the UI thread made startup and workspace switches
// block for hundreds of milliseconds; the frame loop applies the result.
func (a *App) scanTree() {
	a.scanSeq++
	seq := a.scanSeq
	root := a.root
	if root == "" {
		a.workspaceFiles = nil
		a.workspaceFileCount = 0
		a.rebuildTreeRows()
		return
	}
	go func() {
		files, count := walkWorkspace(root)
		scan := workspaceScan{seq: seq, root: root, files: files, count: count}
		select {
		case a.scanCh <- scan:
		default:
			select {
			case <-a.scanCh:
			default:
			}
			select {
			case a.scanCh <- scan:
			default:
			}
		}
		a.invalidateWindow()
	}()
}

// handleWorkspaceScan applies a finished enumeration if it still belongs to the
// current workspace generation.
func (a *App) handleWorkspaceScan(scan workspaceScan) {
	if scan.seq != a.scanSeq || !strings.EqualFold(scan.root, a.root) {
		return
	}
	a.workspaceFiles = scan.files
	a.workspaceFileCount = scan.count
	a.rebuildTreeRows()
	if a.openFirstPending && len(a.tabs) == 0 {
		a.openFirstPending = false
		for _, f := range a.workspaceFiles {
			if strings.HasSuffix(f, ".go") || strings.HasSuffix(f, ".md") || strings.HasSuffix(f, ".json") {
				a.openFile(f)
				break
			}
		}
	}
}

// walkWorkspace lists workspace files, skipping hidden entries and heavy
// dependency folders, up to the palette/tree cap.
func walkWorkspace(root string) ([]string, int) {
	files := make([]string, 0, 512)
	count := 0
	if root == "" {
		return files, 0
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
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
		count++
		if len(files) < 5000 {
			files = append(files, path)
		}
		if count >= 5000 {
			// Large workspaces must not delay the UI or grow the palette index
			// without bound; the first 5000 files are plenty for quick-open.
			return filepath.SkipAll
		}
		return nil
	})
	return files, count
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
}

// treeRowClicked handles a click on a tree row.
func (a *App) treeRowClicked(r treeRow) {
	a.ensureTreeMaps()
	a.treeMenu = false
	a.treeSelected = r.Path
	if r.Dir {
		a.treeExpanded[r.Path] = !a.treeExpanded[r.Path]
		// Do not rebuild a.treeRows from inside layout.List's row callback: the
		// slice length would change while the list is still iterating and Gio
		// panics (the whole window exits). Apply it after the card layout.
		a.treeRebuildPending = true
		return
	}
	a.openFile(r.Path)
	a.showTree = false
}

// --- files and tabs -------------------------------------------------------

func (a *App) openFirstFile() bool {
	candidates := []string{"main.go", "go.mod", "README.md"}
	for _, c := range candidates {
		p := filepath.Join(a.root, c)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			a.openFile(p)
			return true
		}
	}
	for _, f := range a.workspaceFiles {
		if strings.HasSuffix(f, ".go") || strings.HasSuffix(f, ".md") || strings.HasSuffix(f, ".json") {
			a.openFile(f)
			return true
		}
	}
	return false
}

func (a *App) openFile(path string) *Tab {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	for i, t := range a.tabs {
		if t.Path == path {
			a.active = i
			a.applyDiagnostics(t)
			if a.showFind {
				a.refreshFind()
			}
			a.focusEditor()
			return t
		}
	}
	st, statErr := os.Stat(path)
	if statErr == nil && st.Size() > maxEditorBytes {
		return a.openLargeFileTab(path, st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		a.status = err.Error()
		return nil
	}
	text := string(data)
	shape := inspectText(text)
	if needsLargeFileView(shape, len(data)) {
		return a.openLargeFileTab(path, int64(len(data)))
	}
	tab := &Tab{Path: path, TotalLines: shape.lines, TotalBytes: int64(len(data))}
	if statErr == nil {
		tab.loadedMtime = st.ModTime()
	}
	tab.Editor = a.newTabEditor(tab)
	a.setEditorContent(tab, text)
	a.openInLSP(tab)
	a.tabs = append(a.tabs, tab)
	a.active = len(a.tabs) - 1
	a.status = "已打开 " + tab.Name()
	a.rememberRecent(path)
	a.updateProblems()
	a.applyDiagnostics(tab)
	if a.showFind {
		a.refreshFind()
	}
	a.focusEditor()
	return tab
}

// openLargeFileTab opens a file in the virtual read-only viewer. It never reads
// the whole file into memory: the line index is built by a streaming scan and
// rows read through a small chunk cache. Files above largeAsyncIndexBytes are
// indexed off the UI goroutine so opening a 100+ MB generated file does not
// freeze the window.
func (a *App) openLargeFileTab(path string, size int64) *Tab {
	lf, err := openLargeFileShell(path)
	if err != nil {
		a.status = "打开大文件失败: " + err.Error()
		return nil
	}
	indexAsync := size >= largeAsyncIndexBytes
	if !indexAsync {
		if err := lf.index(); err != nil {
			lf.Close()
			a.status = "打开大文件失败: " + err.Error()
			return nil
		}
	}
	view := newLargeFileView(lf)
	view.indexing = indexAsync
	tab := &Tab{
		Path:       path,
		Preview:    true,
		TotalLines: lf.LineCount(),
		TotalBytes: size,
		Large:      view,
		CursorLine: 1,
		CursorCol:  1,
	}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText("")
	a.tabs = append(a.tabs, tab)
	a.active = len(a.tabs) - 1
	if indexAsync {
		if uiLang == "en" {
			a.status = fmt.Sprintf("Indexing large file %s…", tab.Name())
		} else {
			a.status = fmt.Sprintf("正在建立大文件索引：%s…", tab.Name())
		}
		go func(f *os.File) {
			offsets, err := lf.scanOffsets(f)
			res := largeIndexResult{file: lf, offsets: offsets, err: err}
			select {
			case a.largeCh <- res:
			default:
				// The UI thread drains this channel every frame; if several huge
				// files finish at once, do not block the worker on a full buffer.
				go func() { a.largeCh <- res }()
			}
			a.invalidateWindow()
		}(lf.f)
	} else if uiLang == "en" {
		a.status = fmt.Sprintf("Opened %s in the virtual read-only viewer (%d lines)", tab.Name(), tab.TotalLines)
	} else {
		a.status = fmt.Sprintf("已打开 %s（大文件虚拟滚动：共 %d 行）", tab.Name(), tab.TotalLines)
	}
	a.rememberRecent(path)
	a.updateProblems()
	a.applyDiagnostics(tab)
	a.focusEditor()
	return tab
}

// handleLargeIndexResult installs the background line index if the tab is
// still open. A tab closed during indexing simply closes the file again.
func (a *App) handleLargeIndexResult(res largeIndexResult) {
	var tab *Tab
	for _, t := range a.tabs {
		if t.Large != nil && t.Large.file == res.file {
			tab = t
			break
		}
	}
	if tab == nil {
		res.file.Close()
		return
	}
	tab.Large.indexing = false
	tab.Large.indexErr = res.err
	if res.err != nil {
		a.status = "建立大文件索引失败: " + res.err.Error()
		a.invalidateWindow()
		return
	}
	res.file.offsets = res.offsets
	tab.TotalLines = len(res.offsets)
	tab.Large.list.Position = layout.Position{}
	if uiLang == "en" {
		a.status = fmt.Sprintf("Opened %s in the virtual read-only viewer (%d lines)", tab.Name(), tab.TotalLines)
	} else {
		a.status = fmt.Sprintf("已打开 %s（大文件虚拟滚动：共 %d 行）", tab.Name(), tab.TotalLines)
	}
	a.invalidateWindow()
}

func (a *App) setEditorContent(tab *Tab, text string) {
	tab.Editor.SetText(text)
	tab.Dirty = false
	tab.importTargets = nil
	tab.importClickTags = nil
	if tab.Preview {
		// A truncated Go buffer would produce bogus parser diagnostics and run
		// markers for code that is not actually in the editor.
		tab.Scan = nil
		tab.Markers = nil
	} else if isGoSource(tab.Path) {
		tab.Scan = goScanDiagnostics(text)
	} else {
		tab.Scan = nil
	}
	a.updateTabSyntax(tab)
	a.applyDiagnostics(tab)
}

func (a *App) updateTabSyntax(tab *Tab) {
	a.updateTabSyntaxText(tab, tab.Editor.Text())
}

func (a *App) updateTabSyntaxText(tab *Tab, text string) {
	if tab.Preview {
		tab.Markers = nil
	} else if isGoSource(tab.Path) {
		tab.Markers = runMarkers(text)
	} else {
		tab.Markers = nil
	}
	tokens := syntaxTokensFor(tab.Path, text)
	tab.Editor.SetSyntaxTokens(tokens...)
	if !tab.Preview && isGoSource(tab.Path) && strings.Contains(text, ".") {
		tab.importTargets = missingSelectors(text)
	} else {
		tab.importTargets = nil
	}
	tab.Editor.ClearDecorations("lumen.unusedimports")
	if isGoSource(tab.Path) && strings.Contains(text, "import") {
		var decos []decoration.Decoration
		for _, r := range unusedImportRanges(text) {
			decos = append(decos, decoration.Decoration{
				Source:        "lumen.unusedimports",
				Priority:      30,
				Start:         r.Start,
				End:           r.End,
				Strikethrough: &decoration.Strikethrough{Color: gvcolor.MakeColor(a.ui.TextDim)},
			})
		}
		if len(decos) > 0 {
			_ = tab.Editor.AddDecorations(decos...)
		}
	}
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
	if tab.Preview || tab.FoldFull != "" {
		return
	}
	a.closeImportPopup()
	tab.Dirty = true
	a.invalidateQuality()
	// One buffer snapshot per ChangeEvent: Editor.Text() copies the whole
	// buffer, so passing the same string to every consumer avoids 3-4 copies
	// per keystroke on large files.
	text := tab.Editor.Text()
	if isGoSource(tab.Path) {
		if newText, imported := a.autoImportMissing(tab, text); imported {
			text = newText
		}
		tab.Scan = goScanDiagnostics(text)
	} else {
		tab.Scan = nil
	}
	a.updateTabSyntaxText(tab, text)
	a.changeInLSPText(tab, text)
	a.updateProblems()
	if a.showFind {
		a.refreshFind()
	}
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
				text := tab.Editor.Text()
				for _, d := range diags {
					sev := "warning"
					switch d.Severity {
					case 1:
						sev = "error"
					case 3, 4:
						sev = "info"
					}
					msg := d.Message
					if d.Source != "" {
						msg = d.Source + ": " + msg
					}
					off, lineText := lspPositionToRuneOffsetAndLine(text, d.Range.Start)
					if off < 0 {
						off = 0
					}
					runeCol := lsp.UTF16ColumnToRune(lineText, d.Range.Start.Character)
					out = append(out, problem{
						Path: tab.Path, Line: d.Range.Start.Line + 1, Col: runeCol + 1,
						Offset: off + 1, Severity: sev, Message: msg,
					})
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
	a.applyDiagnostics(a.activeTab())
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
		a.gitRequestRefresh()
		if tab := a.openFile(path); tab != nil {
			a.status = "已新建 " + tab.Name()
		}
		return
	}
}

// encodedText restores the file's original line ending on save. gvcode keeps
// the buffer in LF internally, so writing Text() verbatim silently converted
// CRLF files to LF.
func encodedText(tab *Tab, text string) []byte {
	if tab.Editor != nil && tab.Editor.DetectedLineEnding() == gvcode.CRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return []byte(text)
}

func (a *App) saveAll() {
	saved := 0
	for _, tab := range a.tabs {
		if tab == nil || !tab.Dirty || tab.Path == "" || tab.Preview {
			continue
		}
		text := tab.Editor.Text()
		if tab.FoldFull != "" {
			text = tab.FoldFull
		}
		if err := os.WriteFile(tab.Path, encodedText(tab, text), 0o644); err != nil {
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
		if tab := a.activeTab(); tab != nil && tab.Preview {
			a.status = "大文件预览为只读，不能保存"
			return
		}
		a.status = "没有需要保存的文件"
		return
	}
	a.status = fmt.Sprintf("已保存 %d 个文件", saved)
	a.qualityOnSave()
	a.gitRequestRefresh()
}

func (a *App) saveActive() {
	tab := a.activeTab()
	if tab == nil {
		return
	}
	if tab.Preview {
		a.status = "大文件预览为只读，不能保存"
		return
	}
	if a.settings.FormatOnSave {
		// formatActiveSync applies gopls edits before the write; the async
		// formatActive would return after the file was already saved.
		a.formatActiveSync()
	}
	text := tab.Editor.Text()
	if tab.FoldFull != "" {
		text = tab.FoldFull
	}
	if err := os.WriteFile(tab.Path, encodedText(tab, text), 0o644); err != nil {
		a.status = "保存失败: " + err.Error()
		return
	}
	tab.Dirty = false
	a.invalidateQuality()
	a.saveInLSP(tab)
	a.updateProblems()
	a.qualityOnSave()
	// Source control must reflect the save immediately; otherwise the panel
	// keeps showing the pre-edit state until a manual refresh.
	a.gitRequestRefresh()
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
	if a.tabs[i].Dirty {
		// The confirmation card must be the only overlay on screen, otherwise
		// Enter goes to the find bar underneath it.
		a.closeFindState()
		a.showCloseConfirm = true
		a.closeConfirmIdx = i
		a.status = "文件有未保存改动"
		return
	}
	a.forceCloseTab(i)
}

// forceCloseTab discards unsaved changes; it is only called after the user
// explicitly confirms in closeConfirmOverlay.
func (a *App) forceCloseTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	oldActive := a.active
	a.closeInLSP(a.tabs[i])
	if a.tabs[i].Large != nil {
		a.tabs[i].Large.Close()
	}
	delete(a.tabClicks, a.tabs[i].Path)
	delete(a.tabClose, a.tabs[i].Path)
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	a.stopLSPIfNoGoTabs()
	switch {
	case len(a.tabs) == 0:
		a.active = 0
	case i < oldActive:
		// Everything after the closed tab shifts one slot left; keep the same
		// document active instead of silently switching to its neighbour.
		a.active = oldActive - 1
	case i == oldActive:
		a.active = min(oldActive, len(a.tabs)-1)
	default:
		a.active = oldActive
	}
	if a.active < 0 {
		a.active = 0
	}
	a.updateProblems()
	if a.showFind {
		a.refreshFind()
	}
	a.focusEditor()
}

func (a *App) rememberRecent(path string) {
	next := []string{path}
	for _, p := range a.settings.RecentFiles {
		if !strings.EqualFold(p, path) && len(next) < 12 {
			next = append(next, p)
		}
	}
	a.settings.RecentFiles = next
	a.persistSettings()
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
	if a.palSel < 0 || a.palSel >= len(a.palItems) {
		return
	}
	fn := a.palItems[a.palSel].Run
	// The palette is a launcher: close it before running the command so the
	// result (an overlay, a file, a terminal) is what the user sees next.
	a.showPalette = false
	if fn != nil {
		fn()
	}
}

// --- workspace search -----------------------------------------------------

type searchHit struct {
	Path      string
	Line, Col int
	Text      string
}

type searchRequest struct {
	seq   int
	root  string
	query string
	rg    string
}

type searchResult struct {
	seq    int
	engine string
	hits   []searchHit
	err    string
}

// scheduleSearch debounces input and hands the query to the search worker. The
// previous implementation called ripgrep synchronously from the layout callback,
// freezing the UI on every keystroke for as long as the search took.
func (a *App) scheduleSearch() {
	raw := a.searchInput.Text()
	q := strings.TrimSpace(raw)
	a.searchRaw = raw
	a.searchQuery = q
	a.searchSeq++
	if q == "" {
		a.searchHits = nil
		a.searchEngine = ""
		a.searchPending = false
		return
	}
	seq := a.searchSeq
	root := a.root
	// Only use an already resolved path on this hot path: resolving can run
	// `go env`, and searchfiles falls back to PATH when rgPath is empty.
	rg := a.cachedToolPath("rg")
	if rg == "" {
		rg = a.settings.RipgrepPath
	}
	a.searchPending = true
	time.AfterFunc(120*time.Millisecond, func() {
		a.searchReqCh <- searchRequest{seq: seq, root: root, query: q, rg: rg}
		a.invalidateWindow()
	})
}

// searchWorker runs searches serially. Requests that queued up while a search
// was running are coalesced so a fast typist does not spawn one process per key.
func (a *App) searchWorker() {
	for req := range a.searchReqCh {
		latest := req
	coalesce:
		for {
			select {
			case next := <-a.searchReqCh:
				latest = next
			default:
				break coalesce
			}
		}
		res := searchResult{seq: latest.seq}
		out, err := searchfiles.SearchWith(latest.root, latest.query, latest.rg, searchfiles.Options{MaxHits: 300})
		if err != nil {
			res.err = err.Error()
		} else {
			res.engine = out.Engine
			res.hits = make([]searchHit, 0, len(out.Hits))
			for _, h := range out.Hits {
				res.hits = append(res.hits, searchHit{Path: h.Path, Line: h.Line, Col: h.Col, Text: h.LineText})
			}
		}
		// Keep only the newest result; the UI ignores stale sequence numbers.
		select {
		case a.searchResCh <- res:
		default:
			select {
			case <-a.searchResCh:
			default:
			}
			select {
			case a.searchResCh <- res:
			default:
			}
		}
		a.invalidateWindow()
	}
}

// handleSearchResult applies a finished search on the UI goroutine.
func (a *App) handleSearchResult(res searchResult) {
	if res.seq != a.searchSeq {
		return
	}
	a.searchPending = false
	if res.err != "" {
		a.searchHits = nil
		a.searchEngine = ""
		a.status = "搜索失败: " + res.err
		return
	}
	a.searchEngine = res.engine
	a.searchHits = res.hits
}

func (a *App) openSearchHit(h searchHit) {
	tab := a.openFile(h.Path)
	if tab == nil {
		return
	}
	off, _ := tab.Editor.ConvertPos(h.Line-1, h.Col-1)
	tab.Editor.SetCaret(off, off)
	a.showSearch = false
	a.applyDiagnostics(tab)
	a.focusEditor()
}

// --- command model --------------------------------------------------------

func (a *App) commands() []palItem {
	return []palItem{
		{Label: "关闭当前标签页", Detail: "Ctrl+W", Category: "编辑", Run: a.closeActiveTab},
		{Label: "新建文件…", Detail: "", Category: "编辑", Run: a.newFile},
		{Label: "保存文件", Detail: "Ctrl+S", Category: "编辑", Run: a.saveActive},
		{Label: "保存全部", Detail: "Ctrl+Alt+S", Category: "编辑", Run: a.saveAll},
		{Label: "命令面板", Detail: "F1", Category: "编辑", Run: func() { a.openPalette() }},
		{Label: "在文件中查找", Detail: "Ctrl+F", Category: "编辑", Run: func() { a.openFind(false) }},
		{Label: "在文件中替换", Detail: "Ctrl+H", Category: "编辑", Run: a.openReplace},
		{Label: "转到行", Detail: "Ctrl+G", Category: "编辑", Run: func() { a.openFind(true) }},
		{Label: "下一个问题", Detail: "F8", Category: "编辑", Run: func() { a.gotoProblem(1) }},
		{Label: "检查开发环境", Detail: "", Category: "工具", Run: func() {
			a.refreshToolChecks()
			a.showToolSetup = true
		}},
		{Label: "格式化文档", Detail: "Shift+Alt+F", Category: "编辑", Run: a.formatActive},
		{Label: "折叠代码块", Detail: "Ctrl+Shift+[", Category: "编辑", Run: a.foldAtCaret},
		{Label: "展开所有代码折叠", Detail: "Ctrl+Shift+]", Category: "编辑", Run: a.unfoldAllFolds},
		{Label: "工作区文件树", Detail: "Ctrl+Shift+E", Category: "视图", Run: func() {
			a.closeAllOverlays()
			a.showTree = true
			a.treeQuery = ""
			a.treeInput.SetText("")
			a.rebuildTreeRows()
			a.focusTag = &a.treeInput
		}},
		{Label: "跨文件搜索", Detail: "Ctrl+Shift+F", Category: "视图", Run: func() {
			a.closeAllOverlays()
			a.showSearch = true
			a.searchInput.SetText("")
			a.focusTag = &a.searchInput
		}},
		{Label: "打开设置", Detail: "Ctrl+,", Category: "视图", Run: func() { a.closeAllOverlays(); a.showSettings = true }},
		{Label: "键盘快捷键", Detail: "Ctrl+Alt+K", Category: "视图", Run: func() { a.closeAllOverlays(); a.showKeys = true }},
		{Label: "工作区菜单", Detail: "", Category: "工作区", Run: func() { a.closeAllOverlays(); a.showWorkspace = true }},
		{Label: "打开文件夹…", Detail: "Ctrl+O", Category: "工作区", Run: a.pickFolderAsync},
		{Label: "切换工作区…", Detail: "Ctrl+Shift+O", Category: "工作区", Run: a.openWorkspacePicker},
		{Label: "关闭工作区", Detail: "", Category: "工作区", Run: a.closeWorkspace},
		{Label: "切换深色/浅色主题", Detail: "", Category: "外观", Run: a.toggleTheme},
		{Label: "问题面板", Detail: "Ctrl+Shift+J", Category: "视图", Run: func() { a.closeAllOverlays(); a.showDrawer = true; a.drawerTab = 0 }},
		{Label: "Go 质量检测", Detail: "Ctrl+Shift+Q", Category: "工具", Run: func() { a.closeAllOverlays(); a.showDrawer = true; a.drawerTab = 0; a.runQualityCheck() }},
		{Label: "悬停信息", Detail: "Alt+H", Category: "工具", Run: a.requestHover},
		{Label: "转到定义", Detail: "F12", Category: "工具", Run: a.goToDefinition},
		{Label: "启动/继续调试", Detail: "F5", Category: "调试", Run: a.startOrContinueDebug},
		{Label: "停止调试", Detail: "Shift+F5", Category: "调试", Run: a.stopDebug},
		{Label: "终端", Detail: "Ctrl+`", Category: "视图", Run: func() {
			a.closeAllOverlays()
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

// applyDiagnostics paints the current tab's problems as squiggles. gvcode
// decorations use rune offsets and track edits by themselves, so swapping the
// whole set on each diagnostic update is cheap and stays aligned while typing.
func (a *App) applyDiagnostics(tab *Tab) {
	if tab == nil || tab.Editor == nil {
		return
	}
	ed := tab.Editor
	ed.ClearDecorations("lumen.diagnostics")
	var decos []decoration.Decoration
	for _, p := range a.problems {
		if p.Path != tab.Path || p.Line < 1 || p.Col < 1 {
			continue
		}
		start := p.Offset - 1
		if p.Offset == 0 {
			start, _ = ed.ConvertPos(p.Line-1, p.Col-1)
		}
		if start < 0 || start >= ed.Len() {
			continue
		}
		end := start + 1
		snippet := []rune(ed.ReadTextBetween(start, min(start+80, ed.Len())))
		for end-start < len(snippet) && isWordRune(snippet[end-start]) {
			end++
		}
		c := a.ui.Err
		if p.Severity != "error" {
			c = a.ui.Warn
		}
		decos = append(decos, decoration.Decoration{
			Source:   "lumen.diagnostics",
			Priority: 20,
			Start:    start,
			End:      end,
			Squiggle: &decoration.Squiggle{Color: gvcolor.MakeColor(c)},
		})
	}
	if len(decos) > 0 {
		_ = ed.AddDecorations(decos...)
	}
}

func isWordRune(r rune) bool {
	return r == '_' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// openProblem focuses a problem, opening its file when needed.
func (a *App) openProblem(p problem) {
	if p.Path == "" || p.Line < 1 {
		return
	}
	var tab *Tab
	for _, t := range a.tabs {
		if t.Path == p.Path {
			tab = t
			break
		}
	}
	if tab == nil {
		tab = a.openFile(p.Path)
		if tab == nil {
			return
		}
	}
	for i, t := range a.tabs {
		if t == tab {
			a.active = i
			break
		}
	}
	a.showDrawer = false
	off := p.Offset - 1
	if p.Offset == 0 {
		off, _ = tab.Editor.ConvertPos(p.Line-1, max(0, p.Col-1))
	}
	tab.Editor.SetCaret(off, off)
	a.applyDiagnostics(tab)
	a.focusEditor()
}

// gotoProblem moves the caret to the next (or previous) problem in file order.
func (a *App) gotoProblem(delta int) {
	if len(a.problems) == 0 {
		a.status = "没有发现问题"
		return
	}
	sorted := append([]problem(nil), a.problems...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Path != sorted[j].Path {
			return sorted[i].Path < sorted[j].Path
		}
		if sorted[i].Line != sorted[j].Line {
			return sorted[i].Line < sorted[j].Line
		}
		return sorted[i].Col < sorted[j].Col
	})
	cur := -1
	if tab := a.activeTab(); tab != nil {
		line, col := tab.Editor.CaretPos()
		for i, p := range sorted {
			if p.Path == tab.Path && p.Line-1 == line && p.Col-1 <= col {
				cur = i
			}
		}
	}
	next := cur + delta
	if next < 0 {
		next = len(sorted) - 1
	}
	if next >= len(sorted) {
		next = 0
	}
	a.openProblem(sorted[next])
	a.status = fmt.Sprintf("问题 %d/%d", next+1, len(sorted))
}
