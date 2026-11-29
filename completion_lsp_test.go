package main

// completion_lsp_test.go pins the LSP -> gvcode candidate conversion. The
// tricky part is the position space: LSP counts UTF-16 code units, gvcode
// counts runes, so a textEdit range copied verbatim replaces the wrong text as
// soon as the line contains a non-BMP character.

import (
	"testing"

	"github.com/oligo/gvcode"

	"lumen/internal/lsp"
)

func convertOne(t *testing.T, text string, item lsp.CompletionItem) gvcode.CompletionCandidate {
	t.Helper()
	candidates := convertCompletionItems([]lsp.CompletionItem{item}, text)
	if len(candidates) != 1 {
		t.Fatalf("convertCompletionItems returned %d candidates, want 1", len(candidates))
	}
	return candidates[0]
}

func TestConvertCompletionItemsUTF16Columns(t *testing.T) {
	// Line 0: v(0) a(1) r(2) space(3) 名(4) space(5) =(6) space(7) "(8) 😀(9) "(10)
	// In UTF-16 the emoji occupies units 9 and 10, so column 11 is the closing
	// quote (rune 10).
	text := "var 名 = \"😀\"\n"
	item := lsp.CompletionItem{
		Label: "Println",
		TextEdit: &lsp.CompletionTextEdit{
			Range:   &lsp.Range{Start: lsp.Position{Line: 0, Character: 9}, End: lsp.Position{Line: 0, Character: 11}},
			NewText: "Println",
		},
	}
	candidate := convertOne(t, text, item)
	edit := candidate.TextEdit.EditRange
	if edit.Start.Column != 9 || edit.End.Column != 10 {
		t.Fatalf("edit range = %+v, want rune columns 9..10 (UTF-16 9..11 around the emoji)", edit)
	}
	if edit.Start.Line != 0 || edit.End.Line != 0 {
		t.Fatalf("edit range lines = %d..%d, want 0..0", edit.Start.Line, edit.End.Line)
	}
	if candidate.TextEdit.NewText != "Println" {
		t.Fatalf("new text = %q, want Println", candidate.TextEdit.NewText)
	}
}

func TestConvertCompletionItemsMultiLineRangeUsesLineText(t *testing.T) {
	// The end column must be converted against its own line, not the line the
	// range starts on.
	text := "h😀llo\nworld\n"
	item := lsp.CompletionItem{
		Label: "x",
		TextEdit: &lsp.CompletionTextEdit{
			Range:   &lsp.Range{Start: lsp.Position{Line: 0, Character: 3}, End: lsp.Position{Line: 1, Character: 2}},
			NewText: "x",
		},
	}
	candidate := convertOne(t, text, item)
	edit := candidate.TextEdit.EditRange
	if edit.Start.Line != 0 || edit.Start.Column != 2 {
		t.Fatalf("start = %+v, want line 0 rune column 2", edit.Start)
	}
	if edit.End.Line != 1 || edit.End.Column != 2 {
		t.Fatalf("end = %+v, want line 1 rune column 2", edit.End)
	}
}

func TestConvertCompletionItemsInsertReplaceForms(t *testing.T) {
	text := "fmt.Pr\n"
	// Replace wins over Insert when the server sends the insert/replace form.
	replace := convertOne(t, text, lsp.CompletionItem{
		Label: "Println",
		TextEdit: &lsp.CompletionTextEdit{
			Insert:  &lsp.Range{Start: lsp.Position{}, End: lsp.Position{Line: 0, Character: 6}},
			Replace: &lsp.Range{Start: lsp.Position{}, End: lsp.Position{Line: 0, Character: 4}},
			NewText: "Println",
		},
	})
	if got := replace.TextEdit.EditRange.End.Column; got != 4 {
		t.Fatalf("replace form end column = %d, want 4", got)
	}

	insert := convertOne(t, text, lsp.CompletionItem{
		Label: "Printf",
		TextEdit: &lsp.CompletionTextEdit{
			Insert:  &lsp.Range{Start: lsp.Position{}, End: lsp.Position{Line: 0, Character: 6}},
			NewText: "Printf",
		},
	})
	if got := insert.TextEdit.EditRange.End.Column; got != 6 {
		t.Fatalf("insert form end column = %d, want 6", got)
	}
}

func TestConvertCompletionItemsFallsBackToLabel(t *testing.T) {
	candidate := convertOne(t, "package main\n", lsp.CompletionItem{Label: "main"})
	if candidate.TextEdit.NewText != "main" {
		t.Fatalf("new text = %q, want the label", candidate.TextEdit.NewText)
	}
	if candidate.TextFormat != "plaintext" {
		t.Fatalf("text format = %q, want plaintext", candidate.TextFormat)
	}
	if candidate.TextEdit.EditRange != (gvcode.EditRange{}) {
		t.Fatalf("edit range = %+v, want the zero range", candidate.TextEdit.EditRange)
	}

	snippet := convertOne(t, "package main\n", lsp.CompletionItem{
		Label:            "for",
		InsertText:       "for i := 0; i < n; i++ {\n\t$0\n}",
		InsertTextFormat: lsp.InsertTextFormatSnippet,
		Documentation:    "for loop\n\nmore",
		Kind:             lsp.CompletionItemKindSnippet,
	})
	if snippet.TextFormat != "snippet" {
		t.Fatalf("text format = %q, want snippet", snippet.TextFormat)
	}
	if snippet.Description != "for loop" {
		t.Fatalf("description = %q, want the first documentation line", snippet.Description)
	}
	if snippet.Kind != "snippet" {
		t.Fatalf("kind = %q, want snippet", snippet.Kind)
	}
}

func TestConvertCompletionItemsSkipsBlankLabels(t *testing.T) {
	candidates := convertCompletionItems([]lsp.CompletionItem{
		{Label: "  "},
		{Label: "ok"},
	}, "x\n")
	if len(candidates) != 1 || candidates[0].Label != "ok" {
		t.Fatalf("candidates = %+v, want only the non-blank label", candidates)
	}
	if candidates := convertCompletionItems(nil, ""); candidates != nil {
		t.Fatalf("convertCompletionItems(nil) = %+v, want nil", candidates)
	}
}
