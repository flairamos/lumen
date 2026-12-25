package app

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// importBadgeVisible reports whether the package qualifier deserves an inline
// import affordance. A lone standard-library match is handled silently by the
// auto-importer and does not need a badge.
func (a *App) importBadgeVisible(name string) bool {
	cands := a.importCandidates(name)
	// A lone standard-library match is handled silently by the auto-importer
	// and does not need a badge. Everything else gets the inline affordance so
	// the user can always ask for the import popover, even if the index has not
	// produced a candidate yet.
	return !(len(cands) == 1 && cands[0].Std)
}

func (a *App) importBadgeGeometry(gtx C, tab *Tab, target missingSelector) (x, y, size int, ok bool) {
	if !a.importBadgeVisible(target.Name) {
		return 0, 0, 0, false
	}
	size = gtx.Dp(unit.Dp(14))
	pt := tab.Editor.RuneCoords(target.Start)
	maxX := gtx.Constraints.Max.X
	maxY := gtx.Constraints.Max.Y
	if int(pt.Y) < -size || int(pt.Y) > maxY+size {
		return 0, 0, 0, false
	}
	// GoLand-style lightbulb immediately before the unresolved package name.
	// Keeping it in the text surface (rather than the gutter) also keeps the
	// click target above the editor's line-number input area.
	x = int(pt.X) + tab.Editor.GutterWidth() - size - gtx.Dp(unit.Dp(4))
	// Never let the bulb or its hit target spill into the gutter: column 0
	// would otherwise cover fold arrows and breakpoint dots.
	textLeft := tab.Editor.GutterWidth() + gtx.Dp(unit.Dp(2))
	if x < textLeft {
		x = textLeft
	}
	if x+size > maxX {
		x = maxX - size
	}
	y = int(pt.Y) - size
	if y+size > maxY {
		y = maxY - size
	}
	if y < 0 {
		y = 0
	}
	return x, y, size, true
}

// paintImportBadges draws a small bare lightbulb before every unresolved
// package qualifier. The bulb is decorative; the click is handled by
// importClickLayer so it can pass the event through to the editor.
func (a *App) paintImportBadges(gtx C, tab *Tab) D {
	if tab == nil || tab.Preview || !isGoSource(tab.Path) || len(tab.importTargets) == 0 {
		return D{}
	}
	for _, target := range tab.importTargets {
		x, y, size, ok := a.importBadgeGeometry(gtx, tab, target)
		if !ok {
			continue
		}
		a.drawImportBadge(gtx, x, y, size)
	}
	return D{}
}

func (a *App) drawImportBadge(gtx C, x, y, size int) {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	// Draw a bare GoLand-style bulb; no circular button background over the
	// code or the indentation.
	col := color.NRGBA{R: 0xF2, G: 0xC0, B: 0x4D, A: 235}
	cx, cy := size/2, size/2-1
	r := max(2, size/4)
	bulb := image.Rect(cx-r, cy-r, cx+r, cy+r)
	paint.FillShape(gtx.Ops, col, clip.Ellipse(bulb).Op(gtx.Ops))
	// Socket/base under the glass.
	baseW := max(3, size/4)
	baseH := max(2, size/10)
	base := image.Rect(cx-baseW/2, cy+r, cx+baseW/2, cy+r+baseH)
	paint.FillShape(gtx.Ops, col, clip.Rect(base).Op())
}

// importClickLayer registers a pass-through pointer handler over the editor.
// A click on a + badge opens the compact import popover; clicks elsewhere still
// reach the editor normally.
func (a *App) importClickLayer(gtx C, tab *Tab) D {
	if tab == nil || tab.Preview || !isGoSource(tab.Path) || a.showImportPopup || len(tab.importTargets) == 0 {
		return D{}
	}
	if a.anyOverlay() {
		return D{}
	}
	if gtx.Constraints.Max.X <= 0 || gtx.Constraints.Max.Y <= 0 {
		return D{}
	}
	if tab.importClickTags == nil {
		tab.importClickTags = make(map[int]*eventTag)
	}
	targets := make([]missingSelector, 0, len(tab.importTargets))
	for _, target := range tab.importTargets {
		x, y, size, ok := a.importBadgeGeometry(gtx, tab, target)
		if !ok {
			continue
		}
		tag := tab.importClickTags[target.End]
		if tag == nil {
			tag = new(eventTag)
			tab.importClickTags[target.End] = tag
		}
		targets = append(targets, target)
		// The gutter-sized bulb itself can be obscured by the editor's line
		// number input area; make the whole bulb-to-name span one hit target,
		// like GoLand's quick-fix affordance.
		startPt := tab.Editor.RuneCoords(target.Start)
		endPt := tab.Editor.RuneCoords(target.End)
		nameLeft := int(startPt.X) + tab.Editor.GutterWidth()
		nameRight := int(endPt.X) + tab.Editor.GutterWidth()
		if nameRight <= nameLeft {
			nameRight = nameLeft + size
		}
		hit := image.Rect(x-3, y-2, nameRight+2, y+size+4)
		textLeft := tab.Editor.GutterWidth() + gtx.Dp(unit.Dp(2))
		if hit.Min.X < textLeft {
			hit.Min.X = textLeft
		}
		func() {
			defer clip.Rect(hit).Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, tag)
			pointer.CursorPointer.Add(gtx.Ops)
		}()
	}
	for _, target := range targets {
		tag := tab.importClickTags[target.End]
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
			if !ok {
				break
			}
			pe, ok := ev.(pointer.Event)
			if !ok || pe.Kind != pointer.Press {
				continue
			}
			_, y, size, ok := a.importBadgeGeometry(gtx, tab, target)
			if !ok {
				continue
			}
			startPt := tab.Editor.RuneCoords(target.Start)
			a.openImportPopup(tab, target.Name, int(startPt.X)+tab.Editor.GutterWidth()+gtx.Dp(unit.Dp(2)), y+size+gtx.Dp(unit.Dp(4)))
			return D{}
		}
	}
	return D{}
}

