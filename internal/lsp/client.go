package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrClosed is returned by operations performed on a closed client and by
// in-flight calls that are aborted by Close (or by the server closing the
// connection).
var ErrClosed = errors.New("lsp: client closed")

const (
	// maxMessageSize bounds a single incoming frame, guarding against a peer
	// that announces an absurd Content-Length.
	maxMessageSize = 64 << 20
	// maxHeaderLine bounds a single header line.
	maxHeaderLine = 8 << 10
	// readBufferSize is the size of the buffered reader used for framing.
	readBufferSize = 32 << 10
	// closeGrace bounds how long Close waits for the read loop and child
	// process before killing the process.
	closeGrace = time.Second
	// stderrLimit bounds the captured stderr tail.
	stderrLimit = 64 << 10
	// maxConcurrentServerRequests bounds how many server-initiated requests
	// are handled concurrently, so a misbehaving server cannot make the client
	// spawn an unbounded number of goroutines.
	maxConcurrentServerRequests = 8
)

// Client is a JSON-RPC 2.0 client for a language server.
//
// A Client is created by Dial or Start and is safe for concurrent use by
// multiple goroutines. The zero value is not usable.
type Client struct {
	conn   io.ReadWriteCloser
	proc   *process
	stderr *stderrBuffer

	stderrDone chan struct{}

	writeMu sync.Mutex
	nextID  atomic.Int64

	// serverRequestSlots is the semaphore bounding concurrent handlers for
	// server-initiated requests. It is never closed.
	serverRequestSlots chan struct{}

	mu                sync.Mutex
	pending           map[int64]chan callResult
	diagnostics       map[string]diagnosticsSnapshot
	versions          map[string]int
	folders           []WorkspaceFolder
	formattingOptions FormattingOptions
	terminatedErr     error

	// OnDiagnostics, when non-nil, is called with the document URI after the
	// diagnostics snapshot for that URI has been replaced. It runs on the
	// client's read-loop goroutine and must not block or call Close; assign it
	// before the client starts receiving notifications, or use
	// SetOnDiagnostics to install it safely from another goroutine.
	OnDiagnostics func(uri string)

	readDone      chan struct{}
	closeOnce     sync.Once
	closeErr      error
	terminateOnce sync.Once
}

// callResult is delivered by the read loop to a waiting request.
type callResult struct {
	result json.RawMessage
	err    error
}

// process is the read/write side of a language server started by Start.
type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	// job owns the server and every process it spawns in a Windows job object;
	// zero outside Windows or when the job could not be created.
	job uintptr
}

func (p *process) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *process) Write(b []byte) (int, error) { return p.stdin.Write(b) }

func (p *process) Close() error {
	err := p.stdin.Close()
	if outErr := p.stdout.Close(); err == nil {
		err = outErr
	}
	return err
}

// killTree terminates the server and every child process it spawned by closing
// the kill-on-close job handle. It is a fallback-safe no-op outside Windows or
// when the job could not be created.
func (p *process) killTree() {
	if p.job != 0 {
		closeProcessJob(p.job)
		p.job = 0
	}
}

// Dial returns a client that speaks LSP over rw.
//
// The caller transfers ownership of rw to the client: Close closes it. Dial
// starts the background read loop and returns immediately, so it never reports
// a construction error; Dial(nil) returns an already-closed client.
func Dial(rw io.ReadWriteCloser) *Client {
	client := newClient(rw)
	if rw == nil {
		client.terminate(errors.New("lsp: Dial: nil transport"))
	}
	return client
}

// Start launches the command described by cmd (cmd[0] plus arguments) and
// returns a client speaking LSP to its stdin/stdout.
//
// dir is the working directory of the child process and may be empty to inherit
// the current directory. Standard error is captured into a bounded buffer that
// can be retrieved with Stderr and is not otherwise interpreted.
func Start(cmd []string, dir string) (*Client, error) {
	if len(cmd) == 0 {
		return nil, errors.New("lsp: Start: empty command")
	}
	child := exec.Command(cmd[0], cmd[1:]...)
	if dir != "" {
		child.Dir = dir
	}
	stdin, err := child.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp: Start: stdin pipe: %w", err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("lsp: Start: stdout pipe: %w", err)
	}
	stderr, err := child.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("lsp: Start: stderr pipe: %w", err)
	}
	hideProcessWindow(child)
	if err := child.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("lsp: Start %q: %w", cmd[0], err)
	}
	proc := &process{cmd: child, stdin: stdin, stdout: stdout, job: attachProcessJob(child)}
	client := newClient(proc)
	client.proc = proc
	client.stderr = newStderrBuffer(stderrLimit)
	client.stderrDone = make(chan struct{})
	go client.captureStderr(stderr)
	return client, nil
}

