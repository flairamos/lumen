package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gioui.org/unit"
)

// Hunk-level staging (S2).
//
// `git diff -U3` splits one file diff into @@ blocks. Each block is a complete
// standalone patch once the file header lines (diff --git / --- / +++) that
// precede it are copied along, so `git apply` can stage or discard exactly that
// block without touching the rest of the file. The patches are fed through
// stdin: no temporary file with a predictable name is ever created.

// diffPatchHunk is one @@ block plus the file header it belongs to.
type diffPatchHunk struct {
	// SectionHeader are the lines before the first @@ of the file section
	// (diff --git, index, ---, +++, mode lines...). They are required for
	// `git apply` to know which path and which side the hunk belongs to.
	SectionHeader []string
	// Header is the "@@ -a,b +c,d @@" line without its trailing newline.
	Header string
	// Lines are the hunk content lines with their leading ' ', '+' or '-'
	// byte, including a "\ No newline at end of file" marker when present.
	Lines []string

	OldStart, OldCount int
	NewStart, NewCount int

	// Complete is false when the raw diff was truncated before the hunk could
	// be consumed, or when the line counts in the header disagree with the
	// body. An incomplete hunk must never be offered for staging: applying a
	// partial hunk would corrupt the index.
	Complete bool
	// IsNewFile marks a section that creates a file. Reversing one hunk of a
	// new file would leave an empty index entry, so the menu hides it.
	IsNewFile bool
}

// isValidHunkHeader reports whether line is a "@@ -a,b +c,d @@" header that
// parseDiffPatchHunks would accept as a hunk. styleGitDiff uses the same rule so
// a malformed header cannot shift the row→hunk index mapping.
func isValidHunkHeader(line string) bool {
	_, _, _, _, ok := parseHunkHeader(line)
	return ok
}

// parseHunkHeader parses "@@ -a,b +c,d @@ suffix" into its four numbers. The
// count is optional in the unified diff format and defaults to 1.
func parseHunkHeader(line string) (oldStart, oldCount, newStart, newCount int, ok bool) {
	if !strings.HasPrefix(line, "@@") {
		return 0, 0, 0, 0, false
	}
	end := strings.Index(line[2:], "@@")
	if end < 0 {
		return 0, 0, 0, 0, false
	}
	fields := strings.Fields(line[2 : 2+end])
	if len(fields) != 2 {
		return 0, 0, 0, 0, false
	}
	parse := func(s string) (int, int, bool) {
		s = strings.TrimPrefix(s, "-")
		s = strings.TrimPrefix(s, "+")
		start, count := s, "1"
		if i := strings.IndexByte(s, ','); i >= 0 {
			start, count = s[:i], s[i+1:]
		}
		startN, err := strconv.Atoi(start)
		if err != nil {
			return 0, 0, false
		}
		countN, err := strconv.Atoi(count)
		if err != nil {
			return 0, 0, false
		}
		return startN, countN, true
	}
	os, oc, ok := parse(fields[0])
	if !ok {
		return 0, 0, 0, 0, false
	}
	ns, nc, ok := parse(fields[1])
	if !ok {
		return 0, 0, 0, 0, false
	}
	return os, oc, ns, nc, true
}

// parseDiffPatchHunks groups raw `git diff -U3` output into per-file hunks. A
// block whose "@@" header cannot be parsed is left out together with its rows;
// the file header is kept, so the hunks after it stay applicable.
func parseDiffPatchHunks(raw string) []diffPatchHunk {
	lines := strings.Split(raw, "\n")
	var out []diffPatchHunk
	var header []string
	var cur *diffPatchHunk
	isNewFile := false
	// skipping is set between a rejected header and the next header.
	skipping := false
	flush := func() {
		if cur == nil {
			return
		}
		cur.Complete = hunkCountsMatch(*cur)
		cur.IsNewFile = isNewFile
		out = append(out, *cur)
		cur = nil
	}
	for _, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		if line == "" {
			continue
		}
		if cur != nil {
			switch {
			case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "diff --git "):
				flush()
				// Fall through to the header handling below.
			case line[0] == ' ' || line[0] == '+' || line[0] == '-' || line[0] == '\\':
				// Keep the raw line: git diff prints the file's own line
				// terminators, so a CRLF file carries a trailing "\r" on every
				// content line. Stripping it here would rebuild the patch with
				// LF context and `git apply` would reject it.
				cur.Lines = append(cur.Lines, rawLine)
				continue
			default:
				// Metadata of a following file section (mode changes, binary
				// notice, etc.) ends the current hunk but is also part of the
				// next section's header.
				flush()
			}
		}
		if strings.HasPrefix(line, "diff --git ") {
			header = header[:0]
			isNewFile = false
			skipping = false
		}
		if strings.HasPrefix(line, "@@") {
			os, oc, ns, nc, ok := parseHunkHeader(line)
			if !ok {
				// An unparsable hunk header cannot be applied; keep its block
				// out of the entries entirely.
				skipping = true
				continue
			}
			skipping = false
			cur = &diffPatchHunk{
				SectionHeader: append([]string(nil), header...),
				Header:        line,
				OldStart:      os, OldCount: oc,
				NewStart: ns, NewCount: nc,
			}
			continue
		}
		if skipping {
			continue
		}
		if strings.HasPrefix(line, "new file mode ") {
			isNewFile = true
		}
		header = append(header, line)
	}
	flush()
	return out
}

