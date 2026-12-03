package app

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
	if !isGoSource(tab.Path) {
		a.status = "调试仅支持 Go 文件"
		return
	}
	// Delve compiles from disk; never launch a stale build because another
	// dirty file in the package was not saved.
	if !a.saveBeforeGoTool() {
		return
	}
	a.debugExpanded = nil
	a.debugWatchVals = nil
	a.debugEvalResult = ""
	a.debugEvalErr = ""
	dlv := a.toolPath("dlv")
	dir := filepath.Dir(tab.Path)
	a.debug.SetLaunchOptions(a.settings.DebugArgs, a.settings.DebugEnv)
	a.status = "启动调试 " + filepath.Base(dir)
	go func() {
		err := a.debug.Start(dir, dlv)
		if err != nil {
			a.post(func() { a.status = "调试启动失败: " + err.Error() })
		}
	}()
}

func (a *App) stopDebug() {
	if a.debug == nil || !a.debug.Started() {
		return
	}
	go func() { _ = a.debug.Stop() }()
	a.debugExpanded = nil
	a.debugWatchVals = nil
	a.debugEvalResult = ""
	a.debugEvalErr = ""
	a.status = "调试已停止"
}

// debugToggleBreakpoint toggles a breakpoint at the active cursor line.
// Tab.CursorLine is a display row, so folded documents must translate it to the
// source line the debugger uses. ToggleBreakpoint updates the local set and
// syncs the adapter in the background, so this stays safe on the frame
// goroutine (F9).
func (a *App) debugToggleBreakpoint() {
	tab := a.activeTab()
	if tab == nil || a.debug == nil {
		return
	}
	if !isGoSource(tab.Path) {
		a.status = "断点仅支持 Go 文件"
		return
	}
	line := sourceLineOf(tab, tab.CursorLine) + 1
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
	if a.debug == nil {
		return ""
	}
	// The status bar is laid out every frame, even while the debug drawer is
	// closed, so it is the refresh pump that makes the stack (and therefore the
	// gutter stop marker) available without opening the panel first. The
	// controller ignores the call while not stopped.
	a.debug.RequestRefresh()
	if !a.debug.Started() {
		return ""
	}
	snap := a.debug.Snapshot()
	if snap.Stopped && len(snap.Frames) > 0 {
		fr := snap.Frames[0]
		if snap.SelectedFrame >= 0 && snap.SelectedFrame < len(snap.Frames) {
			fr = snap.Frames[snap.SelectedFrame]
		}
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
	if a.debug == nil {
		return layout.Center.Layout(gtx, a.txt("调试器不可用", 11.5, a.ui.TextFaint, 400).Layout)
	}
	snap := a.debug.Snapshot()
	// The controller owns refresh scheduling: it starts at most one background
	// refresh per stop generation, remembers the requested generation/thread
	// and retries failed stops with backoff instead of once per frame.
	a.debug.RequestRefresh()

	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return a.debugToolbar(gtx, snap) }),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
	}
	if notice := debugBreakpointNoticeText(snap); notice != "" {
		children = append(children, layout.Rigid(func(gtx C) D { return a.debugBreakpointNotice(gtx, notice) }))
	}
	children = append(children, layout.Flexed(1, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return a.debugPane(gtx, "调用栈", func(gtx C) D { return a.debugCallStack(gtx, snap) })
			}),
			layout.Rigid(func(gtx C) D {
				w := gtx.Dp(unit.Dp(1))
				fill := image.Pt(w, gtx.Constraints.Max.Y)
				paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Max: fill}.Op())
				return D{Size: fill}
			}),
			layout.Flexed(1, func(gtx C) D {
				return a.debugPane(gtx, "变量", func(gtx C) D { return a.debugVariables(gtx, snap) })
			}),
		)
	}))
	children = append(children, layout.Rigid(func(gtx C) D { return a.debugEvalBar(gtx, snap) }))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// debugPane adds a titled header to one half of the debug drawer. Without it
