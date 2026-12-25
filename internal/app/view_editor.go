package app

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/gutter/providers"
	gvwidget "github.com/oligo/gvcode/widget"
)

// newTabEditor creates the gvcode editor for one tab with the design's editor
// options: mono font, 1.62 line height, soft tabs, bracket pairs and the
// run-marker gutter.
func (a *App) newTabEditor(tab *Tab) *gvcode.Editor {
	ed := gvwidget.NewEditor(a.th)
	opts := []gvcode.EditorOption{
		gvcode.WithFont(monoFont()),
		gvcode.WithTextSize(unit.Sp(float32(a.settings.FontSize))),
		gvcode.WithLineHeight(0, 1.62),
		gvcode.WithTabWidth(a.settings.TabSize),
		gvcode.WithSoftTab(true),
		gvcode.WithGutterGap(unit.Dp(8)),
	}
	// The fork's WithLineNumber is a no-op; gating the provider itself is what
	// actually honors the setting (toggling rebuilds all editors). Two digits
	// are enough for most files and keep the blank left of the numbers narrow;
	// the provider grows automatically for longer files.
	if a.settings.LineNumbers {
		opts = append(opts, gvcode.WithGutter(providers.NewLineNumberProviderWithMinDigits(1)))
	}
	opts = append(opts,
		gvcode.WithGutter(&runGutter{a: a, tab: tab}),
		gvcode.WithGutter(&marksGutter{a: a, tab: tab}),
		gvcode.WithGutter(&dividerGutter{a: a}),
		gvcode.WithColorScheme(colorScheme(a.ui, a.syn)),
		gvcode.WithOccurrenceHighlight(false),
		gvcode.WithBracketPairs(map[rune]rune{'(': ')', '[': ']', '{': '}'}),
		gvcode.WithQuotePairs(map[rune]rune{'"': '"', '\'': '\'', '`': '`'}),
		gvcode.WrapLine(a.settings.WordWrap),
	)
	if tab.Preview {
		// A large-file preview must never be writable: the buffer only holds the
		// first N lines and saving it would destroy the rest of the file.
		opts = append(opts, gvcode.ReadOnlyMode(true))
	}
	ed.WithOptions(opts...)
	if !tab.Preview {
		a.setupCompletion(ed, tab)
	}
	return ed
}

// editorArea is the always-full-width editor region below the tab bar.
// releaseInactiveLayouts frees the shaped glyph layout of tabs that have been
// hidden for a short while. Releasing immediately on a tab click raced with the
// focus/IME handoff and could take the process down; the delay lets the old tab
// finish its event/focus transition first. Folded tabs are skipped because their
// buffer is a temporary projection that is rebuilt on unfold.
const layoutReleaseDelay = 1500 * time.Millisecond

func (a *App) releaseInactiveLayouts() {
	now := time.Now()
	a.ensureGroups()
	a.storeActiveGroup()
	for _, g := range a.groups {
		for ti, tab := range g.tabs {
			if tab == nil || tab.Editor == nil || tab.Preview {
				continue
			}
			// Every group currently rendered on screen is visible, not only
			// the focused split. Only hidden tabs inside a group may release
			// their shaped layout; releasing the active tab of a non-focused
			// split caused a full re-shape on the next frame.
			if ti == g.active {
				tab.layoutReleased = false
				tab.inactiveSince = time.Time{}
				continue
			}
			if tab.layoutReleased || tab.FoldFull != "" {
				continue
			}
			if tab.inactiveSince.IsZero() {
				tab.inactiveSince = now
				continue
			}
			if now.Sub(tab.inactiveSince) < layoutReleaseDelay {
				continue
			}
			if tab.compl != nil && tab.compl.completion != nil {
				// A hidden tab must not keep a completion session that still
				// points at the old shaped layout.
				tab.compl.completion.Cancel()
			}
			tab.Editor.ReleaseLayout()
			tab.layoutReleased = true
		}
	}
}

func (a *App) editorAreaFor(gtx C, tab *Tab, primary bool) D {
	fillMax(gtx, a.ui.Bg)
	if tab == nil {
		return a.welcome(gtx)
	}
	if primary && a.showImportPopup && a.importPopupTab != tab {
		a.closeImportPopup()
	}
	if tab.Large != nil {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.largeFileBanner(gtx, tab) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{
					Top: unit.Dp(6), Bottom: unit.Dp(8), Left: unit.Dp(8), Right: unit.Dp(8),
				}.Layout(gtx, func(gtx C) D {
					return tab.Large.Layout(gtx, a, tab)
				})
			}),
		)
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
	// Squiggle decorations are stored per editor; paint the active tab's when
	// the user switches tabs instead of waiting for the next diagnostic update.
	if primary && a.diagTab != tab {
		a.diagTab = tab
		a.applyDiagnostics(tab)
	}
	body := func(gtx C) D {
		return layout.Inset{
			Top: unit.Dp(6), Bottom: unit.Dp(8), Left: unit.Dp(8), Right: unit.Dp(8),
		}.Layout(gtx, func(gtx C) D {
			children := []layout.StackChild{
				layout.Stacked(func(gtx C) D {
					return tab.Editor.Layout(gtx, a.th.Shaper)
				}),
			}
			if primary {
				children = append(children,
					layout.Stacked(func(gtx C) D { return a.paintImportBadges(gtx, tab) }),
					layout.Stacked(func(gtx C) D { return a.importClickLayer(gtx, tab) }),
					layout.Stacked(func(gtx C) D { return a.importPopupLayer(gtx, tab) }),
				)
			}
			return layout.Stack{Alignment: layout.NW}.Layout(gtx, children...)
		})
	}
	return body(gtx)
}

