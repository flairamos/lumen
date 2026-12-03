package app

import (
	"fmt"
	"image"
	"image/color"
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

// welcome shows the empty state: the Gopher mark, quick actions and recent
// workspaces. It is the first screen on a fresh install, so it doubles as a
// compact "what can this editor do" page instead of a bare logo.
func (a *App) welcome(gtx C) D {
	a.refreshWelcomeLists()
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx C) D { return D{Size: gtx.Constraints.Max} }),
		layout.Stacked(func(gtx C) D {
			w := min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(620)))
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Constraints.Max.Y)}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return fixedSize(gtx, 68, 68, func(gtx C) D {
						a.drawLogomarkBadge(gtx, image.Pt(gtx.Dp(68), gtx.Dp(68)))
						return D{Size: image.Pt(gtx.Dp(68), gtx.Dp(68))}
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(a.txt("Lumen", 28, a.ui.Text, 600).Layout),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
							layout.Rigid(func(gtx C) D { return a.badge(gtx, "Go 专用编辑器", a.ui.Accent) }),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx,
						a.txt("专注 Go 的桌面编辑器 · gopls 智能补全 · Delve 调试 · go vet / staticcheck", 11.5, a.ui.TextDim, 400).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx,
						a.txt("一束光被整形之后，只需要照亮正在发生的那一处。", 10.5, a.ui.TextFaint, 400).Layout)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(w, gtx.Dp(unit.Dp(22)))} }),
				layout.Rigid(func(gtx C) D {
					if a.root != "" {
						return a.welcomeWorkspaceActions(gtx)
					}
					actions := []layout.Widget{
						a.welcomeButton(gtx, "welcome.open", "打开文件夹", "Ctrl+Shift+O", true, a.pickFolderAsync),
					}
					if len(a.recents) > 0 {
						actions = append(actions, a.welcomeButton(gtx, "welcome.recent", "最近工作区", "Ctrl+Shift+O", false, a.openWorkspacePicker))
					}
					actions = append(actions, a.welcomeButton(gtx, "welcome.settings", "打开设置", "Ctrl+,", false, func() { a.openSettingsOverlay() }))
					return hstack(unit.Dp(10), actions...)(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					recents := a.welcomeWorkspaces
					if len(recents) == 0 {
						return D{Size: image.Pt(w, 0)}
					}
					rows := make([]layout.Widget, 0, len(recents))
					for _, root := range recents {
						rows = append(rows, a.welcomeRecentRow(root))
					}
					return layout.Inset{Top: unit.Dp(26)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx,
									a.txt("最近工作区", 10, a.ui.TextFaint, 600).Layout)
							}),
							layout.Rigid(a.welcomeList(rows)),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					recents := a.welcomeFiles
					if len(recents) == 0 {
						return D{}
					}
					return layout.Inset{Top: unit.Dp(22)}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = w
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx,
									a.txt("最近文件", 10, a.ui.TextFaint, 600).Layout)
							}),
							layout.Rigid(func(gtx C) D {
								rows := make([]layout.Widget, 0, len(recents))
								for _, path := range recents {
									rows = append(rows, a.welcomeRecentFileRow(path))
								}
								return a.welcomeList(rows)(gtx)
							}),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: unit.Dp(28)}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = 0
						return a.txt("F1 命令面板   ·   Ctrl+Shift+E 文件树   ·   Ctrl+Shift+F 搜索   ·   Ctrl+` 终端", 10, a.ui.TextFaint, 400).Layout(gtx)
					})
				}),
			)
		}),
	)
}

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
			sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(32)))
			gtx.Constraints = layout.Exact(sz)
			if clk.Hovered() {
				fillRRect(gtx, image.Rect(0, 1, sz.X, sz.Y-1), a.ui.Surface3, float32(gtx.Dp(unit.Dp(7))))
			}
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = sz.Y
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(filepathBase(path), 11.5, a.ui.TextDim, 500).Layout),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						l := a.txt(filepath.Dir(path), 10, a.ui.TextFaint, 400)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
			})
		})
	}
}

// welcomeWorkspaceActions is the action row shown when a workspace is open but
// no files are.
func (a *App) welcomeWorkspaceActions(gtx C) D {
	name := filepathBase(a.root)
	actions := []layout.Widget{
		a.welcomeButton(gtx, "welcome.tree", "打开文件树", "Ctrl+Shift+E", true, func() {
			a.closeAllOverlays()
			a.showSidebar = true
			a.sidebarTab = 0
			a.treeQuery = ""
			a.treeInput.SetText("")
			a.rebuildTreeRows()
		}),
		a.welcomeButton(gtx, "welcome.new", "新建文件", "Ctrl+N", false, a.newFile),
		a.welcomeButton(gtx, "welcome.palette", "命令面板", "F1", false, a.openPalette),
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx,
				a.txt("工作区 · "+name, 11.5, a.ui.TextFaint, 500).Layout)
		}),
		layout.Rigid(func(gtx C) D { return hstack(unit.Dp(10), actions...)(gtx) }),
	)
}

// welcomeButton is a CTA pill. The primary action is accent-filled; secondary
// actions use a surface with a border. Both react to hover and press so the
// empty state feels alive.
func (a *App) welcomeButton(gtx C, id, label, hint string, primary bool, fn func()) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			hh := gtx.Dp(unit.Dp(34))
			labelCol := a.ui.Text
			hintCol := a.ui.TextFaint
			if primary {
				labelCol = a.ui.BgDeep
				hintCol = withAlpha(a.ui.BgDeep, 170)
			}
			macro := op.Record(gtx.Ops)
			inner := layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(label, 12, labelCol, 600).Layout),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
					layout.Rigid(a.txt(hint, 10, hintCol, 400).Layout),
				)
			})
			call := macro.Stop()
			sz := image.Pt(inner.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			bg := a.ui.Surface3
			border := a.ui.Line
			if primary {
				bg = a.ui.Accent
				border = a.ui.Accent
			}
			if clk.Hovered() {
				if primary {
					bg = a.ui.Accent2
				} else {
					bg = a.ui.Surface2
				}
			}
			if clk.Pressed() {
				if primary {
					bg = withAlpha(a.ui.Accent2, 220)
				} else {
					bg = a.ui.Surface2
					border = a.ui.Accent
				}
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(9))))
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, float32(gtx.Dp(unit.Dp(9))))
			if dy := (sz.Y - inner.Size.Y) / 2; dy > 0 {
				off := op.Offset(image.Pt(0, dy)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				off.Pop()
			} else {
				call.Add(gtx.Ops)
			}
			return D{Size: sz}
		})
	}
}

// welcomeList clips and scrolls recent workspaces.
func (a *App) welcomeList(rows []layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layoutList(gtx, &a.recentsList, rows)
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
			hh := gtx.Dp(unit.Dp(38))
			sz := image.Pt(gtx.Constraints.Max.X, hh)
			gtx.Constraints = layout.Exact(sz)
			bg := color.NRGBA{}
			if clk.Hovered() {
				bg = a.ui.Surface2
			}
			if clk.Pressed() {
				bg = a.ui.Surface3
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(8))))
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, sz.X*32/100)
						return a.txt(filepathBase(root), 11.5, a.ui.Text, 500).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(12), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(34)))
						return a.txt(root, 10, a.ui.TextFaint, 400).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
					layout.Rigid(a.txt("打开", 10, a.ui.Accent, 500).Layout),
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
