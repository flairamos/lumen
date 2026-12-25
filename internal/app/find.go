package app

import (
	"fmt"
	"image"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

// openFind shows the floating find/replace bar. Ctrl+G reuses the same bar in
// go-to-line mode, which keeps the overlay state machine small.
func (a *App) openFind(gotoLine bool) { a.openFindMode(gotoLine, false) }

// openReplace opens the find bar with the replace field focused (Ctrl+H).
func (a *App) openReplace() { a.openFindMode(false, true) }

func (a *App) openFindMode(gotoLine, replace bool) {
	if tab := a.activeTab(); tab != nil && tab.Large != nil {
		a.status = "大文件虚拟视图暂不支持查找，可用拖动选择后 Ctrl+C 复制"
		return
	}
	wasOpen := a.showFind && a.findGoto == gotoLine
	a.closeAllOverlays()
	a.showFind = true
	a.findGoto = gotoLine
	if gotoLine {
		a.findInput.SetText("")
	}
	// Seeding the query from the selection is an opening convenience only:
	// re-invoking Ctrl+F while the bar is open must not overwrite what the user
	// typed with the current match.
	if !wasOpen && !gotoLine {
		if tab := a.activeTab(); tab != nil {
			if sel := tab.Editor.SelectedText(); sel != "" && !strings.Contains(sel, "\n") {
				a.findInput.SetText(sel)
			}
		}
	}
	a.findQuery = a.findInput.Text()
	a.findCursor = 0
	a.refreshFind()
	if len(a.findMatches) > 0 && !gotoLine {
		m := a.findMatches[0]
		if tab := a.activeTab(); tab != nil {
			tab.Editor.SetCaret(m.Start, m.End)
		}
	}
	if replace {
		a.focusTag = &a.findReplaceIn
	} else {
		a.focusTag = &a.findInput
	}
}

func (a *App) closeFind() {
	a.closeFindState()
	a.focusEditor()
}

// closeFindState hides the bar and drops its match cache without touching
// keyboard focus; used when another overlay must take over the screen.
func (a *App) closeFindState() {
	a.showFind = false
	a.findGoto = false
	a.findMatches = nil
	if tab := a.activeTab(); tab != nil {
		tab.Editor.ClearDecorations("lumen.find")
	}
}

// refreshFind recomputes matches and their highlighting. It is called when the
// query or options change, after the editor content changes while the bar is
// open, and before any replace operation.
func (a *App) refreshFind() {
	tab := a.activeTab()
	if tab == nil {
		a.findMatches = nil
		return
	}
	ed := tab.Editor
	ed.ClearDecorations("lumen.find")
	if a.findGoto {
		a.findMatches = nil
		return
	}
	a.findQuery = a.findInput.Text()
	if a.findQuery == "" {
		a.findMatches = nil
		return
	}
	matches, err := a.findAllMatches(ed.Text())
	a.findMatches = matches
	if err != nil {
		a.status = "正则表达式无效: " + err.Error()
		return
	}
	if len(a.findMatches) == 0 {
		return
	}
	alpha := uint8(64)
	if a.ui.Bg.R > 180 {
		alpha = 48
	}
	bg := gvcolor.MakeColor(withAlpha(a.ui.Accent, alpha))
	decos := make([]decoration.Decoration, 0, len(a.findMatches))
	for _, m := range a.findMatches {
		decos = append(decos, decoration.Decoration{
			Source:     "lumen.find",
			Priority:   10,
			Start:      m.Start,
			End:        m.End,
			Background: &decoration.Background{Color: bg},
		})
	}
	_ = ed.AddDecorations(decos...)
	if a.findCursor >= len(a.findMatches) {
		a.findCursor = 0
	}
}

func (a *App) findPattern(q string) string {
	p := q
	if !a.findCase {
		p = "(?i)" + p
	}
	if a.findWhole {
		p = `\b(?:` + p + `)\b`
	}
	return p
}

func (a *App) findAllMatches(text string) ([]gvcode.TextRange, error) {
	q := a.findInput.Text()
	if q == "" {
		return nil, nil
	}
	if a.findRegex {
		re, err := regexp.Compile(a.findPattern(q))
		if err != nil {
			return nil, err
		}
		matches := re.FindAllStringIndex(text, -1)
		return byteSpansToRunes(text, matches), nil
	}
	needle := []rune(q)
	if !a.findCase {
		for i, r := range needle {
			needle[i] = foldRune(r)
		}
	}
	if len(needle) == 0 {
		return nil, nil
	}
	if a.findCase {
		return findByteMatches(text, q, a.findWhole), nil
	}
	runes := []rune(text)
	var out []gvcode.TextRange
	for i := 0; i+len(needle) <= len(runes); i++ {
		ok := true
		for j, r := range needle {
			if foldRune(runes[i+j]) != r {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if a.findWhole && ((i > 0 && isFindWordRune(runes[i-1])) ||
			(i+len(needle) < len(runes) && isFindWordRune(runes[i+len(needle)]))) {
			continue
		}
		out = append(out, gvcode.TextRange{Start: i, End: i + len(needle)})
	}
	return out, nil
}

// byteSpansToRunes converts sorted [start,end) byte spans to rune ranges in one
// pass. Counting each match's runes from the beginning of the file is O(n·m) on
// files with many hits.
func byteSpansToRunes(text string, spans [][]int) []gvcode.TextRange {
	if len(spans) == 0 {
		return nil
	}
	out := make([]gvcode.TextRange, 0, len(spans))
	lastByte, lastRune := 0, 0
	for _, span := range spans {
		start, end := span[0], span[1]
		if start < lastByte || end < start || end > len(text) {
			continue
		}
		startRune := lastRune + utf8.RuneCountInString(text[lastByte:start])
		endRune := startRune + utf8.RuneCountInString(text[start:end])
		out = append(out, gvcode.TextRange{Start: startRune, End: endRune})
		lastByte, lastRune = end, endRune
	}
	return out
}

// findByteMatches handles the common case-sensitive query with byte-level
// strings.Index and a single incremental rune conversion pass.
func findByteMatches(text, q string, whole bool) []gvcode.TextRange {
	var out []gvcode.TextRange
	lastByte, lastRune := 0, 0
	for {
		i := strings.Index(text[lastByte:], q)
		if i < 0 {
			break
		}
		start := lastByte + i
		end := start + len(q)
		if whole && !wholeWordBytes(text, start, end) {
			// Advance one rune so overlapping matches are still considered.
			_, size := utf8.DecodeRuneInString(text[start:])
			if size <= 0 {
				break
			}
			lastRune += utf8.RuneCountInString(text[lastByte : start+size])
			lastByte = start + size
			continue
		}
		startRune := lastRune + utf8.RuneCountInString(text[lastByte:start])
		endRune := startRune + utf8.RuneCountInString(text[start:end])
		out = append(out, gvcode.TextRange{Start: startRune, End: endRune})
		lastByte, lastRune = end, endRune
	}
	return out
}

func wholeWordBytes(text string, start, end int) bool {
	if start > 0 {
		if r, _ := utf8.DecodeLastRuneInString(text[:start]); isFindWordRune(r) {
			return false
		}
	}
	if end < len(text) {
		if r, _ := utf8.DecodeRuneInString(text[end:]); isFindWordRune(r) {
			return false
		}
	}
	return true
}

// isFindWordRune follows regexp's \b boundary: dot is not a word character,
// unlike the diagnostic squiggle helper which deliberately includes it.
func isFindWordRune(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// foldRune uses the direct Unicode mapping: the old []rune(strings.ToLower())
// per character allocated a string and a slice for every compared rune.
func foldRune(r rune) rune {
	return unicode.ToLower(r)
}

func (a *App) findNext(delta int) {
	if a.findGoto {
		a.gotoLineInput()
		return
	}
	// Matches are stale when the bar is closed (edits while it is closed do not
	// refresh them) or when the query changed since the last scan. Recompute
	// instead of jumping to offsets from an older buffer.
	if len(a.findMatches) == 0 || a.findInput.Text() != a.findQuery {
		a.findQuery = a.findInput.Text()
		a.refreshFind()
	}
	if len(a.findMatches) == 0 {
		return
	}
	a.findCursor = (a.findCursor + delta + len(a.findMatches)) % len(a.findMatches)
	a.selectFindMatch(a.findCursor)
	if tab := a.activeTab(); tab != nil {
		a.status = fmt.Sprintf("查找 %d/%d", a.findCursor+1, len(a.findMatches))
	}
}

// selectFindMatch moves the caret to match i without changing the match list.
func (a *App) selectFindMatch(i int) {
	if i < 0 || i >= len(a.findMatches) {
		return
	}
	a.findCursor = i
	if tab := a.activeTab(); tab != nil {
		m := a.findMatches[i]
		tab.Editor.SetCaret(m.Start, m.End)
	}
}

func (a *App) gotoLineInput() {
	n, err := strconv.Atoi(strings.TrimSpace(a.findInput.Text()))
	if err != nil || n < 1 {
		a.status = "请输入有效行号"
		return
	}
	tab := a.activeTab()
	if tab == nil {
		return
	}
	if tab.FoldFull != "" {
		// Lines() counts display lines while the user means source lines; unfold
		// first so the jump target is unambiguous.
		a.unfoldAllFolds()
	}
	lines := tab.Editor.Lines()
	if lines < 1 {
		lines = 1
	}
	if n > lines {
		n = lines
	}
	off, _ := tab.Editor.ConvertPos(n-1, 0)
	tab.Editor.SetCaret(off, off)
	a.closeFind()
	a.status = fmt.Sprintf("已转到第 %d 行", n)
}

func (a *App) replaceFind(all bool) {
	tab := a.activeTab()
	if tab == nil {
		return
	}
	if tab.FoldFull != "" {
		// The visible buffer is a read-only fold snapshot; replacing in it would
		// edit a copy that unfold discards.
		a.status = "请先展开代码折叠"
		return
	}
	// Matches may be stale after a programmatic SetText (which emits no
	// ChangeEvent); recompute against the current buffer before touching it.
	a.refreshFind()
	if len(a.findMatches) == 0 {
		a.status = "没有匹配结果"
		return
	}
	repl := a.findReplaceIn.Text()
	ranges := a.findMatches
	n := 0
	if all {
		n = a.replaceMatches(tab, ranges, repl)
	} else {
		idx := a.findCursor
		if idx < 0 || idx >= len(ranges) {
			idx = 0
		}
		n = a.replaceMatches(tab, ranges[idx:idx+1], repl)
	}
	a.status = fmt.Sprintf("已替换 %d 处", n)
	a.refreshFind()
	if len(a.findMatches) > 0 {
		m := a.findMatches[min(a.findCursor, len(a.findMatches)-1)]
		tab.Editor.SetCaret(m.Start, m.End)
	}
}

// replaceMatches applies the replacement to each range. In regex mode $-group
// references are expanded per match (processed back-to-front so earlier rune
// offsets stay valid); plain replacements use the editor's bulk path.
func (a *App) replaceMatches(tab *Tab, ranges []gvcode.TextRange, repl string) int {
	if !a.findRegex || !strings.Contains(repl, "$") || len(ranges) == 0 {
		return tab.Editor.ReplaceAll(ranges, repl)
	}
	re, err := regexp.Compile(a.findPattern(a.findInput.Text()))
	if err != nil {
		return 0
	}
	text := tab.Editor.Text()
	// rune index -> byte offset
	runeToByte := make([]int, 0, len(ranges)+1)
	for i := range text {
		runeToByte = append(runeToByte, i)
	}
	runeToByte = append(runeToByte, len(text))
	n := 0
	for i := len(ranges) - 1; i >= 0; i-- {
		r := ranges[i]
		if r.Start < 0 || r.Start >= r.End || r.End >= len(runeToByte) {
			continue
		}
		matched := text[runeToByte[r.Start]:runeToByte[r.End]]
		idx := re.FindStringSubmatchIndex(matched)
		if idx == nil {
			continue
		}
		expanded := string(re.ExpandString(nil, repl, matched, idx))
		if tab.Editor.ReplaceAll([]gvcode.TextRange{r}, expanded) > 0 {
			n++
		}
	}
	return n
}

// findOverlay is the compact top-right bar; it deliberately does not dim the
// editor, so find-as-you-type keeps the code visible.
func (a *App) findOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	if a.findInput.Text() != a.findQuery {
		a.findQuery = a.findInput.Text()
		a.findCursor = 0
		a.refreshFind()
		a.selectFindMatch(0)
	}
	maxW := max(1, sz.X)
	avail := maxW - gtx.Dp(unit.Dp(24))
	if avail < 1 {
		avail = maxW
	}
	w := min(gtx.Dp(unit.Dp(680)), avail)
	minW := gtx.Dp(unit.Dp(280))
	if minW > maxW {
		minW = maxW
	}
	if w < minW {
		w = minW
	}
	h := gtx.Dp(unit.Dp(58))
	if !a.findGoto {
		h = gtx.Dp(unit.Dp(132))
	}
	x := max(0, sz.X-w-gtx.Dp(unit.Dp(16)))
	y := gtx.Dp(headerHeight+tabBarHeight) + gtx.Dp(unit.Dp(4))
	field := func(gtx C, ed *widget.Editor, hint string) D {
		return a.textField(gtx, ed, hint, 32, 9)
	}
	ghost := func(gtx C, clk *widget.Clickable, label string, fn func()) D {
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			hh := gtx.Dp(unit.Dp(26))
			measure := gtx
			measure.Constraints.Min = image.Point{}
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(measure, func(gtx C) D {
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(label, textTiny, a.ui.TextDim, 500).Layout),
				)
			})
			call := macro.Stop()
			sz := image.Pt(dims.Size.X, hh)
			gtx.Constraints = layout.Exact(sz)
			bg := color.NRGBA{}
			if clk.Hovered() {
				bg = a.ui.Surface2
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
			off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: sz}
		})
	}
	iconBtn := func(gtx C, id string, icon iconID, fn func()) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			sz := image.Pt(gtx.Dp(unit.Dp(26)), gtx.Dp(unit.Dp(26)))
			gtx.Constraints = layout.Exact(sz)
			if clk.Hovered() {
				fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface2, float32(gtx.Dp(unit.Dp(7))))
			}
			col := a.ui.TextFaint
			if clk.Hovered() {
				col = a.ui.Text
			}
			d := gtx.Dp(unit.Dp(13))
			off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
			a.drawIcon(gtx, icon, image.Pt(d, d), col)
			off.Pop()
			return D{Size: sz}
		})
	}
	toggle := func(gtx C, id, label string, on bool, fn func()) D {
		clk := a.overlayAction(id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				fn()
			}
			sz := image.Pt(gtx.Dp(unit.Dp(30)), gtx.Dp(unit.Dp(24)))
			gtx.Constraints = layout.Exact(sz)
			bg := a.ui.Surface2
			border := color.NRGBA{}
			col := a.ui.TextDim
			if on {
				bg = a.ui.AccentSoft
				border = a.ui.AccentLine
				col = a.ui.Accent
			} else if clk.Hovered() {
				bg = a.ui.Surface3
				col = a.ui.Text
			}
			radius := float32(gtx.Dp(unit.Dp(7)))
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
			if border.A != 0 {
				strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
			}
			l := a.mono(label, unit.Sp(10.5), col)
			l.Font.Weight = 500
			return layout.Center.Layout(gtx, l.Layout)
		})
	}
	content := func(gtx C) D {
		gtx.Constraints.Min.X = w
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8), Top: unit.Dp(10), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					row := []layout.FlexChild{
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(unit.Dp(15))
							gtx.Constraints = layout.Exact(image.Pt(d, d))
							a.drawIcon(gtx, icoSearch, image.Pt(d, d), a.ui.Accent)
							return D{Size: image.Pt(d, d)}
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(9), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							if a.findGoto {
								return field(gtx, &a.findInput, "行号")
							}
							return field(gtx, &a.findInput, "在文件中查找…")
						}),
					}
					if !a.findGoto {
						label := fmt.Sprintf("%d/%d", a.findCursor+1, len(a.findMatches))
						if len(a.findMatches) == 0 {
							label = "0/0"
						}
						row = append(row,
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
							layout.Rigid(func(gtx C) D { return a.txt(label, textTiny, a.ui.TextFaint, 500).Layout(gtx) }),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
							layout.Rigid(func(gtx C) D {
								return iconBtn(gtx, "find.prev", icoChevronUp, func() { a.findNext(-1) })
							}),
							layout.Rigid(func(gtx C) D {
								return iconBtn(gtx, "find.next", icoChevronDown, func() { a.findNext(1) })
							}),
						)
					}
					row = append(row,
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
						layout.Rigid(func(gtx C) D {
							return iconBtn(gtx, "find.close", icoX, a.closeFind)
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
				})
			}),
		}
		if !a.findGoto {
			children = append(children,
				layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8), Top: unit.Dp(7), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Min.X = gtx.Dp(unit.Dp(34))
								return a.txt("替换", textTiny, a.ui.TextDim, 500).Layout(gtx)
							}),
							layout.Flexed(1, func(gtx C) D { return field(gtx, &a.findReplaceIn, "替换为…") }),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
							layout.Rigid(func(gtx C) D {
								return ghost(gtx, a.overlayAction("find.replace"), "替换", func() { a.replaceFind(false) })
							}),
							layout.Rigid(func(gtx C) D {
								return ghost(gtx, a.overlayAction("find.replaceAll"), "全部替换", func() { a.replaceFind(true) })
							}),
						)
					})
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(2), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return toggle(gtx, "find.case", "Aa", a.findCase, func() {
									a.findCase = !a.findCase
									a.refreshFind()
								})
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
							layout.Rigid(func(gtx C) D {
								return toggle(gtx, "find.word", "ab", a.findWhole, func() {
									a.findWhole = !a.findWhole
									a.refreshFind()
								})
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
							layout.Rigid(func(gtx C) D {
								return toggle(gtx, "find.regex", ".*", a.findRegex, func() {
									a.findRegex = !a.findRegex
									a.refreshFind()
								})
							}),
							layout.Flexed(1, flexFill),
							layout.Rigid(a.keyHint(gtx, "Enter", "下一个")),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
							layout.Rigid(a.keyHint(gtx, "Esc", "关闭")),
						)
					})
				}),
			)
		} else {
			children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: imagePt(w, 0)} }))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// imagePt keeps the call sites terse in the overlay layout.
func imagePt(x, y int) image.Point { return image.Pt(x, y) }
