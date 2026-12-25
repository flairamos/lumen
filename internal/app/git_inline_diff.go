package app

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// Inline diff preview (S1).
//
// Clicking a change row expands its diff inside the source-control panel. The
// floating overlay is kept for diffs that exceed the existing caps (4 MB /
// 20000 lines): those are better served by a full-size scrollable overlay than
// by a short preview embedded in the list.
//
// Syntax highlighting reuses the same lexers as the editor (lexer.go via
// syntaxTokensFor), applied per display row: the diff prefix byte is not part of
// the file content, so it is stripped before tokenizing and painted separately.
// Multi-line string/comment continuation rows therefore fall back to the default
// foreground colour, which is the same trade-off most compact diff previews take.

const (
	// inlineDiffHeaderDp is the height of the preview's small title bar.
	inlineDiffHeaderDp = 22
	// inlineDiffMaxRows bounds the embedded list; longer diffs scroll inside the
	// preview and the overlay button remains available.
	inlineDiffMaxRows = 12
)

type styledDiffSpan struct {
	Text string
	Col  color.NRGBA
}

// styledDiffLine is one pre-tokenized display row of the inline preview. Hunk
// is the index into parseDiffPatchHunks' result, or -1 for rows that are not
// part of a hunk (notes, hunk headers are part of the following hunk).
type styledDiffLine struct {
	Kind   byte
	Hunk   int
	Spans  []styledDiffSpan
	Prefix string
	Bg     color.NRGBA
}

// styleGitDiff tokenizes the diff rows once, when the preview is loaded. Doing
// it on the UI goroutine during layout would re-run the Go scanner for every
// visible row on every frame.
func (a *App) styleGitDiff(path string, lines []diffLine) []styledDiffLine {
	out := make([]styledDiffLine, 0, len(lines))
	hunk := -1
	// skipping mirrors parseDiffPatchHunks: a block whose "@@" header cannot be
	// parsed is dropped there, so its rows must not carry a hunk index here
	// either, or right-clicking one would act on the block before it.
	skipping := false
	for _, line := range lines {
		if line.Kind == '@' {
			// Only count headers parseDiffPatchHunks would accept as hunks, so
			// the row's Hunk index cannot drift from git_hunks.go's parse when a
			// malformed "@@" header appears in the patch.
			if isValidHunkHeader(line.Text) {
				hunk++
				skipping = false
			} else {
				skipping = true
			}
		}
		row := styledDiffLine{Kind: line.Kind, Hunk: hunk}
		if skipping {
			row.Hunk = -1
		}
		switch line.Kind {
		case '@':
			row.Bg = a.ui.AccentSoft
			row.Spans = []styledDiffSpan{{Text: line.Text, Col: a.ui.Info}}
		case '+':
			row.Bg = withAlpha(a.ui.Ok, 34)
			row.Prefix = "+"
			row.Spans = append(row.Spans, styledDiffSpan{Text: line.Text, Col: a.ui.Ok})
		case '-':
			row.Bg = withAlpha(a.ui.Err, 34)
			row.Prefix = "-"
			row.Spans = append(row.Spans, styledDiffSpan{Text: line.Text, Col: a.ui.Err})
		default:
			if isDiffNote(line.Text) {
				row.Hunk = -1
				row.Spans = append(row.Spans, styledDiffSpan{Text: line.Text, Col: a.ui.TextFaint})
				break
			}
			row.Prefix = " "
			row.Spans = append(row.Spans, styledDiffSpan{Text: line.Text, Col: a.ui.TextDim})
		}
		out = append(out, row)
	}
	return out
}

// isDiffNote reports rows the diff builder appends (truncation notes, whole-file
// preview placeholders). They are not content and must not be tokenized. Note
// rows start with the ellipsis directly: the note is appended to the parsed line
// list, not produced by parsing a real diff line.
func isDiffNote(text string) bool {
	return strings.HasPrefix(text, "…（")
}

// syntaxScopeColor maps a gvcode syntax scope to the current palette.
func (a *App) syntaxScopeColor(scope string) color.NRGBA {
	switch strings.ToLower(scope) {
	case "keyword":
		return a.syn.Keyword
	case "string", "importpath":
		return a.syn.Str
	case "number":
		return a.syn.Num
	case "function":
		return a.syn.Fn
	case "type":
		return a.syn.Ty
	case "comment":
		return a.syn.Comment
	case "constant", "constantname":
		return a.syn.Constant
	case "property":
		return a.syn.Prop
	case "key":
		return a.syn.Key
	case "link":
		return a.syn.Link
	case "package":
		return a.syn.Package
	case "builtin":
		return a.syn.Builtin
	case "builtintype":
		return a.syn.BuiltinTy
	case "variable", "operator", "punctuation":
		return a.ui.TextDim
	default:
		return a.ui.TextDim
	}
}