// the empty drawer was two unexplained columns of centered grey text.
func (a *App) debugPane(gtx C, title string, body layout.Widget) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx,
				a.txt(title, 10, a.ui.TextFaint, 600).Layout)
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, body),
	)
}

// debugBreakpointNotice renders the adapter's breakpoint warnings. They used
// to be dropped, which left the user with a breakpoint that silently never
// fired.
func (a *App) debugBreakpointNotice(gtx C, notice string) D {
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
		a.txt("⚠ "+debugTruncate(notice, 96), 10.5, a.ui.Warn, 500).Layout)
}

// debugBreakpointNoticeText builds one truncated line from
// Snapshot.BreakpointIssues.
func debugBreakpointNoticeText(snap debugSnapshot) string {
	if len(snap.BreakpointIssues) == 0 {
		return ""
	}
	parts := make([]string, 0, len(snap.BreakpointIssues)+1)
	for i, issue := range snap.BreakpointIssues {
		if i == 2 {
			parts = append(parts, "…")
			break
		}
		if issue.Path == "" {
			parts = append(parts, issue.Message)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s:%d %s", filepath.Base(issue.Path), issue.Line, issue.Message))
	}
	return strings.Join(parts, " · ")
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
		stopped := snap.Stopped
		running := snap.Running
		// F5 starts a session when none exists, resumes a stopped one, and is
		// a no-op while running or after the debuggee exited. The old code
		// enabled it whenever the target was running and did nothing.
		continueLabel := "继续 F5"
		if !snap.Started && !stopped {
			continueLabel = "启动 F5"
		}
		canContinue := stopped || (!snap.Started && !running)
		children := []layout.Widget{
			button("continue", continueLabel, canContinue, a.startOrContinueDebug),
			button("pause", "暂停", running, func() { a.debugStep(a.debug.Pause) }),
			button("over", "步过 F10", stopped, func() { a.debugStep(a.debug.Next) }),
			button("in", "步入 F11", stopped, func() { a.debugStep(a.debug.StepIn) }),
			button("out", "步出 ⇧F11", stopped, func() { a.debugStep(a.debug.StepOut) }),
			button("stop", "停止 ⇧F5", snap.Started, a.stopDebug),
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

// debugCallStackEmptyText explains why the pane has no rows. The panel used to
// always claim "按 F5 启动调试" even while the target was running or had exited.
func debugCallStackEmptyText(snap debugSnapshot) string {
	switch {
	case snap.Exited:
		return "调试目标已退出"
	case snap.Running:
		return "运行中，暂停后显示调用栈"
	case snap.Stopped && snap.RefreshError != "":
		return "调用栈获取失败，稍后自动重试"
	case snap.Stopped && !snap.RefreshDone:
		return "正在获取调用栈…"
	case snap.Stopped:
		return "没有可显示的调用栈"
	case !snap.Started:
		return "按 F5 启动调试 / F9 切换断点"
	default:
		return "没有可显示的调用栈"
	}
}

func (a *App) debugCallStack(gtx C, snap debugSnapshot) D {
	if len(snap.Frames) == 0 {
		return layout.Center.Layout(gtx, a.txt(debugCallStackEmptyText(snap), 11.5, a.ui.TextFaint, 400).Layout)
	}
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return a.debugFrameList.Layout(gtx, len(snap.Frames), func(gtx C, i int) D {
				fr := snap.Frames[i]
				// The action key includes the index because frame ids can repeat in
				// synthetic stacks (and can be 0 in tests).
				clk := a.overlayAction(fmt.Sprintf("debug.frame.%d.%d", fr.ID, i))
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						// Selecting fetches the scopes of this frame (not always
						// frames[0]), then the editor jumps to its source line.
						a.debug.SelectFrame(i)
						a.jumpToFrame(fr)
					}
					bg := color.NRGBA{}
					if i == snap.SelectedFrame {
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
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, &a.debugFrameList, len(snap.Frames), gtx.Dp(unit.Dp(26)))
		}),
	)
}

// debugVariablesEmptyText explains the variables pane state.
func debugVariablesEmptyText(snap debugSnapshot) string {
	switch {
	case snap.RefreshError != "":
		return "变量获取失败: " + debugTruncate(snap.RefreshError, 60) + "（稍后自动重试）"
	case snap.Exited:
		return "调试目标已退出"
	case snap.Running:
		return "运行中，暂停后显示变量"
	case snap.Stopped && !snap.RefreshDone:
		return "正在获取变量…"
	case snap.Stopped:
		return "没有可显示的变量"
	case !snap.Started:
		return "停止后显示变量"
	default:
		return "停止后显示变量"
	}
}

func (a *App) debugVariables(gtx C, snap debugSnapshot) D {
	if len(snap.Scopes) == 0 && len(a.debugWatches) == 0 {
		return layout.Center.Layout(gtx, a.txt(debugVariablesEmptyText(snap), 11.5, a.ui.TextFaint, 400).Layout)
	}
	rows := make([]layout.Widget, 0, 64)
	if len(a.debugWatches) > 0 {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(2)}.Layout(gtx,
				a.txt("监视", 10.5, a.ui.TextFaint, 600).Layout)
		})
		for _, expr := range a.debugWatches {
			expr := expr
			rows = append(rows, func(gtx C) D {
				clk := a.overlayAction("debug.watch." + expr)
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						a.removeDebugWatch(expr)
					}
					h := gtx.Dp(unit.Dp(21))
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
					if clk.Hovered() {
						fillMax(gtx, a.ui.Surface3)
					}
					value := a.debugWatchVals[expr]
					if value == "" {
						value = "…"
					}
					return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.Y = h
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(a.mono(expr, 11.5, a.ui.TextDim).Layout),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
							layout.Flexed(1, func(gtx C) D {
								return a.mono(debugTruncate(value, 60), 11.5, a.ui.Accent).Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D {
								if !clk.Hovered() {
									return D{}
								}
								return layout.Inset{Left: unit.Dp(4)}.Layout(gtx,
									a.txt("×", 11, a.ui.TextFaint, 500).Layout)
							}),
						)
					})
				})
			})
		}
	}
	if snap.RefreshError != "" {
		// Partial failures still show the scopes that were fetched; keep the
		// adapter's error visible instead of silently dropping it.
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8), Top: unit.Dp(4), Bottom: unit.Dp(2)}.Layout(gtx,
				a.txt("⚠ "+debugTruncate(snap.RefreshError, 70), 10, a.ui.Warn, 400).Layout)
		})
	}
	if a.debugExpanded == nil {
		a.debugExpanded = map[int]bool{}
	}
	for _, scope := range snap.Scopes {
		scope := scope
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(2)}.Layout(gtx,
				a.txt(scope.Name, 10.5, a.ui.TextFaint, 600).Layout)
		})
		vars := snap.Variables[scope.VariablesReference]
		for i, v := range vars {
			v := v
			idx := i
			ref := scope.VariablesReference
			rows = append(rows, func(gtx C) D {
				return a.debugVariableRow(gtx, snap, ref, idx, v, 0)
			})
			if v.VariablesReference != 0 && a.debugExpanded[v.VariablesReference] {
				rows = a.appendDebugChildren(rows, snap, v.VariablesReference, 1)
			}
		}
	}
	// A separate list keeps the variables scroll offset independent from the
	// call stack (both panes used to share a.treeList).
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return a.debugVarList.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, &a.debugVarList, len(rows), gtx.Dp(unit.Dp(22)))
		}),
	)
}