func newClient(conn io.ReadWriteCloser) *Client {
	client := &Client{
		conn:               conn,
		pending:            make(map[int64]chan callResult),
		diagnostics:        make(map[string]diagnosticsSnapshot),
		versions:           make(map[string]int),
		formattingOptions:  FormattingOptions{TabSize: 4, InsertSpaces: false},
		serverRequestSlots: make(chan struct{}, maxConcurrentServerRequests),
		readDone:           make(chan struct{}),
	}
	if conn == nil {
		close(client.readDone)
		return client
	}
	go client.readLoop()
	return client
}

// Close shuts the client down.
//
// Close is idempotent and returns the same result on every call. It fails all
// in-flight and future calls with ErrClosed, closes the transport, and, for
// clients created by Start, terminates the child process (killing it if it does
// not exit within a short grace period). Close does not send the LSP
// shutdown/exit pair; call Shutdown first for a graceful server exit.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.close()
	})
	return c.closeErr
}

func (c *Client) close() error {
	c.terminate(ErrClosed)
	if c.proc != nil {
		return c.closeProcess()
	}
	if c.conn == nil {
		return nil
	}
	return c.closeTransport()
}

func (c *Client) closeTransport() error {
	closeCh := make(chan error, 1)
	go func() {
		closeCh <- c.conn.Close()
	}()
	select {
	case <-c.readDone:
	case <-time.After(closeGrace):
	}
	select {
	case err := <-closeCh:
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return nil
		}
		return err
	case <-time.After(closeGrace):
		return nil
	}
}

func (c *Client) closeProcess() error {
	// Closing stdin sends EOF to the server, which should make a well-behaved
	// language server exit.
	_ = c.proc.stdin.Close()
	select {
	case <-c.readDone:
	case <-time.After(closeGrace):
		c.proc.killTree()
		_ = c.proc.cmd.Process.Kill()
		_ = c.proc.stdout.Close()
		select {
		case <-c.readDone:
		case <-time.After(closeGrace):
		}
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- c.proc.cmd.Wait()
	}()
	select {
	case <-waitCh:
	case <-time.After(closeGrace):
		c.proc.killTree()
		_ = c.proc.cmd.Process.Kill()
		select {
		case <-waitCh:
		case <-time.After(closeGrace):
		}
	}
	// The server may have exited while helpers it spawned (go list, module
	// downloads) are still running. Closing the job reaps them too.
	c.proc.killTree()
	_ = c.proc.stdout.Close()
	if c.stderrDone != nil {
		select {
		case <-c.stderrDone:
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}

// Stderr returns the tail of the language server's standard error output
// captured so far. It is useful for logging when the server misbehaves.
func (c *Client) Stderr() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}

// Shutdown performs the LSP shutdown handshake: it sends the "shutdown" request
// and, when the server answers, the "exit" notification. Call it before Close
// if a graceful server shutdown matters.
func (c *Client) Shutdown(ctx context.Context) error {
	if _, err := c.call(ctx, methodShutdown, nil); err != nil {
		return err
	}
	return c.notify(methodExit, nil)
}

// Initialize sends the LSP initialize request for the workspace rooted at
// rootPath and returns the server's capabilities.
//
// rootPath is converted to an absolute filesystem path; its file URI is sent as
// rootUri and also advertised as a single workspace folder. An empty rootPath
// sends null rootUri and no workspace folders. The client advertises utf-16
// positions, didSave synchronisation, hover (markdown/plaintext), definition,
// completion (no snippets, markdown documentation), formatting and
// publishDiagnostics. The caller must send Initialized after Initialize
// succeeds.
func (c *Client) Initialize(ctx context.Context, rootPath string) (*InitializeResult, error) {
	params, folders := makeInitializeParams(rootPath)
	// Record the advertised folders before the request: a server may ask
	// workspace/workspaceFolders or workspace/configuration while it is still
	// processing initialize, and those answers must already describe the
	// workspace that was just announced.
	c.mu.Lock()
	c.folders = folders
	c.mu.Unlock()
	raw, err := c.call(ctx, methodInitialize, params)
	if err != nil {
		c.mu.Lock()
		c.folders = nil
		c.mu.Unlock()
		return nil, err
	}

	result := &InitializeResult{Capabilities: ServerCapabilities{PositionEncoding: PositionEncodingUTF16}}
	if !isJSONNull(raw) {
		if err := json.Unmarshal(raw, result); err != nil {
			return nil, fmt.Errorf("lsp: decode initialize result: %w", err)
		}
	}
	if result.Capabilities.PositionEncoding == "" {
		result.Capabilities.PositionEncoding = PositionEncodingUTF16
	}
	return result, nil
}

// Initialized sends the "initialized" notification that completes the
// initialize handshake.
func (c *Client) Initialized(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return c.notify(methodInitialized, struct{}{})
}

// DidOpen sends a textDocument/didOpen notification. version is the document
// version the server should associate with the text.
func (c *Client) DidOpen(uri, languageID string, version int, text string) error {
	params := didOpenTextDocumentParams{
		TextDocument: textDocumentItem{
			URI:        uri,
			LanguageID: languageID,
			Version:    version,
			Text:       text,
		},
	}
	if err := c.notify(methodDidOpen, params); err != nil {
		return err
	}
	c.markDocumentChanged(uri, version)
	return nil
}

// DidChangeFull sends a textDocument/didChange notification carrying the full
// document text (full synchronisation, not incremental edits).
func (c *Client) DidChangeFull(uri string, version int, text string) error {
	params := didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: []textDocumentContentChangeEvent{{Text: text}},
	}
	if err := c.notify(methodDidChange, params); err != nil {
		return err
	}
	c.markDocumentChanged(uri, version)
	return nil
}

