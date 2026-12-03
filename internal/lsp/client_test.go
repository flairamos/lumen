package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedMessage is a request or notification the fake server received.
type recordedMessage struct {
	method string
	params json.RawMessage
}

// receivedResponse is a response the fake server received for one of its own
// requests.
type receivedResponse struct {
	id     json.RawMessage
	result json.RawMessage
	errRaw json.RawMessage
}

// fakeServer is a minimal LSP server speaking JSON-RPC over a net.Pipe. It uses
// its own frame parser so the client's writer is verified independently of the
// client's reader.
type fakeServer struct {
	conn net.Conn
	br   *bufio.Reader

	writeMu sync.Mutex

	dropMu sync.Mutex
	drop   map[string]bool

	resultMu sync.Mutex
	results  map[string]any

	requests  chan recordedMessage
	responses chan receivedResponse
	done      chan struct{}
}

func startFakeServer(conn net.Conn) *fakeServer {
	server := &fakeServer{
		conn:      conn,
		br:        bufio.NewReader(conn),
		drop:      make(map[string]bool),
		results:   make(map[string]any),
		requests:  make(chan recordedMessage, 64),
		responses: make(chan receivedResponse, 16),
		done:      make(chan struct{}),
	}
	go server.serve()
	return server
}

func (s *fakeServer) serve() {
	defer close(s.done)
	defer s.conn.Close()
	for {
		payload, err := readTestFrame(s.br)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(payload, &message); err != nil {
			return
		}
		if message.Method == "" {
			if len(message.ID) > 0 {
				select {
				case s.responses <- receivedResponse{id: message.ID, result: message.Result, errRaw: message.Error}:
				case <-time.After(5 * time.Second):
					return
				}
			}
			continue
		}
		select {
		case s.requests <- recordedMessage{method: message.Method, params: message.Params}:
		case <-time.After(5 * time.Second):
			return
		}
		if len(message.ID) == 0 || string(message.ID) == "null" || s.isDropped(message.Method) {
			continue
		}
		s.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      message.ID,
			"result":  s.resultFor(message.Method),
		})
	}
}

func (s *fakeServer) resultFor(method string) any {
	s.resultMu.Lock()
	override, hasOverride := s.results[method]
	s.resultMu.Unlock()
	if hasOverride {
		return override
	}
	switch method {
	case "initialize":
		return map[string]any{
			"capabilities": map[string]any{
				"positionEncoding":           "utf-16",
				"textDocumentSync":           map[string]any{"openClose": true, "change": 2, "save": true},
				"hoverProvider":              true,
				"definitionProvider":         true,
				"completionProvider":         map[string]any{"triggerCharacters": []string{"."}},
				"documentFormattingProvider": true,
			},
			"serverInfo": map[string]any{"name": "fake-gopls", "version": "0.0.0-test"},
		}
	case "textDocument/definition":
		return []map[string]any{{
			"uri": "file:///C:/work/main.go",
			"range": map[string]any{
				"start": map[string]int{"line": 1, "character": 2},
				"end":   map[string]int{"line": 1, "character": 8},
			},
		}}
	case "textDocument/references":
		return []map[string]any{
			{
				"uri": "file:///C:/work/main.go",
				"range": map[string]any{
					"start": map[string]int{"line": 4, "character": 1},
					"end":   map[string]int{"line": 4, "character": 5},
				},
			},
			{
				"uri": "file:///C:/work/other.go",
				"range": map[string]any{
					"start": map[string]int{"line": 9, "character": 0},
					"end":   map[string]int{"line": 9, "character": 4},
				},
			},
		}
	case "textDocument/rename":
		return map[string]any{
			"documentChanges": []map[string]any{{
				"textDocument": map[string]any{"uri": "file:///C:/work/main.go", "version": 3},
				"edits": []map[string]any{{
					"range": map[string]any{
						"start": map[string]int{"line": 1, "character": 2},
						"end":   map[string]int{"line": 1, "character": 5},
					},
					"newText": "renamed",
				}},
			}},
		}
	case "textDocument/codeAction":
		return []any{
			map[string]any{
				"title": "Add import",
				"kind":  "quickfix",
				"edit": map[string]any{
					"changes": map[string]any{
						"file:///C:/work/main.go": []map[string]any{{
							"range": map[string]any{
								"start": map[string]int{"line": 0, "character": 0},
								"end":   map[string]int{"line": 0, "character": 0},
							},
							"newText": "import \"fmt\"\n",
						}},
					},
				},
			},
			map[string]any{"title": "Run test", "command": "gopls.run_tests", "arguments": []any{"x"}},
		}
	case "textDocument/documentSymbol":
		// The legacy flat form: decoding this as DocumentSymbol used to leave a
		// zero range behind.
		return []map[string]any{{
			"name":          "main",
			"kind":          12,
			"containerName": "cmd",
			"location": map[string]any{
				"uri": "file:///C:/work/main.go",
				"range": map[string]any{
					"start": map[string]int{"line": 12, "character": 0},
					"end":   map[string]int{"line": 12, "character": 4},
				},
			},
		}}
	case "textDocument/hover":
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": "func main()"},
			"range": map[string]any{
				"start": map[string]int{"line": 1, "character": 2},
				"end":   map[string]int{"line": 1, "character": 8},
			},
		}
	case "textDocument/completion":
		return map[string]any{
			"isIncomplete": false,
			"items": []map[string]any{{
				"label":            "Println",
				"kind":             3,
				"detail":           "func(a ...any) (n int, err error)",
				"insertText":       "Println",
				"insertTextFormat": 1,
				"documentation":    map[string]any{"kind": "markdown", "value": "Println formats using the default formats."},
			}},
		}
	case "textDocument/formatting":
		return []map[string]any{{
			"range": map[string]any{
				"start": map[string]int{"line": 0, "character": 0},
				"end":   map[string]int{"line": 2, "character": 0},
			},
			"newText": "package main\n",
		}}
	default:
		return nil
	}
}

