package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"lumen/internal/dap"
	"lumen/internal/lsp"
)

// --- debug session wiring --------------------------------------------------

// startOrContinueDebug starts a Delve session for the active file's package,
// or resumes the current session.
func (a *App) startOrContinueDebug() {
	tab := a.activeTab()
	if a.debug == nil {
		return
	}
	if a.debug.Started() {
		snap := a.debug.Snapshot()
		if snap.Stopped {
			go func(thread int) {
				_ = a.debug.ContinueContext(context.Background(), thread)
			}(snap.ThreadID)
		}
		return
	}
	if tab == nil {
		a.status = "没有可调试的文件"
		return
	}
	dlv := a.settings.DlvPath
	dir := filepath.Dir(tab.Path)
	a.status = "启动调试 " + filepath.Base(dir)
	go func() {
		if err := a.debug.Start(dir, dlv); err != nil {
			a.status = "调试启动失败: " + err.Error()
		}
	}()
}

func (a *App) stopDebug() {
	if a.debug == nil || !a.debug.Started() {
		return
	}
	go func() { _ = a.debug.Stop() }()
	a.status = "调试已停止"
}

// debugToggleBreakpoint toggles a breakpoint at the active cursor line.
func (a *App) debugToggleBreakpoint() {
	tab := a.activeTab()
	if tab == nil || a.debug == nil {
		return
	}
	line := tab.CursorLine + 1
	on, err := a.debug.ToggleBreakpoint(tab.Path, line)
	if err != nil {
		a.status = err.Error()
		return
	}
	if on {
		a.status = fmt.Sprintf("断点 %s:%d", tab.Name(), line)
	} else {
		a.status = fmt.Sprintf("移除断点 %s:%d", tab.Name(), line)
	}
}

func (a *App) debugStep(fn func(int) error) {
	if a.debug == nil {
		return
	}
	snap := a.debug.Snapshot()
	go func(thread int) {
		if thread <= 0 {
			thread = 1
		}
		_ = fn(thread)
	}(snap.ThreadID)
}

// debugStatusText is shown in the status bar.
func (a *App) debugStatusText() string {
	if a.debug == nil || !a.debug.Started() {
		return ""
	}
	snap := a.debug.Snapshot()
	if snap.Stopped && len(snap.Frames) > 0 {
		fr := snap.Frames[0]
		name := fr.Name
		if name == "" {
			name = filepath.Base(fr.Source.Path)
		}
		return fmt.Sprintf("调试: %s · %s:%d", snap.Reason, name, fr.Line)
	}
	return "调试: " + snap.Status
}

// debugOverlayView is the debug drawer body: toolbar, call stack and variables.
func (a *App) debugOverlayView(gtx C) D {
	snap := a.debug.Snapshot()
	// Pull frames/scopes/variables once per stop event.
	if len(snap.Frames) == 0 {
		a.debugRefreshing = false
	}
	if snap.Stopped && len(snap.Frames) == 0 && snap.ThreadID > 0 && !a.debugRefreshing {
		a.debugRefreshing = true
		go func(thread int) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = a.debug.Refresh(ctx, thread)
		}(snap.ThreadID)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.debugToolbar(gtx, snap) }),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return a.debugCallStack(gtx, snap) }),
				layout.Rigid(func(gtx C) D {
					w := gtx.Dp(unit.Dp(1))
					fill := image.Pt(w, gtx.Constraints.Max.Y)
					paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Max: fill}.Op())
					return D{Size: fill}
				}),
				layout.Flexed(1, func(gtx C) D { return a.debugVariables(gtx, snap) }),
			)
		}),
	)
}

