package app

import (
	"bufio"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// File-level blame (S6).
//
// The status-bar chip only needs the commit of the current line, so it keeps
// using the single-line loader above. This file adds the whole-file view: a
// `git blame --line-porcelain` parse that keeps one row per source line, capped
// so a generated file cannot freeze the overlay.

const (
	// gitBlameMaxLines bounds the rendered rows. The loader requests one extra
	// line so it can report honestly that the file was truncated.
	gitBlameMaxLines = 5000
	// gitBlameRowDp is the fixed height of one blame row.
	gitBlameRowDp = 18
)

// gitBlameLine is one source line's attribution.
type gitBlameLine struct {
	Line        int // 1-based final line number in the working-tree file
	Hash        string
	Short       string
	Author      string
	Date        time.Time
	Summary     string
	Text        string
	Uncommitted bool
}

// parseGitBlamePorcelain parses `git blame --line-porcelain` output.
//
// Every entry is: a header line "<sha> <orig-line> <final-line> [<count>]",
// zero or more metadata lines ("author …", "summary …", …) and finally the
// content line prefixed with a tab. --line-porcelain repeats the metadata for
// every line, so the parser is a simple state machine: a tab line ends the
// current entry, a header line starts the next.
func parseGitBlamePorcelain(out string) []gitBlameLine {
	var lines []gitBlameLine
	var cur gitBlameLine
	started := false
	flush := func() {
		if started {
			lines = append(lines, cur)
			started = false
			cur = gitBlameLine{}
		}
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "\t") {
			// Content line: the tab is the delimiter, the rest is the source.
			cur.Text = line[1:]
			flush()
			continue
		}
		if hash, final, ok := parseGitBlameHeader(line); ok {
			flush()
			cur = gitBlameLine{Hash: hash, Line: final}
			if strings.Trim(hash, "0") == "" {
				cur.Uncommitted = true
				cur.Hash = ""
			} else if len(hash) >= 8 {
				cur.Short = hash[:8]
			} else {
				cur.Short = hash
			}
			started = true
			continue
		}
		if !started {
			continue
		}
		switch {
		case strings.HasPrefix(line, "author "):
			cur.Author = strings.TrimPrefix(line, "author ")
		case strings.HasPrefix(line, "author-time "):
			if sec, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "author-time ")), 10, 64); err == nil {
				cur.Date = time.Unix(sec, 0)
			}
		case strings.HasPrefix(line, "summary "):
			cur.Summary = strings.TrimPrefix(line, "summary ")
		}
	}
	flush()
	return lines
}

// parseGitBlameHeader recognises the porcelain entry header. Boundary commits
// are printed with a leading '^' by some git versions, so it is trimmed before
// the hash test.
func parseGitBlameHeader(line string) (hash string, finalLine int, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return "", 0, false
	}
	hash = strings.TrimPrefix(fields[0], "^")
	if len(hash) < 7 || len(hash) > 40 || !hexOnly(hash) {
		return "", 0, false
	}
	if _, err := strconv.Atoi(fields[1]); err != nil {
		return "", 0, false
	}
	final, err := strconv.Atoi(fields[2])
	if err != nil {
		return "", 0, false
	}
	return hash, final, true
}

// countFileLines counts the lines of path, stopping at cap+1 so a huge file is
// never fully read just to compute a blame range.
func countFileLines(path string, cap int) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64*1024)
	n := 0
	for n < cap {
		chunk, err := r.ReadString('\n')
		if len(chunk) > 0 {
			n++
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return n, err
		}
	}
	return n, nil
}

// loadGitFileBlame reads the attribution of every line of one tracked file.
// maxLines bounds the work; truncated reports that the file had more lines.
func loadGitFileBlame(root, fullPath, relPath string, maxLines int) (rows []gitBlameLine, truncated bool, err error) {
	if maxLines <= 0 {
		maxLines = gitBlameMaxLines
	}
	count, err := countFileLines(fullPath, maxLines+1)
	if err != nil {
		return nil, false, fmt.Errorf("无法读取文件: %w", err)
	}
	if count == 0 {
		return nil, false, nil
	}
	end := min(count, maxLines+1)
	out, err := runGitTimeout(root, 20*time.Second, "--literal-pathspecs", "blame", "--line-porcelain",
		"-L", fmt.Sprintf("1,%d", end), "--", filepath.ToSlash(relPath))
	if err != nil {
		return nil, false, err
	}
	rows = parseGitBlamePorcelain(out)
	if len(rows) > maxLines {
		rows = rows[:maxLines]
		truncated = true
	}
	return rows, truncated, nil
}