// appendDebugChildren recursively appends expanded variable rows. Depth is
// capped so a self-referential pointer graph cannot hang a frame.
func (a *App) appendDebugChildren(rows []layout.Widget, snap debugSnapshot, ref int, depth int) []layout.Widget {
	if depth > 6 {
		return rows
	}
	vars := snap.Variables[ref]
	for i, v := range vars {
		v := v
		idx := i
		parent := ref
		d := depth
		rows = append(rows, func(gtx C) D {
			return a.debugVariableRow(gtx, snap, parent, idx, v, d)
		})
		if v.VariablesReference != 0 && a.debugExpanded[v.VariablesReference] {
			rows = a.appendDebugChildren(rows, snap, v.VariablesReference, depth+1)
		}
	}
	return rows
}

func (a *App) debugVariableRow(gtx C, snap debugSnapshot, parentRef, idx int, v dap.Variable, depth int) D {
	clk := a.overlayAction(fmt.Sprintf("debug.var.%d.%d.%d", parentRef, idx, v.VariablesReference))
	expandable := v.VariablesReference != 0
	expanded := expandable && a.debugExpanded[v.VariablesReference]
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && expandable {
			if expanded {
				delete(a.debugExpanded, v.VariablesReference)
			} else {
				a.debugExpanded[v.VariablesReference] = true
				ref := v.VariablesReference
				go func() {
					if _, err := a.debug.Variables(ref); err != nil {
						a.post(func() { a.status = "展开变量失败: " + err.Error() })
					}
					a.invalidateWindow()
				}()
			}
		}
		indent := depth * 14
		gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(21))
		layout.Inset{Left: unit.Dp(float32(12 + indent)), Right: unit.Dp(8), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if !expandable {
						return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)}
					}
					d := gtx.Dp(unit.Dp(9))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					if expanded {
						a.drawChevron(gtx, image.Pt(d, d), a.ui.TextFaint)
					} else {
						a.drawChevronRight(gtx, image.Pt(d, d), a.ui.TextFaint)
					}
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					l := a.mono(v.Name, 11.5, a.ui.TextDim)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					return a.mono(debugTruncate(v.Value, 60), 11.5, a.ui.Accent).Layout(gtx)
				}),
			)
		})
		if clk.Hovered() {
			fillMax(gtx, withAlpha(a.ui.Surface3, 90))
		}
		return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(21)))}
	})
}