func (s *fakeServer) writeRaw(data []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.conn.Write(data)
}

func (s *fakeServer) writeJSON(value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := io.WriteString(s.conn, fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))); err != nil {
		return
	}
	_, _ = s.conn.Write(payload)
}

func (s *fakeServer) sendNotification(method string, params any) {
	s.writeJSON(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (s *fakeServer) sendRequest(id int, method string, params any) {
	s.writeJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func (s *fakeServer) dropMethod(method string) {
	s.dropMu.Lock()
	s.drop[method] = true
	s.dropMu.Unlock()
}

// setResult overrides the canned result for one request method.
func (s *fakeServer) setResult(method string, result any) {
	s.resultMu.Lock()
	s.results[method] = result
	s.resultMu.Unlock()
}

func (s *fakeServer) isDropped(method string) bool {
	s.dropMu.Lock()
	defer s.dropMu.Unlock()
	return s.drop[method]
}

func (s *fakeServer) waitFor(t *testing.T, method string) recordedMessage {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case request := <-s.requests:
			if request.method == method {
				return request
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q request", method)
		case <-s.done:
			t.Fatalf("fake server stopped before receiving %q", method)
		}
	}
}

func (s *fakeServer) waitResponse(t *testing.T) receivedResponse {
	t.Helper()
	select {
	case response := <-s.responses:
		return response
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a client response")
	case <-s.done:
		t.Fatal("fake server stopped before receiving a client response")
	}
	return receivedResponse{}
}

// readTestFrame parses one Content-Length framed payload using its own parser.
func readTestFrame(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("malformed header line %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue
		}
		length, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || length < 0 {
			return nil, fmt.Errorf("invalid Content-Length %q", value)
		}
		contentLength = length
	}
	if contentLength < 0 {
		return nil, errors.New("frame is missing a Content-Length header")
	}
	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func newPipePair(t *testing.T) (*Client, *fakeServer) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	server := startFakeServer(serverConn)
	client := Dial(clientConn)
	t.Cleanup(func() {
		_ = client.Close()
		go func() {
			_ = serverConn.Close()
		}()
	})
	return client, server
}

func callContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func testRootPath() string {
	if runtime.GOOS == "windows" {
		return `C:\work\proj`
	}
	return "/work/proj"
}

func decodeParams(t *testing.T, raw json.RawMessage, value any) {
	t.Helper()
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatalf("decode params %s: %v", raw, err)
	}
}

func asMap(t *testing.T, value any, path string) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s: want JSON object, got %T (%v)", path, value, value)
	}
	return object
}

func asSlice(t *testing.T, value any, path string) []any {
	t.Helper()
	array, ok := value.([]any)
	if !ok {
		t.Fatalf("%s: want JSON array, got %T (%v)", path, value, value)
	}
	return array
}

