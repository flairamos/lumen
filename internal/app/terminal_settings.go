package app

import (
	"image"
	"sync"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// availableShell is one shell the machine actually has, offered by the settings
// row so the user can switch with one click instead of typing a path.
type availableShell struct {
	path  string
	label string
}

// detectedShells returns the machine's shells once; the settings row renders
// every frame while open, and a handful of os.Stat calls per frame would be
// wasteful. Shells do not appear or disappear during a session in practice.
var detectedShellsCache struct {
	once   sync.Once
	shells []availableShell
}

func (a *App) detectedShells() []availableShell {
	detectedShellsCache.once.Do(func() {
		detectedShellsCache.shells = detectAvailableShells()
	})
	return detectedShellsCache.shells
}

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
			shell := normalizeTerminalShell(path)
			if shell == "" {
				a.status = "未识别的终端 shell：" + path
				return
			}
			a.settings.TerminalShell = shell
			a.persistSettings()
			a.reloadTerminals(shell)
			a.status = "终端 shell 已设为 " + shellDisplayName(shell)
		})
	}()
}

// openTerminalShellMenu anchors the "+" popover under the button. It lists the
// machine's detected shells so a new terminal can start in any of them without
// first changing the global default; "浏览…" keeps the native picker for custom
// wrappers and "自动检测" uses the automatic default.
func (a *App) openTerminalShellMenu(x, y int) {
	a.tabMenu = false
	a.gitMenu = false
	a.gitBranchMenu = false
	a.gitHeaderMenu = false
	a.gitHunkMenu = false
	a.gitStashMenu = false
	a.gitHistoryMenu = false
	if len(a.detectedShells()) == 0 {
		a.status = "未检测到常用 shell，可用「浏览…」手动选择"
	}
	a.termShellMenu = true
	a.termShellMenuX = x
	a.termShellMenuY = y
	a.termShellMenuAt = time.Now()
}

// termShellMenuEntries builds the "+" popover. Each entry captures its shell
// path now, so a later detection refresh cannot change what a click launches.
func (a *App) termShellMenuEntries() []contextMenuEntry {
	shells := a.detectedShells()
	entries := make([]contextMenuEntry, 0, len(shells)+2)
	for _, sh := range shells {
		sh := sh
		entries = append(entries, contextMenuEntry{
			id:    "terminal.new.shell." + sh.path,
			label: sh.label,
			run: func() {
				a.termShellMenu = false
				a.revealNewTerminal(a.newTerminalWithShell(sh.path))
			},
		})
	}
	entries = append(entries,
		contextMenuEntry{id: "terminal.new.browse", label: "浏览…", run: func() {
			a.termShellMenu = false
			a.newTerminalWithPickedShell()
		}},
		contextMenuEntry{id: "terminal.new.auto", label: "自动检测", run: func() {
			a.termShellMenu = false
			a.revealNewTerminal(a.newTerminal())
		}},
	)
	return entries
}

// revealNewTerminal shows a freshly created pane in the drawer.
func (a *App) revealNewTerminal(p *terminalPane) {
	if p == nil {
		return
	}
	a.showDrawer = true
	a.drawerTab = 2
	p.Focus()
}

// newTerminalWithPickedShell asks for an executable and then opens a terminal
// on it. The pane is created only after the pick returns, so it never starts in
// the previous shell first, and the global default stays untouched. A pick the
// validation refuses is reported instead of quietly opening the default shell.
func (a *App) newTerminalWithPickedShell() {
	go func() {
		path := pickExecutableNative(a.hwnd)
		if path == "" {
			return
		}
		a.post(func() {
			if normalizeTerminalShell(path) == "" {
				a.status = "未识别的终端 shell：" + path
				return
			}
			a.revealNewTerminal(a.newTerminalWithShell(path))
		})
	}()
}

// terminalShellMenuLayer paints the "+" popover above the drawer and dismisses
// it on an outside click. The backdrop only catches clicks; it does not dim.
func (a *App) terminalShellMenuLayer(gtx C) D {
	if !a.termShellMenu {
		return D{}
	}
	sz := gtx.Constraints.Max
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			// The press that opened the menu must not dismiss it in the same
			// gesture.
			if a.clkTermShellBackdrop.Clicked(gtx) && time.Since(a.termShellMenuAt) > 150*time.Millisecond {
				a.termShellMenu = false
			}
			return a.clkTermShellBackdrop.Layout(gtx, func(gtx C) D { return D{Size: sz} })
		}),
		layout.Stacked(func(gtx C) D {
			return a.contextMenuView(gtx, a.termShellMenuEntries(), a.termShellMenuX, a.termShellMenuY)
		}),
	)
}

// setTerminalShell switches the terminal to one of the detected shells. It is
// the one-click action behind the settings row's detected-shell buttons, so a
// user never has to browse for a path when PowerShell / Git Bash / cmd.exe is
// already on the machine. The path is validated like every other way of
// configuring a shell; a refused value is reported and never stored.
func (a *App) setTerminalShell(path string) {
	shell := normalizeTerminalShell(path)
	if shell == "" {
		a.status = "未识别的终端 shell：" + path
		return
	}
	a.settings.TerminalShell = shell
	a.persistSettings()
	a.reloadTerminals(shell)
	a.status = "终端 shell 已设为 " + shellDisplayName(shell)
}

// autoTerminalShell restores automatic detection (LUMEN_SHELL, then
// powershell.exe / pwsh.exe / Git Bash / cmd.exe). It goes through
// resolveTerminalShell, the same resolver a new pane uses, so LUMEN_SHELL is
// validated here exactly as it is everywhere else.
func (a *App) autoTerminalShell() {
	_, label := resolveTerminalShell("")
	a.settings.TerminalShell = ""
	a.persistSettings()
	a.reloadTerminals("")
	a.status = "终端 shell 自动检测：" + label
	if msg := invalidShellSetting(""); msg != "" {
		a.status += "（" + msg + "）"
	}
}