// largeFileBanner explains that the file is virtualized and read-only.
func (a *App) largeFileBanner(gtx C, tab *Tab) D {
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillMax(gtx, withAlpha(a.ui.Warn, 26))
	paint.FillShape(gtx.Ops, withAlpha(a.ui.Warn, 80),
		clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
	total := tab.TotalLines
	if tab.Large != nil {
		total = tab.Large.file.LineCount()
	}
	mb := float64(tab.TotalBytes) / (1 << 20)
	var msg string
	switch {
	case tab.Large != nil && tab.Large.indexing:
		if uiLang == "en" {
			msg = fmt.Sprintf("Indexing large file (%.1f MB)… visible rows will appear when ready", mb)
		} else {
			msg = fmt.Sprintf("正在为大文件建立索引（%.1f MB）…完成后即可滚动", mb)
		}
	case tab.Large != nil && tab.Large.indexErr != nil:
		msg = "大文件索引失败：" + tab.Large.indexErr.Error()
		if uiLang == "en" {
			msg = "Large-file index failed: " + tab.Large.indexErr.Error()
		}
	case uiLang == "en":
		msg = fmt.Sprintf("Large file read-only virtual scroll: %d lines (%.1f MB). Drag to select, Ctrl+C to copy.", total, mb)
	default:
		msg = fmt.Sprintf("大文件只读虚拟滚动：共 %d 行（%.1f MB）· 仅渲染可见行 · 拖动选择，Ctrl+C 复制", total, mb)
	}
	layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = h
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.txt("⚠", 12, a.ui.Warn, 600).Layout(gtx) }),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
			layout.Flexed(1, func(gtx C) D {
				l := a.txt(msg, 11, a.ui.TextDim, 400)
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
	})
	return D{Size: image.Pt(w, h)}
}

// applyEditorSettings pushes font/theme options into every open editor.
func (a *App) applyEditorSettings() {
	for _, tab := range a.allTabs() {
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

// welcome shows the empty state: a responsive hero with the Gopher mark,
// quick actions and recent workspaces/files. Wide windows use two columns
// (hero on the left, recents card on the right); compact windows stack the
// same content in one scrollable column.
// welcome shows the empty state inside the editor island: a decorative light
// beam behind a responsive hero (logo, positioning, capability chips, primary
// actions) and a floating card with recent workspaces/files or a shortcut
// cheat sheet. Wide windows use two columns; narrow windows stack them in one
// scrollable column.
func (a *App) welcome(gtx C) D {
	a.refreshWelcomeLists()
	mode := a.mode(gtx)
	sz := gtx.Constraints.Max
	pad := gtx.Dp(unit.Dp(28))
	contentW := min(sz.X-pad*2, gtx.Dp(unit.Dp(1040)))
	if contentW < gtx.Dp(unit.Dp(240)) {
		contentW = sz.X
	}
	wide := mode.Wide && !mode.Short
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx C) D { a.welcomeBackdrop(gtx, sz.X, sz.Y); return D{Size: sz} }),
		layout.Stacked(func(gtx C) D {
			gtx.Constraints = layout.Constraints{Max: image.Pt(contentW, sz.Y)}
			insetV := unit.Dp(20)
			if sz.X < gtx.Dp(unit.Dp(560)) {
				insetV = unit.Dp(14)
			}
			return layout.Inset{Top: insetV, Bottom: insetV}.Layout(gtx, func(gtx C) D {
				return a.welcomeScroll.Layout(gtx, 1, func(gtx C, _ int) D {
					if wide {
						return a.welcomeWide(gtx, contentW)
					}
					return a.welcomeNarrow(gtx)
				})
			})
		}),
	)
}

// welcomeBackdrop paints a soft dotted matrix in the top-right and bottom-left
// corners of the island. Dots use opaque mixes of the editor background (not
// low-alpha gradients, which Gio's linear compositing renders far stronger
// than expected on dark surfaces) so the texture stays quiet and predictable
// in both themes.
func (a *App) welcomeBackdrop(gtx C, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	step := gtx.Dp(unit.Dp(26))
	if step <= 0 {
		return
	}
	dot := max(2, gtx.Dp(unit.Dp(2)))
	radius := float32(min(w, h)) * 0.58
	cluster := func(ax, ay, r float32) {
		x0 := max(0, int(ax-r))
		x1 := min(w, int(ax+r))
		y0 := max(0, int(ay-r))
		y1 := min(h, int(ay+r))
		for y := (y0/step + 1) * step; y < y1; y += step {
			for x := (x0/step + 1) * step; x < x1; x += step {
				dx := (float32(x) - ax) / r
				dy := (float32(y) - ay) / r
				d2 := dx*dx + dy*dy
				if d2 >= 1 {
					continue
				}
				fade := 1 - float32(math.Sqrt(float64(d2)))
				if fade < 0.12 {
					continue
				}
				col := mixOpaque(a.ui.Bg, a.ui.AccentAlt, 0.26*fade)
				fillRRect(gtx, image.Rect(x, y, x+dot, y+dot), col, float32(dot)/2)
			}
		}
	}
	cluster(float32(w)*0.88, float32(h)*0.16, radius)
	cluster(float32(w)*0.08, float32(h)*0.92, radius*0.8)
}