func TestInitialize(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	root := testRootPath()
	result, err := client.Initialize(ctx, root)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if result == nil {
		t.Fatal("Initialize returned nil result")
	}
	if got := result.Capabilities.PositionEncoding; got != PositionEncodingUTF16 {
		t.Errorf("positionEncoding = %q, want %q", got, PositionEncodingUTF16)
	}
	if got := result.Capabilities.TextDocumentSync.Change; got != TextDocumentSyncIncremental {
		t.Errorf("textDocumentSync.change = %d, want %d", got, TextDocumentSyncIncremental)
	}
	if !result.Capabilities.TextDocumentSync.OpenClose {
		t.Error("textDocumentSync.openClose = false, want true")
	}
	if result.Capabilities.TextDocumentSync.Save == nil {
		t.Error("textDocumentSync.save = nil, want non-nil")
	}
	if result.ServerInfo == nil || result.ServerInfo.Name != "fake-gopls" {
		t.Errorf("serverInfo = %+v, want name fake-gopls", result.ServerInfo)
	}

	request := server.waitFor(t, "initialize")
	var params map[string]any
	decodeParams(t, request.params, &params)

	clientInfo := asMap(t, params["clientInfo"], "clientInfo")
	if clientInfo["name"] != ClientName {
		t.Errorf("clientInfo.name = %v, want %q", clientInfo["name"], ClientName)
	}
	wantURI := PathToURI(root)
	if params["rootUri"] != wantURI {
		t.Errorf("rootUri = %v, want %q", params["rootUri"], wantURI)
	}
	folders := asSlice(t, params["workspaceFolders"], "workspaceFolders")
	if len(folders) != 1 {
		t.Fatalf("workspaceFolders has %d entries, want 1", len(folders))
	}
	folder := asMap(t, folders[0], "workspaceFolders[0]")
	if folder["uri"] != wantURI {
		t.Errorf("workspaceFolders[0].uri = %v, want %q", folder["uri"], wantURI)
	}
	if want := filepath.Base(root); folder["name"] != want {
		t.Errorf("workspaceFolders[0].name = %v, want %q", folder["name"], want)
	}

	capabilities := asMap(t, params["capabilities"], "capabilities")
	general := asMap(t, capabilities["general"], "general")
	encodings := asSlice(t, general["positionEncodings"], "general.positionEncodings")
	if len(encodings) != 1 || encodings[0] != PositionEncodingUTF16 {
		t.Errorf("general.positionEncodings = %v, want [%q]", encodings, PositionEncodingUTF16)
	}
	workspace := asMap(t, capabilities["workspace"], "workspace")
	if workspace["workspaceFolders"] != true {
		t.Errorf("workspace.workspaceFolders = %v, want true", workspace["workspaceFolders"])
	}
	textDocument := asMap(t, capabilities["textDocument"], "textDocument")
	synchronization := asMap(t, textDocument["synchronization"], "synchronization")
	if synchronization["didSave"] != true {
		t.Errorf("synchronization.didSave = %v, want true", synchronization["didSave"])
	}
	hover := asMap(t, textDocument["hover"], "hover")
	contentFormat := asSlice(t, hover["contentFormat"], "hover.contentFormat")
	if len(contentFormat) != 2 || contentFormat[0] != MarkupKindMarkdown || contentFormat[1] != MarkupKindPlainText {
		t.Errorf("hover.contentFormat = %v, want [markdown plaintext]", contentFormat)
	}
	completion := asMap(t, textDocument["completion"], "completion")
	if completion["snippetSupport"] != false {
		t.Errorf("completion.snippetSupport = %v, want false", completion["snippetSupport"])
	}
	documentationFormat := asSlice(t, completion["documentationFormat"], "completion.documentationFormat")
	if len(documentationFormat) != 1 || documentationFormat[0] != MarkupKindMarkdown {
		t.Errorf("completion.documentationFormat = %v, want [markdown]", documentationFormat)
	}
	for _, provider := range []string{"definition", "formatting", "publishDiagnostics"} {
		if _, ok := textDocument[provider]; !ok {
			t.Errorf("textDocument.%s capability is missing", provider)
		}
	}
	codeAction := asMap(t, textDocument["codeAction"], "codeAction")
	literalSupport := asMap(t, codeAction["codeActionLiteralSupport"], "codeAction.codeActionLiteralSupport")
	kind := asMap(t, literalSupport["codeActionKind"], "codeActionKind")
	valueSet := asSlice(t, kind["valueSet"], "codeActionKind.valueSet")
	if len(valueSet) == 0 {
		t.Error("codeActionKind.valueSet is empty; spec-compliant servers would never send CodeAction objects")
	}
	found := false
	for _, entry := range valueSet {
		if entry == "quickfix" {
			found = true
		}
	}
	if !found {
		t.Errorf("codeActionKind.valueSet = %v, want it to include quickfix", valueSet)
	}
	documentSymbol := asMap(t, textDocument["documentSymbol"], "documentSymbol")
	if documentSymbol["hierarchicalDocumentSymbolSupport"] != true {
		t.Errorf("documentSymbol.hierarchicalDocumentSymbolSupport = %v, want true", documentSymbol["hierarchicalDocumentSymbolSupport"])
	}
}

func TestInitialized(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()
	if err := client.Initialized(ctx); err != nil {
		t.Fatalf("Initialized: %v", err)
	}
	request := server.waitFor(t, "initialized")
	if len(request.params) == 0 {
		t.Error("initialized notification has no params, want {}")
	}
	var params map[string]any
	decodeParams(t, request.params, &params)
	if len(params) != 0 {
		t.Errorf("initialized params = %v, want empty object", params)
	}
}

func TestTextDocumentSynchronisation(t *testing.T) {
	client, server := newPipePair(t)
	uri := "file:///C:/work/main.go"
	text := "package main\n"

	if err := client.DidOpen(uri, "go", 1, text); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	openRequest := server.waitFor(t, "textDocument/didOpen")
	var open struct {
		TextDocument struct {
			URI        string `json:"uri"`
			LanguageID string `json:"languageId"`
			Version    int    `json:"version"`
			Text       string `json:"text"`
		} `json:"textDocument"`
	}
	decodeParams(t, openRequest.params, &open)
	if open.TextDocument.URI != uri || open.TextDocument.LanguageID != "go" ||
		open.TextDocument.Version != 1 || open.TextDocument.Text != text {
		t.Errorf("didOpen params = %+v", open.TextDocument)
	}

	updated := text + "\nfunc main() {}\n"
	if err := client.DidChangeFull(uri, 2, updated); err != nil {
		t.Fatalf("DidChangeFull: %v", err)
	}
	changeRequest := server.waitFor(t, "textDocument/didChange")
	var change struct {
		TextDocument struct {
			URI     string `json:"uri"`
			Version int    `json:"version"`
		} `json:"textDocument"`
		ContentChanges []struct {
			Text string `json:"text"`
		} `json:"contentChanges"`
	}
	decodeParams(t, changeRequest.params, &change)
	if change.TextDocument.URI != uri || change.TextDocument.Version != 2 {
		t.Errorf("didChange textDocument = %+v", change.TextDocument)
	}
	if len(change.ContentChanges) != 1 || change.ContentChanges[0].Text != updated {
		t.Errorf("didChange contentChanges = %+v, want one full-text change", change.ContentChanges)
	}

	if err := client.DidSave(uri); err != nil {
		t.Fatalf("DidSave: %v", err)
	}
	var document struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	saveRequest := server.waitFor(t, "textDocument/didSave")
	decodeParams(t, saveRequest.params, &document)
	if document.TextDocument.URI != uri {
		t.Errorf("didSave uri = %q, want %q", document.TextDocument.URI, uri)
	}

	if err := client.DidClose(uri); err != nil {
		t.Fatalf("DidClose: %v", err)
	}
	closeRequest := server.waitFor(t, "textDocument/didClose")
	document.TextDocument.URI = ""
	decodeParams(t, closeRequest.params, &document)
	if document.TextDocument.URI != uri {
		t.Errorf("didClose uri = %q, want %q", document.TextDocument.URI, uri)
	}
}

