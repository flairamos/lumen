package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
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
	methodSignatureHelp      = "textDocument/signatureHelp"
	methodDefinition         = "textDocument/definition"
	methodCompletion         = "textDocument/completion"
	methodFormatting         = "textDocument/formatting"
	methodReferences         = "textDocument/references"
	methodRename             = "textDocument/rename"
	methodCodeAction         = "textDocument/codeAction"
	methodDocumentSymbol     = "textDocument/documentSymbol"
	methodWorkspaceSymbol    = "workspace/symbol"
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

// WorkspaceEdit describes edits across zero or more documents. Changes uses
// URIs as keys; DocumentChanges is the newer, version-aware form.
type WorkspaceEdit struct {
	Changes         map[string][]TextEdit `json:"changes,omitempty"`
	DocumentChanges []TextDocumentEdit    `json:"documentChanges,omitempty"`
}

// UnmarshalJSON decodes a workspace edit, keeping only text document edits.
//
// documentChanges is a union that also carries create/rename/delete resource
// operations. Lumen does not implement those, and decoding one as a text
// document edit would leave an empty URI behind, which the editor would then
// try to open as a file. They are therefore dropped here instead of surfacing
// as a bogus edit.
func (e *WorkspaceEdit) UnmarshalJSON(data []byte) error {
	var raw struct {
		Changes         map[string][]TextEdit `json:"changes"`
		DocumentChanges []json.RawMessage     `json:"documentChanges"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = WorkspaceEdit{Changes: raw.Changes}
	for _, item := range raw.DocumentChanges {
		item = bytes.TrimSpace(item)
		if isJSONNull(item) || item[0] != '{' {
			continue
		}
		var edit TextDocumentEdit
		if err := json.Unmarshal(item, &edit); err != nil {
			return fmt.Errorf("lsp: decode documentChanges entry: %w", err)
		}
		if edit.TextDocument.URI == "" {
			continue
		}
		e.DocumentChanges = append(e.DocumentChanges, edit)
	}
	return nil
}

// TextDocumentEdit is a versioned set of edits for one document. Version is
// nil when the server omitted it or sent null, in which case the edit is not
// version checked.
type TextDocumentEdit struct {
	TextDocument OptionalVersionedTextDocumentIdentifier `json:"textDocument"`
	Edits        []TextEdit                              `json:"edits"`
}

// OptionalVersionedTextDocumentIdentifier is the textDocument of a workspace
// edit: unlike didChange, the protocol lets the version be absent or null.
type OptionalVersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version *int   `json:"version"`
}

// Command is a server-side command reference returned by a code action.
type Command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}

// CodeAction is one Quick Fix offered by the server at a position.
type CodeAction struct {
	Title       string         `json:"title"`
	Kind        string         `json:"kind,omitempty"`
	Diagnostics []Diagnostic   `json:"diagnostics,omitempty"`
	Edit        *WorkspaceEdit `json:"edit,omitempty"`
	Command     *Command       `json:"command,omitempty"`
}

// DocumentSymbol is a symbol inside one document. Children is populated when
// the client advertises hierarchical document symbol support.
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

// SymbolInformation is the flat legacy form of a document symbol response.
type SymbolInformation struct {
	Name          string   `json:"name"`
	Kind          int      `json:"kind"`
	Location      Location `json:"location"`
	ContainerName string   `json:"containerName,omitempty"`
}

// SymbolKindName returns a short label for an LSP symbol kind.
func SymbolKindName(kind int) string {
	names := [...]string{"", "file", "module", "namespace", "package", "class", "method",
		"property", "field", "constructor", "enum", "interface", "function", "variable",
		"constant", "string", "number", "boolean", "array", "object", "key", "null",
		"enum-member", "struct", "event", "operator", "type-parameter"}
	if kind < 1 || kind >= len(names) {
		return "symbol"
	}
	// #nosec G602 -- kind is bounds-checked immediately above.
	return names[kind]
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
	ReferencesProvider         json.RawMessage  `json:"referencesProvider,omitempty"`
	RenameProvider             json.RawMessage  `json:"renameProvider,omitempty"`
	CodeActionProvider         json.RawMessage  `json:"codeActionProvider,omitempty"`
	DocumentSymbolProvider     json.RawMessage  `json:"documentSymbolProvider,omitempty"`
	SignatureHelpProvider      json.RawMessage  `json:"signatureHelpProvider,omitempty"`
	WorkspaceSymbolProvider    json.RawMessage  `json:"workspaceSymbolProvider,omitempty"`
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
	WorkspaceFolders bool                             `json:"workspaceFolders,omitempty"`
	WorkspaceEdit    *workspaceEditClientCapabilities `json:"workspaceEdit,omitempty"`
}

type workspaceEditClientCapabilities struct {
	// DocumentChanges advertises support for versioned per-document edits
	// (documentChanges). Without it a spec-compliant server answers with the
	// versionless `changes` map, and a rename computed against an older buffer
	// can silently overwrite newer text.
	DocumentChanges bool `json:"documentChanges,omitempty"`
}

type textDocumentClientCapabilities struct {
	Synchronization    textDocumentSyncClientCapabilities   `json:"synchronization"`
	Hover              hoverClientCapabilities              `json:"hover"`
	SignatureHelp      signatureHelpClientCapabilities      `json:"signatureHelp"`
	Definition         definitionClientCapabilities         `json:"definition"`
	Completion         completionClientCapabilities         `json:"completion"`
	Formatting         documentFormattingClientCapabilities `json:"formatting"`
	PublishDiagnostics publishDiagnosticsClientCapabilities `json:"publishDiagnostics"`
	References         referenceClientCapabilities          `json:"references"`
	Rename             renameClientCapabilities             `json:"rename"`
	CodeAction         codeActionClientCapabilities         `json:"codeAction"`
	DocumentSymbol     documentSymbolClientCapabilities     `json:"documentSymbol"`
}

type referenceClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
}

type renameClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
	PrepareSupport      bool `json:"prepareSupport,omitempty"`
}

type codeActionClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
	// CodeActionLiteralSupport tells the server it may answer with CodeAction
	// objects (kind/edit/command) instead of bare Commands. Without it a
	// spec-compliant server only sends Commands and Ctrl+. loses quick fixes
	// that carry a WorkspaceEdit.
	CodeActionLiteralSupport *codeActionLiteralSupport `json:"codeActionLiteralSupport,omitempty"`
	// IsPreferredSupport lets the server mark the preferred quick fix.
	IsPreferredSupport bool `json:"isPreferredSupport,omitempty"`
}

type codeActionLiteralSupport struct {
	CodeActionKind codeActionKindSupport `json:"codeActionKind"`
}

type codeActionKindSupport struct {
	ValueSet []string `json:"valueSet"`
}

// codeActionKinds are the code action kinds the editor can run: quick fixes
// plus refactor/source actions whose edits are plain text edits.
var codeActionKinds = []string{
	"quickfix", "refactor", "refactor.extract", "refactor.inline",
	"refactor.rewrite", "source", "source.fixAll", "source.organizeImports",
}

type documentSymbolClientCapabilities struct {
	HierarchicalDocumentSymbolSupport bool `json:"hierarchicalDocumentSymbolSupport,omitempty"`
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

type signatureHelpClientCapabilities struct {
	SignatureInformation signatureInformationClientCapabilities `json:"signatureInformation"`
}

type signatureInformationClientCapabilities struct {
	DocumentationFormat []string `json:"documentationFormat,omitempty"`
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
			General: generalClientCapabilities{PositionEncodings: []string{PositionEncodingUTF16}},
			Workspace: workspaceClientCapabilities{
				WorkspaceFolders: true,
				WorkspaceEdit:    &workspaceEditClientCapabilities{DocumentChanges: true},
			},
			TextDocument: textDocumentClientCapabilities{
				Synchronization:    textDocumentSyncClientCapabilities{DidSave: true},
				Hover:              hoverClientCapabilities{ContentFormat: []string{MarkupKindMarkdown, MarkupKindPlainText}},
				SignatureHelp:      signatureHelpClientCapabilities{SignatureInformation: signatureInformationClientCapabilities{DocumentationFormat: []string{MarkupKindMarkdown, MarkupKindPlainText}}},
				Definition:         definitionClientCapabilities{},
				Completion:         completionClientCapabilities{DocumentationFormat: []string{MarkupKindMarkdown}},
				Formatting:         documentFormattingClientCapabilities{},
				PublishDiagnostics: publishDiagnosticsClientCapabilities{RelatedInformation: true, VersionSupport: true},
				References:         referenceClientCapabilities{},
				Rename:             renameClientCapabilities{PrepareSupport: true},
				CodeAction: codeActionClientCapabilities{
					CodeActionLiteralSupport: &codeActionLiteralSupport{
						CodeActionKind: codeActionKindSupport{ValueSet: codeActionKinds},
					},
					IsPreferredSupport: true,
				},
				DocumentSymbol: documentSymbolClientCapabilities{HierarchicalDocumentSymbolSupport: true},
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

// TextDocumentContentChangeEvent describes one edit using byte offsets in the
// document text. Client methods convert it to LSP UTF-16 positions.
type TextDocumentContentChangeEvent struct {
	Start   int
	End     int
	NewText string
}

type textDocumentContentChangeEvent struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

func lspRangeForBytes(text string, start, end int) Range {
	return Range{Start: OffsetToPosition(text, start), End: OffsetToPosition(text, end)}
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

type referenceParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      referenceContext       `json:"context"`
}

type referenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type renameParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	NewName      string                 `json:"newName"`
}

type codeActionParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
	Context      codeActionContext      `json:"context"`
}

type codeActionContext struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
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

// decodeReferences converts a textDocument/references result into locations.
// null yields (nil, nil).
func decodeReferences(raw json.RawMessage) ([]Location, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	if raw[0] != '[' {
		return nil, fmt.Errorf("lsp: decode references result: unexpected JSON %s", raw)
	}
	var locations []Location
	if err := json.Unmarshal(raw, &locations); err != nil {
		return nil, fmt.Errorf("lsp: decode references: %w", err)
	}
	return locations, nil
}

// decodeRename converts a textDocument/rename result into a workspace edit.
//
// A null result is an error: some servers answer null when the symbol cannot
// be renamed (for example a method that implements an interface method), and
// reporting that as an empty edit made the editor claim a successful rename.
func decodeRename(raw json.RawMessage) (*WorkspaceEdit, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, errors.New("lsp: rename returned no workspace edit")
	}
	if raw[0] != '{' {
		return nil, fmt.Errorf("lsp: decode rename result: unexpected JSON %s", raw)
	}
	var edit WorkspaceEdit
	if err := json.Unmarshal(raw, &edit); err != nil {
		return nil, fmt.Errorf("lsp: decode rename: %w", err)
	}
	return &edit, nil
}

// decodeCodeActions converts a textDocument/codeAction result into actions.
//
// The result is a union: every entry is either a CodeAction object (which may
// also carry a Command) or a bare Command. A bare Command is normalized into a
// CodeAction whose Command is set, so callers only need one shape.
func decodeCodeActions(raw json.RawMessage) ([]CodeAction, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	if raw[0] != '[' {
		return nil, fmt.Errorf("lsp: decode code action result: unexpected JSON %s", raw)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("lsp: decode code action result: %w", err)
	}
	actions := make([]CodeAction, 0, len(items))
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if isJSONNull(item) || item[0] != '{' {
			continue
		}
		action, err := decodeCodeActionItem(item)
		if err != nil {
			return nil, err
		}
		if action.Title == "" {
			continue
		}
		actions = append(actions, action)
	}
	return actions, nil
}

// decodeCodeActionItem decodes one entry of a CodeAction[] result.
//
// CodeAction.command is a Command object while a bare Command's command is a
// string, so the JSON shape of the field decides which branch this entry is.
func decodeCodeActionItem(raw json.RawMessage) (CodeAction, error) {
	var wire struct {
		Title       string          `json:"title"`
		Kind        string          `json:"kind"`
		Diagnostics []Diagnostic    `json:"diagnostics"`
		Edit        *WorkspaceEdit  `json:"edit"`
		Command     json.RawMessage `json:"command"`
		Arguments   []any           `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return CodeAction{}, fmt.Errorf("lsp: decode code action: %w", err)
	}
	action := CodeAction{Title: wire.Title, Kind: wire.Kind, Diagnostics: wire.Diagnostics, Edit: wire.Edit}
	command := bytes.TrimSpace(wire.Command)
	switch {
	case len(command) > 0 && command[0] == '{':
		var cmd Command
		if err := json.Unmarshal(command, &cmd); err != nil {
			return CodeAction{}, fmt.Errorf("lsp: decode code action command: %w", err)
		}
		if cmd.Title == "" {
			cmd.Title = wire.Title
		}
		action.Command = &cmd
	case len(command) > 0 && command[0] == '"':
		var id string
		if err := json.Unmarshal(command, &id); err != nil {
			return CodeAction{}, fmt.Errorf("lsp: decode code action command: %w", err)
		}
		action.Command = &Command{Title: wire.Title, Command: id, Arguments: wire.Arguments}
	}
	return action, nil
}

