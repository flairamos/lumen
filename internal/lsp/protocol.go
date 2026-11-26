package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ClientName is reported as clientInfo.name in the initialize request.
const ClientName = "lumen"

// Markup kinds returned in MarkupContent values.
const (
	MarkupKindMarkdown  = "markdown"
	MarkupKindPlainText = "plaintext"
)

// PositionEncodingUTF16 is the only position encoding negotiated by Client.
// LSP measures Position.Character in UTF-16 code units by default; the client
// advertises it explicitly and all conversion helpers assume it.
const PositionEncodingUTF16 = "utf-16"

// JSON-RPC 2.0 and LSP method names.
const (
	jsonRPCVersion = "2.0"

	methodInitialize         = "initialize"
	methodInitialized        = "initialized"
	methodShutdown           = "shutdown"
	methodExit               = "exit"
	methodCancelRequest      = "$/cancelRequest"
	methodDidOpen            = "textDocument/didOpen"
	methodDidChange          = "textDocument/didChange"
	methodDidSave            = "textDocument/didSave"
	methodDidClose           = "textDocument/didClose"
	methodHover              = "textDocument/hover"
	methodDefinition         = "textDocument/definition"
	methodCompletion         = "textDocument/completion"
	methodFormatting         = "textDocument/formatting"
	methodPublishDiagnostics = "textDocument/publishDiagnostics"

	methodWorkspaceConfiguration     = "workspace/configuration"
	methodWorkspaceWorkspaceFolders  = "workspace/workspaceFolders"
	methodWorkspaceApplyEdit         = "workspace/applyEdit"
	methodWorkDoneProgressCreate     = "window/workDoneProgress/create"
	methodShowMessageRequest         = "window/showMessageRequest"
	methodClientRegisterCapability   = "client/registerCapability"
	methodClientUnregisterCapability = "client/unregisterCapability"
)

// Position identifies a point in a text document.
//
// Line and Character are zero-based; Character is measured in UTF-16 code
// units, as mandated by LSP.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range is a half-open span in a text document: Start is inclusive, End is
// exclusive.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location is a position range inside a specific document.
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

// Diagnostic severity values from the LSP specification.
const (
	DiagnosticSeverityError       = 1
	DiagnosticSeverityWarning     = 2
	DiagnosticSeverityInformation = 3
	DiagnosticSeverityHint        = 4
)