// openGitBlame opens the whole-file blame overlay for path.
func (a *App) openGitBlame(path string) {
	if path == "" {
		return
	}
	root := a.gitRepoRoot()
	if root == "" {
		a.status = "当前工作区不是 Git 仓库"
		return
	}
	rel, err := gitRepoRel(root, path)
	if err != nil {
		a.status = err.Error()
		return
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if st, err := os.Stat(full); err != nil || st.IsDir() {
		a.status = "文件不存在或在磁盘上已被删除，无法查看 Blame"
		return
	}
	title := "文件 Blame · " + a.rel(path)
	a.closeAllOverlays()
	a.showBlame = true
	a.blameTitle = title
	a.blameRows = nil
	a.blameErr = ""
	a.blameLoading = true
	a.blameTruncated = false
	a.blameList.ScrollTo(0)
	a.blameSeq++
	seq := a.blameSeq
	go func() {
		rows, truncated, err := loadGitFileBlame(root, full, rel, gitBlameMaxLines)
		a.post(func() {
			if seq != a.blameSeq || !a.showBlame || a.blameTitle != title {
				return
			}
			a.blameLoading = false
			a.blameTruncated = truncated
			if err != nil {
				a.blameErr = shortGitError(err)
				a.blameRows = nil
			} else {
				a.blameRows = rows
			}
			a.invalidateWindow()
		})
	}()
}

// closeGitBlame closes the blame overlay and releases its row buffer.
func (a *App) closeGitBlame() {
	a.showBlame = false
	a.blameSeq++
	a.blameLoading = false
	a.blameRows = nil
	a.blameErr = ""
	a.blameTruncated = false
}

// blameOverlay is the full-size scrollable blame card.
func (a *App) blameOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(int(float32(sz.X)*0.88), gtx.Dp(unit.Dp(1100)))
	h := min(int(float32(sz.Y)*0.82), gtx.Dp(unit.Dp(760)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	status := fmt.Sprintf("%d 行", len(a.blameRows))
	switch {
	case a.blameLoading:
		status = "读取中…"
	case a.blameTruncated:
		status = fmt.Sprintf("%d 行 · 仅显示前 %d 行", len(a.blameRows), gitBlameMaxLines)
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(9), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt(a.blameTitle, 12, a.ui.TextDim, 600).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.txt(status, 10, a.ui.TextFaint, 400).Layout(gtx)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("blame.close"), "×", 14, a.ui.TextFaint, a.closeGitBlame)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				switch {
				case a.blameLoading && len(a.blameRows) == 0:
					return layout.Center.Layout(gtx, a.txt("正在读取 Blame…", 11.5, a.ui.TextDim, 400).Layout)
				case a.blameErr != "":
					return layout.Center.Layout(gtx, a.txt(a.blameErr, 11.5, a.ui.Err, 400).Layout)
				case len(a.blameRows) == 0:
					return layout.Center.Layout(gtx, a.txt("没有可显示的 Blame 行", 11.5, a.ui.TextFaint, 400).Layout)
				}
				return layout.Stack{Alignment: layout.NW}.Layout(gtx,
					layout.Stacked(func(gtx C) D {
						return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
							return a.blameList.Layout(gtx, len(a.blameRows), func(gtx C, i int) D {
								return a.blameRow(gtx, i, a.blameRows[i])
							})
						})
					}),
					layout.Stacked(func(gtx C) D {
						return a.listScrollbar(gtx, &a.blameList, len(a.blameRows), gtx.Dp(unit.Dp(gitBlameRowDp)))
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("点击任意一行可打开该行所属提交的差异", 9.5, a.ui.TextFaint, 400).Layout)
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// blameRow draws one fixed-height attribution row. The line number is padded
// with leading spaces so a monospace label right-aligns without a second
// measurement pass.
func (a *App) blameRow(gtx C, i int, row gitBlameLine) D {
	rowH := gtx.Dp(unit.Dp(gitBlameRowDp))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
	clk := a.overlayAction(fmt.Sprintf("git.blame.%s:%d", row.Hash, row.Line))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			if row.Uncommitted {
				a.status = "该行尚未提交，没有可打开的提交"
			} else if row.Hash != "" {
				a.openCommitDiffFromBlame(row.Hash, row.Summary)
			}
		}
		if clk.Hovered() {
			fillMax(gtx, a.ui.Surface3)
		}
		short := row.Short
		hashCol := a.ui.Accent
		if row.Uncommitted {
			short = "未提交"
			hashCol = a.ui.TextFaint
		}
		lineLabel := fmt.Sprintf("%4d", row.Line)
		return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(34)), rowH))
					return a.mono(lineLabel, 9.5, a.ui.TextFaint).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(62)), rowH))
					return a.mono(short, 9.5, hashCol).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(124)), rowH))
					return a.txt(row.Author, 9.5, a.ui.TextDim, 400).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D {
					if row.Text == "" {
						return D{Size: image.Pt(gtx.Constraints.Max.X, rowH)}
					}
					return a.mono(row.Text, 9.5, a.ui.Text).Layout(gtx)
				}),
			)
		})
	})
}