func (a *App) welcomeWide(gtx C, w int) D {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Right: unit.Dp(26)}.Layout(gtx, func(gtx C) D {
				return a.welcomeHero(gtx, false)
			})
		}),
		layout.Rigid(func(gtx C) D {
			sideW := min(gtx.Dp(unit.Dp(408)), w*42/100)
			gtx.Constraints = layout.Constraints{Min: image.Pt(sideW, 0), Max: image.Pt(sideW, gtx.Constraints.Max.Y)}
			return a.welcomeSide(gtx)
		}),
	)
}

func (a *App) welcomeNarrow(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: unit.Dp(24)}.Layout(gtx, func(gtx C) D {
				return a.welcomeHero(gtx, true)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.welcomeSide(gtx) }),
	)
}

// welcomeHero renders the brand block and primary actions. center aligns the
// column for compact windows.
// welcomeHero renders the brand block and primary actions. center aligns the
// column for compact windows; narrow heroes shrink the logo tile and gaps so
// the recent-workspaces card stays visible without scrolling on 480dp windows.
func (a *App) welcomeHero(gtx C, center bool) D {
	align := layout.Start
	if center {
		align = layout.Middle
	}
	compact := gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < gtx.Dp(unit.Dp(560))
	tileD := unit.Dp(80)
	logoD := unit.Dp(50)
	topTitle := unit.Dp(20)
	topSub := unit.Dp(12)
	topFeatures := unit.Dp(20)
	topActions := unit.Dp(24)
	topShortcuts := unit.Dp(22)
	if compact {
		tileD, logoD = unit.Dp(64), unit.Dp(40)
		topTitle, topSub = unit.Dp(14), unit.Dp(9)
		topFeatures, topActions, topShortcuts = unit.Dp(14), unit.Dp(18), unit.Dp(14)
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: align}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := gtx.Dp(tileD)
			tile := image.Rect(0, 0, d, d)
			r := float32(d) * 0.3
			fillGlow(gtx, image.Rect(4, 4, d-4, d-4), r, a.ui.AccentAlt, 10, 0.55)
			fillGradientRRect(gtx, tile, r, a.ui.GradFrom, a.ui.GradTo, true)
			inner := tile.Inset(2)
			fillRRect(gtx, inner, a.ui.SurfaceHi, r-2)
			if a.dark {
				strokeRRect(gtx, inner, mixOpaque(a.ui.SurfaceHi, a.ui.Text, 0.08), r-2)
			}
			gd := gtx.Dp(logoD)
			off := op.Offset(image.Pt((d-gd)/2, (d-gd)/2)).Push(gtx.Ops)
			a.drawLogomark(gtx, image.Pt(gd, gd))
			off.Pop()
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			return D{Size: image.Pt(d, d)}
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: topTitle}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt("Lumen", textHero, a.ui.Text, 600).Layout),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(12), 0)} }),
					layout.Rigid(func(gtx C) D {
						label := "Go 专用编辑器"
						hh := gtx.Dp(unit.Dp(24))
						measure := gtx
						measure.Constraints.Min = image.Point{}
						macro := op.Record(gtx.Ops)
						dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(measure, func(gtx C) D {
							gtx.Constraints.Min.Y = hh
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(a.txt(label, textTiny, a.ui.Accent, 600).Layout),
							)
						})
						call := macro.Stop()
						sz := image.Pt(dims.Size.X, hh)
						gtx.Constraints = layout.Exact(sz)
						fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, float32(sz.Y)/2)
						strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentLine, float32(sz.Y)/2)
						off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
						call.Add(gtx.Ops)
						off.Pop()
						return D{Size: sz}
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: topSub}.Layout(gtx,
				a.txt("简洁、专注的 Go 代码编辑器", textTitle, a.ui.TextDim, 500).Layout)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: unit.Dp(5)}.Layout(gtx,
				a.txt("gopls 智能补全 · Delve 调试 · 即时错误提示 · 内置终端", textSmall, a.ui.TextFaint, 400).Layout)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: topFeatures}.Layout(gtx, func(gtx C) D { return a.welcomeFeatures(gtx) })
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: topActions}.Layout(gtx, func(gtx C) D { return a.welcomeActions(gtx, center) })
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: topShortcuts}.Layout(gtx, func(gtx C) D { return a.welcomeShortcutStrip(gtx) })
		}),
	)
}

