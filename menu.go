package main

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// logoMenuItem is one entry of the brand menu shown when clicking the logo.
type logoMenuItem struct {
	id    string
	label string
	icon  string
	run   func()
}

func (a *App) logoMenuItems() []logoMenuItem {
	themeLabel := "切换到浅色主题"
	themeIcon := "sun"
	if !a.dark {
		themeLabel = "切换到深色主题"
		themeIcon = "moon"
	}
	items := []logoMenuItem{
		{"new", "新建文件…", "plus", a.newFile},
		{"openFolder", "打开文件夹…", "files", a.pickFolderAsync},
	}
	if a.root != "" {
		items = append(items,
			logoMenuItem{"switchWorkspace", "切换工作区…", "files", a.openWorkspacePicker},
			logoMenuItem{"closeWorkspace", "关闭工作区", "x", a.closeWorkspace},
		)
	}
	return append(items, []logoMenuItem{
		{"files", "工作区文件", "files", func() {
			a.closeAllOverlays()
			a.showTree = true
			a.rebuildTreeRows()
		}},
		{"search", "在文件中搜索", "search", func() {
			a.closeAllOverlays()
			a.showSearch = true
			a.searchInput.SetText("")
			a.focusTag = &a.searchInput
		}},
		{"terminal", "终端", "terminal", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 2
			if a.terminalPane != nil {
				a.terminalPane.Focus()
			}
		}},
		{"git", "源代码管理", "git", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 1
			a.gitRequestRefresh()
		}},
		{"problems", "问题", "alert", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 0
		}},
		{"saveAll", "保存全部", "save", a.saveAll},
		{"theme", themeLabel, themeIcon, a.toggleTheme},
		{"settings", "打开设置", "sliders", func() {
			a.closeAllOverlays()
			a.showSettings = true
		}},
		{"keys", "键盘快捷方式", "panel", func() {
			a.closeAllOverlays()
			a.showKeys = true
		}},
		{"about", "关于 Lumen", "info", func() {
			a.closeAllOverlays()
			a.showLogoMenu = false
			a.showAbout = true
		}},
	}...)
}

func (a *App) closeAllOverlays() {
	a.closeImportPopup()
	a.closeTreeSubOverlays()
	if a.showFind {
		if tab := a.activeTab(); tab != nil {
			tab.Editor.ClearDecorations("lumen.find")
		}
	}
	a.showAbout = false
	a.showTree = false
	a.showPalette = false
	a.showSearch = false
	a.showSettings = false
	a.showKeys = false
	a.showWorkspace = false
	a.showDrawer = false
	a.showHover = false
	a.findGoto = false
	a.findMatches = nil
	a.showFind = false
	a.showCloseConfirm = false
	a.showPicker = false
	a.showRename = false
	a.showDiff = false
	a.showToolSetup = false
}

// logoMenuLayer draws the brand dropdown above everything else. The backdrop
// only catches clicks (it does not dim the editor) so the menu feels like a
// lightweight popover rather than a modal.
func (a *App) logoMenuLayer(gtx C) D {
	if !a.showLogoMenu {
		return D{Size: gtx.Constraints.Max}
	}
	sz := gtx.Constraints.Max
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			if a.clkMenuBackdrop.Clicked(gtx) {
				a.showLogoMenu = false
				gtx.Execute(op.InvalidateCmd{})
			}
			return a.clkMenuBackdrop.Layout(gtx, func(gtx C) D {
				return D{Size: sz}
			})
		}),
		layout.Stacked(func(gtx C) D { return a.logoMenuCard(gtx) }),
	)
}

