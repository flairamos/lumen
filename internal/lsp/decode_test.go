package lsp

// decode_test.go covers the result-shape unions the protocol allows: code
// actions (CodeAction | Command), document symbols (DocumentSymbol[] |
// SymbolInformation[]), references and rename. These shapes are easy to get
// subtly wrong (a "successful" decode into the wrong struct), so they are
// pinned here instead of relying on a live gopls.

import (
	"encoding/json"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, raw string) json.RawMessage {
	t.Helper()
	if !json.Valid([]byte(raw)) {
		t.Fatalf("test fixture is not valid JSON: %s", raw)
	}
	return json.RawMessage(raw)
}

func TestDecodeDocumentSymbolsHierarchical(t *testing.T) {
	raw := mustJSON(t, `[
		{
			"name": "Server",
			"detail": "type",
			"kind": 23,
			"range": {"start": {"line": 0, "character": 0}, "end": {"line": 20, "character": 1}},
			"selectionRange": {"start": {"line": 0, "character": 5}, "end": {"line": 0, "character": 11}},
			"children": [
				{
					"name": "Start",
					"kind": 6,
					"range": {"start": {"line": 3, "character": 0}, "end": {"line": 8, "character": 1}},
					"selectionRange": {"start": {"line": 3, "character": 8}, "end": {"line": 3, "character": 13}}
				}
			]
		}
	]`)
	symbols, err := decodeDocumentSymbols(raw)
	if err != nil {
		t.Fatalf("decodeDocumentSymbols: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("decoded %d symbols, want 1", len(symbols))
	}
	symbol := symbols[0]
	if symbol.Name != "Server" || symbol.Kind != 23 || symbol.Detail != "type" {
		t.Errorf("symbol = %+v", symbol)
	}
	if got, want := symbol.SelectionRange.Start.Line, 0; got != want {
		t.Errorf("selection line = %d, want %d", got, want)
	}
	if len(symbol.Children) != 1 {
		t.Fatalf("children = %d, want 1", len(symbol.Children))
	}
	child := symbol.Children[0]
	if child.Name != "Start" || child.SelectionRange.Start.Character != 8 {
		t.Errorf("child = %+v", child)
	}
}

func TestDecodeDocumentSymbolsLegacySymbolInformation(t *testing.T) {
	// The legacy flat form has no range/selectionRange fields. Decoding it as
	// DocumentSymbol silently produced a zero range, which made Ctrl+F12 jump
	// to the top of the file; the location must be lifted instead.
	raw := mustJSON(t, `[
		{
			"name": "main",
			"kind": 12,
			"containerName": "cmd",
			"location": {
				"uri": "file:///C:/work/main.go",
				"range": {"start": {"line": 4, "character": 1}, "end": {"line": 4, "character": 5}}
			}
		}
	]`)
	symbols, err := decodeDocumentSymbols(raw)
	if err != nil {
		t.Fatalf("decodeDocumentSymbols: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("decoded %d symbols, want 1", len(symbols))
	}
	symbol := symbols[0]
	if symbol.Name != "main" || symbol.Kind != 12 || symbol.Detail != "cmd" {
		t.Errorf("symbol = %+v", symbol)
	}
	want := Range{Start: Position{Line: 4, Character: 1}, End: Position{Line: 4, Character: 5}}
	if symbol.Range != want {
		t.Errorf("range = %+v, want %+v", symbol.Range, want)
	}
	if symbol.SelectionRange != want {
		t.Errorf("selectionRange = %+v, want %+v", symbol.SelectionRange, want)
	}
}

func TestDecodeDocumentSymbolsMixedAndNull(t *testing.T) {
	raw := mustJSON(t, `[
		null,
		{"name": "A", "kind": 12, "range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 3}}, "selectionRange": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 1}}},
		{"name": "B", "kind": 13, "location": {"uri": "file:///b.go", "range": {"start": {"line": 9, "character": 0}, "end": {"line": 9, "character": 3}}}}
	]`)
	symbols, err := decodeDocumentSymbols(raw)
	if err != nil {
		t.Fatalf("decodeDocumentSymbols: %v", err)
	}
	if len(symbols) != 2 {
		t.Fatalf("decoded %d symbols, want 2", len(symbols))
	}
	if symbols[0].SelectionRange.Start.Line != 1 || symbols[1].SelectionRange.Start.Line != 9 {
		t.Errorf("symbols = %+v", symbols)
	}
	if symbols, err := decodeDocumentSymbols(mustJSON(t, `null`)); err != nil || symbols != nil {
		t.Errorf("null result = (%v, %v), want (nil, nil)", symbols, err)
	}
	if _, err := decodeDocumentSymbols(mustJSON(t, `{}`)); err == nil {
		t.Error("object result did not fail")
	}
}

func TestDecodeCodeActionLiteral(t *testing.T) {
	raw := mustJSON(t, `[
		{
			"title": "Add missing import",
			"kind": "quickfix",
			"diagnostics": [{"range": {"start": {"line": 3, "character": 2}, "end": {"line": 3, "character": 5}}, "message": "undefined: fmt"}],
			"edit": {
				"changes": {
					"file:///C:/work/main.go": [
						{"range": {"start": {"line": 2, "character": 0}, "end": {"line": 2, "character": 0}}, "newText": "import \"fmt\"\n"}
					]
				}
			}
		}
	]`)
	actions, err := decodeCodeActions(raw)
	if err != nil {
		t.Fatalf("decodeCodeActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("decoded %d actions, want 1", len(actions))
	}
	action := actions[0]
	if action.Title != "Add missing import" || action.Kind != "quickfix" {
		t.Errorf("action = %+v", action)
	}
	if action.Edit == nil || len(action.Edit.Changes["file:///C:/work/main.go"]) != 1 {
		t.Fatalf("edit = %+v, want one text edit", action.Edit)
	}
	if len(action.Diagnostics) != 1 || action.Diagnostics[0].Message != "undefined: fmt" {
		t.Errorf("diagnostics = %+v", action.Diagnostics)
	}
	if action.Command != nil {
		t.Errorf("command = %+v, want nil", action.Command)
	}
}

func TestDecodeCodeActionCommandUnion(t *testing.T) {
	// A bare Command result entry is legal and must not be lost: without the
	// literal support capability that is the only shape some servers send.
	raw := mustJSON(t, `[
		{"title": "Run test", "command": "gopls.run_tests", "arguments": [{"uri": "file:///a_test.go"}]}
	]`)
	actions, err := decodeCodeActions(raw)
	if err != nil {
		t.Fatalf("decodeCodeActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("decoded %d actions, want 1", len(actions))
	}
	action := actions[0]
	if action.Command == nil {
		t.Fatal("command = nil, want the bare Command result normalized into a CodeAction")
	}
	if action.Command.Title != "Run test" || action.Command.Command != "gopls.run_tests" {
		t.Errorf("command = %+v", action.Command)
	}
	if len(action.Command.Arguments) != 1 {
		t.Errorf("arguments = %v, want 1", action.Command.Arguments)
	}
}

func TestDecodeCodeActionEmbeddedCommandObject(t *testing.T) {
	raw := mustJSON(t, `[
		{
			"title": "Organize imports",
			"kind": "source.organizeImports",
			"command": {"title": "gopls.organizeImports", "command": "gopls.organizeImports", "arguments": []}
		}
	]`)
	actions, err := decodeCodeActions(raw)
	if err != nil {
		t.Fatalf("decodeCodeActions: %v", err)
	}
	if len(actions) != 1 || actions[0].Command == nil {
		t.Fatalf("actions = %+v", actions)
	}
	if actions[0].Command.Command != "gopls.organizeImports" {
		t.Errorf("command = %+v", actions[0].Command)
	}
	if actions, err := decodeCodeActions(mustJSON(t, `null`)); err != nil || actions != nil {
		t.Errorf("null result = (%v, %v), want (nil, nil)", actions, err)
	}
	if _, err := decodeCodeActions(mustJSON(t, `3`)); err == nil {
		t.Error("numeric result did not fail")
	}
}

func TestDecodeRenameNullIsError(t *testing.T) {
	if _, err := decodeRename(mustJSON(t, `null`)); err == nil {
		t.Fatal("decodeRename(null) returned no error; a null rename is a refusal, not a no-op edit")
	}
	edit, err := decodeRename(mustJSON(t, `{"changes":{}}`))
	if err != nil {
		t.Fatalf("decodeRename: %v", err)
	}
	if edit == nil || edit.Changes == nil {
		t.Fatalf("edit = %+v", edit)
	}
	if _, err := decodeRename(mustJSON(t, `[]`)); err == nil {
		t.Error("array rename result did not fail")
	}
}

func TestDecodeRenameDocumentChangesVersions(t *testing.T) {
	raw := mustJSON(t, `{
		"documentChanges": [
			{
				"textDocument": {"uri": "file:///C:/work/a.go", "version": 7},
				"edits": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 1}}, "newText": "b"}]
			},
			{
				"textDocument": {"uri": "file:///C:/work/b.go", "version": null},
				"edits": [{"range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 1}}, "newText": "c"}]
			},
			{"kind": "create", "uri": "file:///C:/work/new.go"},
			{"kind": "rename", "oldUri": "file:///C:/work/old.go", "newUri": "file:///C:/work/renamed.go"}
		]
	}`)
	edit, err := decodeRename(raw)
	if err != nil {
		t.Fatalf("decodeRename: %v", err)
	}
	if len(edit.DocumentChanges) != 2 {
		t.Fatalf("documentChanges = %d, want 2 text edits (resource ops dropped)", len(edit.DocumentChanges))
	}
	first := edit.DocumentChanges[0]
	if first.TextDocument.URI != "file:///C:/work/a.go" {
		t.Errorf("first uri = %q", first.TextDocument.URI)
	}
	if first.TextDocument.Version == nil || *first.TextDocument.Version != 7 {
		t.Errorf("first version = %v, want 7", first.TextDocument.Version)
	}
	if second := edit.DocumentChanges[1]; second.TextDocument.Version != nil {
		t.Errorf("null version decoded as %v, want nil", *second.TextDocument.Version)
	}
}

func TestDecodeReferences(t *testing.T) {
	raw := mustJSON(t, `[
		{"uri": "file:///C:/work/a.go", "range": {"start": {"line": 1, "character": 2}, "end": {"line": 1, "character": 5}}},
		{"uri": "file:///C:/work/b.go", "range": {"start": {"line": 9, "character": 0}, "end": {"line": 9, "character": 3}}}
	]`)
	locations, err := decodeReferences(raw)
	if err != nil {
		t.Fatalf("decodeReferences: %v", err)
	}
	if len(locations) != 2 || locations[1].Range.Start.Line != 9 {
		t.Fatalf("locations = %+v", locations)
	}
	if locations, err := decodeReferences(mustJSON(t, `null`)); err != nil || locations != nil {
		t.Errorf("null result = (%v, %v), want (nil, nil)", locations, err)
	}
	if _, err := decodeReferences(mustJSON(t, `{}`)); err == nil {
		t.Error("object result did not fail")
	}
}

func TestInitializeParamsAdvertiseCodeActionLiterals(t *testing.T) {
	params, _ := makeInitializeParams("")
	capabilities := params.Capabilities.TextDocument.CodeAction
	if capabilities.CodeActionLiteralSupport == nil {
		t.Fatal("codeActionLiteralSupport is missing from the initialize capabilities")
	}
	kinds := strings.Join(capabilities.CodeActionLiteralSupport.CodeActionKind.ValueSet, ",")
	for _, want := range []string{"quickfix", "refactor", "source.organizeImports"} {
		if !strings.Contains(kinds, want) {
			t.Errorf("codeActionKind.valueSet = %q, want it to contain %q", kinds, want)
		}
	}
}
