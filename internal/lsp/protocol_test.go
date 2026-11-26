package lsp

import (
	"encoding/json"
	"testing"
)

func TestDecodeHover(t *testing.T) {
	hover, err := decodeHover(json.RawMessage(`{"contents":"hello **world**","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":4}}}`))
	if err != nil {
		t.Fatalf("decodeHover: %v", err)
	}
	if hover == nil {
		t.Fatal("decodeHover returned nil hover")
	}
	if hover.Contents != "hello **world**" {
		t.Errorf("Contents = %q, want %q", hover.Contents, "hello **world**")
	}
	if hover.Kind != MarkupKindMarkdown {
		t.Errorf("Kind = %q, want %q", hover.Kind, MarkupKindMarkdown)
	}
	wantRange := Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 4}}
	if hover.Range == nil || *hover.Range != wantRange {
		t.Errorf("Range = %v, want %v", hover.Range, wantRange)
	}

	hover, err = decodeHover(json.RawMessage(`{"contents":{"kind":"plaintext","value":"raw text"}}`))
	if err != nil {
		t.Fatalf("decodeHover(MarkupContent): %v", err)
	}
	if hover.Contents != "raw text" || hover.Kind != MarkupKindPlainText || hover.Range != nil {
		t.Errorf("MarkupContent hover = %+v", hover)
	}

	hover, err = decodeHover(json.RawMessage(`{"contents":[{"language":"go","value":"func main()"},{"language":"","value":"plain"}]}`))
	if err != nil {
		t.Fatalf("decodeHover(MarkedString[]): %v", err)
	}
	if want := "```go\nfunc main()\n```\n\nplain"; hover.Contents != want {
		t.Errorf("MarkedString[] contents = %q, want %q", hover.Contents, want)
	}

	for _, nilResult := range []json.RawMessage{nil, json.RawMessage(`null`)} {
		hover, err = decodeHover(nilResult)
		if err != nil || hover != nil {
			t.Errorf("decodeHover(%q) = (%v, %v), want (nil, nil)", nilResult, hover, err)
		}
	}

	if _, err := decodeHover(json.RawMessage(`{`)); err == nil {
		t.Error("decodeHover(bad JSON) returned no error")
	}
}

func TestDecodeDefinition(t *testing.T) {
	single, err := decodeDefinition(json.RawMessage(`{"uri":"file:///a.go","range":{"start":{"line":0,"character":1},"end":{"line":0,"character":2}}}`))
	if err != nil {
		t.Fatalf("decodeDefinition(single): %v", err)
	}
	if len(single) != 1 || single[0].URI != "file:///a.go" {
		t.Fatalf("decodeDefinition(single) = %+v", single)
	}

	multiple, err := decodeDefinition(json.RawMessage(`[{"uri":"file:///a.go","range":{"start":{"line":1,"character":0},"end":{"line":1,"character":3}}},{"uri":"file:///b.go","range":{"start":{"line":2,"character":4},"end":{"line":2,"character":6}}}]`))
	if err != nil {
		t.Fatalf("decodeDefinition(array): %v", err)
	}
	if len(multiple) != 2 || multiple[0].URI != "file:///a.go" || multiple[1].URI != "file:///b.go" {
		t.Fatalf("decodeDefinition(array) = %+v", multiple)
	}
	if multiple[1].Range.Start != (Position{Line: 2, Character: 4}) {
		t.Errorf("second location range = %+v", multiple[1].Range)
	}

	links, err := decodeDefinition(json.RawMessage(`[{"targetUri":"file:///c.go","targetRange":{"start":{"line":5,"character":1},"end":{"line":5,"character":4}},"targetSelectionRange":{"start":{"line":5,"character":1},"end":{"line":5,"character":2}}}]`))
	if err != nil {
		t.Fatalf("decodeDefinition(LocationLink[]): %v", err)
	}
	if len(links) != 1 || links[0].URI != "file:///c.go" {
		t.Fatalf("decodeDefinition(LocationLink[]) = %+v", links)
	}
	wantRange := Range{Start: Position{Line: 5, Character: 1}, End: Position{Line: 5, Character: 4}}
	if links[0].Range != wantRange {
		t.Errorf("link range = %+v, want %+v", links[0].Range, wantRange)
	}

	for _, nilResult := range []json.RawMessage{nil, json.RawMessage(`null`)} {
		locations, err := decodeDefinition(nilResult)
		if err != nil || locations != nil {
			t.Errorf("decodeDefinition(%q) = (%v, %v), want (nil, nil)", nilResult, locations, err)
		}
	}
}