func (a *App) openImportAtCaret(gtx C) {
	tab := a.activeTab()
	if tab == nil || tab.Preview || !isGoSource(tab.Path) || len(tab.importTargets) == 0 {
		a.status = "光标附近没有未导入的包"
		return
	}
	line, col := tab.Editor.CaretPos()
	caret, _ := tab.Editor.ConvertPos(line, col)
	text := tab.Editor.Text()
	runes := []rune(text)
	best := -1
	bestDist := 1 << 30
	for i, target := range tab.importTargets {
		end := min(len(runes), target.Start)
		targetLine := 1 + strings.Count(string(runes[:end]), "\n")
		if targetLine != line+1 {
			continue
		}
		dist := absInt(target.Start - caret)
		if dist < bestDist {
			bestDist = dist
			best = i
		}
	}
	if best < 0 || bestDist > 160 {
		a.status = "光标附近没有未导入的包"
		return
	}
	target := tab.importTargets[best]
	startPt := tab.Editor.RuneCoords(target.Start)
	a.openImportPopup(tab, target.Name,
		int(startPt.X)+tab.Editor.GutterWidth()+gtx.Dp(unit.Dp(8)),
		int(startPt.Y)+gtx.Dp(unit.Dp(2)))
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (a *App) openImportPopup(tab *Tab, name string, x, y int) {
	if tab == nil {
		return
	}
	a.showImportPopup = true
	a.importPopupTab = tab
	a.importPopupName = name
	a.importPopupX = x
	a.importPopupY = y
	a.importPopupCands = nil
	a.importPopupClicks = nil
	a.importPopupClose = widget.Clickable{}
	if tab.compl != nil && tab.compl.completion != nil {
		// The import popover is an explicit choice; do not let a completion
		// list fight it for the same screen space.
		tab.compl.completion.Cancel()
	}
	a.refreshImportPopup()
	if a.root == "" {
		a.importIndexReady = true
	}
	if !a.importIndexReady && !a.importIndexBusy {
		a.startImportIndex(a.root)
	}
}

func (a *App) closeImportPopup() {
	a.showImportPopup = false
	a.importPopupTab = nil
	a.importPopupName = ""
	a.importPopupCands = nil
	a.importPopupClicks = nil
}

func (a *App) refreshImportPopup() {
	if !a.showImportPopup || a.importPopupTab == nil {
		return
	}
	text := a.importPopupTab.Editor.Text()
	var cands []importCandidate
	for _, c := range a.importCandidates(a.importPopupName) {
		if hasImportedPath(text, c.Path) {
			continue
		}
		cands = append(cands, c)
	}
	a.importPopupCands = cands
	for len(a.importPopupClicks) < len(cands) {
		a.importPopupClicks = append(a.importPopupClicks, widget.Clickable{})
	}
	if len(a.importPopupClicks) > len(cands) {
		a.importPopupClicks = a.importPopupClicks[:len(cands)]
	}
}

// importPopupLayer renders the compact picker anchored under a + badge. It is
// intentionally not modal: the user can close it with ×, Esc, or by typing.
func (a *App) importPopupLayer(gtx C, tab *Tab) D {
	if !a.showImportPopup || a.importPopupTab != tab || tab == nil {
		return D{}
	}
	maxX, maxY := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	if maxX <= 0 || maxY <= 0 {
		return D{}
	}
	w := gtx.Dp(unit.Dp(340))
	if w > maxX {
		w = maxX
	}
	rowH := gtx.Dp(unit.Dp(28))
	headerH := gtx.Dp(unit.Dp(30))
	rows := len(a.importPopupCands)
	if rows == 0 {
		rows = 1
	}
	h := headerH + rows*rowH + gtx.Dp(unit.Dp(6))
	if h > maxY {
		h = maxY
	}
	x := a.importPopupX
	y := a.importPopupY
	if x+w > maxX {
		x = maxX - w
	}
	if y+h > maxY {
		y = maxY - h
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}

	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	card := image.Rect(0, 0, w, h)
	fillRRect(gtx, card, a.ui.Surface, float32(gtx.Dp(unit.Dp(7))))
	paint.FillShape(gtx.Ops, withAlpha(a.ui.TextFaint, 46),
		clip.Stroke{
			Path:  clip.UniformRRect(card, gtx.Dp(unit.Dp(7))).Path(gtx.Ops),
			Width: float32(gtx.Dp(unit.Dp(1))),
		}.Op())

	title := "引入 \"" + a.importPopupName + "\""
	if uiLang == "en" {
		title = "Import \"" + a.importPopupName + "\""
	}
	closePopup := false
	closeClicked := false
	var chosen *importCandidate

	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(w, headerH))
			layout.Inset{Top: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.X = w - gtx.Dp(unit.Dp(38))
						return a.txt(title, 10.5, a.ui.Text, 600).Layout(gtx)
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(20)), gtx.Dp(unit.Dp(20))))
						closeClicked = a.importPopupClose.Clicked(gtx)
						a.importPopupClose.Layout(gtx, func(gtx C) D {
							return layout.Center.Layout(gtx, a.txt("×", 13, a.ui.TextDim, 500).Layout)
						})
						return D{Size: image.Pt(gtx.Dp(unit.Dp(20)), gtx.Dp(unit.Dp(20)))}
					}),
				)
			})
			return D{Size: image.Pt(w, headerH)}
		}),
	}

	if len(a.importPopupCands) == 0 {
		msg := "正在查找可导入的包…"
		if a.importIndexReady {
			msg = "未找到可导入的包；请先 go get 或手动添加 import"
		}
		children = append(children, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(w, rowH))
			layout.Inset{Top: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
				return a.txt(msg, 10, a.ui.TextFaint, 400).Layout(gtx)
			})
			return D{Size: image.Pt(w, rowH)}
		}))
	} else {
		for i := range a.importPopupCands {
			i := i
			c := a.importPopupCands[i]
			children = append(children, layout.Rigid(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(w, rowH))
				click := &a.importPopupClicks[i]
				clicked := click.Clicked(gtx)
				click.Layout(gtx, func(gtx C) D {
					bg := color.NRGBA{}
					if click.Hovered() {
						bg = withAlpha(a.ui.Accent, 26)
					}
					if bg.A != 0 {
						fillRRect(gtx, image.Rect(4, 1, w-4, rowH-1), bg, float32(gtx.Dp(unit.Dp(5))))
					}
					detail := "模块"
					if c.Std {
						detail = "标准库"
					}
					if uiLang == "en" {
						if c.Std {
							detail = "stdlib"
						} else {
							detail = "module"
						}
					}
					kind := "pkg"
					if c.Std {
						kind = "std"
					}
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(9)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								d := gtx.Dp(unit.Dp(17))
								gtx.Constraints = layout.Exact(image.Pt(d, d))
								fillRRect(gtx, image.Rect(0, 0, d, d), withAlpha(a.ui.Accent, 24), float32(gtx.Dp(unit.Dp(4))))
								return layout.Center.Layout(gtx, a.txt(kind, 7, a.ui.Accent, 700).Layout)
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(7)), 0)} }),
							layout.Flexed(1, func(gtx C) D {
								return a.mono(c.Path, 10, a.ui.Text).Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D {
								return a.txt(detail, 9, a.ui.TextFaint, 400).Layout(gtx)
							}),
						)
					})
				})
				if clicked || click.Clicked(gtx) {
					chosen = &c
				}
				return D{Size: image.Pt(w, rowH)}
			}))
		}
	}

	layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	if closeClicked || a.importPopupClose.Clicked(gtx) {
		closePopup = true
	}
	if chosen != nil {
		alias := ""
		if chosen.Name != a.importPopupName {
			alias = a.importPopupName
		}
		a.applyChosenImport(tab.Path, chosen.Path, alias)
		a.closeImportPopup()
		return D{Size: image.Pt(w, h)}
	}
	if closePopup {
		a.closeImportPopup()
		a.focusEditor()
	}
	return D{Size: image.Pt(w, h)}
}
