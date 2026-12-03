package app

import (
	"image"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// settingsSmallAction is the compact secondary button used by settings rows.
func (a *App) settingsSmallAction(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		w := float32(14)
		for _, r := range label {
			if r < 0x2e80 {
				w += 6.2
			} else {
				w += 10.5
			}
		}
		dims := image.Pt(gtx.Dp(unit.Dp(w)), gtx.Dp(unit.Dp(24)))
		gtx.Constraints = layout.Exact(dims)
		bg := a.ui.Surface3
		col := a.ui.TextDim
		if clk.Hovered() {
			bg = a.ui.Surface2
			col = a.ui.Text
		}
		fillRRect(gtx, image.Rect(0, 0, dims.X, dims.Y), bg, float32(gtx.Dp(unit.Dp(5))))
		return layout.Center.Layout(gtx, a.txt(label, 10.5, col, 500).Layout)
	})
}

// pickTerminalShellAsync lets the user point the terminal at any shell
// executable (cmd.exe, PowerShell, Git Bash, a custom wrapper).
func (a *App) pickTerminalShellAsync() {
	go func() {
		path := pickExecutableNative(a.hwnd)
		if path == "" {
			return
		}
		a.post(func() {
			a.settings.TerminalShell = path
			a.persistSettings()
			if a.terminalPane != nil {
				a.terminalPane.Reload(path)
			}
			a.status = "终端 shell 已设为 " + shellDisplayName(path)
		})
	}()
}

// autoTerminalShell restores automatic detection (Git Bash when installed).
func (a *App) autoTerminalShell() {
	shell, label := detectDefaultShell()
	a.settings.TerminalShell = ""
	a.persistSettings()
	if a.terminalPane != nil {
		a.terminalPane.Reload(shell)
	}
	a.status = "终端 shell 自动检测：" + label
}
