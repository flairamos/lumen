package main

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter"
	gvwidget "github.com/oligo/gvcode/widget"
)

// newTabEditor creates the gvcode editor for one tab with the design's editor
// options: mono font, 1.62 line height, soft tabs, bracket pairs and the
// run-marker gutter.
func (a *App) newTabEditor(tab *Tab) *gvcode.Editor {
	ed := gvwidget.NewEditor(a.th)
	ed.WithOptions(
		gvcode.WithFont(monoFont()),
		gvcode.WithTextSize(unit.Sp(float32(a.settings.FontSize))),
		gvcode.WithLineHeight(0, 1.62),
		gvcode.WithTabWidth(a.settings.TabSize),
		gvcode.WithSoftTab(true),
		gvcode.WithGutterGap(unit.Dp(16)),
		gvcode.WithDefaultGutters(),
		gvcode.WithGutter(&marksGutter{a: a, tab: tab}),
		gvcode.WithColorScheme(colorScheme(a.ui, a.syn)),
		gvcode.WithOccurrenceHighlight(false),
		gvcode.WithBracketPairs(map[rune]rune{'(': ')', '[': ']', '{': '}'}),
		gvcode.WithQuotePairs(map[rune]rune{'"': '"', '\'': '\'', '`': '`'}),
		gvcode.WrapLine(a.settings.WordWrap),
	)
	a.setupCompletion(ed, tab)
	return ed
}

// editorArea is the always-full-width editor region below the tab bar.
func (a *App) editorArea(gtx C) D {
	fillMax(gtx, a.ui.Bg)
	tab := a.activeTab()
	if tab == nil {
		return a.welcome(gtx)
	}
	for {
		ev, ok := tab.Editor.Update(gtx)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case gvcode.ChangeEvent:
			a.onEditorChange(tab)
		case gvcode.GutterEventWrapper:
			_ = e
		}
	}
	line, col := tab.Editor.CaretPos()
	tab.CursorLine, tab.CursorCol = line, col
	return layout.Inset{
		Top: unit.Dp(6), Bottom: unit.Dp(8), Left: unit.Dp(8), Right: unit.Dp(8),
	}.Layout(gtx, func(gtx C) D {
		return tab.Editor.Layout(gtx, a.th.Shaper)
	})
}

// applyEditorSettings pushes font/theme options into every open editor.
func (a *App) applyEditorSettings() {
	for _, tab := range a.tabs {
		tab.Editor.WithOptions(
			gvcode.WithFont(monoFont()),
			gvcode.WithTextSize(unit.Sp(float32(a.settings.FontSize))),
			gvcode.WithLineHeight(0, 1.62),
			gvcode.WithTabWidth(a.settings.TabSize),
			gvcode.WrapLine(a.settings.WordWrap),
			gvcode.WithColorScheme(colorScheme(a.ui, a.syn)),
			gvcode.WithOccurrenceHighlight(false),
		)
		// WithColorScheme replaces gvcode's token table, so restore the
		// highlighting that was computed from the current buffer.
		a.updateTabSyntax(tab)
	}
	a.refreshCompletionTheme()
}

// welcome shows the empty state with the brand and quick actions.
func (a *App) welcome(gtx C) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return fixedSize(gtx, 44, 44, func(gtx C) D {
					a.drawDiamond(gtx, image.Pt(44, 44), a.ui.Accent)
					return D{Size: image.Pt(44, 44)}
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, a.txt("lumen", 26, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, a.txt("一束光被整形之后，只需要照亮正在发生的那一处。", 11.5, a.ui.TextFaint, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(22)}.Layout(gtx, func(gtx C) D {
					actions := []layout.Widget{
						a.welcomeAction(gtx, "打开文件夹", "Ctrl+O", a.pickFolderAsync),
					}
					if a.root == "" {
						if len(a.recents) > 0 {
							actions = append(actions, a.welcomeAction(gtx, "最近工作区", "Ctrl+Shift+O", a.openWorkspacePicker))
						}
						actions = append(actions, a.welcomeAction(gtx, "打开设置", "Ctrl+,", func() { a.showSettings = true }))
					} else {
						actions = append(actions,
							a.welcomeAction(gtx, "打开命令面板", "F1", func() { a.openPalette() }),
							a.welcomeAction(gtx, "工作区文件树", "Ctrl+Shift+E", func() { a.showTree = true }),
							a.welcomeAction(gtx, "打开设置", "Ctrl+,", func() { a.showSettings = true }),
						)
					}
					return hstack(unit.Dp(8), actions...)(gtx)
				})
			}),
		)
	})
}