// Diagnostic is a single problem reported by the server through a
// textDocument/publishDiagnostics notification.
//
// Code is left as "any" because the protocol allows either a string or a
// number; JSON numbers decode as float64.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity,omitempty"`
	Code     any    `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

// TextEdit is a replacement of the text in Range with NewText.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// FormattingOptions are the client side formatting preferences sent with a
// textDocument/formatting request.
type FormattingOptions struct {
	// TabSize is the number of spaces a tab is equivalent to.
	TabSize int `json:"tabSize"`
	// InsertSpaces reports whether the server should format with spaces rather
	// than tabs.
	InsertSpaces bool `json:"insertSpaces"`
}

// MarkupContent is markdown or plaintext content returned by a language server.
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Hover is the result of a textDocument/hover request.
//
// Contents is always plain text; when Kind is MarkupKindMarkdown the text is
// markdown-formatted (code blocks fenced) and when Kind is
// MarkupKindPlainText it must be shown verbatim. A server that returns a plain
// MarkedString is reported as markdown, per the LSP specification.
type Hover struct {
	Contents string `json:"contents"`
	Kind     string `json:"kind,omitempty"`
	Range    *Range `json:"range,omitempty"`
}

// CompletionItemKind values from the LSP specification.
const (
	CompletionItemKindText          = 1
	CompletionItemKindMethod        = 2
	CompletionItemKindFunction      = 3
	CompletionItemKindConstructor   = 4
	CompletionItemKindField         = 5
	CompletionItemKindVariable      = 6
	CompletionItemKindClass         = 7
	CompletionItemKindInterface     = 8
	CompletionItemKindModule        = 9
	CompletionItemKindProperty      = 10
	CompletionItemKindUnit          = 11
	CompletionItemKindValue         = 12
	CompletionItemKindEnum          = 13
	CompletionItemKindKeyword       = 14
	CompletionItemKindSnippet       = 15
	CompletionItemKindColor         = 16
	CompletionItemKindFile          = 17
	CompletionItemKindReference     = 18
	CompletionItemKindFolder        = 19
	CompletionItemKindEnumMember    = 20
	CompletionItemKindConstant      = 21
	CompletionItemKindStruct        = 22
	CompletionItemKindEvent         = 23
	CompletionItemKindOperator      = 24
	CompletionItemKindTypeParameter = 25
)

// InsertTextFormat values from the LSP specification.
const (
	InsertTextFormatPlainText = 1
	InsertTextFormatSnippet   = 2
)

var completionItemKindNames = [...]string{"",
	"text", "method", "function", "constructor", "field", "variable", "class",
	"interface", "module", "property", "unit", "value", "enum", "keyword",
	"snippet", "color", "file", "reference", "folder", "enum-member",
	"constant", "struct", "event", "operator", "type-parameter",
}

// CompletionItemKindName returns a short human readable name for a
// CompletionItem.Kind value ("unknown" for values outside the specification).
func CompletionItemKindName(kind int) string {
	if kind > 0 && kind < len(completionItemKindNames) {
		return completionItemKindNames[kind]
	}
	return "unknown"
}

// CompletionTextEdit is the text edit attached to a completion item. Servers
// send either the classic range/newText form or the insert/replace form.
type CompletionTextEdit struct {
	Range   *Range `json:"range,omitempty"`
	NewText string `json:"newText"`
	Insert  *Range `json:"insert,omitempty"`
	Replace *Range `json:"replace,omitempty"`
}

// CompletionItem is a single completion proposal.
type CompletionItem struct {
	Label            string              `json:"label"`
	Kind             int                 `json:"kind,omitempty"`
	Detail           string              `json:"detail,omitempty"`
	InsertText       string              `json:"insertText,omitempty"`
	InsertTextFormat int                 `json:"insertTextFormat,omitempty"`
	FilterText       string              `json:"filterText,omitempty"`
	SortText         string              `json:"sortText,omitempty"`
	Preselect        bool                `json:"preselect,omitempty"`
	Documentation    string              `json:"documentation,omitempty"`
	TextEdit         *CompletionTextEdit `json:"textEdit,omitempty"`
}

// UnmarshalJSON decodes a completion item, flattening the string/MarkupContent
// union used by the documentation field.
func (item *CompletionItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label            string              `json:"label"`
		Kind             int                 `json:"kind"`
		Detail           string              `json:"detail"`
		InsertText       string              `json:"insertText"`
		InsertTextFormat int                 `json:"insertTextFormat"`
		FilterText       string              `json:"filterText"`
		SortText         string              `json:"sortText"`
		Preselect        bool                `json:"preselect"`
		Documentation    json.RawMessage     `json:"documentation"`
		TextEdit         *CompletionTextEdit `json:"textEdit"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	documentation, _ := extractMarkup(raw.Documentation)
	*item = CompletionItem{
		Label:            raw.Label,
		Kind:             raw.Kind,
		Detail:           raw.Detail,
		InsertText:       raw.InsertText,
		InsertTextFormat: raw.InsertTextFormat,
		FilterText:       raw.FilterText,
		SortText:         raw.SortText,
		Preselect:        raw.Preselect,
		Documentation:    documentation,
		TextEdit:         raw.TextEdit,
	}
	return nil
}

// ServerInfo describes the language server that answered initialize.
type ServerInfo struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

// InitializeResult is the result of the initialize request.
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   *ServerInfo        `json:"serverInfo,omitempty"`
}

// ServerCapabilities is the subset of server capabilities that the client is
// interested in. Provider fields are kept as raw JSON because the protocol
// allows either a boolean or an options object.
type ServerCapabilities struct {
	PositionEncoding           string           `json:"positionEncoding,omitempty"`
	TextDocumentSync           TextDocumentSync `json:"textDocumentSync,omitempty"`
	HoverProvider              json.RawMessage  `json:"hoverProvider,omitempty"`
	DefinitionProvider         json.RawMessage  `json:"definitionProvider,omitempty"`
	CompletionProvider         json.RawMessage  `json:"completionProvider,omitempty"`
	DocumentFormattingProvider json.RawMessage  `json:"documentFormattingProvider,omitempty"`
}

