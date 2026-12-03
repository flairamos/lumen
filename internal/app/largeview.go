package app

import (
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// largeFileView is the virtualized, read-only viewer used for files that are
// too large for gvcode. layout.List asks only for visible rows, and each row
// reads its line through a small chunk cache, so memory stays flat while the
// whole file remains scrollable.
type largeFileView struct {
	file *largeFile
	list layout.List

	tag    struct{}
	keyTag struct{}

	anchor, cursor int
	dragging       bool
	scrollDrag     bool
	scrollGrab     int
	lineH          int
	numDigits      int
	numW           int
	indexing       bool
	indexErr       error
}

func newLargeFileView(lf *largeFile) *largeFileView {
	v := &largeFileView{file: lf, anchor: -1, cursor: -1}
	v.list.Axis = layout.Vertical
	return v
}

func (v *largeFileView) Close() {
	if v != nil && v.file != nil {
		v.file.Close()
	}
}

func (v *largeFileView) selection() (from, to int, ok bool) {
	if v.anchor < 0 || v.cursor < 0 {
		return 0, 0, false
	}
	from, to = v.anchor, v.cursor
	if from > to {
		from, to = to, from
	}
	return from, to, true
}

func (v *largeFileView) Layout(gtx C, a *App, tab *Tab) D {
	v.lineH = gtx.Dp(unit.Dp(19))
	if v.lineH < 12 {
		v.lineH = 18
	}
	n := v.file.LineCount()
	v.numDigits = len(strconv.Itoa(max(1, n)))
	v.numW = gtx.Dp(unit.Dp(7))*max(1, v.numDigits) + gtx.Dp(unit.Dp(16))
	if n == 0 {
		v.handlePointer(gtx, a, gtx.Constraints.Max)
		msg := "正在建立大文件索引…"
		if uiLang == "en" {
			msg = "Indexing large file…"
		}
		if v.indexErr != nil {
			msg = "索引失败: " + v.indexErr.Error()
			if uiLang == "en" {
				msg = "Index failed: " + v.indexErr.Error()
			}
		}
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Center.Layout(gtx, a.txt(msg, 11, a.ui.TextDim, 500).Layout)
	}
	v.handleKeys(gtx, a)
	d := v.list.Layout(gtx, n, func(gtx C, i int) D {
		return a.largeFileRow(gtx, v, i)
	})
	v.handlePointer(gtx, a, d.Size)
	if v.cursor >= 0 {
		tab.CursorLine, tab.CursorCol = v.cursor+1, 1
	} else {
		tab.CursorLine, tab.CursorCol = min(n, v.list.Position.First+1), 1
	}
	v.drawScrollbar(gtx, a, d.Size)
	return d
}

func (v *largeFileView) drawScrollbar(gtx C, a *App, size image.Point) {
	track, thumb, ok := v.scrollbarGeometry(gtx, size)
	if !ok {
		return
	}
	fillRectPx(gtx, track, withAlpha(a.ui.TextFaint, 35))
	fillRRect(gtx, thumb, withAlpha(a.ui.TextFaint, 110), float32(track.Dx())/2)
}

func (v *largeFileView) scrollbarGeometry(gtx C, size image.Point) (track, thumb image.Rectangle, ok bool) {
	n := v.file.LineCount()
	visible := max(1, size.Y/max(1, v.lineH))
	if n <= visible || size.X <= 0 {
		return image.Rectangle{}, image.Rectangle{}, false
	}
	w := max(2, gtx.Dp(unit.Dp(4)))
	x := size.X - w - gtx.Dp(unit.Dp(2))
	track = image.Rect(x, gtx.Dp(unit.Dp(4)), x+w, size.Y-gtx.Dp(unit.Dp(4)))
	if track.Dy() <= 0 {
		return image.Rectangle{}, image.Rectangle{}, false
	}
	thumbH := max(gtx.Dp(unit.Dp(18)), track.Dy()*visible/n)
	maxFirst := max(1, n-visible)
	frac := float64(min(max(0, v.list.Position.First), maxFirst)) / float64(maxFirst)
	y0 := track.Min.Y + int(float64(track.Dy()-thumbH)*frac)
	thumb = image.Rect(track.Min.X, y0, track.Max.X, y0+thumbH)
	return track, thumb, true
}

func (v *largeFileView) scrollToY(gtx C, size image.Point, y, grab int) {
	track, thumb, ok := v.scrollbarGeometry(gtx, size)
	if !ok {
		return
	}
	n := v.file.LineCount()
	visible := max(1, size.Y/max(1, v.lineH))
	maxFirst := max(0, n-visible)
	span := track.Dy() - thumb.Dy()
	if span <= 0 || maxFirst == 0 {
		v.list.ScrollTo(0)
		return
	}
	frac := float64(y-grab-track.Min.Y) / float64(span)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	v.list.ScrollTo(int(frac*float64(maxFirst) + 0.5))
}

func (v *largeFileView) handleKeys(gtx C, a *App) {
	// The viewer is the active editor surface; a drawer or floating overlay
	// must keep its keyboard handling. Keyboard focus proved unreliable for a
	// tag that is not a text input, so the filters are global within this tab
	// and explicitly disabled while another surface is open.
	if a.showDrawer || a.showFind || a.showPalette || a.showSettings || a.showKeys ||
		a.showWorkspace || a.showAbout || a.showCloseConfirm || a.showPicker ||
		a.showRename || a.showDiff {
		return
	}
	page := max(1, gtx.Constraints.Max.Y/v.lineH-2)
	filters := []event.Filter{
		key.Filter{Name: key.NamePageDown},
		key.Filter{Name: key.NamePageUp},
		key.Filter{Name: key.NameHome},
		key.Filter{Name: key.NameEnd},
		key.Filter{Name: "A", Required: key.ModShortcut},
		key.Filter{Name: "C", Required: key.ModShortcut},
		key.Filter{Name: "C", Required: key.ModShortcut | key.ModShift},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NamePageDown:
			v.list.ScrollBy(float32(page))
		case key.NamePageUp:
			v.list.ScrollBy(-float32(page))
		case key.NameHome:
			v.list.ScrollTo(0)
		case key.NameEnd:
			v.list.ScrollTo(v.file.LineCount() - 1)
		case "A":
			v.anchor, v.cursor = 0, v.file.LineCount()-1
		case "C":
			if ke.Modifiers.Contain(key.ModShift) {
				a.copyLargeLines(gtx, v, 0, v.file.LineCount()-1)
				continue
			}
			from, to, ok := v.selection()
			if !ok {
				if v.cursor < 0 {
					a.status = "请先点击一行或拖动选择要复制的内容"
					continue
				}
				from, to = v.cursor, v.cursor
			}
			a.copyLargeLines(gtx, v, from, to)
		}
	}
}

