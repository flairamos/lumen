package app

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// overlayLayer draws the scrim and the active floating card, above the editor.
func (a *App) overlayLayer(gtx C) D {
	if !a.anyOverlay() {
		return D{Size: gtx.Constraints.Max}
	}
	sz := gtx.Constraints.Max
	if !a.hasModalOverlay() {
		// Find/replace and hover are editor-anchored tools, not dialogs. They
		// must not dim the workspace or swallow clicks on the code underneath,
		// otherwise the user cannot scroll/select while searching.
		return a.overlayCards(gtx)
	}
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			if clickedState(&a.clkBackdrop) {
				a.closeTopOverlay()
			}
			return a.clkBackdrop.Layout(gtx, func(gtx C) D {
				fillMax(gtx, withAlpha(uiScrim(a.ui), 138))
				return D{Size: sz}
			})
		}),
		layout.Stacked(func(gtx C) D { return a.overlayCards(gtx) }),
	)
}

// hasModalOverlay reports whether an open overlay owns focus and should dim
// the rest of the window. The modal flag lives in the single overlay table so
// drawing and keyboard ownership cannot disagree.
func (a *App) hasModalOverlay() bool {
	for _, entry := range a.overlayStack() {
		if entry.modal && entry.open() {
			return true
		}
	}
	return false
}

func (a *App) anyOverlay() bool {
	for _, entry := range a.overlayStack() {
		if entry.open() {
			return true
		}
	}
	// The panel context menus live in their own panels but are still overlays
	// from the keyboard's point of view. The list lives in one place, so a new
	// menu cannot be forgotten here.
	return a.panelMenuOpen() || a.showImportPopup || a.showLogoMenu
}

func (a *App) overlayCards(gtx C) D {
	for _, entry := range a.overlayStack() {
		if entry.open() {
			return entry.draw(gtx)
		}
	}
	return D{Size: gtx.Constraints.Max}
}

// --- tree row -------------------------------------------------------------

func (a *App) treeRow(gtx C, r treeRow) D {
	clk := a.treeClick(r.Path)
	active, dirty := false, false
	if !r.Dir {
		for i, tab := range a.tabs {
			if tab.Path == r.Path {
				dirty = tab.Dirty
				active = i == a.active
				break
			}
		}
	}
	selected := a.treeSelected == r.Path
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.treeRowClicked(r)
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(treeRowHeight))
		gtx.Constraints = layout.Exact(sz)
		rowRect := image.Rect(6, 1, sz.X-6, sz.Y-1)
		radius := float32(gtx.Dp(unit.Dp(8)))
		switch {
		case active:
			fillRRect(gtx, rowRect, a.ui.AccentSoft, radius)
			strokeRRect(gtx, rowRect, a.ui.AccentLine, radius)
		case selected || clk.Hovered():
			fillRRect(gtx, rowRect, a.ui.Hover, radius)
		}
		if active {
			barH := gtx.Dp(unit.Dp(14))
			fillGradientRRect(gtx, image.Rect(7, (sz.Y-barH)/2, 9, (sz.Y+barH)/2), 1, a.ui.GradFrom, a.ui.GradTo, false)
		}
		// Indent guides: a hairline per ancestor level, like modern tree views.
		indent := r.Depth * 13
		if indent > 230 {
			indent = 230
		}
		for level := 0; level < r.Depth && level*13 <= 230; level++ {
			x := 19 + level*13
			paint.FillShape(gtx.Ops, withAlpha(a.ui.LineSoft, 190), clip.Rect{Min: image.Pt(x, 4), Max: image.Pt(x+1, sz.Y-4)}.Op())
		}
		layout.Inset{Left: unit.Dp(float32(indent) + 12), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = sz.Y
			textCol := a.ui.TextDim
			if active || selected {
				textCol = a.ui.Text
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					w := gtx.Dp(unit.Dp(14))
					gtx.Constraints = layout.Exact(image.Pt(w, sz.Y))
					if r.Dir {
						d := gtx.Dp(unit.Dp(12))
						off := op.Offset(image.Pt(0, (sz.Y-d)/2)).Push(gtx.Ops)
						icon := icoChevronRight
						if r.Expanded {
							icon = icoChevronDown
						}
						a.drawIcon(gtx, icon, image.Pt(d, d), a.ui.TextFaint)
						off.Pop()
					}
					return D{Size: image.Pt(w, sz.Y)}
				}),
				layout.Rigid(func(gtx C) D {
					// Fixed-height slot: Flex centres the slot, and the glyph is
					// centred inside it once (a d×d slot with an extra internal
					// offset used to push tree icons ~5px below the row text).
					d := gtx.Dp(unit.Dp(16))
					gtx.Constraints = layout.Exact(image.Pt(d, sz.Y))
					off := op.Offset(image.Pt(0, (sz.Y-d)/2)).Push(gtx.Ops)
					if r.Dir {
						iconCol := a.ui.TextFaint
						if active {
							iconCol = a.ui.Accent
						} else if selected {
							iconCol = a.ui.Text
						}
						if folderIconKind(r.Path, r.Expanded) == "git" {
							a.drawIcon(gtx, icoFolderGit, image.Pt(d, d), iconCol)
						} else if r.Expanded {
							a.drawIcon(gtx, icoFolderOpen, image.Pt(d, d), iconCol)
						} else {
							a.drawIcon(gtx, icoFolder, image.Pt(d, d), iconCol)
						}
					} else {
						tint := fileIconTint(a.ui, r.Path, active || selected)
						a.drawFileBadge(gtx, r.Path, image.Pt(d, d), tint, active || selected)
					}
					off.Pop()
					return D{Size: image.Pt(d, sz.Y)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
				layout.Rigid(func(gtx C) D {
					weight := font.Weight(400)
					if active || selected {
						weight = 500
					}
					l := a.txt(r.Name, unit.Sp(12.5), textCol, weight)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					if !dirty {
						return D{Size: image.Pt(0, 0)}
					}
					d := gtx.Dp(unit.Dp(6))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
					return D{Size: image.Pt(d, d)}
				}),
			)
		})
		return D{Size: sz}
	})
}

