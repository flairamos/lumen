package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"lumen/internal/lsp"
	"lumen/internal/searchfiles"

	"gioui.org/layout"
	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"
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

// revealPathInExplorer expands the ancestors of path, switches the sidebar to
// Explorer and scrolls the matching row into view. Used by breadcrumb path
// segments and the "Reveal in Explorer" command.
func (a *App) revealPathInExplorer(path string) {
	if a.root == "" || path == "" {
		return
	}
	rel, err := filepath.Rel(a.root, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	a.treeQuery = ""
	a.treeInput.SetText("")
	cur := a.root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, part)
		a.treeExpanded[cur] = true
	}
	a.showSidebar = true
	a.sidebarTab = 0
	a.treeSelected = path
	a.rebuildTreeRows()
	for i, row := range a.treeRows {
		if strings.EqualFold(row.Path, path) {
			a.treeList.ScrollTo(i)
			break
		}
	}
	a.invalidateWindow()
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
	if t, gi, ti := a.findTab(path); t != nil {
		a.ensureGroups()
		if gi >= 0 && gi < len(a.groups) {
			a.groups[gi].active = ti
			a.activeGroup = gi
			a.syncGroups()
		}
		a.applyDiagnostics(t)
		if a.showFind {
			a.refreshFind()
		}
		a.dismissCompactSidebar()
		a.focusEditor()
		return t
	}
	st, statErr := os.Stat(path)
	if statErr == nil && st.Size() > maxEditorBytes {
		if looksBinaryFile(path) {
			a.status = "无法以文本打开二进制文件: " + filepathBase(path)
			return nil
		}
		return a.openLargeFileTab(path, st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		a.status = err.Error()
		return nil
	}
	if looksBinary(data) {
		a.status = "无法以文本打开二进制文件: " + filepathBase(path)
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
	tab.loadedHash = fileContentHash([]byte(text))
	tab.hashReady = true
	a.openInLSP(tab)
	a.tabs = append(a.tabs, tab)
	a.active = len(a.tabs) - 1
	a.storeActiveGroup()
	a.status = "已打开 " + tab.Name()
	a.rememberRecent(path)
	a.updateProblems()
	a.applyDiagnostics(tab)
	if a.showFind {
		a.refreshFind()
	}
	a.dismissCompactSidebar()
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
	a.storeActiveGroup()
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
	a.dismissCompactSidebar()
	a.focusEditor()
	return tab
}

// handleLargeIndexResult installs the background line index if the tab is
// still open. A tab closed during indexing simply closes the file again.
func (a *App) handleLargeIndexResult(res largeIndexResult) {
	var tab *Tab
	for _, t := range a.allTabs() {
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
	// Pass the text we already hold: updateTabSyntaxText derives both the
	// syntax tokens and the scanner diagnostics from one pass, and skipping
	// Editor.Text() avoids a second full-buffer copy while opening a file.
	a.updateTabSyntaxText(tab, text)
	a.applyDiagnostics(tab)
}

func (a *App) updateTabSyntax(tab *Tab) {
	a.updateTabSyntaxText(tab, tab.Editor.Text())
}

// updateTabSyntaxText refreshes the cheap per-keystroke presentation (tokens,
// run markers, conflict markers). Import selectors and unused-import
// decorations are parser-based and deliberately go through the debounced
// updateImportDecorations path.
func (a *App) updateTabSyntaxText(tab *Tab, text string) {
	a.updateTabSyntaxFast(tab, text)
	a.updateImportDecorations(tab, text)
}

func (a *App) updateTabSyntaxFast(tab *Tab, text string) {
	var tokens []syntax.Token
	if tab.Preview {
		// A truncated Go buffer would produce bogus parser diagnostics and run
		// markers for code that is not actually in the editor.
		tab.Markers = nil
		tab.Scan = nil
		tokens = syntaxTokensFor(tab.Path, text)
	} else if isGoSource(tab.Path) {
		// One scanner pass yields both the highlighting tokens and the
		// parse-error diagnostics for the Problems drawer.
		tokens, tab.Scan = goAnalyzeSource(text)
		tab.Markers = runMarkers(text)
	} else {
		tab.Markers = nil
		tab.Scan = nil
		tokens = syntaxTokensFor(tab.Path, text)
	}
	tab.Editor.SetSyntaxTokens(tokens...)
	tab.Editor.ClearDecorations("lumen.conflicts")
	if ranges := conflictMarkerRanges(text); len(ranges) > 0 {
		bg := gvcolor.MakeColor(withAlpha(a.ui.Warn, 46))
		decos := make([]decoration.Decoration, 0, len(ranges))
		for _, r := range ranges {
			decos = append(decos, decoration.Decoration{
				Source:     "lumen.conflicts",
				Priority:   35,
				Start:      r.Start,
				End:        r.End,
				Background: &decoration.Background{Color: bg},
			})
		}
		_ = tab.Editor.AddDecorations(decos...)
	}
}

// updateImportDecorations runs the parser-based import affordances. A keystroke
// only schedules it after a short debounce; opening/reloading a file calls it
// synchronously so the first paint already has its badges.
func (a *App) updateImportDecorations(tab *Tab, text string) {
	if tab == nil || tab.Editor == nil {
		return
	}
	if !tab.Preview && isGoSource(tab.Path) && strings.Contains(text, ".") {
		tab.importTargets = missingSelectors(text)
	} else {
		tab.importTargets = nil
	}
	tab.Editor.ClearDecorations("lumen.unusedimports")
	if !canMarkUnusedImports(tab, text) {
		return
	}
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

// scheduleImportDecorations debounces parser-based import decoration work to
// 300 ms after the last keystroke. The AST itself is shared with auto-import
// through parseGoFileCached.
func (a *App) scheduleImportDecorations(tab *Tab) {
	if tab == nil || tab.Preview || tab.FoldFull != "" {
		return
	}
	tab.importsGen++
	gen := tab.importsGen
	time.AfterFunc(300*time.Millisecond, func() {
		a.post(func() {
			if tab.importsGen != gen || tab.Editor == nil || tab.Preview || tab.FoldFull != "" {
				return
			}
			a.updateImportDecorations(tab, tab.Editor.Text())
		})
	})
}

func (a *App) anyDirty() bool {
	for _, tab := range a.allTabs() {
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
	}
	a.updateTabSyntaxFast(tab, text)
	a.scheduleImportDecorations(tab)
	a.changeInLSPText(tab, text)
	a.maybeSignatureHelp(tab, text)
	// Reuse the buffer snapshot for the active tab's diagnostics instead of
	// copying Editor.Text() again inside problemsForTab.
	a.updateProblemsForText(tab, text)
	if a.showFind {
		a.refreshFind()
	}
}

// updateProblems aggregates parse diagnostics from every open tab. LSP
// diagnostics are merged into the same list when the service is connected.
func (a *App) updateProblems() {
	out := a.problems[:0]
	for _, tab := range a.allTabs() {
		out = append(out, a.problemsForTab(tab)...)
	}
	out = a.mergeQualityProblems(out)
	a.problems = out
	a.applyDiagnostics(a.activeTab())
}

// updateProblemsForText refreshes one tab with an already-captured buffer
// snapshot. Passing the snapshot avoids an extra Editor.Text() copy when LSP
// diagnostics exist for the tab.
func (a *App) updateProblemsForText(tab *Tab, text string) {
	if tab == nil {
		return
	}
	out := a.problems[:0]
	for _, p := range a.problems {
		if p.Path != tab.Path {
			out = append(out, p)
		}
	}
	a.problems = append(out, a.problemsForTabText(tab, text)...)
	a.problems = a.mergeQualityProblems(a.problems)
	a.applyDiagnostics(a.activeTab())
}

// problemsForTab converts one tab's LSP or parser diagnostics to the problem
// model. It builds the line index once per tab instead of rescanning the whole
// file from the beginning for every diagnostic.
func (a *App) problemsForTab(tab *Tab) []problem {
	return a.problemsForTabText(tab, "")
}

func (a *App) problemsForTabText(tab *Tab, text string) []problem {
	if tab == nil {
		return nil
	}
	var out []problem
	if a.lsp != nil {
		if diags := a.lsp.Diagnostics(tab.Path); len(diags) > 0 {
			if text == "" && tab.Editor != nil {
				text = tab.Editor.Text()
			}
			idx := newLSPLineIndex(text)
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
				off, lineText := idx.position(d.Range.Start)
				if off < 0 {
					off = 0
				}
				runeCol := lsp.UTF16ColumnToRune(lineText, d.Range.Start.Character)
				out = append(out, problem{
					Path: tab.Path, Line: d.Range.Start.Line + 1, Col: runeCol + 1,
					Offset: off + 1, Severity: sev, Message: msg,
				})
			}
			return out
		}
	}
	for _, d := range tab.Scan {
		out = append(out, problem{Path: tab.Path, Line: d.Line, Col: d.Col, Severity: "error", Message: d.Message})
	}
	return out
}

// lspLineIndex holds the rune offset and text of every line, built in one pass.
type lspLineIndex struct {
	starts []int
	texts  []string
}

func newLSPLineIndex(src string) lspLineIndex {
	idx := lspLineIndex{}
	start, runeOffset := 0, 0
	for i := 0; i <= len(src); i++ {
		if i < len(src) && src[i] != '\n' {
			continue
		}
		idx.starts = append(idx.starts, runeOffset)
		idx.texts = append(idx.texts, strings.TrimSuffix(src[start:i], "\r"))
		runeOffset += utf8.RuneCountInString(src[start:i])
		if i < len(src) {
			runeOffset++
		}
		start = i + 1
	}
	return idx
}

func (idx lspLineIndex) position(pos lsp.Position) (int, string) {
	if pos.Line < 0 || pos.Character < 0 || pos.Line >= len(idx.texts) {
		return -1, ""
	}
	if pos.Line >= len(idx.starts) {
		return -1, ""
	}
	text := idx.texts[pos.Line]
	return idx.starts[pos.Line] + lsp.UTF16ColumnToRune(text, pos.Character), text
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
// textWithLineEnding normalizes a buffer that uses LF internally to the line
// ending of the file it will replace. Merge results and other non-gvcode
// editors need this because writeFileAtomic writes bytes verbatim.
func textWithLineEnding(text string, crlf bool) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return []byte(text)
}

func encodedText(tab *Tab, text string) []byte {
	if tab.Editor != nil && tab.Editor.DetectedLineEnding() == gvcode.CRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return []byte(text)
}

// fileContentHash normalizes line endings before hashing so an external tool
// that only rewrites CRLF to LF is not treated as a content conflict.
func fileContentHash(data []byte) [32]byte {
	normalized := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if data[i] != '\r' {
			normalized = append(normalized, data[i])
			continue
		}
		if i+1 < len(data) && data[i+1] == '\n' {
			i++
		}
		normalized = append(normalized, '\n')
	}
	return sha256.Sum256(normalized)
}

// externalSaveConflict reports whether the file changed on disk since it was
// loaded/saved and the change differs from the buffer about to be written.
func (a *App) externalSaveConflict(tab *Tab) bool {
	if tab == nil || tab.Path == "" || tab.Preview || !tab.hashReady || tab.Editor == nil {
		return false
	}
	data, err := os.ReadFile(tab.Path)
	if err != nil {
		return false
	}
	current := fileContentHash(data)
	if current == tab.loadedHash {
		return false
	}
	text := tab.Editor.Text()
	if tab.FoldFull != "" {
		text = tab.FoldFull
	}
	if fileContentHash([]byte(text)) == current {
		// The disk already matches the buffer; refresh the baseline instead of
		// warning about a save that would be a no-op.
		tab.loadedHash = current
		return false
	}
	return true
}

// saveAll writes every dirty tab. A file whose content changed on disk is
// never overwritten silently: the conflict card lists every conflicting file
// and the user confirms once. A conflict that appears after that confirmation
// is reported instead of being overwritten.
func (a *App) saveAll() {
	conflicts := a.conflictingDirtyTabs()
	if len(conflicts) > 0 {
		a.showSaveConflict = true
		a.saveConflictTabs = conflicts
		a.saveConflictTab = conflicts[0]
		a.saveConflictAll = true
		return
	}
	a.saveAllNow(nil)
}

// conflictingDirtyTabs lists every dirty tab whose file changed on disk since
// it was loaded or saved.
func (a *App) conflictingDirtyTabs() []*Tab {
	var out []*Tab
	for _, tab := range a.allTabs() {
		if tab == nil || !tab.Dirty || tab.Path == "" || tab.Preview {
			continue
		}
		if a.externalSaveConflict(tab) {
			out = append(out, tab)
		}
	}
	return out
}

// saveAllNow writes the dirty tabs. approved holds the tabs the user already
// confirmed overwriting; a tab that is not in that set is re-checked against
// the disk first, so a conflict that appeared after the confirmation is
// reported rather than silently overwritten.
func (a *App) saveAllNow(approved map[*Tab]bool) {
	saved := 0
	var skipped []string
	for _, tab := range a.allTabs() {
		if tab == nil || !tab.Dirty || tab.Path == "" || tab.Preview {
			continue
		}
		if !approved[tab] && a.externalSaveConflict(tab) {
			skipped = append(skipped, tab.Name())
			continue
		}
		text := tab.Editor.Text()
		if tab.FoldFull != "" {
			text = tab.FoldFull
		}
		if err := writeFileAtomic(tab.Path, encodedText(tab, text)); err != nil {
			a.status = "保存失败: " + err.Error()
			return
		}
		tab.Dirty = false
		tab.loadedHash = fileContentHash([]byte(text))
		tab.hashReady = true
		a.clearDraftFor(tab)
		a.invalidateQuality()
		a.saveInLSP(tab)
		if st, err := os.Stat(tab.Path); err == nil {
			tab.loadedMtime = st.ModTime()
		}
		saved++
	}
	a.updateProblems()
	if len(skipped) > 0 {
		a.status = fmt.Sprintf("已保存 %d 个文件，%d 个文件在外部被修改而未覆盖：%s", saved, len(skipped), strings.Join(skipped, "、"))
		a.qualityOnSave()
		a.gitRequestRefresh()
		return
	}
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
	if a.externalSaveConflict(tab) {
		a.showSaveConflict = true
		a.saveConflictTabs = []*Tab{tab}
		a.saveConflictTab = tab
		a.saveConflictAll = false
		return
	}
	a.saveActiveNow(tab)
}

// saveActiveNow writes one tab without re-checking the disk baseline. The
// caller is responsible for either showing the conflict card or having already
// confirmed the overwrite.
func (a *App) saveActiveNow(tab *Tab) {
	if tab == nil || tab.Editor == nil {
		return
	}
	if a.settings.FormatOnSave && tab == a.activeTab() {
		// formatActiveSync applies gopls edits before the write; the async
		// formatActive would return after the file was already saved.
		a.formatActiveSync()
	}
	text := tab.Editor.Text()
	if tab.FoldFull != "" {
		text = tab.FoldFull
	}
	if err := writeFileAtomic(tab.Path, encodedText(tab, text)); err != nil {
		a.status = "保存失败: " + err.Error()
		return
	}
	tab.Dirty = false
	tab.loadedHash = fileContentHash([]byte(text))
	tab.hashReady = true
	a.clearDraftFor(tab)
	a.externalWarnPath = ""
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

// confirmSaveConflict is the explicit overwrite button. It must never be
// reachable without the card being visible.
func (a *App) confirmSaveConflict() {
	if !a.showSaveConflict {
		return
	}
	tab, all := a.saveConflictTab, a.saveConflictAll
	listed := a.saveConflictTabs
	a.showSaveConflict = false
	a.saveConflictTab = nil
	a.saveConflictTabs = nil
	a.saveConflictAll = false
	if all {
		// Only the files the card listed may be overwritten. Any other file
		// that changed on disk in the meantime is re-checked and skipped.
		approved := make(map[*Tab]bool, len(listed))
		for _, t := range listed {
			if t != nil {
				approved[t] = true
			}
		}
		a.saveAllNow(approved)
		return
	}
	if tab == nil {
		return
	}
	if a.activeTab() != tab {
		for _, group := range a.groups {
			for i, t := range group.tabs {
				if t == tab {
					a.activeGroup = a.groupIndex(group)
					group.active = i
					a.syncGroups()
					break
				}
			}
		}
	}
	a.saveActiveNow(tab)
}

// groupIndex returns the index of group in a.groups, falling back to the
// active group for the single-group case.
func (a *App) groupIndex(group *editorGroup) int {
	for i, g := range a.groups {
		if g == group {
			return i
		}
	}
	return a.activeGroup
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
	var wasActive *Tab
	if oldActive >= 0 && oldActive < len(a.tabs) {
		wasActive = a.tabs[oldActive]
	}
	closing := a.tabs[i]
	closing.importsGen++
	if a.tabMenuIdx == i {
		a.tabMenu = false
		a.tabMenuIdx = -1
	}
	a.closeInLSP(closing)
	if closing.Large != nil {
		closing.Large.Close()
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
	a.storeActiveGroup()
	if a.activeTab() != wasActive {
		a.syncActiveTreeSelection()
	}
	if len(a.tabs) == 0 && len(a.groups) > 1 {
		a.closeGroup(a.activeGroup)
		return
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
	if a.root == "" && a.setPath == "" && a.win == nil {
		// No window and no workspace: a headless test or tool opening a
		// throwaway file. Keep the in-memory list but do not rewrite the
		// user-level settings file on %GOPATH% just because a temp file opened.
		return
	}
	a.persistSettings()
}

// --- command palette ------------------------------------------------------

func (a *App) refreshPalette() {
	query := strings.ToLower(strings.TrimSpace(a.palInput.Text()))
	items := make([]palItem, 0, 48)
	for _, c := range a.commands() {
		label := c.Label
		if query != "" && !strings.Contains(strings.ToLower(label), query) && !strings.Contains(strings.ToLower(c.Detail), query) {
			continue
		}
		items = append(items, c)
	}

	// Recent files come first: Ctrl+P on an empty query must be a file
	// switcher, not a wall of 58 commands. Commands remain available through
	// F1 / Ctrl+Shift+P and through the same query.
	seen := make(map[string]bool, 16)
	addFile := func(path, category string) {
		key := strings.ToLower(filepath.Clean(path))
		if path == "" || seen[key] {
			return
		}
		seen[key] = true
		rel := a.rel(path)
		if query != "" && !strings.Contains(strings.ToLower(filepath.Base(path)), query) &&
			!strings.Contains(strings.ToLower(rel), query) {
			return
		}
		p := path
		items = append(items, palItem{
			Label: filepath.Base(p), Detail: filepath.ToSlash(rel), Category: category,
			Run: func() { a.openFile(p); a.showPalette = false },
		})
	}
	recentLimit := 12
	if query == "" {
		for _, p := range a.settings.RecentFiles {
			if recentLimit <= 0 {
				break
			}
			before := len(items)
			addFile(p, "最近文件")
			if len(items) > before {
				recentLimit--
			}
		}
	}
	fileLimit := 200
	for _, f := range a.workspaceFiles {
		if len(items) >= 240 || fileLimit <= 0 {
			break
		}
		before := len(items)
		addFile(f, "文件")
		if len(items) > before {
			fileLimit--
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
	// The palette input kept the focus when it closed: the editor drew no
	// caret and received no key. Give it back unless the command opened
	// something that wants the focus itself.
	a.restoreFocusAfterOverlay()
}

// --- workspace search -----------------------------------------------------

type searchHit struct {
	Path      string
	Line, Col int
	Text      string
	MatchFrom int
	MatchTo   int
}

// searchRow is one flattened row of the grouped result list: either a file
// group header or one occurrence inside the expanded group.
type searchRow struct {
	Group    bool
	Path     string
	Count    int
	Expanded bool
	Hit      searchHit
}

type searchRequest struct {
	seq           int
	root          string
	query         string
	rg            string
	caseSensitive bool
	regex         bool
	wholeWord     bool
}

type searchResult struct {
	seq       int
	engine    string
	hits      []searchHit
	err       string
	cancelled bool
}

// scheduleSearch debounces input and hands the query to the search worker. The
// previous implementation called ripgrep synchronously from the layout callback,
// freezing the UI on every keystroke for as long as the search took.
func (a *App) scheduleSearch() {
	raw := a.searchInput.Text()
	q := strings.TrimSpace(raw)
	if q != a.searchQuery {
		a.searchExpanded = nil
		a.searchList.Position.First = 0
		a.searchList.Position.Offset = 0
	}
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
	req := searchRequest{
		seq: seq, root: root, query: q, rg: rg,
		caseSensitive: a.searchCase, regex: a.searchRegex, wholeWord: a.searchWhole,
	}
	time.AfterFunc(120*time.Millisecond, func() {
		a.searchReqCh <- req
		a.invalidateWindow()
	})
}

// searchWorker runs searches serially. When a newer query arrives while a
// search is running, the old context is cancelled (which kills ripgrep/git) and
// the newest request is started immediately. Requests queued while idle are
// coalesced so a fast typist does not spawn one process per key.
func (a *App) searchWorker() {
	const searchTimeout = 30 * time.Second
	for req := range a.searchReqCh {
		req = a.latestSearchRequest(req)
		for {
			ctx, cancel := context.WithTimeout(context.Background(), searchTimeout)
			done := make(chan searchResult, 1)
			go func(r searchRequest) {
				done <- a.runSearchRequest(ctx, r)
			}(req)
			next, cancelled := req, false
			select {
			case res := <-done:
				cancel()
				a.postSearchResult(res)
				next = searchRequest{}
			case newer := <-a.searchReqCh:
				cancel()
				next = a.latestSearchRequest(newer)
				cancelled = true
			}
			if !cancelled {
				break
			}
			req = next
		}
	}
}

// latestSearchRequest drains already queued requests, keeping only the newest.
func (a *App) latestSearchRequest(req searchRequest) searchRequest {
	for {
		select {
		case next := <-a.searchReqCh:
			req = next
		default:
			return req
		}
	}
}

// runSearchRequest executes one search off the UI thread. Context cancellation
// from a newer query is returned as-is; the worker drops that result.
func (a *App) runSearchRequest(ctx context.Context, req searchRequest) searchResult {
	res := searchResult{seq: req.seq}
	query, regex := req.query, req.regex
	if req.wholeWord {
		if regex {
			query = `\b(?:` + query + `)\b`
		} else {
			query = `\b` + regexp.QuoteMeta(query) + `\b`
		}
		regex = true
	}
	out, err := searchfiles.SearchWithContext(ctx, req.root, query, req.rg, searchfiles.Options{
		MaxHits: 300, CaseSensitive: req.caseSensitive, Regex: regex,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			res.err = "搜索超时（30 秒）"
		} else if ctx.Err() == context.Canceled {
			res.cancelled = true
		} else {
			res.err = err.Error()
		}
		return res
	}
	res.engine = out.Engine
	res.hits = make([]searchHit, 0, len(out.Hits))
	for _, h := range out.Hits {
		res.hits = append(res.hits, searchHit{
			Path: h.Path, Line: h.Line, Col: h.Col, Text: h.LineText,
			MatchFrom: h.MatchStart, MatchTo: h.MatchEnd,
		})
	}
	return res
}

// postSearchResult installs a finished search on the UI goroutine. Only the
// newest result is kept; stale sequence numbers are ignored by the handler.
func (a *App) postSearchResult(res searchResult) {
	if res.cancelled {
		return
	}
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
	a.searchRowsRev++
}

func (a *App) openSearchHit(h searchHit) {
	tab := a.openFile(h.Path)
	if tab == nil {
		return
	}
	off, _ := tab.Editor.ConvertPos(h.Line-1, h.Col-1)
	tab.Editor.SetCaret(off, off)
	a.applyDiagnostics(tab)
	a.focusEditor()
}

// --- command model --------------------------------------------------------

func (a *App) commands() []palItem {
	list := a.commandList()
	out := make([]palItem, 0, len(list))
	for _, cmd := range list {
		out = append(out, palItem{
			ID:       cmd.ID,
			Label:    cmd.Label,
			Detail:   strings.Join(a.effectiveKeys(cmd.ID), " / "),
			Category: cmd.Category,
			Run:      cmd.Run,
		})
	}
	return out
}

// --- editor presentation --------------------------------------------------

// applyDiagnostics paints the current tab's problems as squiggles. gvcode
// decorations use rune offsets and track edits by themselves, so swapping the
// whole set on each diagnostic update is cheap and stays aligned while typing.
func (a *App) applyDiagnostics(tab *Tab) {
	if tab == nil || tab.Editor == nil || tab.FoldFull != "" {
		// A fully folded buffer has display rows that do not match source
		// offsets at all; painting squiggles there would mislabel lines.
		return
	}
	ed := tab.Editor
	ed.ClearDecorations("lumen.diagnostics")
	var decos []decoration.Decoration
	for _, p := range a.problems {
		if p.Path != tab.Path || p.Line < 1 || p.Col < 1 {
			continue
		}
		displayLine := displayLineOf(tab, p.Line-1)
		start, _ := ed.ConvertPos(displayLine, max(0, p.Col-1))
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
	tab, gi, ti := a.findTab(p.Path)
	if tab == nil {
		tab = a.openFile(p.Path)
		if tab == nil {
			return
		}
	} else {
		a.ensureGroups()
		if gi >= 0 && gi < len(a.groups) {
			a.groups[gi].active = ti
			a.activeGroup = gi
			a.syncGroups()
		}
	}
	a.showDrawer = false
	displayLine := displayLineOf(tab, p.Line-1)
	off, _ := tab.Editor.ConvertPos(displayLine, max(0, p.Col-1))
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
			if p.Path == tab.Path && displayLineOf(tab, p.Line-1) == line && p.Col-1 <= col {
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

// canMarkUnusedImports reports whether the unused-import strikethrough pass
// may run for the current editor text. While a fold is active the editor holds
// compacted display text: selectors used inside hidden function bodies are
// gone, so every used package would look unused and be struck through.
func canMarkUnusedImports(tab *Tab, text string) bool {
	return tab.FoldFull == "" && isGoSource(tab.Path) && strings.Contains(text, "import")
}

// searchRowsKey fingerprints every input of searchResultRows, so the cache
// invalidates on a new result set, a cleared query, or a group collapse toggle
// without any caller having to remember to invalidate it manually.
type searchRowsKey struct {
	len     int
	first   searchHit
	last    searchHit
	expLen  int
	expRev  int
	rowsRev int
}

func (a *App) searchRowsFingerprint() searchRowsKey {
	key := searchRowsKey{
		len: len(a.searchHits), expLen: len(a.searchExpanded),
		expRev: a.searchExpandRev, rowsRev: a.searchRowsRev,
	}
	if key.len > 0 {
		key.first = a.searchHits[0]
		key.last = a.searchHits[key.len-1]
	}
	return key
}

// searchResultRows flattens hits into file groups. All groups start expanded;
// a click on a header records an explicit collapse in searchExpanded.
func (a *App) searchResultRows() []searchRow {
	if len(a.searchHits) == 0 {
		return nil
	}
	key := a.searchRowsFingerprint()
	if a.searchRowsCache != nil && key == a.searchRowsKey {
		return a.searchRowsCache
	}
	type group struct {
		path string
		hits []searchHit
	}
	byPath := make(map[string]int, 16)
	groups := make([]group, 0, 16)
	for _, hit := range a.searchHits {
		i, ok := byPath[hit.Path]
		if !ok {
			i = len(groups)
			byPath[hit.Path] = i
			groups = append(groups, group{path: hit.Path})
		}
		groups[i].hits = append(groups[i].hits, hit)
	}
	rows := make([]searchRow, 0, len(a.searchHits)+len(groups))
	for _, g := range groups {
		expanded := true
		if v, ok := a.searchExpanded[g.path]; ok {
			expanded = v
		}
		rows = append(rows, searchRow{Group: true, Path: g.path, Count: len(g.hits), Expanded: expanded})
		if expanded {
			for _, hit := range g.hits {
				rows = append(rows, searchRow{Hit: hit})
			}
		}
	}
	a.searchRowsCache = rows
	a.searchRowsKey = key
	return rows
}
func (a *App) toggleSearchGroup(path string) {
	if a.searchExpanded == nil {
		a.searchExpanded = make(map[string]bool, 8)
	}
	if _, ok := a.searchExpanded[path]; !ok {
		// Groups are expanded by default; record that before flipping.
		a.searchExpanded[path] = true
	}
	a.searchExpanded[path] = !a.searchExpanded[path]
	a.searchExpandRev++
}

// searchFilter toggles one of the case/whole-word/regex switches and reruns the
// current query immediately.
func (a *App) searchFilterToggle(kind string) {
	switch kind {
	case "case":
		a.searchCase = !a.searchCase
	case "whole":
		a.searchWhole = !a.searchWhole
	case "regex":
		a.searchRegex = !a.searchRegex
	}
	a.searchExpanded = nil
	a.scheduleSearch()
}

// refreshExplorer re-scans the workspace so files created or deleted outside
// Lumen show up in both the tree and the Ctrl+P file list. rebuildTreeRows alone
// only re-filtered the stale in-memory file list.
func (a *App) refreshExplorer() {
	if a.root == "" {
		a.rebuildTreeRows()
		return
	}
	a.status = "正在刷新工作区…"
	a.scanTree()
}

// writeFileAtomic writes through a sibling temporary file and renames it into
// place. A crash or full disk during Ctrl+S must never leave a truncated source
// file behind; settings already used this pattern but documents did not.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".lumen-save-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	// CreateTemp makes the sibling 0600; renaming it over an existing file
	// would silently drop its executable bit and group/world permissions.
	// Preserve the destination mode (0644 for a brand-new file).
	mode := os.FileMode(0o644)
	if fi, statErr := os.Stat(path); statErr == nil {
		mode = fi.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		// On Windows renaming over a read-only file fails with a generic
		// "Access is denied"; say what actually blocked the save.
		if fi, statErr := os.Stat(path); statErr == nil && fi.Mode().Perm()&0o200 == 0 {
			return fmt.Errorf("%w（目标文件为只读，请先取消只读属性）", err)
		}
		return err
	}
	return nil
}

// reloadActive reloads the active document from disk. It refuses to discard
// unsaved edits silently; the user can save or close first.
func (a *App) reloadActive() {
	tab := a.activeTab()
	if tab == nil || tab.Preview {
		return
	}
	if tab.Dirty {
		a.status = "文件有未保存改动，请先保存或撤销"
		return
	}
	data, err := os.ReadFile(tab.Path)
	if err != nil {
		a.status = "重新加载失败: " + err.Error()
		return
	}
	text := string(data)
	line, col := tab.Editor.CaretPos()
	tab.Editor.SetText(text)
	tab.loadedHash = fileContentHash([]byte(text))
	tab.hashReady = true
	a.updateTabSyntaxText(tab, text)
	a.changeInLSPText(tab, text)
	a.updateProblems()
	if st, err := os.Stat(tab.Path); err == nil {
		tab.loadedMtime = st.ModTime()
	}
	if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
		tab.Editor.SetCaret(off, off)
	}
	a.status = "已从磁盘重新加载 " + tab.Name()
}

// reloadTabIfChanged refreshes one clean tab after an external write. All open
// tabs are polled (not only the active one) so a `git checkout` or another
// editor cannot leave stale buffers behind in inactive split panes.
func (a *App) reloadTabIfChanged(tab *Tab) {
	if tab == nil || tab.Path == "" || tab.Dirty || tab.FoldFull != "" || tab.Preview {
		return
	}
	st, err := os.Stat(tab.Path)
	if err != nil || !st.ModTime().After(tab.loadedMtime) {
		return
	}
	data, err := os.ReadFile(tab.Path)
	if err != nil {
		return
	}
	text := string(data)
	if (tab.hashReady && fileContentHash(data) == tab.loadedHash) || text == tab.Editor.Text() {
		tab.loadedMtime = st.ModTime()
		tab.loadedHash = fileContentHash(data)
		tab.hashReady = true
		return
	}
	line, col := tab.Editor.CaretPos()
	tab.Editor.SetText(text)
	tab.loadedHash = fileContentHash([]byte(text))
	tab.hashReady = true
	a.updateTabSyntaxText(tab, text)
	tab.loadedMtime = st.ModTime()
	if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
		tab.Editor.SetCaret(off, off)
	}
	a.changeInLSPText(tab, text)
	a.updateProblems()
	if a.showFind && tab == a.activeTab() {
		a.refreshFind()
	}
	a.gitRequestRefresh()
	a.status = "检测到外部更改，已重新加载 " + tab.Name()
}

// looksBinary reports whether data contains NUL bytes, which is the practical
// signal for images, archives and executables. It deliberately does not reject
// non-UTF-8 text: Windows source trees often contain GBK/Shift-JIS comments and
// the editor can still open them as lossless bytes.
func looksBinary(data []byte) bool {
	limit := len(data)
	if limit > 8192 {
		limit = 8192
	}
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}

// looksBinaryFile peeks at the head of path without loading a multi-hundred-MB
// file. Callers then choose the virtual large-file viewer or refuse the open.
func looksBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	return looksBinary(buf[:n])
}
