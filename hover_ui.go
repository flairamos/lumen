package main

import (
	"context"
	"image"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// requestHover asks gopls for hover information at the caret and shows it in a
// floating card. The LSP call is synchronous here because gopls answers hover
// requests in milliseconds; the editor remains usable if it times out.
func (a *App) requestHover() {
	tab := a.activeTab()
	if tab == nil || a.lsp == nil {
		return
	}
	line, col := tab.Editor.CaretPos()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hover, err := a.lsp.Hover(ctx, tab.Path, line, col)
	if err != nil || hover == nil || strings.TrimSpace(hover.Contents) == "" {
		a.status = "没有悬停信息"
		return
	}
	a.hoverText = strings.TrimSpace(hover.Contents)
	a.showHover = true
	a.status = "悬停信息"
}

// hoverOverlayView renders the hover contents in a floating card.
func (a *App) hoverOverlayView(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(580)), sz.X-gtx.Dp(unit.Dp(80)))
	if w < gtx.Dp(unit.Dp(320)) {
		w = gtx.Dp(unit.Dp(320))
	}
	text := cleanHoverMarkdown(a.hoverText)
	lineCount := strings.Count(text, "\n") + 1
	if lineCount > 16 {
		lineCount = 16
	}
	h := gtx.Dp(unit.Dp(float32(56 + lineCount*17)))
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		gtx.Constraints.Max = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("悬停", 11, a.ui.TextFaint, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkHoverClose, "×", 13, a.ui.TextFaint, func() { a.showHover = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Top: unit.Dp(10), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					l := material.Label(a.th, unit.Sp(11.5), text)
					l.Font = monoFont()
					l.Color = a.ui.TextDim
					l.MaxLines = 22
					l.Truncator = "…"
					gtx.Constraints.Max.X = w - gtx.Dp(unit.Dp(28))
					return l.Layout(gtx)
				})
			}),
		)
	}
	x := (sz.X - w) / 2
	y := gtx.Dp(unit.Dp(110))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		fillRRect(gtx, image.Rect(0, 0, w, h), a.ui.Surface2, float32(gtx.Dp(unit.Dp(12))))
		strokeRRect(gtx, image.Rect(0, 0, w, h), a.ui.Line, float32(gtx.Dp(unit.Dp(12))))
		return content(gtx)
	})
}

// cleanHoverMarkdown strips code fences and collapses markdown that Gio labels
// would otherwise show literally.
func cleanHoverMarkdown(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			continue
		}
		line = strings.ReplaceAll(line, "**", "")
		out = append(out, line)
	}
	text := strings.Join(out, "\n")
	if len([]rune(text)) > 1800 {
		text = string([]rune(text)[:1800]) + "\n…"
	}
	return strings.TrimSpace(text)
}
