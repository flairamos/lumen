package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// diffLine is one rendered row of a unified diff.
type diffLine struct {
	Kind byte // '+', '-', '@' or ' '
	Text string
}

const (
	// maxGitDiffBytes caps how much `git diff` output is kept. A generated or
	// vendored change can be arbitrarily large and the line list is held in
	// memory until the overlay closes.
	maxGitDiffBytes = 4 << 20
	// maxGitDiffLines bounds the parsed rows for the same reason.
	maxGitDiffLines = 20000
	// maxDiffLineRunes bounds one rendered row. Gio shapes a whole paragraph
	// even when it wraps, so a single minified/generated line of hundreds of
	// kilobytes would stall the frame; 8k runes is well past any readable diff
	// line.
	maxDiffLineRunes = 8192
	// maxUntrackedPreview is the whole-file read cap for untracked files, which
	// git diff cannot describe.
	maxUntrackedPreview = 2 << 20
)

// parseUnifiedDiff turns `git diff` output into display rows.
//
// Header lines are skipped only before the first hunk: inside a hunk, a removed
// line of "-- foo" is rendered by git as "--- foo" and an added "++ foo" as
// "+++ foo", so filtering those prefixes unconditionally silently dropped real
// content from the diff.
func parseUnifiedDiff(out string) []diffLine {
	var lines []diffLine
	inHunk := false
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "diff --git ") {
			// A new file section starts; its ---/+++ names must be skipped
			// again even though a previous hunk set inHunk.
			inHunk = false
			continue
		}
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			lines = append(lines, diffLine{Kind: '@', Text: line})
			continue
		}
		if !inHunk {
			if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") ||
				strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "new file mode ") ||
				strings.HasPrefix(line, "deleted file mode ") || strings.HasPrefix(line, "old mode ") ||
				strings.HasPrefix(line, "new mode ") || strings.HasPrefix(line, "similarity index ") ||
				strings.HasPrefix(line, "rename from ") || strings.HasPrefix(line, "rename to ") {
				continue
			}
		}
		kind := line[0]
		if kind != '+' && kind != '-' && kind != ' ' {
			// "\ No newline at end of file" and mode/meta lines of later files.
			continue
		}
		lines = append(lines, diffLine{Kind: kind, Text: line})
	}
	return lines
}

// diffLooksBinary reports the placeholder git prints instead of a text diff.
// It must match whole lines: diff content itself may contain "Binary files ".
func diffLooksBinary(out string) bool {
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(line, "Binary files ") || strings.HasPrefix(line, "GIT binary patch") {
			return true
		}
	}
	return false
}

// clipDiffLines applies the size caps and truncates pathological single lines
// so one row can never shape megabytes of text.
func clipDiffLines(lines []diffLine) []diffLine {
	for i := range lines {
		if utf8.RuneCountInString(lines[i].Text) > maxDiffLineRunes {
			r := []rune(lines[i].Text)
			lines[i].Text = string(r[:maxDiffLineRunes]) + " …（行过长，已截断）"
		}
	}
	if len(lines) > maxGitDiffLines {
		lines = append(lines[:maxGitDiffLines], diffLine{Kind: ' ', Text: "…（差异过大，已截断）"})
	}
	return lines
}

// wholeFileAddedLines renders raw file content as a whole-file "+" diff. It
// refuses binary and non-UTF-8 data so NULs are never dumped into the overlay.
func wholeFileAddedLines(data []byte) ([]diffLine, bool) {
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, false
	}
	rows := strings.Split(string(data), "\n")
	if len(rows) > 0 && rows[len(rows)-1] == "" {
		// Files usually end with a newline; that empty tail is not a line.
		rows = rows[:len(rows)-1]
	}
	lines := make([]diffLine, 0, len(rows))
	for _, raw := range rows {
		lines = append(lines, diffLine{Kind: '+', Text: "+" + strings.TrimSuffix(raw, "\r")})
	}
	return lines, true
}