func (a *App) debugToolbar(gtx C, snap debugSnapshot) D {
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		button := func(id, label string, enabled bool, fn func()) layout.Widget {
			return func(gtx C) D {
				clk := a.overlayAction("debug." + id)
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) && enabled {
						fn()
					}
					col := a.ui.TextDim
					if !enabled {
						col = a.ui.TextFaint
					}
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, a.txt(label, 11.5, col, 500).Layout)
				})
			}
		}
		active := snap.Running
		stopped := snap.Stopped
		children := []layout.Widget{
			button("continue", "继续 F5", stopped || active, a.startOrContinueDebug),
			button("pause", "暂停", active, func() { a.debugStep(a.debug.Pause) }),
			button("over", "步过 F10", stopped, func() { a.debugStep(a.debug.Next) }),
			button("in", "步入 F11", stopped, func() { a.debugStep(a.debug.StepIn) }),
			button("out", "步出 ⇧F11", stopped, func() { a.debugStep(a.debug.StepOut) }),
			button("stop", "停止 ⇧F5", a.debug != nil && a.debug.Started(), a.stopDebug),
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			func() []layout.FlexChild {
				out := make([]layout.FlexChild, 0, len(children)*2+1)
				for i, c := range children {
					cc := c
					out = append(out, layout.Rigid(cc))
					if i < len(children)-1 {
						out = append(out, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }))
					}
				}
				out = append(out, layout.Flexed(1, flexFill))
				out = append(out, layout.Rigid(a.txt(debugTruncate(snap.Status, 48), 10.5, a.ui.TextFaint, 400).Layout))
				return out
			}()...,
		)
	})
}

func (a *App) debugCallStack(gtx C, snap debugSnapshot) D {
	if len(snap.Frames) == 0 {
		return layout.Center.Layout(gtx, a.txt("按 F5 启动调试 / F9 切换断点", 11.5, a.ui.TextFaint, 400).Layout)
	}
	return a.treeList.Layout(gtx, len(snap.Frames), func(gtx C, i int) D {
		fr := snap.Frames[i]
		clk := a.overlayAction(fmt.Sprintf("debug.frame.%d", fr.ID))
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				a.jumpToFrame(fr)
			}
			bg := color.NRGBA{}
			if i == 0 {
				bg = a.ui.AccentSoft
			} else if clk.Hovered() {
				bg = a.ui.Surface3
			}
			sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(26)))
			gtx.Constraints = layout.Exact(sz)
			fillRRect(gtx, image.Rect(2, 0, sz.X-2, sz.Y), bg, float32(gtx.Dp(unit.Dp(6))))
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = sz.Y
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(fr.Name, 11.5, a.ui.TextDim, 400).Layout),
					layout.Flexed(1, flexFill),
					layout.Rigid(a.txt(fmt.Sprintf("%s:%d", filepath.Base(fr.Source.Path), fr.Line), 10.5, a.ui.TextFaint, 400).Layout),
				)
			})
		})
	})
}

func (a *App) debugVariables(gtx C, snap debugSnapshot) D {
	if len(snap.Scopes) == 0 {
		return layout.Center.Layout(gtx, a.txt("停止后显示变量", 11.5, a.ui.TextFaint, 400).Layout)
	}
	rows := make([]layout.Widget, 0, 64)
	for _, scope := range snap.Scopes {
		scope := scope
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(2)}.Layout(gtx,
				a.txt(scope.Name, 10.5, a.ui.TextFaint, 600).Layout)
		})
		for _, v := range snap.Variables[scope.VariablesReference] {
			v := v
			rows = append(rows, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.mono(v.Name, 11.5, a.ui.TextDim).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							return a.mono(debugTruncate(v.Value, 60), 11.5, a.ui.Accent).Layout(gtx)
						}),
					)
				})
			})
		}
	}
	return a.treeList.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
}

func debugTruncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var _ = strings.TrimSpace
var _ = dap.StackFrame{}

// jumpToFrame opens a stack frame source and places the caret on its line.
func (a *App) jumpToFrame(fr dap.StackFrame) {
	if fr.Source.Path == "" || fr.Line <= 0 {
		return
	}
	tab := a.openFile(fr.Source.Path)
	if tab == nil {
		return
	}
	off := lspPositionToRuneOffset(tab.Editor.Text(), lsp.Position{Line: int(fr.Line) - 1, Character: int(fr.Column) - 1})
	if off < 0 {
		off = 0
	}
	tab.Editor.SetCaret(off, off)
}
