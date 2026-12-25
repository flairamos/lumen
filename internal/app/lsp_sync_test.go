package app

// lsp_sync_test.go covers the pure glue between gvcode and the LSP protocol:
// document synchronisation (minimal didChange ranges), position conversion,
// text edit application, workspace edit collection, the picker item builders and
// the status/error classification. Keeping these as unit tests means the
// asynchronous request plumbing can change without losing coverage of the
// conversions that are easy to get subtly wrong.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oligo/gvcode"

	"lumen/internal/lsp"
)

func testRange(startLine, startChar, endLine, endChar int) lsp.Range {
	return lsp.Range{
		Start: lsp.Position{Line: startLine, Character: startChar},
		End:   lsp.Position{Line: endLine, Character: endChar},
	}
}

func TestSingleTextChange(t *testing.T) {
	cases := []struct {
		old, new string
		changed  bool
		start    int
		oldEnd   int
		insert   string
	}{
		{"same", "same", false, 0, 0, ""},
		{"hello", "hello world", true, 5, 5, " world"},
		{"hello world", "hello", true, 5, 11, ""},
		{"你好世界", "你好lumen世界", true, 6, 6, "lumen"},
		// Deleting the middle of a multi-byte rune must stay on a UTF-8
		// boundary, otherwise the incremental range addresses half a rune.
		{"a😀b", "ab", true, 1, 5, ""},
		{"a😀b", "a😀cb", true, 5, 5, "c"},
	}
	for _, c := range cases {
		ch, changed := singleTextChange(c.old, c.new)
		if changed != c.changed {
			t.Errorf("singleTextChange(%q,%q) changed=%v, want %v", c.old, c.new, changed, c.changed)
			continue
		}
		if !changed {
			continue
		}
		if ch.Start != c.start || ch.End != c.oldEnd || ch.NewText != c.insert {
			t.Errorf("singleTextChange(%q,%q) = %+v, want start=%d end=%d text=%q", c.old, c.new, ch, c.start, c.oldEnd, c.insert)
		}
		if ch.Start < 0 || ch.End > len(c.old) || ch.Start > ch.End {
			t.Errorf("singleTextChange(%q,%q) produced an invalid range %+v", c.old, c.new, ch)
		}
	}
}

func TestLSPRangeForBytes(t *testing.T) {
	text := "你好\nworld"
	r := lsp.OffsetToPosition(text, 7) // byte 7 is 'r' in "world"? clamp to rune boundary
	if r.Line != 1 {
		t.Fatalf("line = %d, want 1", r.Line)
	}
	if r.Character < 0 {
		t.Fatalf("character = %d", r.Character)
	}
	// UTF-16 columns: the CJK line has two characters but six bytes, so byte
	// offset 7 (after the newline) is line 1, character 0.
	if got := lsp.OffsetToPosition("中文\nx", 7); got.Line != 1 || got.Character != 0 {
		t.Fatalf("OffsetToPosition after a CJK line = %+v, want line 1 character 0", got)
	}
}