func (a *App) logoMenuCard(gtx C) D {
	items := a.logoMenuItems()
	rowH := gtx.Dp(unit.Dp(30))
	w := gtx.Dp(unit.Dp(212))
	x := gtx.Dp(unit.Dp(12))
	y := gtx.Dp(unit.Dp(48))
	h := rowH*len(items) + gtx.Dp(unit.Dp(12))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return a.card(gtx, func(gtx C) D {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				children := make([]layout.FlexChild, 0, len(items))
				for _, it := range items {
					it := it
					children = append(children, layout.Rigid(func(gtx C) D {
						return a.logoMenuRow(gtx, it, rowH)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		}, layout.UniformInset(0), unit.Dp(12), a.ui.Surface2, a.ui.Line)
	})
}

func (a *App) logoMenuRow(gtx C, it logoMenuItem, h int) D {
	clk := a.overlayAction("menu." + it.id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.showLogoMenu = false
			it.run()
		}
		hovered := clk.Hovered()
		bg := color.NRGBA{}
		fg := a.ui.TextDim
		iconCol := a.ui.TextFaint
		if hovered {
			bg = a.ui.AccentSoft
			fg = a.ui.Text
			iconCol = a.ui.Accent
		}
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
		fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, h), bg, float32(gtx.Dp(unit.Dp(7))))
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = h
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(14))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawMenuIcon(gtx, it.icon, image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.txt(it.label, 12.5, fg, 400).Layout(gtx)
				}),
			)
		})
		return D{Size: image.Pt(gtx.Constraints.Max.X, h)}
	})
}