// DidChangeIncremental sends a textDocument/didChange notification with a set
// of ranged edits. Offsets are byte offsets in the document text; they are
// converted to LSP UTF-16 positions before sending.
func (c *Client) DidChangeIncremental(uri string, version int, text string, changes []TextDocumentContentChangeEvent) error {
	converted := make([]textDocumentContentChangeEvent, 0, len(changes))
	for _, ch := range changes {
		converted = append(converted, textDocumentContentChangeEvent{
			Range: func() *Range {
				r := lspRangeForBytes(text, ch.Start, ch.End)
				return &r
			}(),
			Text: ch.NewText,
		})
	}
	params := didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: converted,
	}
	if err := c.notify(methodDidChange, params); err != nil {
		return err
	}
	c.markDocumentChanged(uri, version)
	return nil
}

// DidSave sends a textDocument/didSave notification.
func (c *Client) DidSave(uri string) error {
	params := didSaveTextDocumentParams{TextDocument: textDocumentIdentifier{URI: uri}}
	return c.notify(methodDidSave, params)
}

// DidClose sends a textDocument/didClose notification.
func (c *Client) DidClose(uri string) error {
	params := didCloseTextDocumentParams{TextDocument: textDocumentIdentifier{URI: uri}}
	if err := c.notify(methodDidClose, params); err != nil {
		return err
	}
	c.ClearDiagnostics(uri)
	c.mu.Lock()
	delete(c.versions, uri)
	c.mu.Unlock()
	return nil
}

// Hover requests hover information at the zero-based line and UTF-16 character.
// It returns (nil, nil) when the server has no hover for the position.
func (c *Client) Hover(ctx context.Context, uri string, line, character int) (*Hover, error) {
	raw, err := c.call(ctx, methodHover, c.positionParams(uri, line, character))
	if err != nil {
		return nil, err
	}
	return decodeHover(raw)
}

// SignatureHelp requests the call signature at the given position.
func (c *Client) SignatureHelp(ctx context.Context, uri string, line, character int) (*SignatureHelp, error) {
	raw, err := c.call(ctx, methodSignatureHelp, c.positionParams(uri, line, character))
	if err != nil {
		return nil, err
	}
	if isJSONNull(raw) {
		return nil, nil
	}
	var help SignatureHelp
	if err := json.Unmarshal(raw, &help); err != nil {
		return nil, fmt.Errorf("lsp: decode signature help: %w", err)
	}
	return &help, nil
}

