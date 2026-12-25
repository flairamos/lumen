package app

import (
	"image"
	"image/color"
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

// toastLayer draws the transient feedback pill above the status bar at the
// bottom-right. It takes no input, so it never steals clicks from the editor
// or open overlays.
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
	tone := statusToneOf(msg)
	toneCol := a.ui.Accent
	icon := icoInfo
	switch tone {
	case toneOk:
		toneCol, icon = a.ui.Ok, icoCheckCircle
	case toneWarn:
		toneCol, icon = a.ui.Warn, icoAlert
	case toneErr:
		toneCol, icon = a.ui.Err, icoAlert
	}
	af := uint8(alpha)
	maxTextW := max(gtx.Dp(unit.Dp(140)), gtx.Constraints.Max.X*42/100)
	measure := gtx
	measure.Constraints.Max.X = maxTextW
	measure.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := a.txt(msg, unit.Sp(12.5), withAlpha(a.ui.Text, af), 500).Layout(measure)
	call := macro.Stop()

	iconSize := gtx.Dp(unit.Dp(16))
	gap := gtx.Dp(unit.Dp(9))
	padL, padR := gtx.Dp(unit.Dp(13)), gtx.Dp(unit.Dp(15))
	h := gtx.Dp(unit.Dp(40))
	sz := image.Pt(min(max(dims.Size.X+iconSize+gap+padL+padR, gtx.Dp(unit.Dp(120))), maxTextW+iconSize+gap+padL+padR), h)

	left := gtx.Dp(activityBarWidth)
	if a.showSidebar && !a.layoutCompact {
		left += gtx.Dp(unit.Dp(float32(a.settings.SidebarWidth) + 6))
	}
	x := gtx.Constraints.Max.X - sz.X - gtx.Dp(unit.Dp(16))
	if x < left+gtx.Dp(unit.Dp(12)) {
		x = left + gtx.Dp(unit.Dp(12))
	}
	y := gtx.Constraints.Max.Y - sz.Y - gtx.Dp(statusBarHeight) - gtx.Dp(unit.Dp(14))
	if y < gtx.Dp(headerHeight) {
		y = gtx.Dp(headerHeight)
	}
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer off.Pop()
	bg := withAlpha(a.ui.SurfaceHi, uint8(min(alpha, 250)))
	border := withAlpha(mixOpaque(a.ui.SurfaceHi, toneCol, 0.45), uint8(min(alpha, 210)))
	radius := float32(gtx.Dp(unit.Dp(13)))
	// Soft ambient shadow: two nested rings below the pill.
	sh := withAlpha(a.ui.Shadow, uint8(float32(alpha)*0.35))
	fillRRect(gtx, image.Rect(-2, 1, sz.X+2, sz.Y+4), sh, radius+2)
	fillRRect(gtx, image.Rect(-1, 0, sz.X+1, sz.Y+3), withAlpha(sh, uint8(float32(alpha)*0.55)), radius+1)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)

	iconOff := op.Offset(image.Pt(padL, (sz.Y-iconSize)/2)).Push(gtx.Ops)
	a.drawIcon(gtx, icon, image.Pt(iconSize, iconSize), withAlpha(toneCol, af))
	iconOff.Pop()
	typeOff := op.Offset(image.Pt(padL+iconSize+gap, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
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
	return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
		hh := gtx.Dp(unit.Dp(20))
		macro := op.Record(gtx.Ops)
		measure := gtx
		measure.Constraints.Min = image.Point{}
		dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(9)}.Layout(measure, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(11), 0)} }),
				layout.Rigid(a.txt(text, textTiny, a.ui.Accent, 600).Layout),
			)
		})
		call := macro.Stop()
		sz := image.Pt(dims.Size.X, hh)
		gtx.Constraints = layout.Exact(sz)
		radius := float32(sz.Y) / 2
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, radius)
		strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentLine, radius)
		d := gtx.Dp(unit.Dp(5))
		dy := (sz.Y - d) / 2
		pulse := uint8(170 + 70*((gtx.Now.UnixMilli()/350)%2))
		cx := float32(gtx.Dp(unit.Dp(8))) + float32(d)/2
		fillEllipsePx(gtx, cx, float32(dy)+float32(d)/2, float32(d)/2, float32(d)/2, withAlpha(a.ui.Accent, pulse))
		off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// statusProgressLine paints the thin animated gradient line along the top of
// the status bar while a task is running.
func (a *App) statusProgressLine(gtx C, width int) {
	if a.busyLabel() == "" {
		return
	}
	h := gtx.Dp(unit.Dp(2))
	fillRectPx(gtx, image.Rect(0, 0, width, h), withAlpha(a.ui.GradFrom, 40))
	phase := float64((gtx.Now.UnixMilli()/30)%100) / 100
	segW := width / 5
	x := int(float64(width-segW) * phase)
	fillGradient(gtx, image.Rect(x, 0, x+segW, h), a.ui.GradFrom, a.ui.GradTo, true)
}

func fillRectPx(gtx C, r image.Rectangle, col color.NRGBA) {
	if r.Empty() || col.A == 0 {
		return
	}
	paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
}