// welcomeFeatures is the capability chip row; on narrow widths it degrades to
// two short text lines so the hero never overflows horizontally.
// welcomeFeatures is the capability chip row; on narrow widths it wraps into a
// 2×2 grid so the hero never overflows horizontally.
func (a *App) welcomeFeatures(gtx C) D {
	items := []struct {
		id    iconID
		label string
	}{
		{icoSparkle, "智能补全"},
		{icoBug, "图形化调试"},
		{icoShieldCheck, "即时诊断"},
		{icoTerminal, "内置终端"},
	}
	chip := func(id iconID, label string) layout.Widget {
		return func(gtx C) D {
			hh := gtx.Dp(unit.Dp(32))
			measure := gtx
			measure.Constraints.Min = image.Point{}
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(measure, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				gtx.Constraints.Max.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(14))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawIcon(gtx, id, image.Pt(d, d), a.ui.Accent)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
					layout.Rigid(a.txt(label, textSmall, a.ui.TextDim, 500).Layout),
				)
			})
			call := macro.Stop()
			sz := image.Pt(dims.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface, float32(gtx.Dp(unit.Dp(10))))
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(10))))
			off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: sz}
		}
	}
	row := func(list []layout.Widget) D {
		children := make([]layout.FlexChild, 0, len(list)*2)
		for i, w := range list {
			w := w
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }))
			}
			children = append(children, layout.Rigid(w))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	}
	if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(420)) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return row([]layout.Widget{chip(items[0].id, items[0].label), chip(items[1].id, items[1].label)})
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(8))} }),
			layout.Rigid(func(gtx C) D {
				return row([]layout.Widget{chip(items[2].id, items[2].label), chip(items[3].id, items[3].label)})
			}),
		)
	}
	return row([]layout.Widget{
		chip(items[0].id, items[0].label),
		chip(items[1].id, items[1].label),
		chip(items[2].id, items[2].label),
		chip(items[3].id, items[3].label),
	})
}

// welcomeActionItems returns the primary/secondary actions for the current
// workspace state.
// welcomeActionItems returns the primary/secondary actions for the current
// workspace state.
func (a *App) welcomeActionItems() []layout.Widget {
	var items []layout.Widget
	if a.root == "" {
		items = append(items, func(gtx C) D {
			return a.welcomeButton(gtx, "welcome.open", "打开文件夹", "Ctrl+Shift+O", icoFolderOpen, true, a.pickFolderAsync)(gtx)
		})
		if len(a.recents) > 0 {
			items = append(items, func(gtx C) D {
				return a.welcomeButton(gtx, "welcome.recent", "最近工作区", "", icoFolder, false, a.openWorkspacePicker)(gtx)
			})
		}
		items = append(items, func(gtx C) D {
			return a.welcomeButton(gtx, "welcome.settings", "打开设置", "Ctrl+,", icoSliders, false, func() { a.openSettingsOverlay() })(gtx)
		})
		return items
	}
	items = append(items,
		func(gtx C) D {
			return a.welcomeButton(gtx, "welcome.tree", "浏览文件", "Ctrl+Shift+E", icoFolderOpen, true, func() {
				a.closeAllOverlays()
				a.showSidebar = true
				a.sidebarTab = 0
				a.treeQuery = ""
				a.treeInput.SetText("")
				a.rebuildTreeRows()
			})(gtx)
		},
		func(gtx C) D {
			return a.welcomeButton(gtx, "welcome.new", "新建文件", "Ctrl+N", icoNewFile, false, a.newFile)(gtx)
		},
		func(gtx C) D {
			return a.welcomeButton(gtx, "welcome.palette", "命令面板", "F1", icoSearch, false, a.openPalette)(gtx)
		},
	)
	return items
}

func (a *App) welcomeActions(gtx C, center bool) D {
	items := a.welcomeActionItems()
	// Three pills need roughly 540dp side by side; below that they stack into
	// a tidy column.
	if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(560)) {
		children := make([]layout.FlexChild, 0, len(items)*2)
		for i, item := range items {
			item := item
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(9)))} }))
			}
			children = append(children, layout.Rigid(item))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
	}
	row := func(gtx C) D {
		children := make([]layout.FlexChild, 0, len(items)*2)
		for i, item := range items {
			item := item
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)} }))
			}
			children = append(children, layout.Rigid(item))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	}
	if center {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, layout.Rigid(row))
	}
	return row(gtx)
}

// welcomeSide is the right-hand card: recent workspaces/files, or a shortcut
// cheat sheet when nothing recent exists yet.
// welcomeSide is the right-hand card: recent workspaces/files, or a shortcut
// cheat sheet when nothing recent exists yet.
func (a *App) welcomeSide(gtx C) D {
	recents := a.welcomeWorkspaces
	files := a.welcomeFiles
	if len(recents) == 0 && len(files) == 0 {
		return a.welcomeCard(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.welcomeSectionHeader(gtx, "快速上手", icoSparkle, 0) }),
				layout.Rigid(func(gtx C) D { return a.welcomeTips(gtx) }),
			)
		})
	}
	return a.welcomeCard(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.welcomeSectionHeader(gtx, "最近工作区", icoFolderOpen, len(recents)) }),
			layout.Rigid(func(gtx C) D {
				if len(recents) == 0 {
					return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx,
						a.txt("暂无最近工作区", textSmall, a.ui.TextFaint, 400).Layout)
				}
				rows := make([]layout.FlexChild, 0, len(recents))
				for _, root := range recents {
					root := root
					rows = append(rows, layout.Rigid(a.welcomeRecentRow(root)))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			}),
			layout.Rigid(func(gtx C) D {
				if len(files) == 0 {
					return D{}
				}
				return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return a.welcomeSectionHeader(gtx, "最近文件", icoFile, len(files)) }),
						layout.Rigid(func(gtx C) D {
							rows := make([]layout.FlexChild, 0, len(files))
							for _, p := range files {
								p := p
								rows = append(rows, layout.Rigid(a.welcomeRecentFileRow(p)))
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
						}),
					)
				})
			}),
		)
	})
}

