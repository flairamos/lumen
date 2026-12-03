package app

import (
	"image"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// newTerminal creates another shell pane and makes it active. Multiple panes
// are what make a real Go workflow possible: a `go run` server can keep the
// first terminal busy while tests/builds use the second.
func (a *App) newTerminal() *terminalPane {
	p := newTerminalPane(a)
	if p == nil {
		return nil
	}
	p.SetCwd(a.root)
	a.terminals = append(a.terminals, p)
	a.terminalIdx = len(a.terminals) - 1
	a.terminalPane = p
	return p
}

func (a *App) selectTerminal(idx int) {
	if idx < 0 || idx >= len(a.terminals) {
		return
	}
	a.terminalIdx = idx
	a.terminalPane = a.terminals[idx]
	a.showDrawer = true
	a.drawerTab = 2
	a.terminalPane.Focus()
}

func (a *App) closeTerminal(idx int) {
	if idx < 0 || idx >= len(a.terminals) || len(a.terminals) <= 1 {
		return
	}
	p := a.terminals[idx]
	p.Close()
	a.terminals = append(a.terminals[:idx], a.terminals[idx+1:]...)
	if a.terminalIdx >= len(a.terminals) {
		a.terminalIdx = len(a.terminals) - 1
	}
	a.terminalPane = a.terminals[a.terminalIdx]
}

// runnableTerminal returns the active pane, adding one when the current pane is
// busy. Starting a test should not require stopping the server the user is
// debugging.
func (a *App) runnableTerminal() *terminalPane {
	if len(a.terminals) == 0 {
		if a.terminalPane != nil {
			a.terminals = append(a.terminals, a.terminalPane)
		} else if p := a.newTerminal(); p != nil {
			return p
		}
	}
	if a.terminalPane == nil || a.terminalPane.Busy() {
		if p := a.newTerminal(); p != nil {
			return p
		}
	}
	return a.terminalPane
}

func (a *App) closeAllTerminals() {
	for _, p := range a.terminals {
		if p != nil {
			p.Close()
		}
	}
	a.terminals = nil
	a.terminalPane = nil
}

func (a *App) reloadTerminals(shell string) {
	for _, p := range a.terminals {
		if p != nil {
			p.Reload(shell)
		}
	}
}

func (a *App) terminalsSetCwd(dir string) {
	for _, p := range a.terminals {
		if p != nil {
			p.SetCwd(dir)
		}
	}
}

// terminalTabsBar is the compact pane switcher above the terminal screen.
func (a *App) terminalTabsBar(gtx C) D {
	h := gtx.Dp(unit.Dp(27))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	children := make([]layout.FlexChild, 0, len(a.terminals)*2+4)
	for i, p := range a.terminals {
		idx := i
		p := p
		active := idx == a.terminalIdx
		children = append(children, layout.Rigid(func(gtx C) D {
			clk := a.overlayAction("terminal.tab." + itoa(idx))
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					a.selectTerminal(idx)
				}
				bg := a.ui.Surface3
				col := a.ui.TextFaint
				if active {
					bg = a.ui.Bg
					col = a.ui.Text
				} else if clk.Hovered() {
					bg = a.ui.Surface3
				}
				label := "终端 " + itoa(idx+1)
				if p.Running() || p.Busy() {
					label += " •"
				}
				if !p.Running() && !p.Busy() {
					label += " ✓"
				}
				w := gtx.Dp(unit.Dp(74))
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				fillRRect(gtx, image.Rect(2, 2, w-2, h), bg, float32(gtx.Dp(unit.Dp(5))))
				return layout.Center.Layout(gtx, a.txt(label, 10, col, 500).Layout)
			})
		}))
		if len(a.terminals) > 1 {
			children = append(children, layout.Rigid(func(gtx C) D {
				clk := a.overlayAction("terminal.close." + itoa(idx))
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						a.closeTerminal(idx)
					}
					w := gtx.Dp(unit.Dp(18))
					gtx.Constraints = layout.Exact(image.Pt(w, h))
					col := a.ui.TextFaint
					if clk.Hovered() {
						col = a.ui.Text
					}
					return layout.Center.Layout(gtx, a.txt("×", 11, col, 400).Layout)
				})
			}))
		}
	}
	children = append(children,
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
		layout.Rigid(func(gtx C) D {
			clk := a.overlayAction("terminal.new")
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					a.newTerminal()
					a.showDrawer = true
					a.drawerTab = 2
					a.terminalPane.Focus()
				}
				w := gtx.Dp(unit.Dp(24))
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				if clk.Hovered() {
					fillRRect(gtx, image.Rect(2, 2, w-2, h), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
				}
				return layout.Center.Layout(gtx, a.txt("+", 13, a.ui.TextFaint, 500).Layout)
			})
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, h)} }),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}