// Definition requests the definition(s) of the symbol at the given position.
// It returns a nil slice when the server has no definition.
func (c *Client) Definition(ctx context.Context, uri string, line, character int) ([]Location, error) {
	raw, err := c.call(ctx, methodDefinition, c.positionParams(uri, line, character))
	if err != nil {
		return nil, err
	}
	return decodeDefinition(raw)
}

// Completion requests completion items at the given position. A CompletionList
// result is flattened into its items.
func (c *Client) Completion(ctx context.Context, uri string, line, character int) ([]CompletionItem, error) {
	raw, err := c.call(ctx, methodCompletion, c.positionParams(uri, line, character))
	if err != nil {
		return nil, err
	}
	return decodeCompletionItems(raw)
}

// Formatting requests a full document format. The options are those set with
// SetFormattingOptions; the default is 4-column tabs (InsertSpaces false).
func (c *Client) Formatting(ctx context.Context, uri string) ([]TextEdit, error) {
	c.mu.Lock()
	options := c.formattingOptions
	c.mu.Unlock()
	raw, err := c.call(ctx, methodFormatting, documentFormattingParams{
		TextDocument: textDocumentIdentifier{URI: uri},
		Options:      options,
	})
	if err != nil {
		return nil, err
	}
	return decodeTextEdits(raw)
}

// References returns all locations referencing the symbol at the position.
func (c *Client) References(ctx context.Context, uri string, line, character int, includeDeclaration bool) ([]Location, error) {
	raw, err := c.call(ctx, methodReferences, referenceParams{
		TextDocument: textDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: character},
		Context:      referenceContext{IncludeDeclaration: includeDeclaration},
	})
	if err != nil {
		return nil, err
	}
	return decodeReferences(raw)
}

// Rename requests the workspace edits that rename the symbol at the position.
// A null result is reported as an error because it means the server refused
// the rename.
func (c *Client) Rename(ctx context.Context, uri string, line, character int, newName string) (*WorkspaceEdit, error) {
	raw, err := c.call(ctx, methodRename, renameParams{
		TextDocument: textDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: character},
		NewName:      newName,
	})
	if err != nil {
		return nil, err
	}
	return decodeRename(raw)
}

// CodeAction returns Quick Fixes available for the given range.
func (c *Client) CodeAction(ctx context.Context, uri string, r Range, diagnostics []Diagnostic) ([]CodeAction, error) {
	if diagnostics == nil {
		diagnostics = []Diagnostic{}
	}
	raw, err := c.call(ctx, methodCodeAction, codeActionParams{
		TextDocument: textDocumentIdentifier{URI: uri},
		Range:        r,
		Context:      codeActionContext{Diagnostics: diagnostics},
	})
	if err != nil {
		return nil, err
	}
	return decodeCodeActions(raw)
}

// DocumentSymbol returns the document's symbols, preferring the hierarchical
// DocumentSymbol[] form and accepting the flat SymbolInformation[] fallback.
func (c *Client) DocumentSymbol(ctx context.Context, uri string) ([]DocumentSymbol, error) {
	raw, err := c.call(ctx, methodDocumentSymbol, struct {
		TextDocument textDocumentIdentifier `json:"textDocument"`
	}{TextDocument: textDocumentIdentifier{URI: uri}})
	if err != nil {
		return nil, err
	}
	return decodeDocumentSymbols(raw)
}

// SetFormattingOptions changes the options sent by Formatting. A TabSize below
// one is replaced by 4.
func (c *Client) SetFormattingOptions(options FormattingOptions) {
	if options.TabSize < 1 {
		options.TabSize = 4
	}
	c.mu.Lock()
	c.formattingOptions = options
	c.mu.Unlock()
}

func (c *Client) positionParams(uri string, line, character int) textDocumentPositionParams {
	return textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: character},
	}
}

// call sends a request and waits for its response, the context to expire, or
// the client to be closed.
func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, resultCh, err := c.beginCall()
	if err != nil {
		return nil, err
	}
	request := rpcRequest{JSONRPC: jsonRPCVersion, ID: id, Method: method, Params: params}
	if err := c.writeMessage(request); err != nil {
		c.abandonCall(id)
		return nil, err
	}
	select {
	case result := <-resultCh:
		if result.err != nil {
			return nil, result.err
		}
		return result.result, nil
	case <-ctx.Done():
		c.abandonCall(id)
		// Best effort: tell the server to stop working on the request without
		// blocking the caller on a potentially slow write.
		go func() {
			_ = c.notify(methodCancelRequest, cancelParams{ID: id})
		}()
		return nil, ctx.Err()
	}
}