// welcomeCard measures its content and paints an auto-height card around it.
// welcomeCard measures its content and paints an auto-height floating card.
func (a *App) welcomeCard(gtx C, build func(gtx C) D) D {
	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	inner := layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Top: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return build(gtx)
	})
	call := macro.Stop()
	sz := image.Pt(w, inner.Size.Y)
	gtx.Constraints = layout.Exact(sz)
	rect := image.Rect(0, 0, sz.X, sz.Y)
	radius := float32(gtx.Dp(radiusXl))
	a.island(gtx, rect, radius, a.ui.SurfaceHi, a.ui.Line, true)
	stack := clip.UniformRRect(rect, int(radius)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	stack.Pop()
	return D{Size: sz}
}

func (a *App) welcomeSectionHeader(gtx C, title string, icon iconID, count int) D {
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			d := gtx.Dp(unit.Dp(14))
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			a.drawIcon(gtx, icon, image.Pt(d, d), a.ui.Accent)
			return D{Size: image.Pt(d, d)}
		}),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
		layout.Rigid(func(gtx C) D {
			return a.txt(title, textSmall, a.ui.TextDim, 600).Layout(gtx)
		}),
	}
	if count > 0 {
		children = append(children,
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
			layout.Rigid(func(gtx C) D {
				return a.countPill(gtx, itoa(count), a.ui.TextFaint, a.ui.Surface2)
			}),
		)
	}
	children = append(children, layout.Flexed(1, flexFill))
	return layout.Inset{Left: unit.Dp(6), Bottom: unit.Dp(8), Top: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// welcomeTips is the shortcut cheat sheet shown when there is nothing recent.
// welcomeTips is the shortcut cheat sheet shown when there is nothing recent.
func (a *App) welcomeTips(gtx C) D {
	tips := []struct{ key, label string }{
		{"F1", "命令面板：搜索文件、执行命令"},
		{"Ctrl+P", "按名称快速打开文件"},
		{"Ctrl+Shift+F", "跨文件搜索与替换"},
		{"Ctrl+F5", "运行当前 Go 包"},
		{"F5", "启动 / 继续 Delve 调试"},
	}
	children := make([]layout.FlexChild, 0, len(tips))
	// The chord column is sized to the widest chord rather than a fixed
	// width: 78dp used to clip "Ctrl+Shift+F" down to "Ctrl+Shift..".
	kw := 0
	for _, tip := range tips {
		if w := a.keycapSize(gtx, tip.key).X; w > kw {
			kw = w
		}
	}
	for _, tip := range tips {
		tip := tip
		children = append(children, layout.Rigid(func(gtx C) D {
			hh := gtx.Dp(unit.Dp(34))
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, hh))
			return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints = layout.Exact(image.Pt(kw, hh))
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.keycap(gtx, tip.key)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						l := a.txt(tip.label, textSmall, a.ui.TextDim, 400)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// welcomeRecentFileRow is one recently opened file in the welcome page.
// welcomeRecentFileRow is one recently opened file in the welcome page.
func (a *App) welcomeRecentFileRow(path string) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction("welcome.file." + path)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				// Opening a file mutates tabs and the tree; defer out of layout.
				p := path
				a.post(func() { a.openFile(p); a.focusEditor() })
			}
			hh := gtx.Dp(unit.Dp(42))
			sz := image.Pt(gtx.Constraints.Max.X, hh)
			gtx.Constraints = layout.Exact(sz)
			if clk.Hovered() {
				fillRRect(gtx, image.Rect(0, 1, sz.X, sz.Y-1), a.ui.Hover, float32(gtx.Dp(unit.Dp(10))))
			}
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(18))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawFileBadge(gtx, path, image.Pt(d, d), fileIconTint(a.ui, path, true), true)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.txt(filepathBase(path), textBody, a.ui.Text, 500).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						return a.txt(filepath.Dir(path), textTiny, a.ui.TextFaint, 400).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						col := withAlpha(a.ui.TextFaint, 140)
						if clk.Hovered() {
							col = a.ui.Accent
						}
						a.drawIcon(gtx, icoChevronRight, image.Pt(d, d), col)
						return D{Size: image.Pt(d, d)}
					}),
				)
			})
		})
	}
}