// hunkCountsMatch verifies that the body has exactly the number of old-side and
// new-side lines announced in the header.
func hunkCountsMatch(h diffPatchHunk) bool {
	oldN, newN := 0, 0
	for _, line := range h.Lines {
		if line == "" {
			continue
		}
		switch line[0] {
		case '-':
			oldN++
		case '+':
			newN++
		case ' ':
			oldN++
			newN++
		case '\\':
			// "\ No newline at end of file" annotates the previous line.
		}
	}
	return oldN == h.OldCount && newN == h.NewCount
}

// buildHunkPatch turns one parsed hunk into a standalone patch.
func buildHunkPatch(h diffPatchHunk) string {
	var b strings.Builder
	for _, line := range h.SectionHeader {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(h.Header)
	b.WriteByte('\n')
	for _, line := range h.Lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// gitHunkContextMenu draws hunk entries in the change list. The menu is opened
// by right-clicking a hunk header row of the inline diff preview.
func (a *App) gitHunkMenuEntries() []contextMenuEntry {
	patch := a.gitHunkPatch
	if strings.TrimSpace(patch) == "" {
		return nil
	}
	label := a.gitHunkLabel
	if a.gitHunkStaged {
		return []contextMenuEntry{{
			id:    "git.hunk.unstage",
			label: "取消暂存此块",
			run: func() {
				a.gitHunkMenu = false
				a.gitApplyHunk(patch, "取消暂存此块…", "已取消暂存此块", true, true)
			},
		}}
	}
	return []contextMenuEntry{
		{id: "git.hunk.stage", label: "暂存此块", run: func() {
			a.gitHunkMenu = false
			a.gitApplyHunk(patch, "暂存此块…", "已暂存此块", true, false)
		}},
		{id: "git.hunk.discard", label: "丢弃此块", run: func() {
			a.gitHunkMenu = false
			a.askGitDiscardHunk(patch, label)
		}},
	}
}

func (a *App) gitHunkMenuViewAt(gtx C, top int) D {
	if !a.gitHunkMenu {
		return D{}
	}
	return a.contextMenuView(gtx, a.gitHunkMenuEntries(), a.gitHunkMenuX, a.gitHunkMenuY+top)
}

// gitApplyHunk applies one hunk patch to the index (cached) or the working
// tree. The write goes through gitAction, so the repository trust gate still
// applies, and the command runs on the same serialized git path as every other
// source-control action.
func (a *App) gitApplyHunk(patch, label, success string, cached, reverse bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if strings.TrimSpace(patch) == "" {
		return
	}
	a.gitAction(label, success, false, func() error {
		return applyHunkPatch(repo, patch, cached, reverse)
	})
}

// applyHunkPatch feeds one hunk patch to git apply, for the index (cached) or
// the working tree, reversed when reverse is set. A failure is labelled with
// the command so the feedback says what went wrong.
func applyHunkPatch(repo, patch string, cached, reverse bool) error {
	args := []string{"apply", "--whitespace=nowarn"}
	if cached {
		args = append(args, "--cached")
	}
	if reverse {
		args = append(args, "-R")
	}
	args = append(args, "-")
	if _, err := runGitStdinTimeout(repo, 20*time.Second, patch, args...); err != nil {
		return fmt.Errorf("git apply: %w", err)
	}
	return nil
}

// askGitDiscardHunk confirms and then reverses one hunk in the working tree.
// It is destructive, so it always goes through the shared confirm card.
func (a *App) askGitDiscardHunk(patch, label string) {
	if strings.TrimSpace(patch) == "" {
		return
	}
	msg := "丢弃此代码块的本地更改？此操作不可撤销。"
	if label != "" {
		msg = "丢弃 " + label + " 中此代码块的本地更改？此操作不可撤销。"
	}
	a.openGitConfirm("丢弃代码块", msg, true, func() {
		a.gitApplyHunk(patch, "丢弃代码块…", "已丢弃此块", false, true)
	})
}

// openGitHunkMenu records the hunk patch snapshot and the click position in
// list-local coordinates. The list scrolls, so the patch is captured here and
// never rebuilt from a row index after the menu opens.
func (a *App) openGitHunkMenu(patch, label string, staged bool, x, y int) {
	if strings.TrimSpace(patch) == "" {
		return
	}
	a.gitHunkMenu = true
	a.gitHunkPatch = patch
	a.gitHunkLabel = label
	a.gitHunkStaged = staged
	a.gitHunkMenuX = x
	a.gitHunkMenuY = y
	a.gitMenu = false
	a.gitHeaderMenu = false
	a.gitStashMenu = false
}

// gitInlineHunkAt maps a y offset inside the expanded inline-diff block to the
// hunk whose @@ header row is under the pointer. The display rows are fixed
// height, so the mapping is exact and independent of the outer list scroll.
func (a *App) gitInlineHunkAt(gtx C, yInBlock int, styled []styledDiffLine) (hunk int, ok bool) {
	headerH := gtx.Dp(unit.Dp(inlineDiffHeaderDp))
	listY := yInBlock - headerH
	if listY < 0 {
		return -1, false
	}
	pos := listY + a.gitInlineList.Position.Offset
	idx := a.gitInlineList.Position.First
	lineH := a.gitInlineRowHeight(gtx)
	for idx >= 0 && idx < len(styled) {
		if pos < lineH {
			if styled[idx].Hunk < 0 {
				return -1, false
			}
			return styled[idx].Hunk, true
		}
		pos -= lineH
		idx++
	}
	return -1, false
}

// gitInlineRowHeight is the fixed row height of the inline diff list.
func (a *App) gitInlineRowHeight(gtx C) int {
	return gtx.Dp(unit.Dp(17))
}