// previewUntrackedFile synthesizes a whole-file diff for an untracked path,
// which `git diff` never reports. It returns a note instead of lines for
// missing files, directories, binaries, oversized content and non-UTF-8 data.
func previewUntrackedFile(root, rel string) (lines []diffLine, note string) {
	if rel == "" {
		return nil, "没有可显示的文件"
	}
	// Git reports a wholly untracked directory as "dir/" and never as its
	// individual files; a directory must not be read as text.
	if strings.HasSuffix(rel, "/") {
		return nil, "这是一个未跟踪的目录，请展开后查看其中的文件"
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	// Lstat: a symlink that git reports as untracked must not be followed to
	// content outside the workspace.
	st, err := os.Lstat(full)
	if err != nil {
		return nil, "无法读取文件: " + shortGitError(err)
	}
	if st.IsDir() {
		return nil, "这是一个未跟踪的目录，请展开后查看其中的文件"
	}
	if !st.Mode().IsRegular() {
		return nil, "不是普通文件，无法预览"
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, "无法读取文件: " + shortGitError(err)
	}
	defer f.Close()
	buf := make([]byte, maxUntrackedPreview+1)
	n, readErr := io.ReadFull(f, buf)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return nil, "无法读取文件: " + shortGitError(readErr)
	}
	truncated := n > maxUntrackedPreview
	if truncated {
		n = maxUntrackedPreview
		// Do not cut a multi-byte rune in half: the tail would then fail the
		// UTF-8 check below for the wrong reason.
		for n > 0 && !utf8.Valid(buf[:n]) {
			n--
		}
	}
	data := buf[:n]
	if len(data) == 0 {
		return nil, "未跟踪的空文件"
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, "二进制文件，无法预览"
	}
	lines, ok := wholeFileAddedLines(data)
	if !ok {
		return nil, "文件内容不是有效的 UTF-8 文本，无法预览"
	}
	if truncated {
		lines = append(lines, diffLine{Kind: ' ', Text: "…（文件过大，仅显示前 2 MB）"})
	}
	return lines, ""
}

// diffRenameNote describes a rename that has no hunks because the content did
// not change; "没有差异" alone would hide that the file moved.
func diffRenameNote(out string) string {
	var from, to string
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		switch {
		case strings.HasPrefix(line, "rename from "):
			from = strings.TrimPrefix(line, "rename from ")
		case strings.HasPrefix(line, "rename to "):
			to = strings.TrimPrefix(line, "rename to ")
		}
	}
	if from == "" && to == "" {
		return ""
	}
	return fmt.Sprintf("重命名：%s → %s（内容未修改）", from, to)
}

// gitDiffPreview is a finished diff build. raw keeps the exact unified diff so
// a hunk can be turned into a standalone `git apply` patch; it is empty when the
// diff exceeded the caps (an inline preview is then not offered).
type gitDiffPreview struct {
	lines    []diffLine
	note     string
	raw      string
	tooLarge bool
}

// buildGitDiff produces the rows shown in the diff overlay. It is called from a
// background goroutine and never touches App state.
func buildGitDiff(root, path, origPath string, staged bool) (lines []diffLine, note string) {
	res := buildGitDiffPreview(root, path, origPath, staged)
	return res.lines, res.note
}

// buildGitDiffPreview is buildGitDiff plus the information the inline preview
// needs: the raw patch text and whether the same caps forced a fallback to the
// overlay. The caps are unchanged (4 MB / 20000 lines, 8192 runes per line).
func buildGitDiffPreview(root, path, origPath string, staged bool) gitDiffPreview {
	paths := []string{path}
	if staged && origPath != "" && origPath != path {
		// Both paths let git render the rename instead of a delete plus add.
		paths = append(paths, origPath)
	}
	out, err := loadGitDiff(root, paths, staged)
	if err != nil {
		return gitDiffPreview{note: "读取差异失败: " + shortGitError(err)}
	}
	truncated := false
	raw := out
	if len(out) > maxGitDiffBytes {
		cut := maxGitDiffBytes
		if i := strings.LastIndexByte(out[:cut], '\n'); i > 0 {
			cut = i
		}
		out = out[:cut]
		raw = ""
		truncated = true
	}
	if diffLooksBinary(out) {
		return gitDiffPreview{note: "二进制文件，无法显示文本差异"}
	}
	parsed := parseUnifiedDiff(out)
	tooLarge := truncated || len(parsed) > maxGitDiffLines
	lines := clipDiffLines(parsed)
	if truncated {
		lines = append(lines, diffLine{Kind: ' ', Text: "…（差异过大，仅显示前 4 MB）"})
	}
	res := gitDiffPreview{lines: lines, raw: raw, tooLarge: tooLarge}
	if len(lines) > 0 {
		return res
	}
	if note := diffRenameNote(out); note != "" {
		res.note = note
		return res
	}
	if staged {
		res.note = "没有差异"
		return res
	}
	// `git diff` is silent for untracked files. Only synthesize the whole file
	// after git confirms the path is untracked; otherwise any empty diff
	// (binary file, mode-only change) would be dumped as text.
	if !gitPathTracked(root, path) {
		if lines, note := previewUntrackedFile(root, path); len(lines) > 0 || note != "" {
			res.lines = clipDiffLines(lines)
			res.note = note
			res.raw = ""
			res.tooLarge = false
			return res
		}
	}
	res.note = "没有可显示的文本差异"
	return res
}