// welcomeButton is a CTA pill. The primary action is accent-filled; secondary
// actions use a surface with a border. Both react to hover and press so the
// empty state feels alive.
// welcomeButton is a CTA pill. Primary actions wear the brand gradient with a
// soft glow; secondary actions use a surface with a hairline border.
func (a *App) welcomeButton(gtx C, id, label, hint string, icon iconID, primary bool, fn func()) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			hh := gtx.Dp(unit.Dp(42))
			labelCol := a.ui.Text
			hintCol := a.ui.TextFaint
			iconCol := a.ui.TextDim
			if primary {
				labelCol = a.ui.OnAccent
				hintCol = withAlpha(a.ui.OnAccent, 185)
				iconCol = a.ui.OnAccent
			}
			macro := op.Record(gtx.Ops)
			inner := layout.Inset{Left: unit.Dp(15), Right: unit.Dp(15)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				gtx.Constraints.Max.Y = hh
				children := []layout.FlexChild{
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(15))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawIcon(gtx, icon, image.Pt(d, d), iconCol)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(9), 0)} }),
					layout.Rigid(a.txt(label, textBody, labelCol, 600).Layout),
				}
				if hint != "" {
					children = append(children,
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.txt(hint, textMicro, hintCol, 500).Layout(gtx)
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
			call := macro.Stop()
			sz := image.Pt(inner.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			radius := float32(gtx.Dp(unit.Dp(12)))
			bg, border := a.ui.Surface, a.ui.LineSoft
			if primary {
				from, to := a.ui.GradFrom, a.ui.GradTo
				if clk.Hovered() {
					from, to = a.ui.GradHoverFrom, a.ui.GradHoverTo
				}
				if clk.Hovered() {
					fillGlow(gtx, image.Rect(4, 6, sz.X-4, sz.Y-4), radius, a.ui.Accent, 5, 0.45)
				}
				fillGradientRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), radius, from, to, true)
			} else {
				if clk.Hovered() {
					bg, border = a.ui.Surface3, a.ui.AccentLine
				}
				fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
				strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
			}
			off := op.Offset(image.Pt(0, (sz.Y-inner.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: sz}
		})
	}
}

func (a *App) welcomeRecentRow(root string) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction("welcome.recent:" + root)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				// Opening a workspace replaces tabs, themes and scan state.
				// Defer it to the next frame instead of mutating the layout
				// tree while it is still being traversed.
				a.post(func() { a.openWorkspace(root) })
			}
			hh := gtx.Dp(unit.Dp(42))
			sz := image.Pt(gtx.Constraints.Max.X, hh)
			gtx.Constraints = layout.Exact(sz)
			if clk.Hovered() {
				fillRRect(gtx, image.Rect(0, 1, sz.X, sz.Y-1), a.ui.Hover, float32(gtx.Dp(unit.Dp(10))))
			}
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(30))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						fillRRect(gtx, image.Rect(0, 0, d, d), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(9))))
						strokeRRect(gtx, image.Rect(0, 0, d, d), a.ui.AccentLine, float32(gtx.Dp(unit.Dp(9))))
						id := gtx.Dp(unit.Dp(16))
						off := op.Offset(image.Pt((d-id)/2, (d-id)/2)).Push(gtx.Ops)
						a.drawIcon(gtx, icoFolderOpen, image.Pt(id, id), a.ui.Accent)
						off.Pop()
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(11), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.txt(filepathBase(root), textBody, a.ui.Text, 500).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						return a.txt(root, textTiny, a.ui.TextFaint, 400).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						col := withAlpha(a.ui.TextFaint, 140)
						if clk.Hovered() {
							col = a.ui.Accent
						}
						a.drawIcon(gtx, icoChevronRight, image.Pt(d, d), col)
						return D{Size: image.Pt(d, d)}
					}),
				)
			})
		})
	}
}

// recentWorkspaces returns the most recent roots, newest first, excluding the
// currently open workspace and directories that no longer exist.
func (a *App) recentWorkspaces(limit int) []string {
	out := make([]string, 0, limit)
	seen := map[string]bool{}
	if a.root != "" {
		seen[strings.ToLower(filepath.Clean(a.root))] = true
	}
	for _, root := range a.recents {
		if root == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(root))
		if seen[key] {
			continue
		}
		seen[key] = true
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		out = append(out, root)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// badge is a small rounded label used by the welcome/About headers.
func (a *App) badge(gtx C, label string, col color.NRGBA) D {
	orig := gtx.Constraints
	gtx.Constraints.Min = image.Point{}
	rec := op.Record(gtx.Ops)
	dims := a.txt(label, 9.5, col, 600).Layout(gtx)
	call := rec.Stop()
	gtx.Constraints = orig
	padX, padY := gtx.Dp(unit.Dp(7)), gtx.Dp(unit.Dp(2))
	sz := image.Pt(dims.Size.X+2*padX, dims.Size.Y+2*padY)
	gtx.Constraints = layout.Exact(sz)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), withAlpha(col, 28), float32(sz.Y)/2)
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), withAlpha(col, 90), float32(sz.Y)/2)
	off := op.Offset(image.Pt(padX, padY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: sz}
}

// openSettingsOverlay closes other overlays before showing settings.
func (a *App) openSettingsOverlay() {
	a.closeAllOverlays()
	a.showSettings = true
}

