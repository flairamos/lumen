package main

import (
	"context"
	"sort"
	"strings"
	"time"

	"lumen/internal/lsp"
)

// lspStatusText is shown in the status bar.
func (a *App) lspReady() bool {
	return a.lsp != nil && strings.Contains(a.lsp.Status(), "就绪")
}

// syncLSPWhenReady reopens startup documents once gopls finishes initializing.
func (a *App) syncLSPWhenReady() {
	if a.lspReady() && !a.lspSynced {
		a.lspSynced = true
		for _, tab := range a.tabs {
			a.openInLSP(tab)
		}
	}
}

func (a *App) lspStatusText() string {
	if a.lsp == nil {
		return ""
	}
	return a.lsp.Status()
}

// openInLSP opens/refreshes a document in gopls; errors are non-fatal.
func (a *App) openInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil {
		return
	}
	_ = a.lsp.OpenFile(tab.Path, tab.Editor.Text())
}

func (a *App) changeInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil {
		return
	}
	_ = a.lsp.ChangeFile(tab.Path, tab.Editor.Text())
}

func (a *App) saveInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil {
		return
	}
	_ = a.lsp.SaveFile(tab.Path)
}

func (a *App) closeInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil {
		return
	}
	_ = a.lsp.CloseFile(tab.Path)
}

// formatActive runs LSP document formatting and applies the edits in place.
func (a *App) formatActive() {
	tab := a.activeTab()
	if tab == nil || a.lsp == nil {
		return
	}
	if tab.FoldFull != "" {
		a.status = "请先展开代码折叠"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	edits, err := a.lsp.Format(ctx, tab.Path, a.settings.TabSize)
	if err != nil || len(edits) == 0 {
		if err != nil {
			a.status = "格式化失败: " + err.Error()
		}
		return
	}
	text := tab.Editor.Text()
	newText := applyLSPEdits(text, edits)
	if newText == text {
		return
	}
	line, col := tab.Editor.CaretPos()
	tab.Editor.SetText(newText)
	a.onEditorChange(tab)
	if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
		tab.Editor.SetCaret(off, off)
	}
	a.status = "已格式化 " + tab.Name()
}

// applyLSPEdits applies non-overlapping LSP text edits to src.
func applyLSPEdits(src string, edits []lsp.TextEdit) string {
	r := []rune(src)
	// Convert positions to rune offsets, then replace from the end so earlier
	// offsets stay valid.
	type re struct {
		start, end int
		text       string
	}
	converted := make([]re, 0, len(edits))
	for _, e := range edits {
		start := lspPositionToRuneOffset(src, e.Range.Start)
		end := lspPositionToRuneOffset(src, e.Range.End)
		if start < 0 || end < 0 || end < start || end > len(r) {
			continue
		}
		converted = append(converted, re{start: start, end: end, text: e.NewText})
	}
	sort.Slice(converted, func(i, j int) bool { return converted[i].start > converted[j].start })
	for _, e := range converted {
		r = append(r[:e.start], append([]rune(e.text), r[e.end:]...)...)
	}
	return string(r)
}

// lspPositionToRuneOffset converts a 0-based LSP position to a rune offset.
func lspPositionToRuneOffset(src string, pos lsp.Position) int {
	if pos.Line < 0 || pos.Character < 0 {
		return -1
	}
	lines := strings.SplitAfter(src, "\n")
	start := 0
	for i := 0; i < pos.Line; i++ {
		if i >= len(lines) {
			return -1
		}
		start += len([]rune(lines[i]))
	}
	if pos.Line >= len(lines) {
		return -1
	}
	line := strings.TrimSuffix(lines[pos.Line], "\n")
	line = strings.TrimSuffix(line, "\r")
	runeCol := lsp.UTF16ColumnToRune(line, pos.Character)
	return start + runeCol
}

// goToDefinition opens the primary definition location.
func (a *App) goToDefinition() {
	tab := a.activeTab()
	if tab == nil || a.lsp == nil {
		return
	}
	line, col := tab.Editor.CaretPos()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	locs, err := a.lsp.Definition(ctx, tab.Path, line, col)
	if err != nil || len(locs) == 0 {
		a.status = "未找到定义"
		return
	}
	loc := locs[0]
	target := a.lsp.PathForURI(loc.URI)
	if target == "" {
		return
	}
	t2 := a.openFile(target)
	if t2 == nil {
		return
	}
	off := lspPositionToRuneOffset(t2.Editor.Text(), loc.Range.Start)
	if off < 0 {
		off = 0
	}
	t2.Editor.SetCaret(off, off)
	a.status = "跳转到 " + t2.Name()
}