func (v *largeFileView) handlePointer(gtx C, a *App, size image.Point) {
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		// Pass the wheel through to layout.List's own scroll gesture while this
		// tag handles press/drag/release for line selection.
		pass := pointer.PassOp{}.Push(gtx.Ops)
		defer pass.Pop()
		event.Op(gtx.Ops, &v.tag)
		pointer.CursorText.Add(gtx.Ops)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			// Let the user drag the custom large-file scrollbar directly; the
			// wheel still goes through to layout.List.
			if track, thumb, ok := v.scrollbarGeometry(gtx, size); ok && int(pe.Position.X) >= track.Min.X-2 {
				grab := thumb.Dy() / 2
				if int(pe.Position.Y) >= thumb.Min.Y && int(pe.Position.Y) <= thumb.Max.Y {
					grab = int(pe.Position.Y) - thumb.Min.Y
				}
				v.scrollDrag = true
				v.scrollGrab = grab
				v.scrollToY(gtx, size, int(pe.Position.Y), grab)
				continue
			}
			gtx.Execute(key.FocusCmd{Tag: &v.keyTag})
			line := v.lineAtY(int(pe.Position.Y))
			v.anchor, v.cursor = line, line
			v.dragging = true
		case pointer.Drag:
			if v.scrollDrag {
				v.scrollToY(gtx, size, int(pe.Position.Y), v.scrollGrab)
			} else if v.dragging {
				v.cursor = v.lineAtY(int(pe.Position.Y))
			}
		case pointer.Release:
			v.dragging = false
			v.scrollDrag = false
		}
	}
}

func (v *largeFileView) lineAtY(y int) int {
	delta := y - v.list.Position.Offset
	rows := delta / max(1, v.lineH)
	if delta < 0 && delta%max(1, v.lineH) != 0 {
		// Integer division truncates toward zero; dragging above the first
		// visible row must round towards the previous line instead.
		rows--
	}
	line := v.list.Position.First + rows
	if line < 0 {
		line = 0
	}
	if n := v.file.LineCount(); line >= n {
		line = n - 1
	}
	return line
}

func (a *App) copyLargeLines(gtx C, v *largeFileView, from, to int) {
	text, lines, err := v.file.copyLines(from, to)
	if err != nil {
		a.status = "复制失败: " + err.Error()
		return
	}
	if text == "" {
		a.status = "没有可复制的内容"
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	if uiLang == "en" {
		a.status = fmt.Sprintf("Copied %d lines", lines)
	} else {
		a.status = fmt.Sprintf("已复制 %d 行", lines)
	}
}

// clipRect is a tiny helper so the viewer's input area follows its viewport.
func (a *App) largeFileRow(gtx C, v *largeFileView, i int) D {
	h := v.lineH
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	from, to, selected := v.selection()
	if selected && i >= from && i <= to {
		fillRectPx(gtx, image.Rect(0, 0, w, h), withAlpha(a.ui.Accent, 38))
	}
	numW := v.numW
	if numW <= 0 {
		numW = gtx.Dp(unit.Dp(7))*max(1, v.numDigits) + gtx.Dp(unit.Dp(16))
	}
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = h
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(numW, h))
				l := a.txt(strconv.Itoa(i+1), 10.5, a.ui.TextFaint, 400)
				l.MaxLines = 1
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
			layout.Flexed(1, func(gtx C) D {
				l := a.mono(v.file.lineAt(i), 11.5, a.ui.Text)
				l.MaxLines = 1
				gtx.Constraints.Min.Y = h
				return l.Layout(gtx)
			}),
		)
	})
	return D{Size: image.Pt(w, h)}
}