// runGutter is the leftmost gutter column: it holds the run/test/bench ▶
// affordance and the debugger's stopped-line arrow. Fold chevrons and
// breakpoints live in marksGutter to the right of the line numbers, so a
// runnable function and its fold affordance no longer overlap.
type runGutter struct {
	a   *App
	tab *Tab
}

func (g *runGutter) ID() string { return "lumen.run" }

// Priority 120 is higher than LineNumberProvider's 100, so this column is
// rendered before the line numbers (the manager sorts descending and lays out
// left to right).
func (g *runGutter) Priority() int { return 120 }

func (g *runGutter) Width(gtx C, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(11)
}

func (g *runGutter) Layout(gtx C, ctx gutter.GutterContext) D {
	a := g.a
	lineHeight := ctx.LineHeight.Ceil()
	if lineHeight <= 0 {
		lineHeight = gtx.Dp(unit.Dp(21))
	}
	width := gtx.Constraints.Max.X
	cx := float32(width) / 2
	stopped := a.stoppedLine(g.tab.Path)
	stoppedDisplay := -1
	if stopped >= 0 {
		stoppedDisplay = g.tab.debugDisplayLine(stopped)
	}
	for _, para := range ctx.Paragraphs {
		if para.EndY < ctx.Viewport.Min.Y || para.StartY > ctx.Viewport.Max.Y {
			continue
		}
		line := para.Index
		orig := sourceLineOf(g.tab, line)
		ascent := para.Ascent.Ceil()
		descent := para.Descent.Ceil()
		leading := 0
		if lineHeight > ascent+descent {
			leading = lineHeight - ascent - descent
		}
		top := para.StartY - ascent - leading/2 - ctx.Viewport.Min.Y
		cy := float32(top) + float32(lineHeight)/2
		if _, ok := g.tab.Markers[orig]; ok {
			drawRunTriangle(gtx, cx, cy, a.ui.Accent)
		} else if line == stoppedDisplay {
			drawRunTriangle(gtx, cx, cy, a.ui.Accent2)
		}
	}
	return D{Size: image.Pt(width, gtx.Constraints.Max.Y)}
}

func (g *runGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	orig := sourceLineOf(g.tab, line)
	if _, ok := g.tab.Markers[orig]; ok {
		g.a.runMarker(g.tab, orig)
		return true
	}
	// Let the marks gutter (fold/breakpoint) handle clicks in its own column.
	return false
}

func (g *runGutter) HandleHover(line int) *gutter.HoverInfo { return nil }

func drawRunTriangle(gtx C, cx, cy float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(cx-4, cy-5))
	p.LineTo(f32.Pt(cx+5, cy))
	p.LineTo(f32.Pt(cx-4, cy+5))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
}

// marksGutter draws the fold chevron to the right of the line numbers. Run
// markers and breakpoints have their own columns so no two affordances share a
// hit area or overlap visually.
type marksGutter struct {
	a   *App
	tab *Tab
}

func (g *marksGutter) ID() string    { return "lumen.marks" }
func (g *marksGutter) Priority() int { return 50 }
func (g *marksGutter) Width(gtx C, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	// Left half is the fold chevron, right half the breakpoint dot; keeping both
	// in one column avoids a permanently empty breakpoint column and leaves the
	// number→fold gap tight.
	return unit.Dp(20)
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
		orig := sourceLineOf(g.tab, line)
		// StartY is the baseline; convert it to the top of the line box so the
		// marker is vertically centered on the same visual line as the text.
		ascent := para.Ascent.Ceil()
		descent := para.Descent.Ceil()
		leading := 0
		if lineHeight > ascent+descent {
			leading = lineHeight - ascent - descent
		}
		top := para.StartY - ascent - leading/2 - ctx.Viewport.Min.Y
		cy := float32(top) + float32(lineHeight)/2
		if b, ok := blocks[orig]; ok && b.end > b.start {
			col := a.ui.TextFaint
			if g.tab.foldedAt(orig) {
				col = a.ui.Accent
			}
			drawFoldChevron(gtx, float32(gtx.Dp(unit.Dp(4))), cy, g.tab.foldedAt(orig), col)
		}
		if a.hasBreakpoint(g.tab.Path, orig) {
			cx := float32(width) - 6
			r := float32(gtx.Dp(unit.Dp(3.5)))
			e := clip.Ellipse{
				Min: image.Pt(int(cx-r), int(cy-r)),
				Max: image.Pt(int(cx+r), int(cy+r)),
			}
			if a.breakpointUnverified(g.tab.Path, orig) {
				// The adapter rejected this line: a hollow dot signals that the
				// breakpoint will not actually stop the program.
				paint.FillShape(gtx.Ops, a.ui.Warn, clip.Stroke{Path: e.Path(gtx.Ops), Width: 1.5}.Op())
			} else {
				paint.FillShape(gtx.Ops, a.ui.Err, e.Op(gtx.Ops))
			}
		}
	}
	return D{Size: image.Pt(width, gtx.Constraints.Max.Y)}
}

func (g *marksGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	orig := sourceLineOf(g.tab, line)
	for _, b := range g.a.foldBlocksFor(g.tab) {
		if b.start == orig {
			g.a.toggleFold(g.tab, orig)
			return true
		}
	}
	g.a.toggleBreakpoint(g.tab.Path, orig)
	return true
}