func TestLSPPositionToRuneOffsetAndLine(t *testing.T) {
	text := "a\nbc\r\nd"
	cases := []struct {
		pos      lsp.Position
		offset   int
		lineText string
	}{
		{lsp.Position{Line: 0, Character: 0}, 0, "a"},
		{lsp.Position{Line: 0, Character: 1}, 1, "a"},
		{lsp.Position{Line: 1, Character: 0}, 2, "bc"},
		{lsp.Position{Line: 1, Character: 2}, 4, "bc"},
		{lsp.Position{Line: 2, Character: 0}, 6, "d"},
		{lsp.Position{Line: 9, Character: 0}, -1, ""},
		{lsp.Position{Line: -1, Character: 0}, -1, ""},
		{lsp.Position{Line: 0, Character: -1}, -1, ""},
	}
	for _, c := range cases {
		offset, lineText := lspPositionToRuneOffsetAndLine(text, c.pos)
		if offset != c.offset || lineText != c.lineText {
			t.Errorf("lspPositionToRuneOffsetAndLine(%+v) = (%d, %q), want (%d, %q)", c.pos, offset, lineText, c.offset, c.lineText)
		}
	}

	// UTF-16 columns above U+FFFF: the emoji occupies two code units, and a
	// column between the halves rounds down to the rune that contains it.
	emoji := "x😀y"
	for _, c := range []struct {
		column int
		offset int
	}{
		{1, 1}, // start of the emoji
		{2, 1}, // between the surrogate halves
		{3, 2}, // the y after the emoji
	} {
		if offset, line := lspPositionToRuneOffsetAndLine(emoji, lsp.Position{Line: 0, Character: c.column}); offset != c.offset || line != emoji {
			t.Errorf("offset for UTF-16 column %d = (%d, %q), want offset %d", c.column, offset, line, c.offset)
		}
	}
	if offset := lspPositionToRuneOffset("abc", lsp.Position{Line: 0, Character: 99}); offset != 3 {
		t.Errorf("clamped offset = %d, want 3", offset)
	}
}

func TestApplyLSPEdits(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		edits []lsp.TextEdit
		want  string
	}{
		{
			name: "two edits on different lines",
			src:  "package main\n\nfunc main() {}\n",
			edits: []lsp.TextEdit{
				{Range: testRange(0, 0, 0, 12), NewText: "package demo"},
				{Range: testRange(2, 5, 2, 9), NewText: "Main"},
			},
			want: "package demo\n\nfunc Main() {}\n",
		},
		{
			name:  "insert at end of file",
			src:   "a\n",
			edits: []lsp.TextEdit{{Range: testRange(1, 0, 1, 0), NewText: "b\n"}},
			want:  "a\nb\n",
		},
		{
			name:  "deletes everything",
			src:   "gone",
			edits: []lsp.TextEdit{{Range: testRange(0, 0, 0, 4), NewText: ""}},
			want:  "",
		},
		{
			name:  "utf16 columns around an emoji",
			src:   "var 名 = \"😀\"\n",
			edits: []lsp.TextEdit{{Range: testRange(0, 9, 0, 11), NewText: "x"}},
			want:  "var 名 = \"x\"\n",
		},
		{
			name:  "out of range edits are ignored",
			src:   "abc",
			edits: []lsp.TextEdit{{Range: testRange(5, 0, 5, 0), NewText: "x"}},
			want:  "abc",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := applyLSPEdits(c.src, c.edits); got != c.want {
				t.Fatalf("applyLSPEdits(%q) = %q, want %q", c.src, got, c.want)
			}
		})
	}
}

func TestApplyWorkspaceTextEdits(t *testing.T) {
	src := "one\ntwo\nthree\n"
	edits := []lsp.TextEdit{
		{Range: testRange(1, 0, 1, 3), NewText: "TWO"},
		{Range: testRange(2, 0, 2, 5), NewText: "THREE"},
	}
	got, first, count := applyWorkspaceTextEdits(src, edits)
	if got != "one\nTWO\nTHREE\n" {
		t.Fatalf("applyWorkspaceTextEdits = %q, want %q", got, "one\nTWO\nTHREE\n")
	}
	if first != 4 {
		t.Fatalf("first edited rune offset = %d, want 4", first)
	}
	if count != 2 {
		t.Fatalf("applied edits = %d, want 2", count)
	}

	// An edit that cannot be converted is dropped, and the count reflects it.
	got, first, count = applyWorkspaceTextEdits("abc", []lsp.TextEdit{{Range: testRange(3, 5, 3, 9), NewText: "x"}})
	if got != "abc" || first != -1 || count != 0 {
		t.Fatalf("out-of-range edit = (%q, %d, %d), want (abc, -1, 0)", got, first, count)
	}
}

