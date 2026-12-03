package app

import (
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

const toastDuration = 2600 * time.Millisecond

// tickFeedback mirrors status-message changes into a transient toast. The
// status bar keeps the text; the toast makes actions such as save/format/install
// visible even when the user is looking at the editor instead of the footer.
func (a *App) tickFeedback(gtx C) {
	if a.status == a.toastText {
		return
	}
	a.toastText = a.status
	a.toastAt = gtx.Now
	if a.status != "" {
		time.AfterFunc(toastDuration+200*time.Millisecond, a.invalidateWindow)
	}
}

// toastLayer draws the transient feedback pill above the status bar. It takes
// no input, so it never steals clicks from the editor or open overlays.
func (a *App) toastLayer(gtx C) D {
	if a.toastText == "" || a.toastAt.IsZero() {
		return D{}
	}
	age := gtx.Now.Sub(a.toastAt)
	if age < 0 || age > toastDuration {
		return D{}
	}
	alpha := 255
	const fadeIn, fadeOut = 140 * time.Millisecond, 380 * time.Millisecond
	if age < fadeIn {
		alpha = int(float64(alpha) * float64(age) / float64(fadeIn))
	} else if remain := toastDuration - age; remain < fadeOut {
		alpha = int(float64(alpha) * float64(remain) / float64(fadeOut))
	}
	if alpha <= 0 {
		return D{}
	}
	// Animate only while fading; a solid toast costs nothing to keep on screen.
	if age < fadeIn || toastDuration-age < fadeOut {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}
	msg := a.toastText
	if r := []rune(msg); len(r) > 84 {
		msg = string(r[:84]) + "…"
	}
	maxTextW := max(gtx.Dp(unit.Dp(120)), gtx.Constraints.Max.X*40/100)
	measure := gtx
	measure.Constraints.Max.X = maxTextW
	measure.Constraints.Min.X = 0
	macro := op.Record(gtx.Ops)
	dims := a.txt(msg, 11.5, withAlpha(a.ui.Text, uint8(alpha)), 500).Layout(measure)
	call := macro.Stop()

	padX, h := gtx.Dp(unit.Dp(14)), gtx.Dp(unit.Dp(32))
	sz := image.Pt(min(dims.Size.X+padX*2, maxTextW+padX*2), h)
	// Keep feedback out of the editor and bottom-panel content: notifications
	// dock under the title bar at the right edge instead of covering the save
	// buttons or the line being edited.
	// Dock inside the editor column: when the sidebar is open a right-edge
	// toast would cover the search box and explorer controls.
	left := gtx.Dp(unit.Dp(48))
	if a.showSidebar {
		left += gtx.Dp(unit.Dp(float32(a.settings.SidebarWidth)))
	}
	x := gtx.Constraints.Max.X - sz.X - gtx.Dp(unit.Dp(16))
	if x < left+gtx.Dp(unit.Dp(12)) {
		x = left + gtx.Dp(unit.Dp(12))
	}
	y := gtx.Dp(unit.Dp(44)) + gtx.Dp(unit.Dp(10))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer off.Pop()
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), withAlpha(a.ui.Surface3, uint8(min(alpha, 246))), float32(gtx.Dp(unit.Dp(9))))
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), withAlpha(a.ui.Accent, uint8(min(alpha, 120))), float32(gtx.Dp(unit.Dp(9))))
	fillRRect(gtx, image.Rect(0, 0, gtx.Dp(unit.Dp(3)), sz.Y), withAlpha(a.ui.Accent, uint8(alpha)), float32(gtx.Dp(unit.Dp(2))))
	textY := (sz.Y - dims.Size.Y) / 2
	typeOff := op.Offset(image.Pt(padX, textY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	typeOff.Pop()
	return D{Size: sz}
}

// busyLabel names the long-running operation currently in flight, or "" when
// the UI is idle. It is intentionally short: the status bar has a narrow slot.
func (a *App) busyLabel() string {
	switch {
	case a.toolInstalling != "":
		return "安装 " + a.toolInstalling
	case a.toolChecking:
		return "检测开发工具"
	case a.qualityRunning:
		return "质量检测"
	case a.searchPending && strings.TrimSpace(a.searchQuery) != "":
		return "搜索"
	case a.gitIsBusy():
		return "Git 操作"
	case a.gitIsLoading():
		return "读取 Git"
	case a.lsp != nil && a.lsp.Starting():
		return "gopls 启动"
	}
	return ""
}

// busyChip is the animated status-bar indicator for background work.
func (a *App) busyChip(gtx C) D {
	label := a.busyLabel()
	if label == "" {
		return D{Size: image.Pt(0, 0)}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	phase := (gtx.Now.UnixMilli() / 350) % 4
	text := label + strings.Repeat("·", int(phase))
	return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
		padX, padY := gtx.Dp(unit.Dp(8)), gtx.Dp(unit.Dp(2))
		macro := op.Record(gtx.Ops)
		dims := a.txt(text, 10.5, a.ui.Accent, 500).Layout(gtx)
		call := macro.Stop()
		sz := image.Pt(dims.Size.X+2*padX+gtx.Dp(unit.Dp(10)), dims.Size.Y+2*padY)
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), withAlpha(a.ui.Accent, 22), float32(sz.Y)/2)
		d := gtx.Dp(unit.Dp(5))
		dy := (sz.Y - d) / 2
		pulse := int(150 + 80*((gtx.Now.UnixMilli()/350)%2))
		fillEllipsePx(gtx, float32(padX+d/2), float32(dy+d/2), float32(d)/2, float32(d)/2, withAlpha(a.ui.Accent, uint8(pulse)))
		off := op.Offset(image.Pt(padX+gtx.Dp(unit.Dp(10)), (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// statusProgressLine paints the thin animated accent line at the top of the
// status bar while a task is running.
func (a *App) statusProgressLine(gtx C, width int) {
	if a.busyLabel() == "" {
		return
	}
	phase := float64((gtx.Now.UnixMilli()/30)%100) / 100
	alpha := 70 + int(70*(0.5+0.5*math.Sin(2*math.Pi*phase)))
	fillRectPx(gtx, image.Rect(0, 0, width, gtx.Dp(unit.Dp(2))), withAlpha(a.ui.Accent, uint8(alpha)))
	segW := width / 5
	x := int(float64(width-segW) * phase)
	fillRectPx(gtx, image.Rect(x, 0, x+segW, gtx.Dp(unit.Dp(2))), withAlpha(a.ui.Accent, 190))
}

func fillRectPx(gtx C, r image.Rectangle, col color.NRGBA) {
	if r.Empty() || col.A == 0 {
		return
	}
	paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
}