// coloredContentLine splits one diff content row into colored spans. The first
// byte of line.Text is the unified-diff prefix (' ', '+' or '-'); the rest is
// the file content the lexer understands.
func (a *App) coloredContentLine(path, text string) []styledDiffSpan {
	if len(text) <= 1 {
		return []styledDiffSpan{{Text: text, Col: a.ui.TextDim}}
	}
	content := text[1:]
	tokens := syntaxTokensFor(path, content)
	if len(tokens) == 0 {
		return []styledDiffSpan{{Text: text, Col: a.ui.TextDim}}
	}
	runes := []rune(content)
	spans := make([]styledDiffSpan, 0, len(tokens)*2+1)
	// The prefix is painted as part of the first span so it keeps its own
	// semantic colour; the token spans only cover the content.
	spans = append(spans, styledDiffSpan{Text: text[:1], Col: a.ui.TextDim})
	pos := 0
	for _, tk := range tokens {
		start, end := tk.Start, tk.End
		if start < pos {
			start = pos
		}
		if start >= len(runes) || end <= start {
			continue
		}
		if end > len(runes) {
			end = len(runes)
		}
		if start > pos {
			spans = append(spans, styledDiffSpan{Text: string(runes[pos:start]), Col: a.ui.TextDim})
		}
		spans = append(spans, styledDiffSpan{
			Text: string(runes[start:end]),
			Col:  a.syntaxScopeColor(string(tk.Scope)),
		})
		pos = end
	}
	if pos < len(runes) {
		spans = append(spans, styledDiffSpan{Text: string(runes[pos:]), Col: a.ui.TextDim})
	}
	return spans
}

// styleDiffContent replaces the placeholder content span of one row with real
// syntax-coloured spans while keeping the diff prefix colour.
func (a *App) styleDiffContent(path string, row *styledDiffLine) {
	if row.Prefix == "" || len(row.Spans) != 1 || row.Spans[0].Text == "" {
		return
	}
	spans := a.coloredContentLine(path, row.Spans[0].Text)
	// Keep the semantic prefix colour from the row (green/red) for '+', '-'
	// and context; the tokenized spans cover the content after the prefix.
	if len(spans) > 1 {
		spans[0].Col = row.Spans[0].Col
	}
	row.Spans = spans
}

// --- state transitions ----------------------------------------------------

// gitInlineOpen reports whether the row is the expanded preview.
func (a *App) gitInlineOpen(path string, staged bool) bool {
	return a.gitInlinePath != "" && a.gitInlinePath == path && a.gitInlineStaged == staged
}

func (a *App) clearGitInline() {
	a.gitInlinePath = ""
	a.gitInlineOrig = ""
	a.gitInlineStaged = false
	a.gitInlineRaw = ""
	a.gitInlineHunks = nil
	a.gitInlineStyled = nil
	a.gitInlineLoading = false
	a.gitInlineSeq++
	a.gitHunkMenu = false
}

// toggleGitInline expands or collapses one change row's preview.
func (a *App) toggleGitInline(ch gitChange, staged bool) {
	if a.gitInlineOpen(ch.Path, staged) {
		a.clearGitInline()
		return
	}
	a.startGitInlineDiff(ch, staged)
}

func (a *App) startGitInlineDiff(ch gitChange, staged bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitInlinePath = ch.Path
	a.gitInlineOrig = ch.OrigPath
	a.gitInlineStaged = staged
	a.gitInlineRaw = ""
	a.gitInlineHunks = nil
	a.gitInlineStyled = nil
	a.gitInlineLoading = true
	a.gitHunkMenu = false
	a.gitInlineSeq++
	seq := a.gitInlineSeq
	a.gitInlineList.ScrollTo(0)
	go func() {
		res := buildGitDiffPreview(repo, ch.Path, ch.OrigPath, staged)
		a.post(func() {
			if seq != a.gitInlineSeq || a.gitInlinePath != ch.Path || a.gitInlineStaged != staged {
				return
			}
			a.gitInlineLoading = false
			if res.tooLarge {
				// Too large for an inline preview: fall back to the existing
				// floating overlay, reusing the rows the worker already built.
				lines := res.lines
				if len(lines) == 0 {
					lines = []diffLine{{Kind: ' ', Text: " " + res.note}}
				}
				a.clearGitInline()
				a.showGitDiffLines(ch, staged, lines)
				return
			}
			if len(res.lines) == 0 {
				note := res.note
				if note == "" {
					note = "没有可显示的文本差异"
				}
				a.gitInlineStyled = []styledDiffLine{{
					Hunk:  -1,
					Spans: []styledDiffSpan{{Text: " " + note, Col: a.ui.TextFaint}},
				}}
				return
			}
			a.gitInlineRaw = res.raw
			// The hunks are parsed once here: the right-click menu used to
			// re-parse the whole (up to 4 MB) patch on every click.
			a.gitInlineHunks = parseDiffPatchHunks(res.raw)
			styled := a.styleGitDiff(ch.Path, res.lines)
			for i := range styled {
				if styled[i].Kind == '+' || styled[i].Kind == '-' || (styled[i].Kind == ' ' && styled[i].Hunk >= 0) {
					a.styleDiffContent(ch.Path, &styled[i])
				}
			}
			a.gitInlineStyled = styled
		})
	}()
}