// --- fold-aware coordinate helpers ----------------------------------------

// debugSourceLine maps a 0-based display row of the (possibly folded) editor
// buffer to the 0-based source line the debugger reports. Without folds the
// value is unchanged; the debugger never sees folded line numbers.
func (t *Tab) debugSourceLine(displayLine int) int {
	if t == nil {
		return displayLine
	}
	return t.displayOrigin(displayLine)
}

// debugDisplayLine maps a 0-based source line to the visible display row used
// by the gutter and the editor caret. A source line hidden inside a fold maps
// to the fold's first visible row, which is where the stopped marker belongs.
func (t *Tab) debugDisplayLine(sourceLine int) int {
	if t == nil || len(t.FoldOrigLines) == 0 {
		return sourceLine
	}
	if sourceLine <= 0 {
		return 0
	}
	best := 0
	for display, orig := range t.FoldOrigLines {
		if orig == sourceLine {
			return display
		}
		if orig < sourceLine {
			best = display
			continue
		}
		break
	}
	return best
}

// jumpToFrame opens a stack frame source and places the caret on its line.
func (a *App) jumpToFrame(fr dap.StackFrame) {
	if fr.Source.Path == "" || fr.Line <= 0 {
		return
	}
	tab := a.openFile(fr.Source.Path)
	if tab == nil {
		return
	}
	// Delve reports column 0 when it does not know the column. Converting it
	// straight to an LSP position produced Character -1 and an offset of -1,
	// which clamped to 0 and made every frame click jump to the file start.
	col := int(fr.Column)
	if col < 1 {
		col = 1
	}
	text := tab.Editor.Text()
	displayLine := displayLineOf(tab, int(fr.Line)-1)
	if displayLine < 0 {
		displayLine = 0
	}
	// Source and binary can disagree (stale build, generated code); clamp to
	// the last real line instead of failing back to the file start.
	if last := strings.Count(text, "\n"); displayLine > last {
		displayLine = last
	}
	off := lspPositionToRuneOffset(text, lsp.Position{Line: displayLine, Character: col - 1})
	if off < 0 {
		return
	}
	tab.Editor.SetCaret(off, off)
}