func TestPublishDiagnostics(t *testing.T) {
	client, server := newPipePair(t)
	uri := "file:///C:/work/main.go"
	updates := make(chan string, 8)
	client.SetOnDiagnostics(func(updatedURI string) {
		updates <- updatedURI
	})

	if diagnostics := client.Diagnostics(uri); diagnostics != nil {
		t.Fatalf("Diagnostics before publish = %v, want nil", diagnostics)
	}
	if version := client.DiagnosticsVersion(uri); version != 0 {
		t.Fatalf("DiagnosticsVersion before publish = %d, want 0", version)
	}

	server.sendNotification("textDocument/publishDiagnostics", map[string]any{
		"uri":     uri,
		"version": 7,
		"diagnostics": []any{map[string]any{
			"range": map[string]any{
				"start": map[string]int{"line": 2, "character": 4},
				"end":   map[string]int{"line": 2, "character": 7},
			},
			"severity": 1,
			"source":   "gopls",
			"message":  "undefined: foo",
			"code":     "U1000",
		}},
	})
	waitForDiagnosticsUpdate(t, updates, uri)

	diagnostics := client.Diagnostics(uri)
	if len(diagnostics) != 1 {
		t.Fatalf("Diagnostics after publish has %d entries, want 1", len(diagnostics))
	}
	diagnostic := diagnostics[0]
	wantRange := Range{Start: Position{Line: 2, Character: 4}, End: Position{Line: 2, Character: 7}}
	if diagnostic.Range != wantRange {
		t.Errorf("diagnostic range = %+v, want %+v", diagnostic.Range, wantRange)
	}
	if diagnostic.Severity != DiagnosticSeverityError {
		t.Errorf("diagnostic severity = %d, want %d", diagnostic.Severity, DiagnosticSeverityError)
	}
	if diagnostic.Source != "gopls" || diagnostic.Message != "undefined: foo" {
		t.Errorf("diagnostic = %+v", diagnostic)
	}
	if diagnostic.Code != "U1000" {
		t.Errorf("diagnostic code = %v (%T), want U1000", diagnostic.Code, diagnostic.Code)
	}
	if version := client.DiagnosticsVersion(uri); version != 7 {
		t.Errorf("DiagnosticsVersion = %d, want 7", version)
	}

	// Diagnostics returns a copy: mutating it must not change the snapshot.
	diagnostics[0].Message = "mutated"
	if message := client.Diagnostics(uri)[0].Message; message != "undefined: foo" {
		t.Errorf("snapshot was mutated through the returned copy: message = %q", message)
	}

	// An empty publish clears the snapshot for the URI.
	server.sendNotification("textDocument/publishDiagnostics", map[string]any{
		"uri":         uri,
		"version":     8,
		"diagnostics": []any{},
	})
	waitForDiagnosticsUpdate(t, updates, uri)
	if diagnostics := client.Diagnostics(uri); len(diagnostics) != 0 {
		t.Errorf("Diagnostics after clearing = %v, want empty", diagnostics)
	}
	if version := client.DiagnosticsVersion(uri); version != 8 {
		t.Errorf("DiagnosticsVersion after clearing = %d, want 8", version)
	}
}

func waitForDiagnosticsUpdate(t *testing.T, updates <-chan string, wantURI string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-updates:
			if got == wantURI {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a diagnostics update for %q", wantURI)
		}
	}
}

func TestDefinition(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	uri := "file:///C:/work/main.go"
	locations, err := client.Definition(ctx, uri, 3, 5)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	if len(locations) != 1 {
		t.Fatalf("Definition returned %d locations, want 1", len(locations))
	}
	location := locations[0]
	if location.URI != "file:///C:/work/main.go" {
		t.Errorf("location URI = %q", location.URI)
	}
	wantRange := Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 8}}
	if location.Range != wantRange {
		t.Errorf("location range = %+v, want %+v", location.Range, wantRange)
	}

	request := server.waitFor(t, "textDocument/definition")
	document, position := decodePositionRequest(t, request.params)
	if document.URI != uri || position.Line != 3 || position.Character != 5 {
		t.Errorf("definition request uri/position = %q %+v", document.URI, position)
	}
}

func TestHover(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	uri := "file:///C:/work/main.go"
	hover, err := client.Hover(ctx, uri, 1, 2)
	if err != nil {
		t.Fatalf("Hover: %v", err)
	}
	if hover == nil {
		t.Fatal("Hover returned nil result")
	}
	if hover.Contents != "func main()" {
		t.Errorf("hover contents = %q, want %q", hover.Contents, "func main()")
	}
	if hover.Kind != MarkupKindMarkdown {
		t.Errorf("hover kind = %q, want %q", hover.Kind, MarkupKindMarkdown)
	}
	wantRange := Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 8}}
	if hover.Range == nil || *hover.Range != wantRange {
		t.Errorf("hover range = %v, want %+v", hover.Range, wantRange)
	}

	request := server.waitFor(t, "textDocument/hover")
	_, position := decodePositionRequest(t, request.params)
	if position.Line != 1 || position.Character != 2 {
		t.Errorf("hover request position = %+v", position)
	}
}

