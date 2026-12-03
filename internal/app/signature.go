package app

import (
	"context"
	"image"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/unit"

	"lumen/internal/lsp"
)

// maybeSignatureHelp triggers parameter hints while typing a call. It runs on
// the UI goroutine but only schedules the request; the LSP call itself is
// asynchronous. Requests are debounced so a fast typist does not create one
// gopls request per comma.
func (a *App) maybeSignatureHelp(tab *Tab, text string) {
	if a.lsp == nil || !a.lspReady() || tab == nil || tab != a.activeTab() || !isGoSource(tab.Path) {
		return
	}
	line, col := tab.Editor.CaretPos()
	off, _ := tab.Editor.ConvertPos(line, col)
	if off <= 0 || off > utf8.RuneCountInString(text) {
		return
	}
	prev, _ := utf8.DecodeLastRuneInString(text[:byteOffsetForRune(text, off)])
	if prev != '(' && prev != ',' {
		return
	}
	a.signatureTimerSeq++
	seq := a.signatureTimerSeq
	time.AfterFunc(180*time.Millisecond, func() {
		a.post(func() {
			if seq != a.signatureTimerSeq {
				return
			}
			a.requestSignatureHelp()
		})
	})
}

// requestSignatureHelp asks gopls for the signature at the caret and shows the
// active overload.
func (a *App) requestSignatureHelp() {
	tab := a.requireGoTab("函数签名")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("函数签名")
		return
	}
	path := tab.Path
	line, col := cursorSourcePos(tab)
	a.signatureSeq++
	seq := a.signatureSeq
	service := a.lsp
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		help, err := service.SignatureHelp(ctx, path, line, col)
		a.post(func() {
			if seq != a.signatureSeq {
				return
			}
			if err != nil {
				a.status = lspErrorStatus("函数签名", err)
				return
			}
			a.signatureText = formatSignatureHelp(help)
			if a.signatureText == "" {
				a.showSignature = false
				return
			}
			a.showSignature = true
		})
	}()
}

func formatSignatureHelp(help *lsp.SignatureHelp) string {
	if help == nil || len(help.Signatures) == 0 {
		return ""
	}
	idx := help.ActiveSignature
	if idx < 0 || idx >= len(help.Signatures) {
		idx = 0
	}
	sig := help.Signatures[idx]
	var b strings.Builder
	b.WriteString(sig.Label)
	if doc := strings.TrimSpace(cleanHoverMarkdown(sig.DocumentationText())); doc != "" {
		b.WriteString("\n")
		b.WriteString(doc)
	}
	return b.String()
}

// signatureOverlay is a non-modal card anchored above the editor.
func (a *App) signatureOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(640)), sz.X-gtx.Dp(unit.Dp(60)))
	if w < gtx.Dp(unit.Dp(300)) {
		w = gtx.Dp(unit.Dp(300))
	}
	lines := strings.Count(a.signatureText, "\n") + 1
	if lines > 8 {
		lines = 8
	}
	h := gtx.Dp(unit.Dp(float32(42 + lines*16)))
	x := (sz.X - w) / 2
	y := gtx.Dp(unit.Dp(96))
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("函数签名", 10.5, a.ui.TextFaint, 600).Layout),
						layout.Flexed(1, func(gtx C) D { return D{} }),
						layout.Rigid(a.txt("Esc 关闭", 9.5, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					l := a.mono(a.signatureText, 11.5, a.ui.Text)
					l.MaxLines = 8
					return l.Layout(gtx)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