// drawMenuIcon paints the small line icons used by the brand menu.
func (a *App) drawMenuIcon(gtx C, kind string, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	line := func(path clip.Path) {
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: 1.35}.Op())
	}
	switch kind {
	case "search":
		a.drawSearchIcon(gtx, sz, col)
	case "git":
		a.drawGitIcon(gtx, sz, col)
	case "plus":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.5, h*0.20))
		p.LineTo(f32.Pt(w*0.5, h*0.80))
		p.MoveTo(f32.Pt(w*0.20, h*0.5))
		p.LineTo(f32.Pt(w*0.80, h*0.5))
		line(p)
	case "files":
		strokeRRectPx(gtx, image.Rect(int(w*0.16), int(h*0.26), int(w*0.62), int(h*0.82)), 2, col, 1.3)
		strokeRRectPx(gtx, image.Rect(int(w*0.38), int(h*0.16), int(w*0.86), int(h*0.70)), 2, col, 1.3)
	case "terminal":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.22, h*0.34))
		p.LineTo(f32.Pt(w*0.40, h*0.50))
		p.LineTo(f32.Pt(w*0.22, h*0.66))
		line(p)
		var q clip.Path
		q.Begin(gtx.Ops)
		q.MoveTo(f32.Pt(w*0.50, h*0.70))
		q.LineTo(f32.Pt(w*0.78, h*0.70))
		line(q)
	case "alert":
		ring := clip.Ellipse{Min: image.Pt(int(w*0.12), int(h*0.12)), Max: image.Pt(int(w*0.88), int(h*0.88))}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.3}.Op())
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.5, h*0.32))
		p.LineTo(f32.Pt(w*0.5, h*0.56))
		p.MoveTo(f32.Pt(w*0.5, h*0.72))
		p.LineTo(f32.Pt(w*0.5, h*0.73))
		line(p)
	case "save":
		strokeRRectPx(gtx, image.Rect(int(w*0.18), int(h*0.16), int(w*0.82), int(h*0.84)), 2, col, 1.3)
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.32, h*0.16))
		p.LineTo(f32.Pt(w*0.32, h*0.42))
		p.LineTo(f32.Pt(w*0.68, h*0.42))
		p.LineTo(f32.Pt(w*0.68, h*0.16))
		p.MoveTo(f32.Pt(w*0.36, h*0.68))
		p.LineTo(f32.Pt(w*0.64, h*0.68))
		line(p)
	case "moon":
		var crescent clip.Path
		crescent.Begin(gtx.Ops)
		crescent.MoveTo(f32.Pt(w*0.62, h*0.16))
		crescent.CubeTo(f32.Pt(w*0.30, h*0.28), f32.Pt(w*0.30, h*0.72), f32.Pt(w*0.62, h*0.84))
		crescent.CubeTo(f32.Pt(w*0.46, h*0.66), f32.Pt(w*0.46, h*0.34), f32.Pt(w*0.62, h*0.16))
		crescent.Close()
		paint.FillShape(gtx.Ops, col, clip.Outline{Path: crescent.End()}.Op())
	case "sun":
		ring := clip.Ellipse{Min: image.Pt(int(w*0.30), int(h*0.30)), Max: image.Pt(int(w*0.70), int(h*0.70))}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.3}.Op())
		for i := 0; i < 8; i++ {
			ang := float64(i) * 3.1415926535 / 4
			cx, cy := w/2, h/2
			sin := float32(sin64(ang))
			cos := float32(cos64(ang))
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx+cos*w*0.24, cy+sin*h*0.24))
			p.LineTo(f32.Pt(cx+cos*w*0.36, cy+sin*h*0.36))
			line(p)
		}
	case "sliders":
		for i, y := range []float32{h * 0.28, h * 0.50, h * 0.72} {
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(w*0.16, y))
			p.LineTo(f32.Pt(w*0.84, y))
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.5}.Op())
			kx := []float32{w * 0.38, w * 0.64, w * 0.46}[i]
			knob := clip.Ellipse{
				Min: image.Pt(int(kx-w*0.07), int(y-h*0.07)),
				Max: image.Pt(int(kx+w*0.07), int(y+h*0.07)),
			}
			paint.FillShape(gtx.Ops, a.ui.Surface2, knob.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: knob.Path(gtx.Ops), Width: 1.3}.Op())
		}
	case "panel":
		strokeRRectPx(gtx, image.Rect(int(w*0.16), int(h*0.20), int(w*0.84), int(h*0.80)), 2, col, 1.3)
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.42, h*0.20))
		p.LineTo(f32.Pt(w*0.42, h*0.80))
		line(p)
	case "x":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.26, h*0.26))
		p.LineTo(f32.Pt(w*0.74, h*0.74))
		p.MoveTo(f32.Pt(w*0.74, h*0.26))
		p.LineTo(f32.Pt(w*0.26, h*0.74))
		line(p)
	case "code":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.36, h*0.30))
		p.LineTo(f32.Pt(w*0.18, h*0.50))
		p.LineTo(f32.Pt(w*0.36, h*0.70))
		p.MoveTo(f32.Pt(w*0.64, h*0.30))
		p.LineTo(f32.Pt(w*0.82, h*0.50))
		p.LineTo(f32.Pt(w*0.64, h*0.70))
		line(p)
	case "check":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.20, h*0.52))
		p.LineTo(f32.Pt(w*0.43, h*0.74))
		p.LineTo(f32.Pt(w*0.82, h*0.28))
		line(p)
	case "dot":
		d := w * 0.22
		cx, cy := w/2, h/2
		e := clip.Ellipse{Min: image.Pt(int(cx-d), int(cy-d)), Max: image.Pt(int(cx+d), int(cy+d))}
		paint.FillShape(gtx.Ops, col, e.Op(gtx.Ops))
	case "info":
		ring := clip.Ellipse{Min: image.Pt(int(w*0.12), int(h*0.12)), Max: image.Pt(int(w*0.88), int(h*0.88))}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.3}.Op())
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(w*0.5, h*0.44))
		p.LineTo(f32.Pt(w*0.5, h*0.68))
		p.MoveTo(f32.Pt(w*0.5, h*0.30))
		p.LineTo(f32.Pt(w*0.5, h*0.31))
		line(p)
	}
}

func strokeRRectPx(gtx C, r image.Rectangle, radius int, col color.NRGBA, width float32) {
	rr := clip.RRect{Rect: r, SE: radius, SW: radius, NE: radius, NW: radius}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: rr.Path(gtx.Ops), Width: width}.Op())
}

func sin64(x float64) float64 {
	// Small local sine to avoid pulling math into every draw path.
	// Taylor series is accurate enough for 0..2π icon rays.
	x = x - 6.283185307179586*float64(int(x/6.283185307179586))
	term, sum := x, x
	for n := 1; n < 7; n++ {
		term *= -x * x / float64((2*n)*(2*n+1))
		sum += term
	}
	return sum
}

func cos64(x float64) float64 { return sin64(x + 1.5707963267948966) }

var _ = op.Offset