func TestCompletion(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	uri := "file:///C:/work/main.go"
	items, err := client.Completion(ctx, uri, 0, 0)
	if err != nil {
		t.Fatalf("Completion: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("Completion returned %d items, want 1", len(items))
	}
	item := items[0]
	if item.Label != "Println" {
		t.Errorf("completion label = %q", item.Label)
	}
	if item.Kind != CompletionItemKindFunction {
		t.Errorf("completion kind = %d, want %d", item.Kind, CompletionItemKindFunction)
	}
	if item.Detail != "func(a ...any) (n int, err error)" {
		t.Errorf("completion detail = %q", item.Detail)
	}
	if item.InsertText != "Println" || item.InsertTextFormat != InsertTextFormatPlainText {
		t.Errorf("completion insert text = %q format %d", item.InsertText, item.InsertTextFormat)
	}
	if item.Documentation != "Println formats using the default formats." {
		t.Errorf("completion documentation = %q", item.Documentation)
	}
	if got := CompletionItemKindName(item.Kind); got != "function" {
		t.Errorf("CompletionItemKindName(%d) = %q, want function", item.Kind, got)
	}

	request := server.waitFor(t, "textDocument/completion")
	document, position := decodePositionRequest(t, request.params)
	if document.URI != uri || position.Line != 0 || position.Character != 0 {
		t.Errorf("completion request uri/position = %q %+v", document.URI, position)
	}
}

func TestFormatting(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	uri := "file:///C:/work/main.go"
	edits, err := client.Formatting(ctx, uri)
	if err != nil {
		t.Fatalf("Formatting: %v", err)
	}
	if len(edits) != 1 {
		t.Fatalf("Formatting returned %d edits, want 1", len(edits))
	}
	if edits[0].NewText != "package main\n" {
		t.Errorf("formatting newText = %q", edits[0].NewText)
	}
	wantRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 2, Character: 0}}
	if edits[0].Range != wantRange {
		t.Errorf("formatting range = %+v, want %+v", edits[0].Range, wantRange)
	}

	request := server.waitFor(t, "textDocument/formatting")
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Options FormattingOptions `json:"options"`
	}
	decodeParams(t, request.params, &params)
	if params.TextDocument.URI != uri {
		t.Errorf("formatting uri = %q, want %q", params.TextDocument.URI, uri)
	}
	if params.Options.TabSize != 4 || params.Options.InsertSpaces {
		t.Errorf("default formatting options = %+v, want tabSize 4 insertSpaces false", params.Options)
	}

	client.SetFormattingOptions(FormattingOptions{TabSize: 2, InsertSpaces: true})
	if _, err := client.Formatting(ctx, uri); err != nil {
		t.Fatalf("Formatting with custom options: %v", err)
	}
	request = server.waitFor(t, "textDocument/formatting")
	decodeParams(t, request.params, &params)
	if params.Options.TabSize != 2 || !params.Options.InsertSpaces {
		t.Errorf("custom formatting options = %+v, want tabSize 2 insertSpaces true", params.Options)
	}
}

func decodePositionRequest(t *testing.T, raw json.RawMessage) (textDocumentIdentifier, Position) {
	t.Helper()
	var params struct {
		TextDocument textDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}
	decodeParams(t, raw, &params)
	return params.TextDocument, params.Position
}

func TestFrameReassembly(t *testing.T) {
	client, server := newPipePair(t)
	uri := "file:///C:/work/main.go"
	updates := make(chan string, 1)
	client.SetOnDiagnostics(func(updatedURI string) {
		updates <- updatedURI
	})

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/publishDiagnostics",
		"params": map[string]any{
			"uri":         uri,
			"version":     3,
			"diagnostics": []any{},
		},
	})
	if err != nil {
		t.Fatalf("marshal notification: %v", err)
	}
	frame := append([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))), payload...)
	for len(frame) > 0 {
		chunk := 7
		if chunk > len(frame) {
			chunk = len(frame)
		}
		server.writeRaw(frame[:chunk])
		frame = frame[chunk:]
	}

	waitForDiagnosticsUpdate(t, updates, uri)
	if version := client.DiagnosticsVersion(uri); version != 3 {
		t.Errorf("DiagnosticsVersion after a fragmented frame = %d, want 3", version)
	}
}

func TestRequestTimeout(t *testing.T) {
	client, server := newPipePair(t)
	server.dropMethod("textDocument/hover")

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := client.Hover(ctx, "file:///C:/work/main.go", 0, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Hover with expired context returned %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %v, want a prompt return", elapsed)
	}
	server.waitFor(t, "textDocument/hover")

	// The client must remain usable after a timed-out request.
	requestCtx, requestCancel := callContext(t)
	defer requestCancel()
	locations, err := client.Definition(requestCtx, "file:///C:/work/main.go", 0, 0)
	if err != nil {
		t.Fatalf("Definition after timeout: %v", err)
	}
	if len(locations) != 1 {
		t.Fatalf("Definition after timeout returned %d locations, want 1", len(locations))
	}
}