// debugEvalBar is the expression evaluator at the bottom of the debug drawer.
// Delve already supports evaluate; without an input the capability was dead
// code and users had to inspect every variable by expanding it.
func (a *App) debugEvalBar(gtx C, snap debugSnapshot) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(28))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.txt("表达式", 10.5, a.ui.TextFaint, 600).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						if !snap.Stopped {
							return layout.Inset{Left: unit.Dp(2)}.Layout(gtx,
								a.txt("暂停后可求值（F9 断点 / F5 继续）", 10.5, a.ui.TextFaint, 400).Layout)
						}
						return a.textField(gtx, &a.debugEvalInput, "输入表达式后按 Enter 求值，例如 x + 1", 28, 6)
					}),
					layout.Rigid(func(gtx C) D {
						if !snap.Stopped {
							return D{}
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
							return a.settingsSmallAction(gtx, "debug.eval.run", "求值", a.evaluateDebugExpression)
						})
					}),
					layout.Rigid(func(gtx C) D {
						if !snap.Stopped {
							return D{}
						}
						return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
							return a.settingsSmallAction(gtx, "debug.eval.watch", "监视", a.addDebugWatch)
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if a.debugEvalResult == "" && a.debugEvalErr == "" {
				return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			text, col := a.debugEvalResult, a.ui.TextDim
			if a.debugEvalErr != "" {
				text, col = a.debugEvalErr, a.ui.Err
			}
			return layout.Inset{Left: unit.Dp(54), Right: unit.Dp(10), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				l := a.mono(text, 10.5, col)
				l.MaxLines = 2
				return l.Layout(gtx)
			})
		}),
	)
}

// evaluateDebugExpression evaluates the input against the selected frame.
func (a *App) evaluateDebugExpression() {
	if a.debug == nil {
		return
	}
	expr := strings.TrimSpace(a.debugEvalInput.Text())
	if expr == "" {
		return
	}
	snap := a.debug.Snapshot()
	if !snap.Stopped {
		a.debugEvalErr = "当前未暂停，无法求值"
		return
	}
	frameID := 0
	if snap.SelectedFrame >= 0 && snap.SelectedFrame < len(snap.Frames) {
		frameID = snap.Frames[snap.SelectedFrame].ID
	}
	a.debugEvalErr = ""
	a.debugEvalResult = "求值中…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), debugRequestTimeout)
		defer cancel()
		v, err := a.debug.EvaluateContext(ctx, expr, frameID)
		a.post(func() {
			if err != nil {
				a.debugEvalResult = ""
				a.debugEvalErr = err.Error()
				return
			}
			if v == nil {
				a.debugEvalResult = "（无结果）"
				return
			}
			a.debugEvalErr = ""
			a.debugEvalResult = v.Name + " = " + v.Value
			if v.Type != "" {
				a.debugEvalResult += "  (" + v.Type + ")"
			}
		})
	}()
}

// openBreakpointCondition prompts for a condition on the current line's
// breakpoint. Delve evaluates the expression on every hit and only stops when
// it is true, which is the missing companion to plain F9 breakpoints.
func (a *App) openBreakpointCondition() {
	tab := a.requireGoTab("条件断点")
	if tab == nil || a.debug == nil {
		return
	}
	line := sourceLineOf(tab, tab.CursorLine)
	path := tab.Path
	lineNo := line + 1
	initial := a.debug.BreakpointCondition(path, lineNo)
	title := fmt.Sprintf("断点条件 · %s:%d", tab.Name(), lineNo)
	a.openGitPrompt(title, "例如 i == 10", initial, func(condition string) {
		condition = strings.TrimSpace(condition)
		if _, err := a.debug.SetBreakpointCondition(path, lineNo, condition); err != nil {
			a.status = "设置断点条件失败: " + err.Error()
			return
		}
		if condition == "" {
			a.status = fmt.Sprintf("已清除 %s:%d 的断点条件", tab.Name(), lineNo)
		} else {
			a.status = fmt.Sprintf("断点条件 %s:%d: %s", tab.Name(), lineNo, condition)
		}
	})
}