// TextDocumentSyncKind values from the LSP specification.
const (
	TextDocumentSyncNone        = 0
	TextDocumentSyncFull        = 1
	TextDocumentSyncIncremental = 2
)

// TextDocumentSaveOptions describes how the server wants didSave notifications.
type TextDocumentSaveOptions struct {
	IncludeText bool `json:"includeText,omitempty"`
}

// TextDocumentSync describes the server's text document synchronisation
// settings. LSP encodes it as either a kind number or an options object; both
// forms decode into this type.
type TextDocumentSync struct {
	OpenClose bool                     `json:"openClose,omitempty"`
	Change    int                      `json:"change"`
	WillSave  bool                     `json:"willSave,omitempty"`
	Save      *TextDocumentSaveOptions `json:"save,omitempty"`
}

// UnmarshalJSON accepts both the legacy integer form and the options object
// form of textDocumentSync.
func (s *TextDocumentSync) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if isJSONNull(data) {
		*s = TextDocumentSync{}
		return nil
	}
	if data[0] == '{' {
		var raw struct {
			OpenClose bool            `json:"openClose"`
			Change    int             `json:"change"`
			WillSave  bool            `json:"willSave"`
			Save      json.RawMessage `json:"save"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("lsp: decode textDocumentSync: %w", err)
		}
		sync := TextDocumentSync{OpenClose: raw.OpenClose, Change: raw.Change, WillSave: raw.WillSave}
		save := bytes.TrimSpace(raw.Save)
		if !isJSONNull(save) {
			if save[0] == '{' {
				var options TextDocumentSaveOptions
				if err := json.Unmarshal(save, &options); err != nil {
					return fmt.Errorf("lsp: decode textDocumentSync.save: %w", err)
				}
				sync.Save = &options
			} else {
				var enabled bool
				if err := json.Unmarshal(save, &enabled); err != nil {
					return fmt.Errorf("lsp: decode textDocumentSync.save: %w", err)
				}
				if enabled {
					sync.Save = &TextDocumentSaveOptions{}
				}
			}
		}
		*s = sync
		return nil
	}
	var kind int
	if err := json.Unmarshal(data, &kind); err != nil {
		return fmt.Errorf("lsp: decode textDocumentSync: %w", err)
	}
	*s = TextDocumentSync{OpenClose: true, Change: kind}
	return nil
}

// WorkspaceFolder is an entry of the workspaceFolders parameter.
type WorkspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

// RPCError is a JSON-RPC 2.0 error returned by the language server.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	if e == nil {
		return "lsp: json-rpc error"
	}
	return fmt.Sprintf("lsp: json-rpc error %d: %s", e.Code, e.Message)
}

// wireMessage is the union of JSON-RPC requests, responses and notifications.
type wireMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *RPCError       `json:"error"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// serverResponse is sent back for a server-initiated request.
type serverResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type clientInfo struct {
	Name string `json:"name"`
}

type initializeParams struct {
	ProcessID        int                `json:"processId"`
	ClientInfo       clientInfo         `json:"clientInfo"`
	RootPath         *string            `json:"rootPath,omitempty"`
	RootURI          *string            `json:"rootUri"`
	Capabilities     clientCapabilities `json:"capabilities"`
	WorkspaceFolders []WorkspaceFolder  `json:"workspaceFolders,omitempty"`
}

type clientCapabilities struct {
	General      generalClientCapabilities      `json:"general"`
	Workspace    workspaceClientCapabilities    `json:"workspace"`
	TextDocument textDocumentClientCapabilities `json:"textDocument"`
}

type generalClientCapabilities struct {
	PositionEncodings []string `json:"positionEncodings,omitempty"`
}

type workspaceClientCapabilities struct {
	WorkspaceFolders bool `json:"workspaceFolders,omitempty"`
}

type textDocumentClientCapabilities struct {
	Synchronization    textDocumentSyncClientCapabilities   `json:"synchronization"`
	Hover              hoverClientCapabilities              `json:"hover"`
	Definition         definitionClientCapabilities         `json:"definition"`
	Completion         completionClientCapabilities         `json:"completion"`
	Formatting         documentFormattingClientCapabilities `json:"formatting"`
	PublishDiagnostics publishDiagnosticsClientCapabilities `json:"publishDiagnostics"`
}

type textDocumentSyncClientCapabilities struct {
	DidSave bool `json:"didSave,omitempty"`
}

type hoverClientCapabilities struct {
	ContentFormat []string `json:"contentFormat,omitempty"`
}

type definitionClientCapabilities struct {
	LinkSupport bool `json:"linkSupport,omitempty"`
}

type completionClientCapabilities struct {
	SnippetSupport      bool     `json:"snippetSupport"`
	DocumentationFormat []string `json:"documentationFormat,omitempty"`
}

type documentFormattingClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
}

type publishDiagnosticsClientCapabilities struct {
	RelatedInformation bool `json:"relatedInformation,omitempty"`
	VersionSupport     bool `json:"versionSupport,omitempty"`
}

// makeInitializeParams builds the initialize request payload together with the
// workspace folders advertised for rootPath.
func makeInitializeParams(rootPath string) (initializeParams, []WorkspaceFolder) {
	params := initializeParams{
		ProcessID:  os.Getpid(),
		ClientInfo: clientInfo{Name: ClientName},
		Capabilities: clientCapabilities{
			General:   generalClientCapabilities{PositionEncodings: []string{PositionEncodingUTF16}},
			Workspace: workspaceClientCapabilities{WorkspaceFolders: true},
			TextDocument: textDocumentClientCapabilities{
				Synchronization:    textDocumentSyncClientCapabilities{DidSave: true},
				Hover:              hoverClientCapabilities{ContentFormat: []string{MarkupKindMarkdown, MarkupKindPlainText}},
				Definition:         definitionClientCapabilities{},
				Completion:         completionClientCapabilities{DocumentationFormat: []string{MarkupKindMarkdown}},
				Formatting:         documentFormattingClientCapabilities{},
				PublishDiagnostics: publishDiagnosticsClientCapabilities{RelatedInformation: true, VersionSupport: true},
			},
		},
	}
	if rootPath == "" {
		return params, nil
	}
	abs := rootPath
	if resolved, err := filepath.Abs(rootPath); err == nil {
		abs = resolved
	}
	uri := PathToURI(abs)
	name := filepath.Base(abs)
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = abs
	}
	params.RootPath = &abs
	params.RootURI = &uri
	folders := []WorkspaceFolder{{URI: uri, Name: name}}
	params.WorkspaceFolders = folders
	return params, folders
}