func TestServerRequestHandling(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	root := testRootPath()
	if _, err := client.Initialize(ctx, root); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	server.waitFor(t, "initialize")

	server.sendRequest(11, "window/workDoneProgress/create", map[string]any{"token": "t"})
	response := server.waitResponse(t)
	if string(bytes.TrimSpace(response.id)) != "11" {
		t.Errorf("response id = %s, want 11", response.id)
	}
	if string(bytes.TrimSpace(response.result)) != "null" {
		t.Errorf("response result = %s, want null", response.result)
	}
	if len(response.errRaw) != 0 {
		t.Errorf("response unexpectedly carries an error: %s", response.errRaw)
	}

	server.sendRequest(12, "workspace/workspaceFolders", nil)
	response = server.waitResponse(t)
	var folders []WorkspaceFolder
	decodeParams(t, response.result, &folders)
	if len(folders) != 1 || folders[0].URI != PathToURI(root) {
		t.Errorf("workspaceFolders response = %+v, want the initialized root", folders)
	}
}

// TestServerRequestDispatchBoundsGoroutines exercises the bounded dispatch
// helper directly: the first maxConcurrentServerRequests requests run on new
// goroutines, and once every slot is taken the next request runs synchronously
// on the caller instead of starting yet another goroutine.
func TestServerRequestDispatchBoundsGoroutines(t *testing.T) {
	client := &Client{serverRequestSlots: make(chan struct{}, maxConcurrentServerRequests)}
	if got := cap(client.serverRequestSlots); got != 8 {
		t.Fatalf("server request semaphore capacity = %d, want 8", got)
	}

	var releaseOnce sync.Once
	release := make(chan struct{})
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	// Fail safe: never hang the test if the synchronous fallback is broken.
	watchdog := time.AfterFunc(10*time.Second, unblock)
	defer watchdog.Stop()
	defer unblock()

	var running sync.WaitGroup
	running.Add(maxConcurrentServerRequests)
	for i := 0; i < maxConcurrentServerRequests; i++ {
		client.runServerRequest(func() {
			defer running.Done()
			<-release
		})
	}

	// Dispatch acquired every slot synchronously; the handlers stay blocked.
	if got := len(client.serverRequestSlots); got != maxConcurrentServerRequests {
		t.Fatalf("in-flight server request handlers = %d, want %d", got, maxConcurrentServerRequests)
	}

	// A further request must be handled on the calling goroutine.
	syncHandled := make(chan struct{})
	client.runServerRequest(func() { close(syncHandled) })
	select {
	case <-syncHandled:
	default:
		t.Fatal("request beyond the concurrency limit was not handled synchronously")
	}
	if got := len(client.serverRequestSlots); got != maxConcurrentServerRequests {
		t.Fatalf("synchronous request changed in-flight handlers to %d, want %d", got, maxConcurrentServerRequests)
	}

	// Slots are released once the asynchronous handlers finish.
	unblock()
	running.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for len(client.serverRequestSlots) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("server request slots were not released: %d still held", len(client.serverRequestSlots))
		}
		time.Sleep(time.Millisecond)
	}
}

// TestServerRequestBurstAnswered checks that a burst of server-initiated
// requests, larger than the concurrency limit, is answered without deadlock or
// lost replies and that every semaphore slot is released afterwards.
func TestServerRequestBurstAnswered(t *testing.T) {
	client, server := newPipePair(t)

	const total = maxConcurrentServerRequests + 4
	for i := 1; i <= total; i++ {
		server.sendRequest(i, "window/workDoneProgress/create", map[string]any{"token": strconv.Itoa(i)})
	}

	seen := make(map[int]bool, total)
	for i := 0; i < total; i++ {
		response := server.waitResponse(t)
		var id int
		if err := json.Unmarshal(response.id, &id); err != nil {
			t.Fatalf("decode response id %s: %v", response.id, err)
		}
		if seen[id] {
			t.Errorf("duplicate response id %d", id)
		}
		seen[id] = true
	}
	for i := 1; i <= total; i++ {
		if !seen[i] {
			t.Errorf("missing response for request id %d", i)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(client.serverRequestSlots) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("server request semaphore was not drained: %d slots held", len(client.serverRequestSlots))
		}
		time.Sleep(time.Millisecond)
	}
}

// TestHelperProcess is not a normal test: when the test binary is re-executed
// with the helper marker argument it acts as a tiny language server on
// stdin/stdout. It lets TestStartLanguageServerProcess exercise Start end to
// end without depending on a real gopls installation.
func TestHelperProcess(t *testing.T) {
	if !isLSPHelperProcess() {
		return
	}
	runLSPHelperServer()
	os.Exit(0)
}

func isLSPHelperProcess() bool {
	for _, arg := range os.Args[1:] {
		if arg == "lsp-helper-process" {
			return true
		}
	}
	return false
}

func runLSPHelperServer() {
	reader := bufio.NewReader(os.Stdin)
	for {
		payload, err := readTestFrame(reader)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(payload, &message); err != nil {
			return
		}
		if message.Method == "" || len(message.ID) == 0 {
			continue
		}
		var result any
		if message.Method == "initialize" {
			result = map[string]any{
				"capabilities": map[string]any{
					"positionEncoding": "utf-16",
					"textDocumentSync": 2,
					"hoverProvider":    true,
				},
				"serverInfo": map[string]any{"name": "lumen-test-helper"},
			}
		}
		response, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      message.ID,
			"result":  result,
		})
		if err != nil {
			return
		}
		if _, err := io.WriteString(os.Stdout, fmt.Sprintf("Content-Length: %d\r\n\r\n", len(response))); err != nil {
			return
		}
		if _, err := os.Stdout.Write(response); err != nil {
			return
		}
	}
}