// folderIconKind classifies a directory so callers can pick a glyph variant.
// The repository metadata folder is special-cased; everything else is a plain
// open or closed folder. Both Windows and slash separators are accepted, as is
// a trailing separator.
func folderIconKind(path string, open bool) string {
	trimmed := strings.TrimRight(path, `/\`)
	base := trimmed
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		base = trimmed[i+1:]
	}
	if strings.EqualFold(base, ".git") {
		return "git"
	}
	if open {
		return "folder-open"
	}
	return "folder"
}

// fileIconKind classifies a file by its lower-case extension so the tree can
// draw a distinguishing glyph. Unknown extensions fall back to "text".
func fileIconKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".mod", ".sum":
		return "go"
	case ".json", ".jsonc":
		return "json"
	case ".yaml", ".yml", ".toml":
		return "yaml"
	case ".md", ".markdown":
		return "md"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".svg":
		return "image"
	case ".lock":
		return "lock"
	}
	return "text"
}

// drawTreeFileIcon draws a 14dp document glyph plus at most two small
// kind-specific marks. It runs for every visible file row on every frame, so
// the marks are pure clip paths: no text shaping, no string building and no
// closures. All colours come from col, so light/dark themes need no branch.

// drawFolderIconForPath draws the plain folder variant plus the small branch
// mark that identifies a .git directory. It leaves drawFolderIcon's signature
// untouched so existing tree call sites keep compiling.

// drawFolderGitMark adds a tiny branch glyph (trunk, branch, two nodes) inside
// the folder body. It only uses the caller-provided colour.

// --- palette --------------------------------------------------------------

func (a *App) paletteOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	if a.palInput.Text() != a.palQuery {
		a.palQuery = a.palInput.Text()
		a.refreshPalette()
	}
	w := min(gtx.Dp(unit.Dp(680)), sz.X-gtx.Dp(unit.Dp(32)))
	top := int(float32(sz.Y) * 0.14)
	if top < gtx.Dp(unit.Dp(64)) {
		top = gtx.Dp(unit.Dp(64))
	}
	h := min(gtx.Dp(unit.Dp(580)), sz.Y-top-gtx.Dp(unit.Dp(36)))
	if h < gtx.Dp(unit.Dp(260)) {
		h = gtx.Dp(unit.Dp(260))
	}
	x := (sz.X - w) / 2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(14), Top: unit.Dp(15), Bottom: unit.Dp(13)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(unit.Dp(18))
							gtx.Constraints = layout.Exact(image.Pt(d, d))
							a.drawIcon(gtx, icoSearch, image.Pt(d, d), a.ui.Accent)
							return D{Size: image.Pt(d, d)}
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(12), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(28))
							style := material.Editor(a.th, &a.palInput, trText("搜索文件、命令或跳转…"))
							style.TextSize = unit.Sp(15)
							style.Color = a.ui.Text
							style.HintColor = a.ui.TextFaint
							style.SelectionColor = a.ui.SelectionBg
							return style.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							w2, h2 := gtx.Dp(unit.Dp(38)), gtx.Dp(unit.Dp(22))
							gtx.Constraints = layout.Exact(image.Pt(w2, h2))
							fillRRect(gtx, image.Rect(0, 0, w2, h2), a.ui.Surface2, float32(gtx.Dp(unit.Dp(6))))
							strokeRRect(gtx, image.Rect(0, 0, w2, h2), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(6))))
							return layout.Center.Layout(gtx, a.txt("Esc", textMicro, a.ui.TextFaint, 600).Layout)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				if len(a.palItems) == 0 {
					return a.emptyState(gtx, "search", "没有匹配项", "换个关键词试试", "", nil)
				}
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return a.palList.Layout(gtx, len(a.palItems), func(gtx C, i int) D {
						return a.paletteGroupedRow(gtx, i)
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.keyHint(gtx, "↑↓", "选择")),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(14), 0)} }),
						layout.Rigid(a.keyHint(gtx, "Enter", "执行")),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(14), 0)} }),
						layout.Rigid(a.keyHint(gtx, "Esc", "关闭")),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, top, w, h, content)
}

// keyHint renders a keycap plus a short label for footers.
func (a *App) keyHint(gtx C, key, label string) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.keycap(gtx, key) }),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
			layout.Rigid(a.txt(label, textTiny, a.ui.TextFaint, 400).Layout),
		)
	}
}

// keycap draws a small keyboard-key chip.
// keycapParts measures a keycap, records its label and returns the label's own
// box, so a caller that only needs the size does not have to draw it.
func (a *App) keycapParts(gtx C, key string) (sz, label image.Point, call op.CallOp) {
	measure := gtx
	measure.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(measure, func(gtx C) D {
		l := a.mono(key, unit.Sp(9.5), a.ui.TextDim)
		l.Font.Weight = 500
		return l.Layout(gtx)
	})
	call = macro.Stop()
	sz = image.Pt(max(dims.Size.X, gtx.Dp(unit.Dp(18))), max(dims.Size.Y, gtx.Dp(unit.Dp(18))))
	return sz, dims.Size, call
}

// keycapSize measures a keycap without drawing it.
func (a *App) keycapSize(gtx C, key string) image.Point {
	sz, _, _ := a.keycapParts(gtx, key)
	return sz
}

func (a *App) keycap(gtx C, key string) D {
	sz, label, call := a.keycapParts(gtx, key)
	gtx.Constraints = layout.Exact(sz)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface2, float32(gtx.Dp(unit.Dp(5))))
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(5))))
	off := op.Offset(image.Pt((sz.X-label.X)/2, (sz.Y-label.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: sz}
}

func (a *App) paletteGroupedRow(gtx C, i int) D {
	it := a.palItems[i]
	startGroup := i == 0 || a.palItems[i-1].Category != it.Category
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if !startGroup {
				return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(10), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
				return a.txt(it.Category, textTiny, a.ui.TextFaint, 600).Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.paletteRow(gtx, i, it) }),
	)
}

func (a *App) paletteRow(gtx C, i int, it palItem) D {
	clk := a.ensurePalClick(i)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.palSel = i
			a.runPaletteSelection()
			return D{Size: image.Pt(0, 0)}
		}
		sel := i == a.palSel
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(38)))
		gtx.Constraints = layout.Exact(sz)
		radius := float32(gtx.Dp(unit.Dp(10)))
		switch {
		case sel:
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, radius)
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentLine, radius)
		case clk.Hovered():
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Hover, radius)
		}
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = sz.Y
			col := a.ui.TextDim
			iconCol := a.ui.TextFaint
			if sel {
				col = a.ui.Text
				iconCol = a.ui.Accent
			} else if clk.Hovered() {
				col = a.ui.Text
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(16))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawMenuIcon(gtx, paletteIconFor(it), image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(11), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					weight := font.Weight(400)
					if sel {
						weight = 500
					}
					l := a.txt(it.Label, textBody, col, weight)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if it.Detail == "" {
						return D{Size: image.Pt(0, 0)}
					}
					l := a.mono(it.Detail, unit.Sp(10), a.ui.TextFaint)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
		return D{Size: sz}
	})
}

func paletteCategoryRank(category string) int {
	switch category {
	case "最近文件":
		return 0
	case "文件":
		return 1
	case "编辑":
		return 2
	case "转到":
		return 3
	case "视图":
		return 4
	case "Go":
		return 5
	case "Git":
		return 6
	case "工作区":
		return 7
	case "外观":
		return 8
	case "工具":
		return 9
	case "调试":
		return 10
	default:
		return 11
	}
}

func paletteIconFor(it palItem) string {
	switch it.ID {
	case "file.new":
		return "plus"
	case "file.save", "file.saveAll":
		return "save"
	case "editor.format":
		return "code"
	case "editor.closeTab":
		return "x"
	case "view.explorer", "workspace.open", "workspace.switch", "workspace.menu":
		return "files"
	case "view.search":
		return "search"
	case "view.settings":
		return "sliders"
	case "view.problems", "go.quality":
		return "alert"
	case "view.terminal":
		return "terminal"
	case "view.keys":
		return "panel"
	case "appearance.theme":
		return "sun"
	case "go.definition", "go.references":
		return "code"
	case "debug.start", "debug.stop":
		return "debug"
	case "help.about":
		return "info"
	}
	switch it.Category {
	case "文件":
		return "files"
	}
	switch it.Label {
	case "新建文件…":
		return "plus"
	case "保存文件":
		return "save"
	case "格式化文档":
		return "code"
	case "关闭当前标签页":
		return "x"
	case "工作区文件树", "工作区菜单", "打开文件夹…", "切换工作区…":
		return "files"
	case "关闭工作区":
		return "x"
	case "跨文件搜索", "在文件中搜索":
		return "search"
	case "打开设置":
		return "sliders"
	case "关于 Lumen":
		return "info"
	case "键盘快捷方式":
		return "panel"
	case "切换深色/浅色主题":
		return "sun"
	case "问题面板":
		return "alert"
	case "Go 质量检测":
		return "check"
	case "终端":
		return "terminal"
	case "悬停信息":
		return "info"
	case "转到定义":
		return "code"
	default:
		return "dot"
	}
}
func (a *App) ensurePalClick(i int) *widget.Clickable {
	for len(a.palClicks) <= i {
		a.palClicks = append(a.palClicks, widget.Clickable{})
	}
	return &a.palClicks[i]
}

func (a *App) cardAtPx(gtx C, x, y, w, h int, content layout.Widget) D {
	sz := gtx.Constraints.Max
	// Narrow or very short windows used to push cards partly off-screen (and
	// negative coordinates are not a valid clip origin). Clamp the whole card
	// into the window instead of trusting each caller to do it.
	if w > sz.X {
		w = sz.X
	}
	if h > sz.Y {
		h = sz.Y
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	x = min(max(x, 0), max(0, sz.X-w))
	y = min(max(y, 0), max(0, sz.Y-h))
	gtx.Constraints = layout.Exact(sz)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		// The scrim is full-window and Gio clips do not block pointer events.
		// Put an inert full-card clickable below the content so clicks on a
		// card's blank area are consumed here instead of reaching the scrim and
		// closing the dialog. Buttons inside content are above it and still win
		// the hit test.
		return layout.Stack{}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				return a.clkCard.Layout(gtx, func(gtx C) D { return D{Size: image.Pt(w, h)} })
			}),
			layout.Stacked(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				rect := image.Rect(0, 0, w, h)
				radius := float32(gtx.Dp(radiusXl))
				a.island(gtx, rect, radius, a.ui.SurfaceHi, a.ui.Line, true)
				stack := clip.UniformRRect(rect, int(radius)).Push(gtx.Ops)
				defer stack.Pop()
				return content(gtx)
			}),
		)
	})
}

// --- settings -------------------------------------------------------------

func (a *App) settingsOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(780)), sz.X-gtx.Dp(unit.Dp(48)))
	h := min(int(float32(sz.Y)*0.9), gtx.Dp(unit.Dp(820)))
	x := (sz.X - w) / 2
	y := (sz.Y - h) / 2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(12), Top: unit.Dp(14), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("设置", unit.Sp(15), a.ui.Text, 600).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(18), 0)} }),
						layout.Rigid(func(gtx C) D {
							if a.settingsInput.Text() != a.settingsFilter {
								a.settingsFilter = a.settingsInput.Text()
								a.settingsList.Position.First = 0
								a.settingsList.Position.Offset = 0
							}
							return fixedSize(gtx, 250, 30, func(gtx C) D {
								return a.textField(gtx, &a.settingsInput, "搜索设置…", 30, 9)
							})
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.settingsSmallAction(gtx, "settings.openfile", "settings.json", func() { a.openSettingsFile() })
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkSettingsClose, "×", 16, a.ui.TextFaint, func() { a.showSettings = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					rows := a.settingsRows()
					if strings.TrimSpace(a.settingsFilter) != "" && a.settingsMatchCount == 0 {
						return a.emptyState(gtx, "search", "没有匹配的设置", "试试更短的关键词", "", nil)
					}
					return layout.Stack{Alignment: layout.NW}.Layout(gtx,
						layout.Stacked(func(gtx C) D {
							return materialList(gtx, &a.settingsList, rows)
						}),
						layout.Stacked(func(gtx C) D {
							return a.listScrollbar(gtx, &a.settingsList, a.settingsVisibleRows, gtx.Dp(unit.Dp(38)))
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// settingsRows builds the read/write settings rows.
func (a *App) settingsRows() []layout.Widget {
	ui := a.ui
	matches, sections := 0, 0
	row := func(label string, value layout.Widget) layout.Widget {
		query := strings.ToLower(strings.TrimSpace(a.settingsFilter))
		visible := query == "" || strings.Contains(strings.ToLower(label), query)
		if visible {
			matches++
		}
		return func(gtx C) D {
			if !visible {
				return D{}
			}
			sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(38)))
			gtx.Constraints = layout.Exact(sz)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(140))
					// The row is exactly 40dp tall; do not pass that down as the
					// label minimum or the text sticks to the top of the box.
					gtx.Constraints.Min.Y = 0
					return layout.Inset{Left: unit.Dp(22)}.Layout(gtx, a.txtRaw(label, unit.Sp(12.5), ui.TextDim, 400).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.Y = 0
					return value(gtx)
				}),
			)
		}
	}
	section := func(title string) layout.Widget {
		sections++
		return func(gtx C) D {
			return layout.Inset{Left: unit.Dp(22), Top: unit.Dp(14), Bottom: unit.Dp(4)}.Layout(gtx,
				a.txt(title, textTiny, ui.TextFaint, 600).Layout)
		}
	}
	darkClk, lightClk := &a.clkThemeDark, &a.clkThemeLight
	themeVal := func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.segment(gtx, darkClk, "深色", a.settings.Theme != "light", func() {
					a.settings.Theme = "dark"
					a.applyTheme()
					a.persistSettings()
				})
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
			layout.Rigid(func(gtx C) D {
				return a.segment(gtx, lightClk, "浅色", a.settings.Theme == "light", func() {
					a.settings.Theme = "light"
					a.applyTheme()
					a.persistSettings()
				})
			}),
		)
	}
	fontVal := func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.stepButton(gtx, "font.minus", "−", func() {
					if a.settings.FontSize > 9 {
						a.settings.FontSize--
						a.applyEditorSettings()
						a.persistSettings()
					}
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx,
					a.txtRaw(fmt.Sprintf("%d px", a.settings.FontSize), 12, a.ui.Text, 500).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return a.stepButton(gtx, "font.plus", "+", func() {
					if a.settings.FontSize < 32 {
						a.settings.FontSize++
						a.applyEditorSettings()
						a.persistSettings()
					}
				})
			}),
		)
	}
	a.settingsMatchCount = matches
	a.settingsVisibleRows = matches + sections
	return []layout.Widget{
		section("外观"),
		row("语言", func(gtx C) D {
			langZh := a.settings.Language != "en"
			set := func(lang string) {
				if a.settings.Language == lang {
					return
				}
				a.settings.Language = lang
				setUILanguage(lang)
				a.persistSettings()
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.segment(gtx, a.overlayAction("lang.zh"), "中文", langZh, func() { set("zh") })
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.segment(gtx, a.overlayAction("lang.en"), "English", !langZh, func() { set("en") })
				}),
			)
		}),
		row("主题", themeVal),
		row("强调色", a.accentSwatches()),
		section("编辑器"),
		row("字体大小", fontVal),
		row("Tab 宽度", func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.stepButton(gtx, "tab.minus", "−", func() {
						if a.settings.TabSize > 1 {
							a.settings.TabSize--
							a.applyEditorSettings()
							a.persistSettings()
						}
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx,
						a.txtRaw(fmt.Sprintf("%d", a.settings.TabSize), 12, ui.Text, 500).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					return a.stepButton(gtx, "tab.plus", "+", func() {
						if a.settings.TabSize < 8 {
							a.settings.TabSize++
							a.applyEditorSettings()
							a.persistSettings()
						}
					})
				}),
			)
		}),
		row("显示行号", a.settingsSwitch("lineNumbers", &a.settings.LineNumbers, func() { a.rebuildEditors() })),
		row("自动换行", a.settingsSwitch("wordWrap", &a.settings.WordWrap, a.applyEditorSettings)),
		row("保存时格式化", a.settingsSwitch("formatOnSave", &a.settings.FormatOnSave, nil)),
		row("保存时质量检测", a.settingsSwitch("qualityOnSave", &a.settings.QualityOnSave, nil)),
		row("启动时检查工具", a.settingsSwitch("checkTools", &a.settings.CheckTools, func() {
			if a.settings.CheckTools {
				a.refreshToolChecks()
			}
		})),
		row("自动安装缺失工具", a.settingsSwitch("autoInstallTools", &a.settings.AutoInstall, func() {
			if a.settings.AutoInstall {
				a.autoInstallMissing()
			}
		})),
		section("工具"),
		func(gtx C) D {
			if len(a.toolChecks) == 0 {
				a.refreshToolChecks()
				return layout.Inset{Left: unit.Dp(20), Top: unit.Dp(4)}.Layout(gtx,
					a.txt("检测中…", 11, a.ui.TextFaint, 400).Layout)
			}
			a.startToolVersionCheck()
			return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		},
		row("go", a.settingsToolRow(0)),
		row("gopls", a.settingsToolRow(1)),
		row("dlv", a.settingsToolRow(2)),
		row("staticcheck", a.settingsToolRow(3)),
		row("ripgrep", a.settingsToolRow(4)),
		row("GOBIN", a.settingsLinkRow(goBinDir(), func() { shellOpen(goBinDir()) })),
		row("GOPATH", a.settingsLinkRow(goPathRoot(), func() { shellOpen(goPathRoot()) })),
		row("状态缓存", a.settingsLinkRow(lumenStateDir(), func() { shellOpen(lumenStateDir()) })),
		row("检测更新", func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if a.toolInstallLog == "" {
						return D{Size: image.Pt(0, 0)}
					}
					return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, a.txt(a.toolInstallLog, 10, a.ui.TextFaint, 400).Layout)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.linkButton(gtx, "tools.installAllSettings", "一键安装", a.installAllMissing)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, a.overlayAction("tools.recheckSettings"), "重新检测", 11, a.ui.TextDim, a.recheckDevTools)
				}),
			)
		}),
		row("终端 shell", func(gtx C) D {
			current := "自动"
			if a.terminalPane != nil {
				current = a.terminalPane.ShellDisplay()
			}
			children := []layout.FlexChild{
				layout.Rigid(func(gtx C) D {
					return a.txt(current, 12, ui.Text, 500).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
			}
			// Offer one-click switches to every shell this machine actually
			// has, so the user never has to browse for a path. The active
			// shell is highlighted; "自动" clears the setting back to
			// detection, and "更多…" keeps the native picker for exotic
			// custom wrappers.
			for i, sh := range a.detectedShells() {
				i, sh := i, sh
				children = append(children, layout.Rigid(func(gtx C) D {
					return a.settingsSmallAction(gtx,
						fmt.Sprintf("shell.switch.%d", i), sh.label,
						func() { a.setTerminalShell(sh.path) })
				}))
				children = append(children, layout.Rigid(func(gtx C) D {
					return D{Size: image.Pt(gtx.Dp(4), 0)}
				}))
			}
			children = append(children,
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.settingsSmallAction(gtx, "shell.auto", "自动", func() { a.autoTerminalShell() })
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.settingsSmallAction(gtx, "shell.pick", "更多…", func() { a.pickTerminalShellAsync() })
				}),
			)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		}),
		section("配置"),
		row("settings.json", func(gtx C) D {
			return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, a.txtRaw(a.rel(a.setPath)+" · 自动同步", 11, ui.TextFaint, 400).Layout)
		}),
		// Bottom breathing room: scrolled lists otherwise end flush with the
		// card's rounded corner and clip the last row in half.
		func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(12)))} },
	}
}

// settingsLinkRow shows a managed path (GOBIN/GOPATH/state) with an "open"
// action. Paths are long, so the text gets the flexible slot and truncates.
func (a *App) settingsLinkRow(value string, open func()) layout.Widget {
	return func(gtx C) D {
		if value == "" {
			value = "未配置"
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(44)))
				return a.txtRaw(value, 11, a.ui.TextFaint, 400).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
			layout.Rigid(func(gtx C) D { return a.linkButton(gtx, "open:"+value, "打开", open) }),
		)
	}
}

// linkButton is a compact accent text button used for secondary actions.
func (a *App) linkButton(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction("link:" + id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		bg := color.NRGBA{}
		if clk.Hovered() {
			bg = a.ui.AccentSoft
		}
		col := a.ui.Accent
		if clk.Hovered() {
			col = a.ui.Accent2
		}
		measure := gtx
		measure.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(9), Right: unit.Dp(9), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(measure, func(gtx C) D {
			return a.txt(label, textSmall, col, 600).Layout(gtx)
		})
		call := macro.Stop()
		sz := dims.Size
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(sz.Y)/2)
		call.Add(gtx.Ops)
		return D{Size: sz}
	})
}

func (a *App) segment(gtx C, clk *widget.Clickable, label string, active bool, fn func()) D {
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(58)), gtx.Dp(unit.Dp(28)))
		gtx.Constraints = layout.Exact(sz)
		radius := float32(gtx.Dp(unit.Dp(8)))
		bg := a.ui.Surface2
		border := color.NRGBA{}
		col := a.ui.TextDim
		if active {
			bg = a.ui.AccentSoft
			border = a.ui.AccentLine
			col = a.ui.Accent
		} else if clk.Hovered() {
			bg = a.ui.Surface3
			col = a.ui.Text
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
		if border.A != 0 {
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
		}
		weight := font.Weight(500)
		if active {
			weight = 600
		}
		layout.Center.Layout(gtx, a.txt(label, textSmall, col, weight).Layout)
		return D{Size: sz}
	})
}

func (a *App) accentSwatches() layout.Widget {
	accents := accentPresets
	return func(gtx C) D {
		return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, func(gtx C) D {
			clicks := make([]layout.FlexChild, 0, len(accents)*2)
			for i, hex := range accents {
				hex := hex
				idx := i
				if idx > 0 {
					clicks = append(clicks, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }))
				}
				clicks = append(clicks, layout.Rigid(func(gtx C) D {
					clk := a.overlayAction("swatch." + hex)
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(clk) {
							a.settings.Accent = hex
							a.applyTheme()
							a.persistSettings()
						}
						sz := gtx.Dp(unit.Dp(16))
						gtx.Constraints = layout.Exact(image.Pt(sz, sz))
						c, _, _ := nrgbHex(hex)
						paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(sz, sz)}.Op(gtx.Ops))
						if a.settings.Accent == hex {
							strokeRRect(gtx, image.Rect(0, 0, sz, sz), a.ui.Text, float32(sz)/2)
						}
						return D{Size: image.Pt(sz, sz)}
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, clicks...)
		})
	}
}

func (a *App) stepButton(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(28)), gtx.Dp(unit.Dp(28)))
		gtx.Constraints = layout.Exact(sz)
		radius := float32(gtx.Dp(unit.Dp(8)))
		bg, border := a.ui.Surface2, a.ui.LineSoft
		col := a.ui.TextDim
		if clk.Hovered() {
			bg, border, col = a.ui.Surface3, a.ui.Line, a.ui.Text
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
		strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
		layout.Center.Layout(gtx, func(gtx C) D {
			l := a.txt(label, textBody, col, 500)
			l.Font = font.Font{Typeface: uiFace}
			return l.Layout(gtx)
		})
		return D{Size: sz}
	})
}

// closeConfirmOverlay guards against silently dropping unsaved edits when a
// tab is closed (Ctrl+W or the tab's × button).
func (a *App) closeConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(440)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(158))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	name := ""
	if a.closeConfirmIdx >= 0 && a.closeConfirmIdx < len(a.tabs) {
		name = a.tabs[a.closeConfirmIdx].Name()
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(16), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("未保存的改动", 14, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(14)}.Layout(gtx,
					a.txt(fmt.Sprintf(trText("%s 尚未保存，确定要关闭吗？"), name), 12, a.ui.TextDim, 400).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.cancel", "取消", false, func() { a.showCloseConfirm = false })
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.save", "保存并关闭", false, func() {
								a.active = a.closeConfirmIdx
								a.saveActive()
								a.showCloseConfirm = false
								a.forceCloseTab(a.closeConfirmIdx)
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.discard", "不保存", true, func() {
								a.showCloseConfirm = false
								a.forceCloseTab(a.closeConfirmIdx)
							})
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) confirmButton(gtx C, id, label string, danger bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(88)), gtx.Dp(unit.Dp(32)))
		gtx.Constraints = layout.Exact(sz)
		bg := a.ui.Surface3
		col := a.ui.Text
		if danger {
			bg = withAlpha(a.ui.Err, 48)
			col = a.ui.Err
		}
		if clk.Hovered() {
			bg = withAlpha(a.ui.Accent, 32)
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
		layout.Center.Layout(gtx, a.txtRaw(label, 11.5, col, 500).Layout)
		return D{Size: sz}
	})
}

// --- keys -----------------------------------------------------------------

func (a *App) keysOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(740)), sz.X-gtx.Dp(unit.Dp(48)))
	h := min(gtx.Dp(unit.Dp(660)), sz.Y-gtx.Dp(unit.Dp(96)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	groups := a.keyHelpGroups()
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				// A refused binding is visible here: the user must learn that
				// the chord still belongs to the other command.
				if len(a.keyConflicts) == 0 {
					return D{}
				}
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(12), Top: unit.Dp(8)}.Layout(gtx,
					a.txt(fmt.Sprintf(trText("%d 个自定义快捷键已被占用而未生效"), len(a.keyConflicts)), textTiny, a.ui.Warn, 500).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(12), Top: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.txt("键盘快捷键", unit.Sp(15), a.ui.Text, 600).Layout),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Top: unit.Dp(3)}.Layout(gtx,
										a.txt("所有操作都可以从命令面板（F1）运行；keybindings 可在 settings.json 覆盖", textTiny, a.ui.TextFaint, 400).Layout)
								}),
							)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkKeysClose, "×", 16, a.ui.TextFaint, func() {
								a.showKeys = false
								if a.keyCaptureID != "" {
									a.keyCaptureID = ""
									a.focusEditor()
								}
							})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				children := make([]layout.Widget, 0, 64)
				for _, group := range groups {
					group := group
					children = append(children, func(gtx C) D {
						return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22), Top: unit.Dp(14), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									tw, th := gtx.Dp(unit.Dp(3)), gtx.Dp(unit.Dp(11))
									gtx.Constraints = layout.Exact(image.Pt(tw, th))
									fillRRect(gtx, image.Rect(0, 0, tw, th), a.ui.Accent, float32(tw)/2)
									return D{Size: image.Pt(tw, th)}
								}),
								layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
								layout.Rigid(func(gtx C) D { return a.txt(group.Title, textTiny, a.ui.TextDim, 600).Layout(gtx) }),
							)
						})
					})
					for _, r := range group.Rows {
						row := r
						children = append(children, func(gtx C) D {
							hh := gtx.Dp(unit.Dp(34))
							draw := func(gtx C, hovered bool) D {
								sz := image.Pt(gtx.Constraints.Max.X, hh)
								gtx.Constraints = layout.Exact(sz)
								if hovered {
									fillRRect(gtx, image.Rect(8, 1, sz.X-8, sz.Y-1), a.ui.Hover, float32(gtx.Dp(unit.Dp(8))))
								}
								keyText := row.Keys
								keyCol := a.ui.TextFaint
								capturing := row.ID != "" && a.keyCaptureID == row.ID
								if capturing {
									keyText = "按下新的快捷键…"
									keyCol = a.ui.Accent
								}
								return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22)}.Layout(gtx, func(gtx C) D {
									gtx.Constraints.Min.Y = hh
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx C) D { return a.txt(row.Label, unit.Sp(12.5), a.ui.TextDim, 400).Layout(gtx) }),
										layout.Flexed(1, flexFill),
										layout.Rigid(func(gtx C) D {
											if capturing || keyText == "" || keyText == "未绑定" {
												return a.txt(keyText, textTiny, keyCol, 500).Layout(gtx)
											}
											return a.keycap(gtx, keyText)
										}),
									)
								})
							}
							if row.ID == "" {
								return draw(gtx, false)
							}
							clk := a.overlayAction("keybind." + row.ID)
							return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
								if clickedState(clk) {
									a.startKeyCapture(row.ID)
								}
								return draw(gtx, clk.Hovered())
							})
						})
					}
				}
				children = append(children, func(gtx C) D {
					return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(12)))}
				})
				return a.layoutListWithScrollbar(gtx, &a.keysList, children, gtx.Dp(unit.Dp(34)))
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22), Top: unit.Dp(9), Bottom: unit.Dp(9)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("点击行重新绑定", textTiny, a.ui.TextFaint, 400).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Rigid(func(gtx C) D { return a.keycap(gtx, "Backspace") }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(a.txt("解绑", textTiny, a.ui.TextFaint, 400).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Rigid(func(gtx C) D { return a.keycap(gtx, "Esc") }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(a.txt("取消", textTiny, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// --- workspace menu -------------------------------------------------------

func (a *App) workspaceOverlay(gtx C) D {
	w, h := gtx.Dp(unit.Dp(364)), gtx.Dp(unit.Dp(396))
	x, y := gtx.Dp(unit.Dp(12)), gtx.Dp(headerHeight)+gtx.Dp(unit.Dp(4))
	primaryButton := func(gtx C, id, label string, fn func()) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			hh := gtx.Dp(unit.Dp(34))
			measure := gtx
			measure.Constraints.Min = image.Point{}
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(15), Right: unit.Dp(15)}.Layout(measure, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(label, textSmall, a.ui.OnAccent, 600).Layout),
				)
			})
			call := macro.Stop()
			sz := image.Pt(dims.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			from, to := a.ui.GradFrom, a.ui.GradTo
			if clk.Hovered() {
				from, to = a.ui.GradHoverFrom, a.ui.GradHoverTo
			}
			fillGradientRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), float32(gtx.Dp(unit.Dp(10))), from, to, true)
			off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: sz}
		})
	}
	smallButton := func(gtx C, id, label string, fn func()) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			hh := gtx.Dp(unit.Dp(30))
			measure := gtx
			measure.Constraints.Min = image.Point{}
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(measure, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(label, textTiny, a.ui.TextDim, 500).Layout),
				)
			})
			call := macro.Stop()
			sz := image.Pt(dims.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			radius := float32(gtx.Dp(unit.Dp(9)))
			bg, border := a.ui.Surface2, a.ui.LineSoft
			if clk.Hovered() {
				bg, border = a.ui.Surface3, a.ui.Line
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
			off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: sz}
		})
	}
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(12), Top: unit.Dp(14), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("工作区", unit.Sp(15), a.ui.Text, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkWorkspaceClose, "×", 16, a.ui.TextFaint, func() { a.showWorkspace = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(unit.Dp(28))
							gtx.Constraints = layout.Exact(image.Pt(d, d))
							fillRRect(gtx, image.Rect(0, 0, d, d), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(8))))
							ic := gtx.Dp(unit.Dp(15))
							off := op.Offset(image.Pt((d-ic)/2, (d-ic)/2)).Push(gtx.Ops)
							a.drawIcon(gtx, icoFolderOpen, image.Pt(ic, ic), a.ui.Accent)
							off.Pop()
							return D{Size: image.Pt(d, d)}
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							path := a.root
							if path == "" {
								path = "未打开工作区"
							}
							return a.txt(path, textSmall, a.ui.TextDim, 500).Layout(gtx)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Top: unit.Dp(12), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return a.textField(gtx, &a.wsInput, "输入文件夹路径…", 34, 10)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Rigid(func(gtx C) D {
							return primaryButton(gtx, "ws.openPath", "打开", func() {
								a.openWorkspace(a.wsInput.Text())
								a.wsInput.SetText("")
							})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					children := []layout.FlexChild{
						layout.Rigid(func(gtx C) D { return smallButton(gtx, "ws.browse", "浏览文件夹…", a.pickFolderAsync) }),
					}
					if a.root != "" {
						children = append(children,
							layout.Flexed(1, flexFill),
							layout.Rigid(func(gtx C) D { return smallButton(gtx, "ws.close", "关闭当前工作区", a.closeWorkspace) }),
						)
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(10), Bottom: unit.Dp(4)}.Layout(gtx,
					a.txt("最近工作区", textTiny, a.ui.TextFaint, 600).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				recents := a.recentWorkspaces(12)
				if len(recents) == 0 {
					return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(4)}.Layout(gtx,
						a.txt("暂无最近工作区", textSmall, a.ui.TextFaint, 400).Layout)
				}
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return a.recentsList.Layout(gtx, len(recents), func(gtx C, i int) D {
						path := recents[i]
						clk := a.ensurePalClick(2500 + i)
						return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
							sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(36)))
							gtx.Constraints = layout.Exact(sz)
							if clk.Hovered() {
								fillRRect(gtx, image.Rect(0, 1, sz.X, sz.Y-1), a.ui.Hover, float32(gtx.Dp(unit.Dp(9))))
							}
							d := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
								gtx.Constraints.Min.Y = sz.Y
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										ic := gtx.Dp(unit.Dp(14))
										gtx.Constraints = layout.Exact(image.Pt(ic, ic))
										a.drawIcon(gtx, icoFolder, image.Pt(ic, ic), a.ui.TextFaint)
										return D{Size: image.Pt(ic, ic)}
									}),
									layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
									layout.Rigid(func(gtx C) D {
										return a.txt(filepathBase(path), textSmall, a.ui.Text, 500).Layout(gtx)
									}),
									layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
									layout.Flexed(1, func(gtx C) D {
										return a.txt(filepath.Dir(path), textTiny, a.ui.TextFaint, 400).Layout(gtx)
									}),
								)
							})
							if clickedState(clk) {
								a.post(func() { a.openWorkspace(path) })
							}
							return d
						})
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.keyHint(gtx, "Enter", "打开路径")),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(12), 0)} }),
						layout.Rigid(a.keyHint(gtx, "Esc", "关闭")),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// --- bottom drawer --------------------------------------------------------

// drawerContent is the tab strip plus the active page; it is shared by every
// tab so all pages have exactly the same size.
func drawerTabs() []string {
	return []string{"问题", "源代码管理", "终端", "调试", "测试"}
}

func (a *App) drawerContent(gtx C) D {
	tabs := drawerTabs()
	body := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8), Top: unit.Dp(5), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						func() []layout.FlexChild {
							out := make([]layout.FlexChild, 0, len(tabs)*3)
							for i, label := range tabs {
								idx := i
								if i > 0 {
									out = append(out, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }))
								}
								out = append(out, layout.Rigid(func(gtx C) D {
									return a.drawerTabButton(gtx, idx, label)
								}))
							}
							out = append(out, layout.Flexed(1, flexFill))
							out = append(out, layout.Rigid(func(gtx C) D {
								clk := a.overlayAction("drawer.close")
								return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
									if clickedState(clk) {
										a.showDrawer = false
										a.clearGitInline()
									}
									sz := image.Pt(gtx.Dp(unit.Dp(28)), gtx.Dp(unit.Dp(28)))
									gtx.Constraints = layout.Exact(sz)
									if clk.Hovered() {
										fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface2, float32(gtx.Dp(unit.Dp(8))))
									}
									col := a.ui.TextFaint
									if clk.Hovered() {
										col = a.ui.Text
									}
									d := gtx.Dp(unit.Dp(14))
									off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
									a.drawIcon(gtx, icoX, image.Pt(d, d), col)
									off.Pop()
									return D{Size: sz}
								})
							}))
							return out
						}()...,
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D { return a.drawerBody(gtx) }),
		)
	}
	// The terminal tab context menu is drawn above the whole drawer so it can
	// overlap the terminal body instead of being clipped by the tab strip.
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(body),
		layout.Stacked(func(gtx C) D { return a.terminalTabMenuLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.terminalShellMenuLayer(gtx) }),
	)
}

func (a *App) drawerTabButton(gtx C, idx int, label string) D {
	active := a.drawerTab == idx
	clk := a.overlayAction(fmt.Sprintf("drawer.%d", idx))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.drawerTab = idx
			if idx == 1 {
				a.gitView = gitViewChanges
				a.gitRequestRefresh()
			}
		}
		col := a.ui.TextFaint
		if active {
			col = a.ui.Accent
		} else if clk.Hovered() {
			col = a.ui.Text
		}
		badge, badgeCol := "", color.NRGBA{}
		if idx == 0 {
			if errs, warns := a.problemCounts(); errs > 0 {
				badge, badgeCol = itoa(errs), a.ui.Err
			} else if warns > 0 {
				badge, badgeCol = itoa(warns), a.ui.Warn
			}
		}
		hh := gtx.Dp(unit.Dp(28))
		measure := gtx
		measure.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(measure, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			gtx.Constraints.Max.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					weight := font.Weight(400)
					if active {
						weight = 600
					}
					return a.txt(label, textSmall, col, weight).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if badge == "" {
						return D{}
					}
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
						return a.countPill(gtx, badge, badgeCol, mixOpaque(a.ui.Surface, badgeCol, 0.16))
					})
				}),
			)
		})
		call := macro.Stop()
		sz := image.Pt(dims.Size.X, hh)
		gtx.Constraints = layout.Exact(sz)
		radius := float32(sz.Y) / 2
		if active {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, radius)
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentLine, radius)
		} else if clk.Hovered() {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Hover, radius)
		}
		off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

func (a *App) drawerBody(gtx C) D {
	switch a.drawerTab {
	case 0:
		if len(a.problems) == 0 {
			if a.qualityRunning {
				return a.emptyState(gtx, "dots", "正在检测…", "go vet / staticcheck 运行中", "", nil)
			}
			if a.qualityFailed {
				return a.emptyState(gtx, "warn", "质量检测未完成", a.qualityNote, "重试", a.runQualityCheck)
			}
			return a.emptyState(gtx, "check",
				"没有发现问题", "保存文件或按 Ctrl+Shift+Q 运行质量检测", "", nil)
		}

		return a.problemList.Layout(gtx, len(a.problems), func(gtx C, i int) D {
			d := a.problems[i]
			clk := a.ensurePalClick(2000 + i)
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					a.openProblem(d)
				}
				icon, col := "⚠", a.ui.Warn
				switch d.Severity {
				case "error":
					icon, col = "✕", a.ui.Err
				case "info", "hint":
					icon, col = "i", a.ui.Info
				}
				if clk.Hovered() {
					fillMax(gtx, withAlpha(a.ui.Accent, 20))
				}
				sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(26)))
				gtx.Constraints = layout.Exact(sz)
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
					// The message gets the flexible slot so a long diagnostic
					// never pushes the position off the drawer.
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return a.txt(icon, 11, col, 600).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Rigid(func(gtx C) D { return a.txt(a.rel(d.Path), 11, a.ui.Accent, 400).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							return a.txt(d.Message, 12, a.ui.TextDim, 400).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
								a.txt(fmt.Sprintf("%d:%d", d.Line, d.Col), 10.5, a.ui.TextFaint, 400).Layout)
						}),
					)
				})
			})
		})
	case 1:
		return a.gitOverlayView(gtx)
	case 3:
		return a.debugOverlayView(gtx)
	case 4:
		return a.testPanel(gtx)
	default:
		if a.terminalPane != nil {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, a.terminalTabsBar)
				}),
				layout.Flexed(1, func(gtx C) D {
					// The pane sizes its VT grid and ConPTY from the exact area
					// it gets, so the rendered cells and the PTY stay in sync.
					return a.terminalPane.Layout(gtx, a)
				}),
			)
		}
		return layout.Center.Layout(gtx, a.txt("终端: ConPTY 接入中", 12, a.ui.TextFaint, 400).Layout)
	}
}

// --- tiny list wrappers ---------------------------------------------------

func materialList(gtx C, list *layout.List, children []layout.Widget) D {
	return list.Layout(gtx, len(children), func(gtx C, i int) D { return children[i](gtx) })
}

// --- helpers --------------------------------------------------------------

func filepathBase(p string) string { return filepath.Base(filepath.Clean(p)) }

func fmtLineCol(line, col int) string {
	if uiLang == "en" {
		return fmt.Sprintf("Ln %d, Col %d", line, col)
	}
	return fmt.Sprintf("行 %d, 列 %d", line, col)
}

func itoa(v int) string { return fmt.Sprintf("%d", v) }

func langForPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go":
		return "Go"
	case ".mod", ".sum":
		return "Go"
	case ".md", ".markdown":
		return "MARKDOWN"
	case ".json", ".jsonc":
		return "JSON"
	case ".yaml", ".yml":
		return "YAML"
	case ".toml":
		return "TOML"
	}
	return ""
}

func nrgbHex(hex string) (color.NRGBA, bool, bool) {
	r, g, b, ok := parseAccent(hex)
	if !ok {
		return color.NRGBA{}, false, false
	}
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}, true, true
}

// settingsSwitch renders a two-state pill that updates a settings field and
// persists settings.json immediately.
func (a *App) settingsSwitch(id string, value *bool, after func()) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction("setting." + id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			label := "已关闭"
			bg := a.ui.Surface2
			border := color.NRGBA{}
			col := a.ui.TextDim
			if *value {
				label = "已开启"
				bg = a.ui.AccentSoft
				border = a.ui.AccentLine
				col = a.ui.Accent
			} else if clk.Hovered() {
				bg = a.ui.Surface3
				col = a.ui.Text
			}
			sz := image.Pt(gtx.Dp(unit.Dp(68)), gtx.Dp(unit.Dp(28)))
			gtx.Constraints = layout.Exact(sz)
			radius := float32(gtx.Dp(unit.Dp(8)))
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
			if border.A != 0 {
				strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
			}
			weight := font.Weight(500)
			if *value {
				weight = 600
			}
			layout.Center.Layout(gtx, a.txt(label, textSmall, col, weight).Layout)
			if clickedState(clk) {
				*value = !*value
				a.persistSettings()
				if after != nil {
					after()
				}
			}
			return D{Size: sz}
		})
	}
}

// emptyState is the shared "nothing here yet" panel: a drawn icon, a title, a
// one-line explanation and an optional action. Drawn icons avoid missing-glyph
// tofu and look intentional next to the rest of the UI.
func (a *App) emptyState(gtx C, kind, title, subtitle, action string, fn func()) D {
	maxW := gtx.Constraints.Max.X
	if maxW <= 0 {
		return D{}
	}
	w := min(maxW, gtx.Dp(unit.Dp(320)))
	build := func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = w
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D { return a.emptyIcon(gtx, kind, unit.Dp(52)) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, a.txt(title, textBody, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				if subtitle == "" {
					return D{}
				}
				return layout.Inset{Top: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
					return a.txt(subtitle, textTiny, a.ui.TextFaint, 400).Layout(gtx)
				})
			}),
		}
		if action != "" && fn != nil {
			children = append(children, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					return a.linkButton(gtx, "empty:"+title+":"+action, action, fn)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
	}
	// Measure once and paint centred in the available box. layout.Center only
	// centres inside the parent's Min width, which is zero in several panels;
	// this explicit measurement keeps empty states centred everywhere.
	macro := op.Record(gtx.Ops)
	dims := build(gtx)
	call := macro.Stop()
	x := max(0, (gtx.Constraints.Max.X-dims.Size.X)/2)
	y := max(0, (gtx.Constraints.Max.Y-dims.Size.Y)/2)
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: gtx.Constraints.Max}
}

// emptyIcon draws a 46dp circular badge with a vector glyph.
func (a *App) emptyIcon(gtx C, kind string, d unit.Dp) D {
	size := gtx.Dp(d)
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	rect := image.Rect(0, 0, size, size)
	r := float32(size) / 2
	fillRRect(gtx, rect, a.ui.AccentSoft, r)
	strokeRRect(gtx, rect, a.ui.AccentLine, r)
	if kind == "dots" {
		phase := (gtx.Now.UnixMilli() / 320) % 3
		for i := 0; i < 3; i++ {
			pr := float32(size) * 0.055
			c := withAlpha(a.ui.Accent, 90)
			if int64(i) == phase {
				c = a.ui.Accent
			}
			fillEllipsePx(gtx, float32(size)/2+(float32(i)-1)*float32(size)*0.13, float32(size)/2, pr, pr, c)
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(320 * time.Millisecond)})
		return D{Size: image.Pt(size, size)}
	}
	id := icoInfo
	switch kind {
	case "check":
		id = icoCheckCircle
	case "search":
		id = icoSearch
	case "folder":
		id = icoFolderOpen
	case "git":
		id = icoGit
	case "alert":
		id = icoAlert
	case "debug":
		id = icoDebug
	case "terminal":
		id = icoTerminal
	case "files":
		id = icoFiles
	}
	s := gtx.Dp(unit.Dp(float32(d) * 0.46))
	off := op.Offset(image.Pt((size-s)/2, (size-s)/2)).Push(gtx.Ops)
	a.drawIcon(gtx, id, image.Pt(s, s), a.ui.Accent)
	off.Pop()
	return D{Size: image.Pt(size, size)}
}
