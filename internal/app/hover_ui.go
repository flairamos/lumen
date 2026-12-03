package app

import (
	"context"
	"image"
	"regexp"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

const lspHoverTimeout = 5 * time.Second

// requestHover asks gopls for hover information at the caret and shows it in a
// floating card.
//
// The request runs on a background goroutine: gopls usually answers in
// milliseconds, but a cold load can take seconds, and that must not freeze the
// window. The result is applied in a posted closure on the UI goroutine.
func (a *App) requestHover() {
	tab := a.requireGoTab("悬停信息")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("获取悬停信息")
		return
	}
	path := tab.Path
	line, col := cursorSourcePos(tab)
	service := a.lsp
	a.status = "正在获取悬停信息…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspHoverTimeout)
		defer cancel()
		hover, err := service.Hover(ctx, path, line, col)
		a.post(func() {
			if err != nil {
				// A timeout or a dead server is not "no hover information":
				// reporting it as such hid real failures behind a harmless
				// message.
				a.status = lspErrorStatus("获取悬停信息", err)
				return
			}
			if hover == nil || strings.TrimSpace(hover.Contents) == "" {
				a.status = "没有悬停信息"
				return
			}
			a.hoverText = strings.TrimSpace(hover.Contents)
			a.showHover = true
			a.status = "悬停信息"
		})
	}()
}

// hoverOverlayView renders the hover contents in a floating card. The card is
// measured from the shaped text before painting: the old fixed
// "line count * 17dp" estimate clipped the last wrapped lines of gopls's
// markdown prose.
func (a *App) hoverOverlayView(gtx C) D {
	sz := gtx.Constraints.Max
	avail := sz.X - gtx.Dp(unit.Dp(80))
	if avail < 1 {
		avail = sz.X
	}
	w := min(gtx.Dp(unit.Dp(580)), avail)
	if minW := min(gtx.Dp(unit.Dp(320)), sz.X); w < minW {
		w = minW
	}
	if w > sz.X {
		w = sz.X
	}
	if w < 1 {
		w = 1
	}
	text := cleanHoverMarkdown(a.hoverText)
	padX := gtx.Dp(unit.Dp(14))
	headerH := gtx.Dp(unit.Dp(36))
	x := max(0, (sz.X-w)/2)
	y := min(gtx.Dp(unit.Dp(110)), max(0, sz.Y-gtx.Dp(unit.Dp(80))))
	textW := w - 2*padX

	// Measure the text once at the final width, without a height limit.
	measure := gtx
	measure.Constraints = layout.Constraints{Max: image.Pt(textW, 1<<20)}
	macro := op.Record(gtx.Ops)
	label := material.Label(a.th, unit.Sp(11.5), text)
	label.Font = monoFont()
	label.Color = a.ui.TextDim
	label.MaxLines = 0
	textDims := label.Layout(measure)
	call := macro.Stop()

	maxTextH := max(gtx.Dp(unit.Dp(40)), sz.Y-y-gtx.Dp(unit.Dp(110)))
	textH := textDims.Size.Y
	if textH > maxTextH {
		textH = maxTextH
	}
	if textH < 0 {
		textH = 0
	}
	h := headerH + gtx.Dp(unit.Dp(12)) + textH + gtx.Dp(unit.Dp(10))

	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		fillRRect(gtx, image.Rect(0, 0, w, h), a.ui.Surface2, float32(gtx.Dp(unit.Dp(12))))
		strokeRRect(gtx, image.Rect(0, 0, w, h), a.ui.Line, float32(gtx.Dp(unit.Dp(12))))
		layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10), Top: unit.Dp(7), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = w - gtx.Dp(unit.Dp(24))
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt("悬停", 11, a.ui.TextFaint, 600).Layout),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, &a.clkHoverClose, "×", 13, a.ui.TextFaint, func() { a.showHover = false })
				}),
			)
		})
		a.hline(gtx, a.ui.LineSoft)
		// Replay the measured text clipped to the visible area: long docs are
		// cut at the card edge instead of overflowing it.
		textTop := headerH + gtx.Dp(unit.Dp(10))
		defer op.Offset(image.Pt(padX, textTop)).Push(gtx.Ops).Pop()
		defer clip.Rect{Max: image.Pt(textW, textH)}.Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		return D{Size: image.Pt(w, h)}
	})
}

// linkRE matches inline markdown links: [text](url).
var linkRE = regexp.MustCompile(`\[([^\]]+)\]\((?:https?://)[^)]+\)`)

// cleanHoverMarkdown strips code fences and collapses markdown that Gio labels
// would otherwise show literally (backticks, bold markers, inline links).
func cleanHoverMarkdown(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			continue
		}
		line = linkRE.ReplaceAllString(line, "$1")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		out = append(out, line)
	}
	text := strings.Join(out, "\n")
	if len([]rune(text)) > 1800 {
		text = string([]rune(text)[:1800]) + "\n…"
	}
	return strings.TrimSpace(text)
}