func TestCollectWorkspaceEdit(t *testing.T) {
	version := 7
	edit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			"file:///b.go": {{Range: testRange(0, 0, 0, 1), NewText: "b"}},
		},
		DocumentChanges: []lsp.TextDocumentEdit{
			{
				TextDocument: lsp.OptionalVersionedTextDocumentIdentifier{URI: "file:///a.go", Version: &version},
				Edits:        []lsp.TextEdit{{Range: testRange(1, 0, 1, 1), NewText: "a"}},
			},
			{
				TextDocument: lsp.OptionalVersionedTextDocumentIdentifier{URI: "file:///c.go"},
				Edits:        []lsp.TextEdit{{Range: testRange(2, 0, 2, 1), NewText: "c"}},
			},
		},
	}
	docs := collectWorkspaceEdit(edit)
	if len(docs) != 3 {
		t.Fatalf("collectWorkspaceEdit returned %d documents, want 3", len(docs))
	}
	// Sorted by URI so application order (and tests) stay deterministic.
	if docs[0].uri != "file:///a.go" || docs[1].uri != "file:///b.go" || docs[2].uri != "file:///c.go" {
		t.Fatalf("document order = %q, %q, %q", docs[0].uri, docs[1].uri, docs[2].uri)
	}
	if !docs[0].versioned || docs[0].version != 7 {
		t.Errorf("a.go version = (%d, %v), want (7, true)", docs[0].version, docs[0].versioned)
	}
	if docs[1].versioned {
		t.Error("b.go came from the changes map and must not be version checked")
	}
	if docs[2].versioned {
		t.Error("c.go has no version and must not be version checked")
	}

	if docs := collectWorkspaceEdit(nil); docs != nil {
		t.Fatalf("collectWorkspaceEdit(nil) = %+v, want nil", docs)
	}
	empty := &lsp.WorkspaceEdit{Changes: map[string][]lsp.TextEdit{"file:///empty.go": {}}}
	if docs := collectWorkspaceEdit(empty); len(docs) != 0 {
		t.Fatalf("collectWorkspaceEdit(empty edits) = %+v, want none", docs)
	}
}

func TestLSPErrorStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"timeout", fmt.Errorf("lsp_service: Hover: %w", context.DeadlineExceeded), "超时"},
		{"canceled", context.Canceled, "已取消"},
		{"closed", fmt.Errorf("lsp_service: Hover: %w", lsp.ErrClosed), "gopls 已退出"},
		{"stopped", errLSPServiceStopped, "gopls 未启动"},
		{"starting", errLSPServiceStarting, "gopls 正在启动"},
		{"not open", errLSPDocumentClosed, "尚未同步该文件"},
		{"other", errors.New("json-rpc error -32601"), "json-rpc error -32601"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := lspErrorStatus("转到定义", c.err)
			if c.err == nil {
				if got != "" {
					t.Fatalf("lspErrorStatus(nil) = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, c.want) {
				t.Fatalf("lspErrorStatus(%v) = %q, want it to contain %q", c.err, got, c.want)
			}
			// A real failure must never be reported as "no result".
			if strings.Contains(got, "未找到") || strings.Contains(got, "没有") {
				t.Fatalf("failure was collapsed into a no-result message: %q", got)
			}
		})
	}
}

func TestLSPUnavailableStatus(t *testing.T) {
	app := &App{}
	if got := app.lspUnavailableStatus("转到定义"); !strings.Contains(got, "未配置") {
		t.Fatalf("lspUnavailableStatus without a service = %q", got)
	}
	service := newLSPService(app)
	app.lsp = service
	if got := app.lspUnavailableStatus("转到定义"); !strings.Contains(got, "未启动") {
		t.Fatalf("lspUnavailableStatus before Start = %q", got)
	}
	// A published but not yet initialized client is "starting", not "stopped".
	service.mu.Lock()
	epoch := service.stopEpoch
	service.mu.Unlock()
	if !service.attachClient(lsp.Dial(nil), epoch, service.workspaceRoot, service.configuredGopls) {
		t.Fatal("attachClient rejected a fresh client")
	}
	if got := app.lspUnavailableStatus("转到定义"); !strings.Contains(got, "正在启动") {
		t.Fatalf("lspUnavailableStatus while starting = %q", got)
	}
	service.setStatus(lspStateFailed, lspStatusFailedPrefix+"boom")
	if got := app.lspUnavailableStatus("转到定义"); !strings.Contains(got, "启动失败") {
		t.Fatalf("lspUnavailableStatus after a failed start = %q", got)
	}
	service.detachClient()
	if got := app.lspUnavailableStatus("转到定义"); !strings.Contains(got, "已停止") {
		t.Fatalf("lspUnavailableStatus after Stop = %q", got)
	}
	if app.lspReady() {
		t.Error("lspReady() = true for a stopped service")
	}
}