func (a *App) welcomeAction(gtx C, label, hint string, fn func()) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction("welcome." + label)
		return clickable(gtx, clk, 0, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				return hstack(unit.Dp(8),
					a.txt(label, 12, a.ui.TextDim, 500).Layout,
					a.txt(hint, 10.5, a.ui.TextFaint, 400).Layout,
				)(gtx)
			})
		})
	}
}

// drawDiamond paints the lumen mark: an aperture diamond with a split core.
func (a *App) drawDiamond(gtx C, sz image.Point, col color.NRGBA) {
	cx, cy := float32(sz.X)/2, float32(sz.Y)/2
	r := float32(min(sz.X, sz.Y)) * 0.42
	var outer clip.Path
	outer.Begin(gtx.Ops)
	outer.MoveTo(f32.Pt(cx, cy-r))
	outer.LineTo(f32.Pt(cx+r, cy))
	outer.LineTo(f32.Pt(cx, cy+r))
	outer.LineTo(f32.Pt(cx-r, cy))
	outer.Close()
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: outer.End(), Width: max(1.2, r*0.19)}.Op())
	ri := r * 0.52
	notch := max(0.7, r*0.055)
	var right, left clip.Path
	right.Begin(gtx.Ops)
	right.MoveTo(f32.Pt(cx+notch, cy-ri))
	right.LineTo(f32.Pt(cx+ri, cy))
	right.LineTo(f32.Pt(cx+notch, cy+ri))
	right.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: right.End()}.Op())
	left.Begin(gtx.Ops)
	left.MoveTo(f32.Pt(cx-notch, cy-ri))
	left.LineTo(f32.Pt(cx-ri, cy))
	left.LineTo(f32.Pt(cx-notch, cy+ri))
	left.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: left.End()}.Op())
}

// marksGutter draws run markers and breakpoints in the editor gutter.
type marksGutter struct {
	a   *App
	tab *Tab
}

func (g *marksGutter) ID() string    { return "lumen.marks" }
func (g *marksGutter) Priority() int { return 50 }
func (g *marksGutter) Width(gtx C, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(16)
}

func (g *marksGutter) Layout(gtx C, ctx gutter.GutterContext) D {
	a := g.a
	lineHeight := ctx.LineHeight.Ceil()
	if lineHeight <= 0 {
		lineHeight = gtx.Dp(unit.Dp(21))
	}
	width := gtx.Constraints.Max.X
	blocks := make(map[int]foldRange)
	for _, b := range a.foldBlocksFor(g.tab) {
		blocks[b.start] = b
	}
	for _, para := range ctx.Paragraphs {
		if para.EndY < ctx.Viewport.Min.Y || para.StartY > ctx.Viewport.Max.Y {
			continue
		}
		line := para.Index
		// StartY is the baseline; convert it to the top of the line box so the
		// marker is vertically centered on the same visual line as the text.
		ascent := para.Ascent.Ceil()
		descent := para.Descent.Ceil()
		leading := 0
		if lineHeight > ascent+descent {
			leading = lineHeight - ascent - descent
		}
		top := para.StartY - ascent - leading/2 - ctx.Viewport.Min.Y
		cx := float32(width) * 0.82
		cy := float32(top) + float32(lineHeight)/2
		orig := g.tab.displayOrigin(line)
		if b, ok := blocks[orig]; ok && b.end > b.start {
			col := a.ui.TextFaint
			if g.tab.foldedAt(orig) {
				col = a.ui.Accent
			}
			drawFoldChevron(gtx, float32(gtx.Dp(unit.Dp(4))), cy, g.tab.foldedAt(orig), col)
		}
		if m, ok := g.tab.Markers[line]; ok {
			_ = m
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-4, cy-5))
			p.LineTo(f32.Pt(cx+5, cy))
			p.LineTo(f32.Pt(cx-4, cy+5))
			p.Close()
			paint.FillShape(gtx.Ops, a.ui.Accent, clip.Outline{Path: p.End()}.Op())
		} else if a.stoppedLine(g.tab.Path) == line {
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-4, cy-5))
			p.LineTo(f32.Pt(cx+5, cy))
			p.LineTo(f32.Pt(cx-4, cy+5))
			p.Close()
			paint.FillShape(gtx.Ops, a.ui.Accent2, clip.Outline{Path: p.End()}.Op())
		} else if a.hasBreakpoint(g.tab.Path, line) {
			e := clip.Ellipse{
				Min: image.Pt(int(cx-4), int(cy-4)),
				Max: image.Pt(int(cx+4), int(cy+4)),
			}
			paint.FillShape(gtx.Ops, a.ui.Err, e.Op(gtx.Ops))
		}
	}
	return D{Size: image.Pt(width, gtx.Constraints.Max.Y)}
}