func (g *marksGutter) HandleHover(line int) *gutter.HoverInfo { return nil }

// dividerGutter paints the hairline between the gutter and the code. It has the
// lowest priority, so it is always the rightmost gutter column.
type dividerGutter struct {
	a *App
}

func (g *dividerGutter) ID() string    { return "lumen.divider" }
func (g *dividerGutter) Priority() int { return 0 }
func (g *dividerGutter) Width(gtx C, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(1)
}

func (g *dividerGutter) Layout(gtx C, _ gutter.GutterContext) D {
	width := max(1, gtx.Constraints.Max.X)
	h := gtx.Constraints.Max.Y
	fillRectPx(gtx, image.Rect(0, 0, width, h), withAlpha(g.a.ui.TextFaint, 110))
	return D{Size: image.Pt(width, h)}
}

func (g *dividerGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	return false
}

func (g *dividerGutter) HandleHover(line int) *gutter.HoverInfo { return nil }

// stoppedLine reports the 0-based line where the debugger is paused in path.
func (a *App) stoppedLine(path string) int {
	if a.debug == nil {
		return -1
	}
	return a.debug.StoppedLineFor(path)
}

// samePath compares normalized absolute paths case-insensitively on Windows.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	// Most editor paths are already absolute and identical; avoid two Abs
	// allocations per visible gutter line.
	if strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) {
		return true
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
	return a.debug.HasBreakpointAt(path, line) // gutters are 0-based
}

// breakpointUnverified reports whether Delve rejected the breakpoint at this
// source line (for example code it could not map to machine instructions).
func (a *App) breakpointUnverified(path string, line int) bool {
	if a.debug == nil {
		return false
	}
	return a.debug.BreakpointUnverifiedAt(path, line)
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
	if !ok {
		return
	}
	// Run from the module root: configs/, migrations/ and other project
	// relative paths must resolve exactly as they do for `go run ./cmd/...`.
	if !a.saveBeforeGoTool() {
		return
	}
	// A long-running server keeps one terminal busy; tests launch in a new
	// pane instead of refusing to run.
	pane := a.runnableTerminal()
	if pane == nil {
		a.status = "终端不可用"
		return
	}
	cwd, pkg := goPackageTarget(tab.Path)
	a.showDrawer = true
	a.drawerTab = 2
	pane.Focus()
	switch m.Kind {
	case "test":
		if pane.Run([]string{"go", "test", "-v", "-count=1", "-run", "^" + m.Name + "$", pkg}, cwd) {
			a.status = "运行测试 " + m.Name
		}
	case "bench":
		if pane.Run([]string{"go", "test", "-bench", "^" + m.Name + "$", "-run", "^$", pkg}, cwd) {
			a.status = "运行基准 " + m.Name
		}
	default:
		if pane.Run([]string{"go", "run", pkg}, cwd) {
			a.status = "运行 " + strings.TrimPrefix(pkg, "./")
		}
	}
}

// rebuildEditors recreates every tab editor after appearance settings that
// gvcode cannot change in place (line numbers/gutters).
func (a *App) rebuildEditors() {
	for _, tab := range a.allTabs() {
		a.clearFolds(tab)
		text := tab.Editor.Text()
		line, col := tab.Editor.CaretPos()
		tab.Editor = a.newTabEditor(tab)
		a.setEditorContent(tab, text)
		if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
			tab.Editor.SetCaret(off, off)
		}
	}
	a.updateProblems()
	if a.showFind {
		a.refreshFind()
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

// refreshWelcomeLists caches the exists-on-disk checks used by the welcome
// page. The page repaints every frame; stat-ing every recent file/workspace in
// layout was unnecessary syscall work.
func (a *App) refreshWelcomeLists() {
	now := time.Now()
	if !a.welcomeCacheAt.IsZero() && now.Sub(a.welcomeCacheAt) < 2*time.Second {
		return
	}
	a.welcomeCacheAt = now
	a.welcomeWorkspaces = a.recentWorkspaces(5)
	files := make([]string, 0, 5)
	temp := filepath.Clean(os.TempDir())
	for _, p := range a.settings.RecentFiles {
		if len(files) >= 5 {
			break
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil && strings.HasPrefix(strings.ToLower(abs), strings.ToLower(temp)) {
			continue
		}
		files = append(files, p)
	}
	a.welcomeFiles = files
}

// welcomeShortcutStrip lists the most useful shortcuts as keycaps.
func (a *App) welcomeShortcutStrip(gtx C) D {
	all := [][2]string{
		{"F1", "命令面板"},
		{"Ctrl+P", "快速打开"},
		{"Ctrl+Shift+F", "搜索"},
		{"F5", "调试"},
	}
	count := len(all)
	switch {
	case gtx.Constraints.Max.X < gtx.Dp(unit.Dp(380)):
		count = 1
	case gtx.Constraints.Max.X < gtx.Dp(unit.Dp(560)):
		count = 2
	}
	children := make([]layout.FlexChild, 0, count*2)
	for i := 0; i < count; i++ {
		it := all[i]
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(16), 0)} }))
		}
		children = append(children, layout.Rigid(a.keyHint(gtx, it[0], it[1])))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}