func TestReferenceItems(t *testing.T) {
	root := t.TempDir()
	app := &App{root: root}
	path := filepath.Join(root, "a.go")
	locations := []lsp.Location{
		{URI: lsp.PathToURI(path), Range: testRange(4, 2, 4, 5)},
		{URI: lsp.PathToURI(filepath.Join(root, "sub", "b.go")), Range: testRange(9, 0, 9, 3)},
	}
	items := app.referenceItems(locations)
	if len(items) != 2 {
		t.Fatalf("referenceItems returned %d items, want 2", len(items))
	}
	if items[0].Label != "a.go:5:3" {
		t.Errorf("first label = %q, want a.go:5:3", items[0].Label)
	}
	if items[0].Detail != "a.go" {
		t.Errorf("first detail = %q, want a.go", items[0].Detail)
	}
	if items[1].Label != "b.go:10:1" {
		t.Errorf("second label = %q, want b.go:10:1", items[1].Label)
	}
	if items[1].Detail != "sub/b.go" {
		t.Errorf("second detail = %q, want sub/b.go", items[1].Detail)
	}
}

func TestSymbolItemsIndentAndDetail(t *testing.T) {
	app := &App{}
	symbols := []lsp.DocumentSymbol{
		{
			Name:           "Server",
			Kind:           23,
			SelectionRange: testRange(2, 5, 2, 11),
			Children: []lsp.DocumentSymbol{
				{Name: "Start", Kind: 6, SelectionRange: testRange(6, 8, 6, 13)},
			},
		},
	}
	items := app.symbolItems("x.go", symbols)
	if len(items) != 2 {
		t.Fatalf("symbolItems returned %d items, want 2", len(items))
	}
	if items[0].Label != "Server" || items[0].Detail != "第 3 行" {
		t.Errorf("parent item = %+v", items[0])
	}
	if items[1].Label != "  Start" || items[1].Detail != "第 7 行" {
		t.Errorf("child item = %+v, want an indented label", items[1])
	}
	if items[0].Icon != "struct" || items[1].Icon != "method" {
		t.Errorf("icons = %q, %q", items[0].Icon, items[1].Icon)
	}
	if items := app.symbolItems("x.go", nil); len(items) != 0 {
		t.Fatalf("symbolItems(nil) = %d items, want 0", len(items))
	}
}

func TestCodeActionItems(t *testing.T) {
	app := &App{root: t.TempDir()}
	actions := []lsp.CodeAction{
		{Title: "Add import", Kind: "quickfix", Edit: &lsp.WorkspaceEdit{}},
		{Title: "Run test", Command: &lsp.Command{Title: "Run test", Command: "gopls.run_tests"}},
		{Title: "Nothing"},
	}
	items := app.codeActionItems(actions, nil)
	if len(items) != 3 {
		t.Fatalf("codeActionItems returned %d items, want 3", len(items))
	}
	if items[0].Label != "Add import" || items[0].Detail != "quickfix" {
		t.Errorf("first item = %+v", items[0])
	}
	// The default kind keeps an unkinded fix recognizable.
	if items[2].Detail != "quickfix" {
		t.Errorf("un-kinded action detail = %q, want quickfix", items[2].Detail)
	}
	items[1].Run()
	if !strings.Contains(app.status, "gopls.run_tests") && !strings.Contains(app.status, "Run test") {
		t.Errorf("command action status = %q, want it to name the unsupported command", app.status)
	}
	items[2].Run()
	if !strings.Contains(app.status, "没有可用的编辑") {
		t.Errorf("empty action status = %q, want a no-edit message", app.status)
	}
	items[0].Run()
	// An empty workspace edit must not panic without a running service.
	if !strings.Contains(app.status, "没有") {
		t.Errorf("empty edit status = %q", app.status)
	}
}

