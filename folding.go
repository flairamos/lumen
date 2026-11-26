package main

import (
	"go/scanner"
	"go/token"
	"sort"
	"strings"

	"github.com/oligo/gvcode"
)

// foldRange is a 0-based, inclusive line range that can be collapsed.
type foldRange struct {
	start int
	end   int
}

// foldBlocks finds brace-delimited blocks using the Go scanner so braces inside
// strings, runes and comments are ignored.
func foldBlocks(src string) []foldRange {
	var blocks []foldRange
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, []byte(src), nil, scanner.ScanComments)
	stack := make([]int, 0, 16)
	for {
		pos, tok, _ := s.Scan()
		if tok == token.EOF {
			break
		}
		line := fset.Position(pos).Line - 1
		switch tok {
		case token.LBRACE:
			stack = append(stack, line)
		case token.RBRACE:
			if len(stack) == 0 {
				continue
			}
			start := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if line > start {
				blocks = append(blocks, foldRange{start: start, end: line})
			}
		}
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].start < blocks[j].start })
	return blocks
}

// foldDisplay renders the full source with every active fold collapsed. The
// returned origins maps each visible display line back to its original line so
// gutter markers and fold toggles stay anchored to the real source.
func foldDisplay(full string, folds []foldRange) (string, []int) {
	lines := strings.Split(full, "\n")
	if len(lines) == 0 {
		return full, nil
	}
	hidden := make([]bool, len(lines))
	starts := make(map[int]bool, len(folds))
	for _, f := range folds {
		if f.start < 0 || f.start >= len(lines) {
			continue
		}
		starts[f.start] = true
		for i := f.start + 1; i <= f.end && i < len(lines); i++ {
			hidden[i] = true
		}
	}
	var b strings.Builder
	origins := make([]int, 0, len(lines))
	first := true
	for i, line := range lines {
		if hidden[i] {
			continue
		}
		if !first {
			b.WriteByte('\n')
		}
		first = false
		b.WriteString(line)
		if starts[i] {
			b.WriteString(" …")
		}
		origins = append(origins, i)
	}
	return b.String(), origins
}

func (t *Tab) displayOrigin(line int) int {
	if line >= 0 && line < len(t.FoldOrigLines) {
		return t.FoldOrigLines[line]
	}
	return line
}

func (t *Tab) foldedAt(orig int) bool {
	for _, f := range t.Folds {
		if f.start == orig {
			return true
		}
	}
	return false
}

func (a *App) foldBlocksFor(tab *Tab) []foldRange {
	text := tab.Editor.Text()
	if tab.FoldFull != "" {
		text = tab.FoldFull
	}
	if text == tab.FoldBlocksText && tab.FoldBlocks != nil {
		return tab.FoldBlocks
	}
	tab.FoldBlocksText = text
	tab.FoldBlocks = foldBlocks(text)
	return tab.FoldBlocks
}

// toggleFold collapses or expands the brace block starting at origLine.
func (a *App) toggleFold(tab *Tab, origLine int) {
	full := tab.Editor.Text()
	if tab.FoldFull != "" {
		full = tab.FoldFull
	}
	var target *foldRange
	for _, b := range foldBlocks(full) {
		if b.start == origLine {
			bb := b
			target = &bb
			break
		}
	}
	if target == nil {
		return
	}
	folds := append([]foldRange(nil), tab.Folds...)
	removed := false
	for i, f := range folds {
		if f.start == origLine {
			folds = append(folds[:i], folds[i+1:]...)
			removed = true
			break
		}
	}
	if !removed {
		// Folding an outer block absorbs folds already active inside it.
		kept := folds[:0]
		for _, f := range folds {
			if f.start > target.start && f.end <= target.end {
				continue
			}
			kept = append(kept, f)
		}
		folds = append(kept, *target)
	}
	if len(folds) == 0 {
		tab.Editor.WithOptions(gvcode.ReadOnlyMode(false))
		tab.Editor.SetText(full)
		tab.FoldFull = ""
		tab.Folds = nil
		tab.FoldOrigLines = nil
		a.updateTabSyntax(tab)
		a.status = "已展开代码块"
		return
	}
	display, origins := foldDisplay(full, folds)
	tab.FoldFull = full
	tab.Folds = folds
	tab.FoldOrigLines = origins
	tab.Editor.WithOptions(gvcode.ReadOnlyMode(true))
	tab.Editor.SetText(display)
	a.updateTabSyntax(tab)
	// Put the caret at the start of the folded line.
	lineStart := 0
	before := strings.Split(display, "\n")
	for i, orig := range origins {
		if orig == origLine {
			lineStart = len([]rune(strings.Join(before[:i], "\n")))
			if i > 0 {
				lineStart++
			}
			break
		}
	}
	tab.Editor.SetCaret(lineStart, lineStart)
	a.status = "已折叠代码块"
}

// clearFolds restores the full buffer, used before reload/rebuild operations.
func (a *App) clearFolds(tab *Tab) {
	if tab == nil || tab.FoldFull == "" {
		return
	}
	tab.Editor.WithOptions(gvcode.ReadOnlyMode(false))
	tab.Editor.SetText(tab.FoldFull)
	tab.FoldFull = ""
	tab.Folds = nil
	tab.FoldOrigLines = nil
}

// foldAtCaret folds the innermost brace block containing the caret.
func (a *App) foldAtCaret() {
	tab := a.activeTab()
	if tab == nil {
		return
	}
	line, _ := tab.Editor.CaretPos()
	full := tab.Editor.Text()
	if tab.FoldFull != "" {
		full = tab.FoldFull
		line = tab.displayOrigin(line)
	}
	best := -1
	for _, b := range foldBlocks(full) {
		if line >= b.start && line <= b.end && b.start > best {
			best = b.start
		}
	}
	if best >= 0 {
		a.toggleFold(tab, best)
	}
}

// unfoldAllFolds restores every collapsed block in the active tab.
func (a *App) unfoldAllFolds() {
	tab := a.activeTab()
	if tab == nil || tab.FoldFull == "" {
		return
	}
	full := tab.FoldFull
	tab.Editor.WithOptions(gvcode.ReadOnlyMode(false))
	tab.Editor.SetText(full)
	tab.FoldFull = ""
	tab.Folds = nil
	tab.FoldOrigLines = nil
	a.updateTabSyntax(tab)
	a.status = "已展开所有代码折叠"
}