func TestStartLanguageServerProcess(t *testing.T) {
	client, err := Start([]string{os.Args[0], "-test.run=^TestHelperProcess$", "lsp-helper-process"}, "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ctx, cancel := callContext(t)
	defer cancel()
	result, err := client.Initialize(ctx, testRootPath())
	if err != nil {
		_ = client.Close()
		t.Fatalf("Initialize over a real subprocess: %v", err)
	}
	if result.ServerInfo == nil || result.ServerInfo.Name != "lumen-test-helper" {
		t.Errorf("serverInfo = %+v, want lumen-test-helper", result.ServerInfo)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestStartInvalidCommand(t *testing.T) {
	if _, err := Start(nil, ""); err == nil {
		t.Error("Start(nil) returned no error")
	}
	if _, err := Start([]string{"lumen-definitely-not-an-installed-command"}, ""); err == nil {
		t.Error("Start with an unknown command returned no error")
	}
}

func TestClose(t *testing.T) {
	client, _ := newPipePair(t)
	if err := client.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := client.Definition(context.Background(), "file:///C:/work/main.go", 0, 0); !errors.Is(err, ErrClosed) {
		t.Errorf("Definition after Close returned %v, want ErrClosed", err)
	}
	if _, err := client.Completion(context.Background(), "file:///C:/work/main.go", 0, 0); !errors.Is(err, ErrClosed) {
		t.Errorf("Completion after Close returned %v, want ErrClosed", err)
	}
}

func TestReferencesDecode(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	locations, err := client.References(ctx, "file:///C:/work/main.go", 4, 3, true)
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if len(locations) != 2 {
		t.Fatalf("References returned %d locations, want 2", len(locations))
	}
	if locations[1].Range.Start.Line != 9 || locations[1].URI != "file:///C:/work/other.go" {
		t.Errorf("second location = %+v", locations[1])
	}

	request := server.waitFor(t, "textDocument/references")
	var params struct {
		TextDocument textDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
		Context      struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	decodeParams(t, request.params, &params)
	if params.Position.Line != 4 || !params.Context.IncludeDeclaration {
		t.Errorf("references params = %+v", params)
	}
}

func TestRenameDecode(t *testing.T) {
	client, _ := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	edit, err := client.Rename(ctx, "file:///C:/work/main.go", 1, 3, "renamed")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if len(edit.DocumentChanges) != 1 {
		t.Fatalf("documentChanges = %d, want 1", len(edit.DocumentChanges))
	}
	change := edit.DocumentChanges[0]
	if change.TextDocument.Version == nil || *change.TextDocument.Version != 3 {
		t.Errorf("version = %v, want 3", change.TextDocument.Version)
	}
	if len(change.Edits) != 1 || change.Edits[0].NewText != "renamed" {
		t.Errorf("edits = %+v", change.Edits)
	}
}

func TestRenameNullResultIsError(t *testing.T) {
	client, server := newPipePair(t)
	server.setResult("textDocument/rename", nil)
	ctx, cancel := callContext(t)
	defer cancel()

	edit, err := client.Rename(ctx, "file:///C:/work/main.go", 1, 3, "renamed")
	if err == nil {
		t.Fatalf("Rename with a null result returned no error (edit %+v)", edit)
	}
}

func TestCodeActionUnionDecode(t *testing.T) {
	client, _ := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	actions, err := client.CodeAction(ctx, "file:///C:/work/main.go", Range{
		Start: Position{Line: 1, Character: 0},
		End:   Position{Line: 1, Character: 2},
	}, nil)
	if err != nil {
		t.Fatalf("CodeAction: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("CodeAction returned %d actions, want 2", len(actions))
	}
	if actions[0].Edit == nil || actions[0].Kind != "quickfix" {
		t.Errorf("literal action = %+v", actions[0])
	}
	if actions[1].Command == nil || actions[1].Command.Command != "gopls.run_tests" {
		t.Errorf("command action = %+v", actions[1])
	}
}

func TestDocumentSymbolLegacyDecode(t *testing.T) {
	client, _ := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()

	symbols, err := client.DocumentSymbol(ctx, "file:///C:/work/main.go")
	if err != nil {
		t.Fatalf("DocumentSymbol: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("DocumentSymbol returned %d symbols, want 1", len(symbols))
	}
	symbol := symbols[0]
	if symbol.SelectionRange.Start.Line != 12 {
		t.Errorf("selection line = %d, want the location line 12", symbol.SelectionRange.Start.Line)
	}
	if symbol.Detail != "cmd" {
		t.Errorf("detail = %q, want the containerName", symbol.Detail)
	}
}

func TestWorkspaceConfigurationAnswer(t *testing.T) {
	_, server := newPipePair(t)
	server.sendRequest(21, "workspace/configuration", map[string]any{
		"items": []any{
			map[string]any{"section": "gopls"},
			map[string]any{"section": "build", "scopeUri": "file:///C:/work"},
		},
	})
	response := server.waitResponse(t)
	var settings []any
	decodeParams(t, response.result, &settings)
	if len(settings) != 2 {
		t.Fatalf("workspace/configuration answer has %d entries, want one per item", len(settings))
	}
	for i, entry := range settings {
		object := asMap(t, entry, fmt.Sprintf("settings[%d]", i))
		if len(object) != 0 {
			t.Errorf("settings[%d] = %v, want an empty object", i, object)
		}
	}

	// A request without items must still be answered with an (empty) array so
	// the server is never left waiting for the reply.
	server.sendRequest(22, "workspace/configuration", nil)
	response = server.waitResponse(t)
	if got := strings.TrimSpace(string(response.result)); got != "[]" {
		t.Errorf("empty workspace/configuration answer = %s, want []", got)
	}
}

func TestWorkspaceFoldersBeforeInitialize(t *testing.T) {
	_, server := newPipePair(t)
	server.sendRequest(31, "workspace/workspaceFolders", nil)
	response := server.waitResponse(t)
	if got := strings.TrimSpace(string(response.result)); got != "[]" {
		t.Errorf("workspaceFolders before initialize = %s, want []", got)
	}
}

func TestWorkspaceFoldersEmptyRoot(t *testing.T) {
	client, server := newPipePair(t)
	ctx, cancel := callContext(t)
	defer cancel()
	if _, err := client.Initialize(ctx, ""); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	server.waitFor(t, "initialize")
	server.sendRequest(32, "workspace/workspaceFolders", nil)
	response := server.waitResponse(t)
	if got := strings.TrimSpace(string(response.result)); got != "[]" {
		t.Errorf("workspaceFolders for an empty root = %s, want []", got)
	}
}

func TestPublishDiagnosticsDropsStaleVersions(t *testing.T) {
	// handlePublishDiagnostics is exercised directly so the drop is observable
	// without racing the read loop.
	client := newClient(nil)
	uri := "file:///C:/work/main.go"
	var callbacks int
	client.SetOnDiagnostics(func(string) { callbacks++ })
	client.mu.Lock()
	client.versions[uri] = 5
	client.mu.Unlock()

	client.handlePublishDiagnostics(json.RawMessage(`{
		"uri": "` + uri + `",
		"version": 4,
		"diagnostics": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 1}}, "message": "stale"}]
	}`))
	if diagnostics := client.Diagnostics(uri); diagnostics != nil {
		t.Fatalf("stale publish was accepted: %+v", diagnostics)
	}
	if callbacks != 0 {
		t.Fatalf("stale publish invoked the callback %d times, want 0", callbacks)
	}

	client.handlePublishDiagnostics(json.RawMessage(`{
		"uri": "` + uri + `",
		"version": 5,
		"diagnostics": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 1}}, "message": "fresh"}]
	}`))
	diagnostics := client.Diagnostics(uri)
	if len(diagnostics) != 1 || diagnostics[0].Message != "fresh" {
		t.Fatalf("current publish = %+v, want the fresh diagnostic", diagnostics)
	}
	if callbacks != 1 {
		t.Fatalf("current publish invoked the callback %d times, want 1", callbacks)
	}

	// A publish without a version has nothing to compare against and must not
	// be dropped, otherwise servers that omit the version would never show
	// diagnostics.
	client.handlePublishDiagnostics(json.RawMessage(`{
		"uri": "` + uri + `",
		"diagnostics": [{"range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 1}}, "message": "unversioned"}]
	}`))
	if diagnostics := client.Diagnostics(uri); len(diagnostics) != 1 || diagnostics[0].Message != "unversioned" {
		t.Fatalf("unversioned publish = %+v, want it accepted", diagnostics)
	}
}

func TestDidChangeDropsDiagnosticsSnapshot(t *testing.T) {
	client, server := newPipePair(t)
	uri := "file:///C:/work/main.go"
	updates := make(chan string, 8)
	client.SetOnDiagnostics(func(updatedURI string) { updates <- updatedURI })

	client.handlePublishDiagnostics(json.RawMessage(`{
		"uri": "` + uri + `",
		"version": 2,
		"diagnostics": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 1}}, "message": "undefined"}]
	}`))
	waitForDiagnosticsUpdate(t, updates, uri)
	if len(client.Diagnostics(uri)) != 1 {
		t.Fatal("diagnostics were not stored before the change")
	}

	if err := client.DidOpen(uri, "go", 2, "package main\n"); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	server.waitFor(t, "textDocument/didOpen")
	// Opening a document drops any snapshot left over from a previous session
	// and reports that they are gone.
	waitForDiagnosticsUpdate(t, updates, uri)
	if diagnostics := client.Diagnostics(uri); diagnostics != nil {
		t.Fatalf("Diagnostics after DidOpen = %+v, want nil", diagnostics)
	}
	if err := client.DidChangeFull(uri, 3, "package main\n\nfunc main() {}\n"); err != nil {
		t.Fatalf("DidChangeFull: %v", err)
	}
	server.waitFor(t, "textDocument/didChange")
	// The changed text was never analysed: keeping the old ranges would paint
	// squiggles over unrelated characters.
	if diagnostics := client.Diagnostics(uri); diagnostics != nil {
		t.Fatalf("Diagnostics after didChange = %+v, want nil", diagnostics)
	}
	if version, ok := client.DocumentVersion(uri); !ok || version != 3 {
		t.Fatalf("DocumentVersion = (%d, %v), want (3, true)", version, ok)
	}
}

func TestDecodeWorkspaceSymbols(t *testing.T) {
	raw := []byte(`[{"name":"Serve","kind":12,"containerName":"server","location":{"uri":"file:///D:/repo/main.go","range":{"start":{"line":4,"character":0},"end":{"line":4,"character":5}}}}]`)
	syms, err := decodeWorkspaceSymbols(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0].Name != "Serve" || syms[0].Location.Range.Start.Line != 4 {
		t.Fatalf("symbols = %+v", syms)
	}
}