type textDocumentIdentifier struct {
	URI string `json:"uri"`
}

type versionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

type textDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

type textDocumentPositionParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

type didOpenTextDocumentParams struct {
	TextDocument textDocumentItem `json:"textDocument"`
}

type textDocumentContentChangeEvent struct {
	Text string `json:"text"`
}

type didChangeTextDocumentParams struct {
	TextDocument   versionedTextDocumentIdentifier  `json:"textDocument"`
	ContentChanges []textDocumentContentChangeEvent `json:"contentChanges"`
}

type didSaveTextDocumentParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
}

type didCloseTextDocumentParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
}

type documentFormattingParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Options      FormattingOptions      `json:"options"`
}

type cancelParams struct {
	ID int64 `json:"id"`
}

type publishDiagnosticsParams struct {
	URI         string       `json:"uri"`
	Version     *int         `json:"version,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type completionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

// isJSONNull reports whether raw is absent or the JSON literal null.
func isJSONNull(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
}

// extractMarkup flattens the LSP union of string, MarkedString[] and
// MarkupContent values into plain text plus its markup kind.
func extractMarkup(raw json.RawMessage) (text, kind string) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return "", ""
	}
	switch raw[0] {
	case '"':
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", ""
		}
		return value, MarkupKindMarkdown
	case '{':
		var markup MarkupContent
		if err := json.Unmarshal(raw, &markup); err != nil {
			return "", ""
		}
		if markup.Kind == "" {
			markup.Kind = MarkupKindMarkdown
		}
		return markup.Value, markup.Kind
	case '[':
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			return "", ""
		}
		var b strings.Builder
		for _, part := range parts {
			part = bytes.TrimSpace(part)
			if len(part) == 0 {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			switch part[0] {
			case '"':
				var value string
				if err := json.Unmarshal(part, &value); err == nil {
					b.WriteString(value)
				}
			case '{':
				var marked struct {
					Language string `json:"language"`
					Value    string `json:"value"`
				}
				if err := json.Unmarshal(part, &marked); err != nil {
					continue
				}
				if marked.Language != "" {
					b.WriteString("```")
					b.WriteString(marked.Language)
					b.WriteString("\n")
					b.WriteString(marked.Value)
					b.WriteString("\n```")
				} else {
					b.WriteString(marked.Value)
				}
			}
		}
		return b.String(), MarkupKindMarkdown
	default:
		return "", ""
	}
}