// decodeDocumentSymbols converts a textDocument/documentSymbol result into the
// hierarchical DocumentSymbol form.
//
// The result is a union: DocumentSymbol[] (with range/selectionRange and
// children) or the legacy flat SymbolInformation[] (with location). Both
// shapes decode into []DocumentSymbol without an error, but SymbolInformation
// entries leave every range zeroed, which sent Ctrl+F12 to line 1, so the
// shape is detected per entry instead of guessed from a failed unmarshal.
func decodeDocumentSymbols(raw json.RawMessage) ([]DocumentSymbol, error) {
	raw = bytes.TrimSpace(raw)
	if isJSONNull(raw) {
		return nil, nil
	}
	if raw[0] != '[' {
		return nil, fmt.Errorf("lsp: decode document symbols: unexpected JSON %s", raw)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("lsp: decode document symbols: %w", err)
	}
	symbols := make([]DocumentSymbol, 0, len(items))
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if isJSONNull(item) || item[0] != '{' {
			continue
		}
		var probe struct {
			Location *Location `json:"location"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			return nil, fmt.Errorf("lsp: decode document symbol: %w", err)
		}
		if probe.Location != nil {
			var info SymbolInformation
			if err := json.Unmarshal(item, &info); err != nil {
				return nil, fmt.Errorf("lsp: decode symbol information: %w", err)
			}
			symbols = append(symbols, DocumentSymbol{
				Name: info.Name, Kind: info.Kind, Detail: info.ContainerName,
				Range: info.Location.Range, SelectionRange: info.Location.Range,
			})
			continue
		}
		var symbol DocumentSymbol
		if err := json.Unmarshal(item, &symbol); err != nil {
			return nil, fmt.Errorf("lsp: decode document symbol: %w", err)
		}
		symbols = append(symbols, symbol)
	}
	return symbols, nil
}

// decodeWorkspaceSymbols converts a workspace/symbol result. Servers may
// return SymbolInformation or WorkspaceSymbol; both expose the fields needed
// for navigation.
func decodeWorkspaceSymbols(raw json.RawMessage) ([]SymbolInformation, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	var symbols []SymbolInformation
	if err := json.Unmarshal(raw, &symbols); err != nil {
		return nil, fmt.Errorf("lsp: decode workspace symbols: %w", err)
	}
	return symbols, nil
}

// SignatureHelp is the result of textDocument/signatureHelp.
type SignatureHelp struct {
	Signatures      []SignatureInformation `json:"signatures"`
	ActiveSignature int                    `json:"activeSignature,omitempty"`
	ActiveParameter int                    `json:"activeParameter,omitempty"`
}

// SignatureInformation is one overload shown in the signature popup.
type SignatureInformation struct {
	Label         string                 `json:"label"`
	Documentation json.RawMessage        `json:"documentation,omitempty"`
	Parameters    []ParameterInformation `json:"parameters,omitempty"`
}

// ParameterInformation is one parameter range/label.
type ParameterInformation struct {
	Label json.RawMessage `json:"label"`
}

// ParameterLabelText returns the display label of a parameter. LSP permits
// either a string or a [start, end] offset pair into the signature label.
func (p ParameterInformation) LabelText() string {
	text, _ := extractMarkup(p.Label)
	return text
}

// SignatureDocumentation returns the formatted documentation of the signature.
func (s SignatureInformation) DocumentationText() string {
	text, _ := extractMarkup(s.Documentation)
	return text
}