// addDebugWatch adds the expression currently in the evaluate box to the watch
// list and evaluates it. The list is re-evaluated on every stop event.
func (a *App) addDebugWatch() {
	expr := strings.TrimSpace(a.debugEvalInput.Text())
	if expr == "" {
		a.status = "请先在表达式框输入内容"
		return
	}
	for _, existing := range a.debugWatches {
		if existing == expr {
			a.refreshDebugWatches()
			return
		}
	}
	a.debugWatches = append(a.debugWatches, expr)
	a.refreshDebugWatches()
	a.status = "已添加监视: " + expr
}

func (a *App) removeDebugWatch(expr string) {
	for i, existing := range a.debugWatches {
		if existing == expr {
			a.debugWatches = append(a.debugWatches[:i], a.debugWatches[i+1:]...)
			delete(a.debugWatchVals, expr)
			return
		}
	}
}

// refreshDebugWatches evaluates every watch against the selected frame. It is
// called on each stop and after adding a watch; the generation check drops
// results that arrive after a new run/stop.
func (a *App) refreshDebugWatches() {
	if a.debug == nil || len(a.debugWatches) == 0 {
		return
	}
	snap := a.debug.Snapshot()
	if !snap.Stopped {
		return
	}
	frameID := 0
	if snap.SelectedFrame >= 0 && snap.SelectedFrame < len(snap.Frames) {
		frameID = snap.Frames[snap.SelectedFrame].ID
	}
	watches := append([]string(nil), a.debugWatches...)
	a.debugWatchSeq++
	seq := a.debugWatchSeq
	go func() {
		values := make(map[string]string, len(watches))
		for _, expr := range watches {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			v, err := a.debug.EvaluateContext(ctx, expr, frameID)
			cancel()
			if err != nil {
				values[expr] = "<" + debugTruncate(err.Error(), 80) + ">"
				continue
			}
			if v == nil || v.Value == "" {
				values[expr] = "<无值>"
				continue
			}
			value := v.Value
			if v.Type != "" {
				value += "  (" + v.Type + ")"
			}
			values[expr] = value
		}
		a.post(func() {
			if seq != a.debugWatchSeq {
				return
			}
			a.debugWatchVals = values
		})
	}()
}

// startDebugTest starts Delve in test mode for the active Go file's package.
// This is the daily "debug this failing test" entry point; the package root is
// resolved to the module root so relative testdata paths keep working.
func (a *App) startDebugTest() {
	tab := a.activeTab()
	if a.debug == nil {
		return
	}
	if a.debug.Started() {
		a.status = "调试已启动，请先停止当前会话"
		return
	}
	if tab == nil || !isGoSource(tab.Path) {
		a.status = "请先打开一个 Go 文件"
		return
	}
	if !a.saveBeforeGoTool() {
		return
	}
	a.debugExpanded = nil
	a.debugWatchVals = nil
	a.debugEvalResult = ""
	a.debugEvalErr = ""
	dlv := a.toolPath("dlv")
	dir := filepath.Dir(tab.Path)
	a.debug.SetLaunchOptions(a.settings.DebugArgs, a.settings.DebugEnv)
	a.status = "启动测试调试 " + filepath.Base(dir)
	go func() {
		err := a.debug.StartTest(dir, dlv)
		if err != nil {
			a.post(func() { a.status = "测试调试启动失败: " + err.Error() })
		}
	}()
}