// openGitDiff opens the diff overlay for a path when no rename source is
// known. It is the two-argument entry point for callers outside the panel.
// openGitDiffFrom opens the diff overlay for one change.
//
// This used to run `git diff` and os.ReadFile synchronously inside the layout
// callback (freezing the frame for up to the 8s command timeout) and read
// a.gitRepo/a.gitRoot without gitMu. The repository snapshot is now taken under
// the mutex on the UI thread and all work happens on a goroutine that posts the
// result back.
func (a *App) openGitDiffFrom(path, origPath string, staged bool) {
	a.gitMu.Lock()
	repo := a.gitRepo
	root := a.gitRoot
	a.gitMu.Unlock()
	if !repo || root == "" {
		a.status = "当前工作区不是 Git 仓库"
		return
	}
	label := "工作区"
	if staged {
		label = "已暂存"
	}
	title := fmt.Sprintf("差异 · %s · %s", path, label)
	a.closeAllOverlays()
	a.showDiff = true
	a.diffTitle = title
	a.diffLines = []diffLine{{Kind: ' ', Text: " 读取差异…"}}
	a.diffList.ScrollTo(0)
	go func() {
		lines, note := buildGitDiff(root, path, origPath, staged)
		a.post(func() {
			// The user may have closed the overlay or opened another diff while
			// git ran; never resurrect a stale result.
			if !a.showDiff || a.diffTitle != title {
				return
			}
			if len(lines) == 0 {
				if note == "" {
					note = "没有差异"
				}
				lines = []diffLine{{Kind: ' ', Text: " " + note}}
			}
			a.diffLines = lines
		})
	}()
}

// showGitDiffLines installs an already-built diff in the floating overlay. The
// inline preview calls it when a diff exceeded its caps, so the large diff is
// not fetched from git a second time.
func (a *App) showGitDiffLines(ch gitChange, staged bool, lines []diffLine) {
	label := "工作区"
	if staged {
		label = "已暂存"
	}
	title := fmt.Sprintf("差异 · %s · %s", ch.Path, label)
	a.closeAllOverlays()
	a.showDiff = true
	a.diffTitle = title
	if len(lines) == 0 {
		lines = []diffLine{{Kind: ' ', Text: " 没有可显示的文本差异"}}
	}
	a.diffLines = lines
	a.diffList.ScrollTo(0)
}

// diffLabel styles diff text with wrapping. material.Label's default (MaxLines
// 0) wraps, but the shared a.mono helper truncates at one line; WrapGraphemes
// also breaks long unbroken tokens (minified/generated lines) at grapheme
// boundaries instead of clipping them at the viewport edge.
func (a *App) diffLabel(s string, col color.NRGBA) material.LabelStyle {
	l := material.Label(a.th, 11, s)
	l.Font = monoFont()
	l.Color = col
	l.MaxLines = 0
	l.WrapPolicy = text.WrapGraphemes
	return l
}

func (a *App) diffOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(int(float32(sz.X)*0.88), gtx.Dp(unit.Dp(1100)))
	h := min(int(float32(sz.Y)*0.82), gtx.Dp(unit.Dp(720)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(9), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt(a.diffTitle, 12, a.ui.TextDim, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("diff.close"), "×", 14, a.ui.TextFaint, func() { a.showDiff = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return a.diffList.Layout(gtx, len(a.diffLines), func(gtx C, i int) D {
						return a.diffRow(gtx, a.diffLines[i])
					})
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// diffRow lays out one diff line. It must not force a fixed height: wrapped
// lines grow and the surrounding layout.List supports variable rows.
func (a *App) diffRow(gtx C, line diffLine) D {
	pad := gtx.Dp(unit.Dp(8))
	avail := gtx.Constraints.Max.X
	textW := avail - pad
	if textW < 1 {
		textW = 1
	}
	bg := color.NRGBA{}
	col := a.ui.TextDim
	switch line.Kind {
	case '+':
		bg = withAlpha(a.ui.Ok, 34)
		col = a.ui.Ok
	case '-':
		bg = withAlpha(a.ui.Err, 34)
		col = a.ui.Err
	case '@':
		col = a.ui.Info
	}
	// Measure the wrapped label first so the row background covers every
	// wrapped visual line, then paint the background before the text. The width
	// is pinned so shaping wraps at the viewport edge; the height stays free so
	// a wrapped line can grow the row.
	gtx.Constraints.Min = image.Pt(textW, 0)
	gtx.Constraints.Max.X = textW
	macro := op.Record(gtx.Ops)
	dims := a.diffLabel(line.Text, col).Layout(gtx)
	call := macro.Stop()
	rowH := max(dims.Size.Y, gtx.Dp(unit.Dp(16)))
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(avail, rowH)}.Op())
	}
	off := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: image.Pt(avail, rowH)}
}