// reloadGitInlineIfOpen refreshes an expanded preview after a git action changed
// the index or working tree.
func (a *App) reloadGitInlineIfOpen() {
	if a.gitInlinePath == "" {
		return
	}
	ch := gitChange{Path: a.gitInlinePath, OrigPath: a.gitInlineOrig}
	staged := a.gitInlineStaged
	a.startGitInlineDiff(ch, staged)
}

// dropGitInlineIfGone clears the preview when a status refresh removed its path
// (for example after staging the last hunk of a file).
func (a *App) dropGitInlineIfGone(changes []gitChange) {
	if a.gitInlinePath == "" {
		return
	}
	for _, ch := range changes {
		if ch.Path == a.gitInlinePath {
			return
		}
	}
	a.clearGitInline()
}

// --- layout ---------------------------------------------------------------

// gitInlineBlockHeight is the exact height of the expanded preview; the change
// list's row metrics use it so right-click row mapping stays correct.
func (a *App) gitInlineBlockHeight(gtx C) int {
	headerH := gtx.Dp(unit.Dp(inlineDiffHeaderDp))
	lineH := a.gitInlineRowHeight(gtx)
	divider := max(1, gtx.Dp(unit.Dp(1)))
	if a.gitInlineLoading || len(a.gitInlineStyled) == 0 {
		return headerH + divider + lineH*2 + gtx.Dp(unit.Dp(6))
	}
	rows := min(len(a.gitInlineStyled), inlineDiffMaxRows)
	return headerH + divider + rows*lineH + gtx.Dp(unit.Dp(6))
}

// gitInlineDiffBlock draws the preview under its owning change row.
func (a *App) gitInlineDiffBlock(gtx C, ch gitChange, staged bool) D {
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min.X = width
	headerH := gtx.Dp(unit.Dp(inlineDiffHeaderDp))
	scope := "工作区"
	if staged {
		scope = "已暂存"
	}
	header := func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(width, headerH))
		return layout.Inset{Left: unit.Dp(30), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt("差异预览 · "+scope, 9.5, a.ui.TextFaint, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					if a.gitInlineLoading {
						return a.txt("读取中…", 9.5, a.ui.Accent, 400).Layout(gtx)
					}
					if len(a.gitInlineStyled) > 0 {
						return a.txt("右键代码块可暂存 / 丢弃", 9.5, a.ui.TextFaint, 400).Layout(gtx)
					}
					return D{}
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.inline.overlay", "浮层打开", true, func() {
						a.openGitDiffFrom(ch.Path, ch.OrigPath, staged)
					})
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, "git.inline.close", "收起", true, func() {
						a.clearGitInline()
					})
				}),
			)
		})
	}
	body := func(gtx C) D {
		lineH := a.gitInlineRowHeight(gtx)
		if a.gitInlineLoading || len(a.gitInlineStyled) == 0 {
			gtx.Constraints = layout.Exact(image.Pt(width, lineH*2))
			return layout.Inset{Left: unit.Dp(30), Top: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
				return a.txt("正在读取差异…", 10, a.ui.TextDim, 400).Layout(gtx)
			})
		}
		rows := min(len(a.gitInlineStyled), inlineDiffMaxRows)
		gtx.Constraints = layout.Exact(image.Pt(width, rows*lineH))
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				return a.gitInlineList.Layout(gtx, len(a.gitInlineStyled), func(gtx C, i int) D {
					return a.gitInlineDiffRow(gtx, a.gitInlineStyled[i])
				})
			}),
			layout.Stacked(func(gtx C) D {
				return a.listScrollbar(gtx, &a.gitInlineList, len(a.gitInlineStyled), lineH)
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(body),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(6)))} }),
	)
}

// gitInlineDiffRow draws one fixed-height preview row: background, diff prefix
// and syntax-coloured content. Rows do not wrap so the hunk hit-testing stays
// pixel-exact; the overlay remains the place for full-width wrapped lines.
func (a *App) gitInlineDiffRow(gtx C, row styledDiffLine) D {
	lineH := a.gitInlineRowHeight(gtx)
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, lineH))
	if row.Bg.A > 0 {
		paint.FillShape(gtx.Ops, row.Bg, clip.Rect{Max: image.Pt(width, lineH)}.Op())
	}
	return layout.Inset{Left: unit.Dp(30), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
		children := make([]layout.FlexChild, 0, len(row.Spans))
		for _, span := range row.Spans {
			if span.Text == "" {
				continue
			}
			span := span
			children = append(children, layout.Rigid(func(gtx C) D {
				l := material.Label(a.th, 10, span.Text)
				l.Font = monoFont()
				l.Color = span.Col
				l.MaxLines = 1
				l.WrapPolicy = 0
				gtx.Constraints.Min.Y = 0
				return l.Layout(gtx)
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}