func (g *marksGutter) HandleClick(line int, source pointer.Source, numClicks int, mods key.Modifiers) bool {
	orig := g.tab.displayOrigin(line)
	for _, b := range g.a.foldBlocksFor(g.tab) {
		if b.start == orig {
			g.a.toggleFold(g.tab, orig)
			return true
		}
	}
	if _, ok := g.tab.Markers[line]; ok {
		g.a.runMarker(g.tab, line)
		return true
	}
	g.a.toggleBreakpoint(g.tab.Path, line)
	return true
}

func (g *marksGutter) HandleHover(line int) *gutter.HoverInfo { return nil }

// stoppedLine reports the 0-based line where the debugger is paused in path.
func (a *App) stoppedLine(path string) int {
	if a.debug == nil {
		return -1
	}
	snap := a.debug.Snapshot()
	if !snap.Stopped || len(snap.Frames) == 0 {
		return -1
	}
	fr := snap.Frames[0]
	if fr.Line <= 0 || !samePath(fr.Source.Path, path) {
		return -1
	}
	return fr.Line - 1
}

// samePath compares normalized absolute paths case-insensitively on Windows.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

func (a *App) hasBreakpoint(path string, line int) bool {
	if a.debug == nil {
		return false
	}
	for _, l := range a.debug.Breakpoints(path) {
		if l == line+1 { // gutters are 0-based, DAP breakpoints are 1-based
			return true
		}
	}
	return false
}

func (a *App) toggleBreakpoint(path string, line int) {
	if a.debug == nil {
		return
	}
	on, err := a.debug.ToggleBreakpoint(path, line+1)
	if err != nil {
		a.status = err.Error()
		return
	}
	if on {
		a.status = "断点 " + filepathBase(path) + ":" + itoa(line+1)
	} else {
		a.status = "移除断点 " + filepathBase(path) + ":" + itoa(line+1)
	}
}

func (a *App) runMarker(tab *Tab, line int) {
	m, ok := tab.Markers[line]
	if !ok || a.terminalPane == nil {
		return
	}
	a.showDrawer = true
	a.drawerTab = 2
	cwd := filepath.Dir(tab.Path)
	if m.Kind == "test" {
		a.terminalPane.Run([]string{"go", "test", "-run", "^" + m.Name + "$", "."}, cwd)
		a.status = "运行测试 " + m.Name
	} else {
		a.terminalPane.Run([]string{"go", "run", "."}, cwd)
		a.status = "运行 " + filepath.Base(cwd)
	}
}

var _ = material.NewTheme
var _ = widget.Clickable{}
var _ = layout.Flex{}

// rebuildEditors recreates every tab editor after appearance settings that
// gvcode cannot change in place (line numbers/gutters).
func (a *App) rebuildEditors() {
	for _, tab := range a.tabs {
		a.clearFolds(tab)
		text := tab.Editor.Text()
		line, col := tab.Editor.CaretPos()
		tab.Editor = a.newTabEditor(tab)
		a.setEditorContent(tab, text)
		if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
			tab.Editor.SetCaret(off, off)
		}
	}
}

// drawFoldChevron paints the expand/collapse affordance in the gutter.
func drawFoldChevron(gtx C, cx, cy float32, folded bool, col color.NRGBA) {
	var p clip.Path
	p.Begin(gtx.Ops)
	if folded {
		p.MoveTo(f32.Pt(cx-2, cy-4))
		p.LineTo(f32.Pt(cx+3, cy))
		p.LineTo(f32.Pt(cx-2, cy+4))
	} else {
		p.MoveTo(f32.Pt(cx-4, cy-2))
		p.LineTo(f32.Pt(cx+1, cy+3))
		p.LineTo(f32.Pt(cx+4, cy-2))
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.5}.Op())
}