func TestDecodeCompletionItems(t *testing.T) {
	raw := json.RawMessage(`{"isIncomplete":false,"items":[` +
		`{"label":"Println","kind":3,"detail":"func(a ...any) (n int, err error)","insertText":"Println",` +
		`"insertTextFormat":1,"documentation":{"kind":"markdown","value":"doc **text**"},` +
		`"textEdit":{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":4}},"newText":"Println"}},` +
		`{"label":"Printf","documentation":"plain docs"}]}`)
	items, err := decodeCompletionItems(raw)
	if err != nil {
		t.Fatalf("decodeCompletionItems(list): %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("decodeCompletionItems(list) returned %d items, want 2", len(items))
	}
	first := items[0]
	if first.Label != "Println" || first.Kind != CompletionItemKindFunction ||
		first.Detail != "func(a ...any) (n int, err error)" ||
		first.InsertText != "Println" || first.InsertTextFormat != InsertTextFormatPlainText {
		t.Errorf("first completion item = %+v", first)
	}
	if first.Documentation != "doc **text**" {
		t.Errorf("first item documentation = %q", first.Documentation)
	}
	if first.TextEdit == nil || first.TextEdit.NewText != "Println" {
		t.Errorf("first item textEdit = %+v", first.TextEdit)
	}
	if items[1].Documentation != "plain docs" {
		t.Errorf("second item documentation = %q", items[1].Documentation)
	}

	arrayItems, err := decodeCompletionItems(json.RawMessage(`[{"label":"solo"}]`))
	if err != nil {
		t.Fatalf("decodeCompletionItems(array): %v", err)
	}
	if len(arrayItems) != 1 || arrayItems[0].Label != "solo" {
		t.Fatalf("decodeCompletionItems(array) = %+v", arrayItems)
	}

	if items, err := decodeCompletionItems(json.RawMessage(`null`)); err != nil || items != nil {
		t.Errorf("decodeCompletionItems(null) = (%v, %v), want (nil, nil)", items, err)
	}
}

func TestDecodeTextDocumentSync(t *testing.T) {
	var capabilities ServerCapabilities
	if err := json.Unmarshal([]byte(`{"textDocumentSync":2}`), &capabilities); err != nil {
		t.Fatalf("unmarshal integer textDocumentSync: %v", err)
	}
	if capabilities.TextDocumentSync.Change != TextDocumentSyncIncremental || !capabilities.TextDocumentSync.OpenClose {
		t.Errorf("integer textDocumentSync decoded as %+v", capabilities.TextDocumentSync)
	}

	capabilities = ServerCapabilities{}
	if err := json.Unmarshal([]byte(`{"textDocumentSync":{"openClose":true,"change":1,"save":{"includeText":true}}}`), &capabilities); err != nil {
		t.Fatalf("unmarshal options textDocumentSync: %v", err)
	}
	sync := capabilities.TextDocumentSync
	if !sync.OpenClose || sync.Change != TextDocumentSyncFull {
		t.Errorf("options textDocumentSync decoded as %+v", sync)
	}
	if sync.Save == nil || !sync.Save.IncludeText {
		t.Errorf("textDocumentSync.save = %+v, want includeText", sync.Save)
	}

	capabilities = ServerCapabilities{}
	if err := json.Unmarshal([]byte(`{"textDocumentSync":null}`), &capabilities); err != nil {
		t.Fatalf("unmarshal null textDocumentSync: %v", err)
	}
	if capabilities.TextDocumentSync != (TextDocumentSync{}) {
		t.Errorf("null textDocumentSync decoded as %+v", capabilities.TextDocumentSync)
	}
}

func TestRPCError(t *testing.T) {
	var rpcErr *RPCError
	if got := rpcErr.Error(); got != "lsp: json-rpc error" {
		t.Errorf("nil RPCError.Error() = %q", got)
	}
	rpcErr = &RPCError{Code: -32601, Message: "method not found"}
	if got, want := rpcErr.Error(), "lsp: json-rpc error -32601: method not found"; got != want {
		t.Errorf("RPCError.Error() = %q, want %q", got, want)
	}
}