func TestApplyWorkspaceEditSkipsStaleVersion(t *testing.T) {
	root := t.TempDir()
	app := &App{root: root}
	app.lsp = newLSPService(app)
	path := filepath.Join(root, "a.go")
	version := 3
	edit := &lsp.WorkspaceEdit{
		DocumentChanges: []lsp.TextDocumentEdit{{
			TextDocument: lsp.OptionalVersionedTextDocumentIdentifier{URI: lsp.PathToURI(path), Version: &version},
			Edits:        []lsp.TextEdit{{Range: testRange(0, 0, 0, 3), NewText: "new"}},
		}},
	}
	// The service has never opened (or versioned) the document, so the version
	// check cannot pass and the edit must be skipped rather than applied to a
	// buffer the server did not compute it against.
	applied, skipped := app.applyWorkspaceEdit(edit, nil)
	if applied != 0 || skipped != 1 {
		t.Fatalf("applyWorkspaceEdit = (%d, %d), want (0, 1)", applied, skipped)
	}
	if !strings.Contains(app.status, "没有") {
		t.Fatalf("status = %q, want a no-edit message", app.status)
	}
}

func TestFilterAndRankCandidates(t *testing.T) {
	candidates := []gvcode.CompletionCandidate{
		{Label: "Println", FilterText: "println", SortText: "2"},
		{Label: "Printf", FilterText: "printf", SortText: "1"},
		{Label: "Sprintf", FilterText: "sprintf", SortText: "3"},
		// FilterText, when present, is what gopls wants matched; the label
		// must not make this item appear for "hid".
		{Label: "Hidden", FilterText: "xyz"},
	}
	out := filterAndRankCandidates("pri", candidates)
	if len(out) != 3 {
		t.Fatalf("filtered %d candidates, want 3: %+v", len(out), out)
	}
	// Prefix matches rank before mid-word matches; SortText breaks the tie.
	if out[0].Label != "Printf" || out[1].Label != "Println" || out[2].Label != "Sprintf" {
		t.Fatalf("ranking = %q, %q, %q; want Printf, Println, Sprintf", out[0].Label, out[1].Label, out[2].Label)
	}
	if out := filterAndRankCandidates("hid", candidates); len(out) != 0 {
		t.Fatalf("label was used although FilterText exists: %+v", out)
	}
	if out := filterAndRankCandidates("xyz", candidates); len(out) != 1 || out[0].Label != "Hidden" {
		t.Fatalf("FilterText match = %+v, want Hidden", out)
	}
	if out := filterAndRankCandidates("", candidates); len(out) != len(candidates) {
		t.Fatalf("empty pattern returned %d candidates, want %d", len(out), len(candidates))
	}
	if out := filterAndRankCandidates("zzz", candidates); len(out) != 0 {
		t.Fatalf("non-matching pattern returned %d candidates, want 0", len(out))
	}
}

func TestFilterAndRankCandidatesLimit(t *testing.T) {
	candidates := make([]gvcode.CompletionCandidate, 0, 260)
	for i := 0; i < 260; i++ {
		candidates = append(candidates, gvcode.CompletionCandidate{
			Label: fmt.Sprintf("item%03d", i),
		})
	}
	if out := filterAndRankCandidates("item", candidates); len(out) != 200 {
		t.Fatalf("filtered list has %d entries, want the 200 entry cap", len(out))
	}
}