func (c *Client) beginCall() (int64, chan callResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.terminatedErr != nil {
		return 0, nil, c.terminatedErr
	}
	id := c.nextID.Add(1)
	resultCh := make(chan callResult, 1)
	c.pending[id] = resultCh
	return id, resultCh, nil
}

func (c *Client) abandonCall(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// notify sends a JSON-RPC notification (a request without an id).
func (c *Client) notify(method string, params any) error {
	return c.writeMessage(rpcNotification{JSONRPC: jsonRPCVersion, Method: method, Params: params})
}

// writeMessage marshals v, frames it and writes it in one operation while
// holding the write mutex so concurrent writers never interleave frames.
func (c *Client) writeMessage(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("lsp: marshal message: %w", err)
	}
	frame := make([]byte, 0, len(payload)+32)
	frame = append(frame, "Content-Length: "...)
	frame = strconv.AppendInt(frame, int64(len(payload)), 10)
	frame = append(frame, "\r\n\r\n"...)
	frame = append(frame, payload...)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.terminatedError(); err != nil {
		return err
	}
	if c.conn == nil {
		return ErrClosed
	}
	if _, err := c.conn.Write(frame); err != nil {
		if terminated := c.terminatedError(); terminated != nil {
			return terminated
		}
		return fmt.Errorf("lsp: write: %w", err)
	}
	return nil
}

func (c *Client) terminatedError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminatedErr
}

// terminate records why the client stopped and fails every pending call. Only
// the first call has an effect.
func (c *Client) terminate(err error) {
	if err == nil {
		err = ErrClosed
	}
	c.terminateOnce.Do(func() {
		c.mu.Lock()
		c.terminatedErr = err
		pending := c.pending
		c.pending = nil
		c.mu.Unlock()
		for _, resultCh := range pending {
			resultCh <- callResult{err: err}
		}
	})
}

// readLoop reads frames until the transport fails and dispatches every message.
func (c *Client) readLoop() {
	defer close(c.readDone)
	reader := bufio.NewReaderSize(c.conn, readBufferSize)
	for {
		payload, err := readFrame(reader)
		if err != nil {
			switch {
			case errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, os.ErrClosed):
				c.terminate(ErrClosed)
			default:
				c.terminate(fmt.Errorf("lsp: read loop: %w", err))
			}
			return
		}
		c.handleMessage(payload)
	}
}

// handleMessage dispatches one decoded JSON-RPC message.
func (c *Client) handleMessage(payload []byte) {
	var message wireMessage
	if err := json.Unmarshal(payload, &message); err != nil {
		// A malformed frame is a protocol violation; without a usable id there
		// is nothing to reply to, so it is dropped.
		return
	}
	switch {
	case message.Method != "" && hasID(message.ID):
		c.runServerRequest(func() { c.handleServerRequest(message) })
	case message.Method != "":
		c.handleNotification(message)
	default:
		c.handleResponse(message)
	}
}

func hasID(raw json.RawMessage) bool {
	return !isJSONNull(raw)
}

