package app

import (
	"strings"
	"testing"
)

func TestStyleGitDiffSyntax(t *testing.T) {
	a := newHeadlessApp()
	lines := []diffLine{
		{Kind: '@', Text: "@@ -1,2 +1,2 @@"},
		{Kind: '-', Text: "-func old() {}"},
		{Kind: '+', Text: "+func new() {}"},
		{Kind: ' ', Text: " context"},
		{Kind: ' ', Text: "…（差异过大，已截断）"},
	}
	styled := a.styleGitDiff("main.go", lines)
	if len(styled) != 5 {
		t.Fatalf("rows = %d", len(styled))
	}
	if styled[0].Hunk != 0 || styled[1].Hunk != 0 || styled[2].Hunk != 0 {
		t.Fatalf("hunk indices = %d,%d,%d", styled[0].Hunk, styled[1].Hunk, styled[2].Hunk)
	}
	if styled[4].Hunk != -1 {
		t.Fatalf("note row hunk = %d", styled[4].Hunk)
	}
	if !isDiffNote(styled[4].Spans[0].Text) {
		t.Fatalf("note not recognised: %q", styled[4].Spans[0].Text)
	}
	// The '+' row must carry the '+' prefix and a Go keyword-coloured span.
	a.styleDiffContent("main.go", &styled[2])
	if styled[2].Prefix != "+" || len(styled[2].Spans) < 2 {
		t.Fatalf("styled + row = %+v", styled[2])
	}
	if styled[2].Spans[0].Text != "+" {
		t.Fatalf("first span = %q, want prefix", styled[2].Spans[0].Text)
	}
	if styled[2].Spans[0].Col != a.ui.Ok {
		t.Fatalf("prefix colour = %v, want ok", styled[2].Spans[0].Col)
	}
	foundKeyword := false
	for _, span := range styled[2].Spans[1:] {
		if span.Text == "func" && span.Col == a.syn.Keyword {
			foundKeyword = true
		}
	}
	if !foundKeyword {
		t.Fatalf("keyword not highlighted: %+v", styled[2].Spans)
	}
}

func TestStyleDiffPlainTextFile(t *testing.T) {
	a := newHeadlessApp()
	row := styledDiffLine{Kind: '+', Prefix: "+", Spans: []styledDiffSpan{{Text: "+hello world", Col: a.ui.Ok}}}
	a.styleDiffContent("notes.txt", &row)
	if len(row.Spans) != 1 || row.Spans[0].Text != "+hello world" {
		t.Fatalf("plain file spans = %+v", row.Spans)
	}
}

func TestGitRowHeightExpandsWithInlineDiff(t *testing.T) {
	a := newHeadlessApp()
	gtx := headlessContext(900, 600)
	row := gitListRow{change: gitChange{Path: "main.go", Worktree: 'M'}}
	if got := a.gitRowHeight(gtx, row); got != gtx.Dp(26) {
		t.Fatalf("collapsed row height = %d", got)
	}
	a.gitInlinePath = "main.go"
	a.gitInlineStyled = []styledDiffLine{
		{Kind: '@', Hunk: 0}, {Kind: '-', Hunk: 0}, {Kind: '+', Hunk: 0},
	}
	if got, want := a.gitRowHeight(gtx, row), gtx.Dp(26)+a.gitInlineBlockHeight(gtx); got != want {
		t.Fatalf("expanded row height = %d, want %d", got, want)
	}
}

func TestGitInlineHunkAt(t *testing.T) {
	a := newHeadlessApp()
	gtx := headlessContext(900, 600)
	a.gitInlineStyled = []styledDiffLine{
		{Kind: '@', Hunk: 0},
		{Kind: '-', Hunk: 0},
		{Kind: '+', Hunk: 0},
		{Kind: ' ', Hunk: 0},
		{Kind: '@', Hunk: 1},
		{Kind: '-', Hunk: 1},
		{Kind: '+', Hunk: 1},
	}
	headerH := gtx.Dp(22)
	lineH := a.gitInlineRowHeight(gtx)
	if hunk, ok := a.gitInlineHunkAt(gtx, headerH+lineH*2+1, a.gitInlineStyled); !ok || hunk != 0 {
		t.Fatalf("row 2 hunk = %d,%v", hunk, ok)
	}
	if hunk, ok := a.gitInlineHunkAt(gtx, headerH+lineH*5+1, a.gitInlineStyled); !ok || hunk != 1 {
		t.Fatalf("row 5 hunk = %d,%v", hunk, ok)
	}
	if _, ok := a.gitInlineHunkAt(gtx, 1, a.gitInlineStyled); ok {
		t.Fatal("hunk detected in the preview title bar")
	}
}

func TestGitInlineOpenMatchesPathAndSide(t *testing.T) {
	a := newHeadlessApp()
	if a.gitInlineOpen("", false) {
		t.Fatal("empty path reported open")
	}
	a.gitInlinePath = "a.go"
	if !a.gitInlineOpen("a.go", false) || a.gitInlineOpen("a.go", true) || a.gitInlineOpen("b.go", false) {
		t.Fatal("inline open mismatch")
	}
	a.clearGitInline()
	if a.gitInlineOpen("a.go", false) || a.gitInlinePath != "" {
		t.Fatal("clearGitInline left state")
	}
}

func TestBuildGitDiffPreviewCapsLive(t *testing.T) {
	r := newLiveGitRepo(t)
	var b strings.Builder
	for i := 0; i < 21000; i++ {
		b.WriteString("line ")
		b.WriteString(itoa(i))
		b.WriteString("\n")
	}
	r.write("big.txt", b.String())
	r.run("add", "-A")
	r.run("commit", "-qm", "big")

	var changed strings.Builder
	for i := 0; i < 21000; i++ {
		changed.WriteString("changed ")
		changed.WriteString(itoa(i))
		changed.WriteString("\n")
	}
	r.write("big.txt", changed.String())

	res := buildGitDiffPreview(r.dir, "big.txt", "", false)
	if !res.tooLarge {
		t.Fatalf("21000-line diff not detected as too large (rows %d, raw %d)", len(res.lines), len(res.raw))
	}
	if len(res.lines) != maxGitDiffLines+1 {
		t.Fatalf("capped rows = %d, want %d", len(res.lines), maxGitDiffLines+1)
	}
	if !strings.Contains(res.lines[len(res.lines)-1].Text, "差异过大") {
		t.Fatalf("missing truncation note: %+v", res.lines[len(res.lines)-1])
	}
}

func TestDiffOverlayFallbackLines(t *testing.T) {
	a := newHeadlessApp()
	a.showGitDiffLines(gitChange{Path: "big.txt"}, false, nil)
	if !a.showDiff || a.diffTitle == "" {
		t.Fatalf("fallback overlay state = show:%v title:%q", a.showDiff, a.diffTitle)
	}
	if !strings.Contains(a.diffTitle, "工作区") {
		t.Fatalf("fallback title = %q", a.diffTitle)
	}
	if len(a.diffLines) != 1 {
		t.Fatalf("fallback placeholder rows = %+v", a.diffLines)
	}
}

// TestGitInlineRowHeightPositive pins the fixed row height used by hit testing.
func TestGitInlineRowHeightPositive(t *testing.T) {
	a := newHeadlessApp()
	if h := a.gitInlineRowHeight(headlessContext(100, 100)); h <= 0 {
		t.Fatalf("inline row height = %d", h)
	}
}
