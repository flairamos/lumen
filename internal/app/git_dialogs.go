package app

import (
	"image"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
)

// openGitPrompt asks for one line of text (branch name) and invokes fn on
// confirmation. It reuses the same overlay layer as the other modal cards so
// the backdrop and Esc handling stay consistent.
func (a *App) openGitPrompt(title, hint, initial string, fn func(string)) {
	a.closeAllOverlays()
	a.showGitPrompt = true
	a.gitPromptTitle = title
	a.gitPromptHint = hint
	a.gitPromptAction = fn
	a.gitPromptInput.SetText(initial)
	if initial != "" {
		a.gitPromptInput.SetCaret(len([]rune(initial)), len([]rune(initial)))
	}
	a.focusTag = &a.gitPromptInput
}

func (a *App) openGitConfirm(title, message string, danger bool, fn func()) {
	a.closeAllOverlays()
	a.showGitConfirm = true
	a.gitConfirmTitle = title
	a.gitConfirmMessage = message
	a.gitConfirmDanger = danger
	a.gitConfirmAction = fn
}

func (a *App) gitPromptOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(500)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(64))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10), Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt(a.gitPromptTitle, 11.5, a.ui.TextDim, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					hint := a.gitPromptHint
					if hint == "" {
						hint = "名称"
					}
					return a.textField(gtx, &a.gitPromptInput, hint, 30, 6)
				}),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, a.overlayAction("git.prompt.ok"), "↵", 14, a.ui.Accent, a.applyGitPrompt)
				}),
			)
		})
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) applyGitPrompt() {
	name := strings.TrimSpace(a.gitPromptInput.Text())
	if name == "" {
		a.status = "名称不能为空"
		return
	}
	fn := a.gitPromptAction
	a.showGitPrompt = false
	a.gitPromptAction = nil
	a.focusEditor()
	if fn != nil {
		fn(name)
	}
}

// handleGitPromptKeys lets Enter confirm the prompt before the focused editor
// consumes the key. Called from handleOverlayKeys.
func (a *App) handleGitPromptKeys(gtx C) bool {
	if !a.showGitPrompt {
		return false
	}
	filters := []event.Filter{key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return false
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			a.applyGitPrompt()
			return true
		}
	}
}

func (a *App) gitConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(500)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(160))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Top: unit.Dp(16), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt(a.gitConfirmTitle, 13.5, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					l := a.txt(a.gitConfirmMessage, 11.5, a.ui.TextDim, 400)
					l.MaxLines = 3
					return l.Layout(gtx)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "git.confirm.cancel", "取消", false, func() {
								a.showGitConfirm = false
								a.focusEditor()
							})
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "git.confirm.ok", "确认", a.gitConfirmDanger, func() {
								fn := a.gitConfirmAction
								a.showGitConfirm = false
								a.gitConfirmAction = nil
								a.focusEditor()
								if fn != nil {
									fn()
								}
							})
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