// decodeHover converts a textDocument/hover result into a Hover. A null result
// yields (nil, nil).
func decodeHover(raw json.RawMessage) (*Hover, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	var wire struct {
		Contents json.RawMessage `json:"contents"`
		Range    *Range          `json:"range"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, fmt.Errorf("lsp: decode hover result: %w", err)
	}
	contents, kind := extractMarkup(wire.Contents)
	return &Hover{Contents: contents, Kind: kind, Range: wire.Range}, nil
}

// decodeDefinition converts a textDocument/definition result into locations.
// The result may be a single Location, an array of Locations, or an array of
// LocationLinks; null yields (nil, nil).
func decodeDefinition(raw json.RawMessage) ([]Location, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	switch raw[0] {
	case '{':
		location, err := decodeLocation(raw)
		if err != nil {
			return nil, err
		}
		return []Location{location}, nil
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("lsp: decode definition result: %w", err)
		}
		locations := make([]Location, 0, len(items))
		for _, item := range items {
			item = bytes.TrimSpace(item)
			if isJSONNull(item) || item[0] != '{' {
				continue
			}
			location, err := decodeLocation(item)
			if err != nil {
				return nil, err
			}
			locations = append(locations, location)
		}
		return locations, nil
	default:
		return nil, fmt.Errorf("lsp: decode definition result: unexpected JSON %s", raw)
	}
}

func decodeLocation(raw json.RawMessage) (Location, error) {
	var wire struct {
		URI         string `json:"uri"`
		Range       Range  `json:"range"`
		TargetURI   string `json:"targetUri"`
		TargetRange Range  `json:"targetRange"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Location{}, fmt.Errorf("lsp: decode location: %w", err)
	}
	if wire.URI != "" {
		return Location{URI: wire.URI, Range: wire.Range}, nil
	}
	if wire.TargetURI != "" {
		return Location{URI: wire.TargetURI, Range: wire.TargetRange}, nil
	}
	return Location{Range: wire.Range}, nil
}

// decodeCompletionItems converts a textDocument/completion result into a flat
// slice of items. Both the CompletionItem[] and CompletionList shapes are
// accepted; null yields (nil, nil).
func decodeCompletionItems(raw json.RawMessage) ([]CompletionItem, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	switch raw[0] {
	case '[':
		var items []CompletionItem
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("lsp: decode completion result: %w", err)
		}
		return items, nil
	case '{':
		var list completionList
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("lsp: decode completion list: %w", err)
		}
		return list.Items, nil
	default:
		return nil, fmt.Errorf("lsp: decode completion result: unexpected JSON %s", raw)
	}
}

// decodeTextEdits converts a textDocument/formatting result into edits. null
// yields (nil, nil).
func decodeTextEdits(raw json.RawMessage) ([]TextEdit, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	if raw[0] != '[' {
		return nil, fmt.Errorf("lsp: decode formatting result: unexpected JSON %s", raw)
	}
	var edits []TextEdit
	if err := json.Unmarshal(raw, &edits); err != nil {
		return nil, fmt.Errorf("lsp: decode formatting result: %w", err)
	}
	return edits, nil
}