// handleResponse resolves the waiting call for a JSON-RPC response.
func (c *Client) handleResponse(message wireMessage) {
	id, ok := decodeRequestID(message.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	resultCh := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if resultCh == nil {
		return
	}
	if message.Error != nil {
		resultCh <- callResult{err: message.Error}
		return
	}
	resultCh <- callResult{result: message.Result}
}

func decodeRequestID(raw json.RawMessage) (int64, bool) {
	var id int64
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

// handleNotification dispatches a server notification.
func (c *Client) handleNotification(message wireMessage) {
	switch message.Method {
	case methodPublishDiagnostics:
		c.handlePublishDiagnostics(message.Params)
	default:
		// window/logMessage, window/showMessage, $/progress and unknown
		// notifications are intentionally ignored.
	}
}

// runServerRequest answers a server-initiated request with at most
// maxConcurrentServerRequests handlers in flight. When a slot is free the reply
// is written on a new goroutine that releases the slot afterwards; when every
// slot is busy fn runs synchronously on the calling goroutine (the read loop)
// instead of queueing it or starting yet another goroutine. The semaphore is
// never closed, so a release can never send on a closed channel, and the
// synchronous path does not acquire the semaphore, so it cannot deadlock
// against it.
func (c *Client) runServerRequest(fn func()) {
	select {
	case c.serverRequestSlots <- struct{}{}:
		go func() {
			defer func() { <-c.serverRequestSlots }()
			fn()
		}()
	default:
		fn()
	}
}

// handleServerRequest answers a server-initiated request. runServerRequest
// writes the reply on a separate goroutine when a concurrency slot is
// available, so the read loop normally never blocks on a write.
func (c *Client) handleServerRequest(message wireMessage) {
	response := serverResponse{
		JSONRPC: jsonRPCVersion,
		ID:      message.ID,
		Result:  c.serverRequestResult(message.Method, message.Params),
	}
	_ = c.writeMessage(response)
}

// serverRequestResult produces a safe default answer for server-initiated
// requests. Most answers are null; workspace/configuration and
// workspace/workspaceFolders get protocol-shaped values so a language server
// such as gopls never waits on the client.
func (c *Client) serverRequestResult(method string, params json.RawMessage) any {
	switch method {
	case methodWorkspaceWorkspaceFolders:
		c.mu.Lock()
		folders := append([]WorkspaceFolder(nil), c.folders...)
		c.mu.Unlock()
		if folders == nil {
			folders = []WorkspaceFolder{}
		}
		return folders
	case methodWorkspaceConfiguration:
		// The result must be an array with one settings object per requested
		// item. Lumen has no per-section gopls settings of its own, so every
		// answer is an empty object: that means "no overrides" and keeps
		// gopls on its defaults. Returning null (or skipping the reply) makes
		// some servers wait for the full initialize timeout instead.
		var request struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(params, &request)
		settings := make([]any, len(request.Items))
		for i := range settings {
			settings[i] = map[string]any{}
		}
		return settings
	case methodWorkspaceApplyEdit:
		return map[string]any{
			"applied":       false,
			"failureReason": "lumen does not apply workspace edits",
		}
	case methodWorkDoneProgressCreate, methodShowMessageRequest,
		methodClientRegisterCapability, methodClientUnregisterCapability:
		return nil
	default:
		return nil
	}
}

// captureStderr drains the child process's standard error into the bounded
// buffer, preventing the process from blocking on a full stderr pipe.
func (c *Client) captureStderr(r io.Reader) {
	defer close(c.stderrDone)
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			_, _ = c.stderr.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// readFrame reads one Content-Length framed JSON-RPC payload.
func readFrame(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := readHeaderLine(reader)
		if err != nil {
			return nil, err
		}
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("lsp: malformed header line %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue
		}
		length, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || length < 0 {
			return nil, fmt.Errorf("lsp: invalid Content-Length %q", strings.TrimSpace(value))
		}
		contentLength = length
	}
	if contentLength < 0 {
		return nil, errors.New("lsp: frame is missing a Content-Length header")
	}
	if contentLength > maxMessageSize {
		return nil, fmt.Errorf("lsp: frame of %d bytes exceeds the %d byte limit", contentLength, maxMessageSize)
	}
	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// readHeaderLine reads one CRLF (or LF) terminated header line, bounding the
// line length so a hostile peer cannot make the client allocate without limit.
func readHeaderLine(reader *bufio.Reader) (string, error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		line = append(line, fragment...)
		if len(line) > maxHeaderLine {
			return "", fmt.Errorf("lsp: header line exceeds %d bytes", maxHeaderLine)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return "", err
	}
	return string(bytes.TrimRight(line, "\r\n")), nil
}

// stderrBuffer is a bounded tail buffer for the child process's stderr.
type stderrBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func newStderrBuffer(max int) *stderrBuffer {
	return &stderrBuffer{max: max}
}

func (b *stderrBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if overflow := len(b.data) - b.max; overflow > 0 {
		copy(b.data, b.data[overflow:])
		b.data = b.data[:len(b.data)-overflow]
	}
	return len(p), nil
}

func (b *stderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

// WorkspaceSymbol asks the server for symbols matching query across the
// workspace. An empty query asks the server for its default listing.
func (c *Client) WorkspaceSymbol(ctx context.Context, query string) ([]SymbolInformation, error) {
	raw, err := c.call(ctx, methodWorkspaceSymbol, struct {
		Query string `json:"query"`
	}{Query: query})
	if err != nil {
		return nil, err
	}
	return decodeWorkspaceSymbols(raw)
}
