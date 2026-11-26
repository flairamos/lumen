package main

// lsp_service.go is the editor-side service layer for lumen/internal/lsp.
//
// It owns the gopls process and turns the low-level LSP client into the
// operations the editor needs (open/change/save/close documents, diagnostics,
// hover, definition, completion and formatting) while keeping the
// language-server lifecycle separate from the UI state. The service never
// mutates App: diagnostics updates are delivered to the UI through the callback
// installed with SetOnDiagnostics, and the UI decides how to apply them.
//
// # Concurrency
//
// A *lspService is safe for concurrent use. One mutex guards the client
// pointer, the status string, the diagnostics callback and the per-document
// mirror (version plus last synced text). Document notifications are written
// while that mutex is held, so concurrent OpenFile/ChangeFile/CloseFile calls
// cannot reorder version numbers. The underlying lsp.Client is itself safe for
// concurrent use by multiple goroutines.
//
// Hover, Definition, Completion and Format never touch the gvcode editors:
// they translate rune columns to UTF-16 columns using the text last passed to
// OpenFile/ChangeFile, so they may be called from a background goroutine. The
// diagnostics callback, by contrast, runs on the LSP client's read-loop
// goroutine: it must not block, and it must not call Start or Stop.
//
// Start, Stop and newLSPService read App fields (root and settings), so they
// must be called on the goroutine that owns the App; the request methods only
// read the immutable workspace root and are otherwise safe anywhere.
//
// # Closing
//
// Stop is idempotent. It performs the graceful LSP shutdown/exit handshake on a
// best-effort basis (bounded by a short timeout) and then closes the client,
// which terminates the gopls process and fails any in-flight request with
// lsp.ErrClosed. After Stop the service may be started again; documents are
// forgotten and must be re-opened, because a new gopls process knows nothing
// about them.

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lumen/internal/lsp"
)

const (
	// lspStatusNotStarted is the status before the first Start call.
	lspStatusNotStarted = "gopls: 未启动"
	// lspStatusStarting is the status while the initialize handshake runs.
	lspStatusStarting = "gopls: 启动中…"
	// lspStatusReady is the status once gopls has been initialized.
	lspStatusReady = "gopls: 就绪"
	// lspStatusStopped is the status after Stop shut a running service down.
	lspStatusStopped = "gopls: 已停止"
	// lspStatusFailedPrefix starts every startup-failure status.
	lspStatusFailedPrefix = "gopls: 启动失败: "

	// lspShutdownGrace bounds the graceful shutdown handshake performed by Stop.
	lspShutdownGrace = 2 * time.Second
	// lspStderrLimit bounds the gopls stderr tail embedded in a failure status.
	lspStderrLimit = 512
)

var (
	// errLSPServiceStopped is returned by request methods before Start and after
	// Stop.
	errLSPServiceStopped = errors.New("lsp_service: gopls 未启动")
	// errLSPDocumentClosed is returned when a document was not announced to
	// gopls with OpenFile before an operation that requires it.
	errLSPDocumentClosed = errors.New("lsp_service: 文档未打开")
)

// lspDocument mirrors one text document as last synchronised with gopls.
//
// version is monotonic for the lifetime of the service: it keeps increasing
// across a didClose/didOpen cycle so a restarted document never reuses an old
// version number. open reports whether gopls currently has the document open.
type lspDocument struct {
	version int
	text    string
	open    bool
}

// lspService owns the gopls process and adapts lsp.Client to the editor.
//
// Create it with newLSPService, start it with Start and release it with Stop.
// The zero value is not usable.
type lspService struct {
	app *App

	mu     sync.Mutex
	client *lsp.Client
	status string
	// docs maps a document URI (see uriForPath) to its synchronised state.
	docs map[string]*lspDocument
	// onDiag is the UI callback forwarded on every publishDiagnostics.
	onDiag func(uri string)
}

// newLSPService returns a service bound to a; it does not start gopls. Call
// Start for that. a may be nil, in which case requests have no workspace root
// and the status still works.
func newLSPService(a *App) *lspService {
	return &lspService{
		app:    a,
		status: lspStatusNotStarted,
		docs:   make(map[string]*lspDocument),
	}
}

// Start launches gopls, performs the LSP initialize handshake and reports
// readiness through Status.
//
// The executable is settings.GoplsPath when set, otherwise "gopls" resolved on
// PATH. gopls runs with the workspace root as its working directory and is
// initialized with that root as both rootUri and the single workspace folder.
//
// ctx bounds the handshake only. internal/lsp.Start creates its own
// exec.Command (it has no context-taking variant), so the process lifetime is
// controlled by Stop rather than by ctx: if ctx is cancelled during the
// handshake the partially started server is closed and the error is returned.
//
// Start returns an error when gopls cannot be found, does not start, or refuses
// the handshake; Status then contains a "gopls: 启动失败: …" message including a
// tail of gopls's stderr when available. Start may be retried after a failure
// or after Stop.
func (s *lspService) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	root, configured := "", ""
	if s.app != nil {
		root = s.app.root
		configured = s.app.settings.GoplsPath
	}
	path, err := resolveGoplsPath(configured)
	if err != nil {
		s.setStatus(lspStatusFailedPrefix + err.Error())
		return err
	}

	s.mu.Lock()
	if s.client != nil {
		s.mu.Unlock()
		return errors.New("lsp_service: gopls 已在运行")
	}
	s.status = lspStatusStarting
	s.mu.Unlock()

	client, err := lsp.Start([]string{path}, root)
	if err != nil {
		s.setStatus(lspStatusFailedPrefix + err.Error())
		return err
	}
	// Install the forwarding callback before the handshake so diagnostics
	// published early are not lost. It reads the current UI callback at call
	// time, so SetOnDiagnostics may be used before or after Start.
	client.SetOnDiagnostics(s.dispatchDiagnostics)

	// Publish the client before the handshake so Stop can always shut down a
	// partially started server.
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()

	_, err = client.Initialize(ctx, root)
	if err == nil {
		err = client.Initialized(ctx)
	}
	if err == nil {
		s.mu.Lock()
		if s.client == client {
			s.status = lspStatusReady
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		// A concurrent Stop won the race to the client; treat it as an aborted
		// startup.
		err = lsp.ErrClosed
	}

	// Startup failed: discard the client, forget documents and surface the
	// captured stderr tail for diagnosis.
	_ = client.Close()
	stderr := lspStderrTail(client.Stderr())
	s.mu.Lock()
	if s.client == client {
		s.client = nil
	}
	s.docs = make(map[string]*lspDocument)
	status := lspStatusFailedPrefix + err.Error()
	if stderr != "" {
		status += "（gopls stderr: " + stderr + "）"
	}
	s.status = status
	s.mu.Unlock()
	return fmt.Errorf("lsp_service: 启动 gopls 失败: %w", err)
}

// Stop shuts the service down: it sends the LSP shutdown/exit handshake (best
// effort) and closes the client, terminating the gopls process.
//
// Stop is idempotent and safe to call at any time; calling it before Start is a
// no-op that leaves the "未启动" status untouched. After Stop all open documents
// are forgotten and request methods return errLSPServiceStopped until a
// successful Start.
func (s *lspService) Stop() error {
	s.mu.Lock()
	client := s.client
	s.client = nil
	s.docs = make(map[string]*lspDocument)
	if client != nil {
		s.status = lspStatusStopped
	}
	s.mu.Unlock()
	if client == nil {
		return nil
	}

	// A crashed server legitimately fails the shutdown handshake, so only the
	// final Close result is reported; Close is what actually kills the process.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), lspShutdownGrace)
	defer cancel()
	_ = client.Shutdown(shutdownCtx)
	return client.Close()
}

// OpenFile announces path to gopls with its full text (textDocument/didOpen).
//
// Calling OpenFile for a document that is already open is treated as a reload:
// a full-text didChange is sent instead of a second didOpen, keeping the
// protocol valid and the version monotonic.
func (s *lspService) OpenFile(path, text string) error {
	uri := s.uriForPath(path)
	if uri == "" {
		return errors.New("lsp_service: OpenFile: 空路径")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.client
	if client == nil {
		return errLSPServiceStopped
	}
	doc := s.docs[uri]
	if doc == nil {
		doc = &lspDocument{}
		s.docs[uri] = doc
	}
	version := doc.version + 1
	var err error
	if doc.open {
		err = client.DidChangeFull(uri, version, text)
	} else {
		err = client.DidOpen(uri, languageIDForPath(path), version, text)
	}
	if err != nil {
		return fmt.Errorf("lsp_service: OpenFile %s: %w", filepath.Base(path), err)
	}
	doc.version, doc.text, doc.open = version, text, true
	return nil
}

// ChangeFile sends the full document text as a textDocument/didChange
// notification and increments the document version. The document must have been
// opened with OpenFile first.
func (s *lspService) ChangeFile(path, text string) error {
	uri := s.uriForPath(path)
	if uri == "" {
		return errors.New("lsp_service: ChangeFile: 空路径")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.client
	if client == nil {
		return errLSPServiceStopped
	}
	doc := s.docs[uri]
	if doc == nil || !doc.open {
		return errLSPDocumentClosed
	}
	version := doc.version + 1
	if err := client.DidChangeFull(uri, version, text); err != nil {
		return fmt.Errorf("lsp_service: ChangeFile %s: %w", filepath.Base(path), err)
	}
	doc.version, doc.text = version, text
	return nil
}

// SaveFile notifies gopls that the document was written to disk
// (textDocument/didSave).
func (s *lspService) SaveFile(path string) error {
	uri := s.uriForPath(path)
	if uri == "" {
		return errors.New("lsp_service: SaveFile: 空路径")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.client
	if client == nil {
		return errLSPServiceStopped
	}
	if doc := s.docs[uri]; doc == nil || !doc.open {
		return errLSPDocumentClosed
	}
	if err := client.DidSave(uri); err != nil {
		return fmt.Errorf("lsp_service: SaveFile %s: %w", filepath.Base(path), err)
	}
	return nil
}

// CloseFile notifies gopls that the document is no longer open
// (textDocument/didClose). It is a no-op for a document that is not open, so a
// tab can be closed without tracking whether it was ever announced.
func (s *lspService) CloseFile(path string) error {
	uri := s.uriForPath(path)
	if uri == "" {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.client
	if client == nil {
		// Nothing is open on a stopped service.
		return nil
	}
	doc := s.docs[uri]
	if doc == nil || !doc.open {
		return nil
	}
	if err := client.DidClose(uri); err != nil {
		return fmt.Errorf("lsp_service: CloseFile %s: %w", filepath.Base(path), err)
	}
	// Keep the entry so the version keeps increasing if the file is reopened.
	doc.open, doc.text = false, ""
	return nil
}

// Diagnostics returns a snapshot of the diagnostics gopls last published for
// path, or nil when no diagnostics have been received (or the service is not
// running). The returned slice is a copy owned by the caller; the service keeps
// using its own snapshot.
func (s *lspService) Diagnostics(path string) []lsp.Diagnostic {
	uri := s.uriForPath(path)
	if uri == "" {
		return nil
	}
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return nil
	}
	diagnostics := client.Diagnostics(uri)
	if len(diagnostics) == 0 {
		return nil
	}
	// lsp.Client.Diagnostics already copies the slice; copy once more so the
	// returned data is unambiguously owned by the caller.
	return append([]lsp.Diagnostic(nil), diagnostics...)
}

// Format asks gopls for full-document formatting edits for path using tabSize
// as the tab width. gvcode editors are configured with soft tabs, so formatting
// is requested with InsertSpaces set.
func (s *lspService) Format(ctx context.Context, path string, tabSize int) ([]lsp.TextEdit, error) {
	uri := s.uriForPath(path)
	if uri == "" {
		return nil, errors.New("lsp_service: Format: 空路径")
	}
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	if tabSize < 1 {
		tabSize = 4
		if s.app != nil && s.app.settings.TabSize > 0 {
			tabSize = s.app.settings.TabSize
		}
	}
	client.SetFormattingOptions(lsp.FormattingOptions{TabSize: tabSize, InsertSpaces: true})
	edits, err := client.Formatting(ctx, uri)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: Format %s: %w", filepath.Base(path), err)
	}
	return edits, nil
}

// Hover requests hover information at the zero-based line and rune column. It
// returns (nil, nil) when gopls has nothing to show for that position.
func (s *lspService) Hover(ctx context.Context, path string, line, col int) (*lsp.Hover, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	hover, err := client.Hover(ctx, uri, pos.Line, pos.Character)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: Hover %s: %w", filepath.Base(path), err)
	}
	return hover, nil
}

// Definition requests the definition location(s) of the symbol at the
// zero-based line and rune column. A nil slice means gopls found no definition.
func (s *lspService) Definition(ctx context.Context, path string, line, col int) ([]lsp.Location, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	locations, err := client.Definition(ctx, uri, pos.Line, pos.Character)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: Definition %s: %w", filepath.Base(path), err)
	}
	return locations, nil
}

// Completion requests completion items at the zero-based line and rune column.
func (s *lspService) Completion(ctx context.Context, path string, line, col int) ([]lsp.CompletionItem, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	items, err := client.Completion(ctx, uri, pos.Line, pos.Character)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: Completion %s: %w", filepath.Base(path), err)
	}
	return items, nil
}

// Status reports the human readable service state:
//
//   - "gopls: 未启动" before the first Start and when Start could not resolve an
//     executable,
//   - "gopls: 启动中…" during the initialize handshake,
//   - "gopls: 就绪" once initialized,
//   - "gopls: 启动失败: …" after a failed start, including a gopls stderr tail
//     when one was captured,
//   - "gopls: 已停止" after Stop shut a running server down.
func (s *lspService) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// SetOnDiagnostics installs the callback invoked whenever gopls publishes
// diagnostics for a document. fn receives the document URI; use PathForURI to
// map it back to a filesystem path.
//
// fn runs on the LSP client's read-loop goroutine: it must not block and must
// not call Start or Stop (it may call Diagnostics and the other request
// methods). Passing nil unsubscribes. The service never touches the UI itself;
// the callback is where the UI should schedule a redraw or update its problems
// list.
func (s *lspService) SetOnDiagnostics(fn func(uri string)) {
	s.mu.Lock()
	s.onDiag = fn
	s.mu.Unlock()
}

// PathForURI converts a document URI, such as the argument of the
// OnDiagnostics callback, into a filesystem path. It returns "" for non-file
// URIs.
func (s *lspService) PathForURI(uri string) string {
	return lsp.URIToPath(uri)
}

// Stderr returns the tail of gopls's standard error output captured so far. It
// is empty before Start and is useful for logging when gopls misbehaves.
func (s *lspService) Stderr() string {
	client, err := s.startedClient()
	if err != nil {
		return ""
	}
	return client.Stderr()
}

// RuneColumnToLSP converts a zero-based rune (code point) column within one line
// of text into the zero-based UTF-16 code-unit column the LSP protocol uses.
//
// gvcode reports caret columns as rune indexes while LSP positions count UTF-16
// code units, so every request that crosses the boundary must convert first: a
// code point above U+FFFF (such as most emoji) is two UTF-16 units wide.
// Columns past the end of line are clamped to the line length; negative columns
// map to zero.
func RuneColumnToLSP(line string, runeCol int) int {
	return lsp.RuneToUTF16(line, runeCol)
}

// startedClient returns the live client or errLSPServiceStopped.
func (s *lspService) startedClient() (*lsp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, errLSPServiceStopped
	}
	return s.client, nil
}

// positionFor converts a zero-based rune column into the UTF-16 position gopls
// expects, using the text last synchronised through OpenFile/ChangeFile. It
// returns the document URI as well.
func (s *lspService) positionFor(path string, line, runeCol int) (string, lsp.Position, error) {
	if line < 0 {
		return "", lsp.Position{}, fmt.Errorf("lsp_service: 行号 %d 不能为负", line)
	}
	uri := s.uriForPath(path)
	if uri == "" {
		return "", lsp.Position{}, errors.New("lsp_service: 空路径")
	}
	s.mu.Lock()
	var (
		text string
		open bool
	)
	if doc := s.docs[uri]; doc != nil {
		text, open = doc.text, doc.open
	}
	s.mu.Unlock()
	if !open {
		return "", lsp.Position{}, errLSPDocumentClosed
	}
	return uri, lsp.Position{Line: line, Character: RuneColumnToLSP(lspLineAt(text, line), runeCol)}, nil
}

// dispatchDiagnostics forwards a client diagnostics notification to the UI
// callback. The callback is read under the lock but invoked outside it, so it
// may call back into the service.
func (s *lspService) dispatchDiagnostics(uri string) {
	s.mu.Lock()
	fn := s.onDiag
	s.mu.Unlock()
	if fn != nil {
		fn(uri)
	}
}

// setStatus updates the status string under the lock.
func (s *lspService) setStatus(status string) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

// uriForPath converts a filesystem path into the file URI used as the document
// key. Relative paths are resolved against the workspace root (or the process
// working directory when the service has no App), matching how tabs store
// absolute paths.
func (s *lspService) uriForPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) && s.app != nil && s.app.root != "" {
		path = filepath.Join(s.app.root, path)
	}
	return lsp.PathToURI(filepath.Clean(path))
}

// resolveGoplsPath locates the gopls executable. A non-empty configured path
// (settings.json "goplsPath") wins; otherwise "gopls" is resolved on PATH.
func resolveGoplsPath(configured string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		path, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("goplsPath %q 不可用: %w", configured, err)
		}
		return path, nil
	}
	path, err := exec.LookPath("gopls")
	if err != nil {
		return "", fmt.Errorf("PATH 中找不到 gopls（可在 settings.json 的 goplsPath 指定）: %w", err)
	}
	return path, nil
}

// languageIDForPath maps a file name to the LSP language identifier sent with
// didOpen. gopls only needs "go" (plus go.mod/go.sum); the remaining entries
// keep the service sensible if another language server is wired in later.
func languageIDForPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".mod":
		return "go.mod"
	case ".sum":
		return "go.sum"
	case ".md", ".markdown":
		return "markdown"
	case ".json":
		return "json"
	case ".jsonc":
		return "jsonc"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".cxx", ".hh", ".hpp":
		return "cpp"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".ts", ".mts", ".cts":
		return "typescript"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".sh", ".bash":
		return "shellscript"
	case ".ps1", ".psm1":
		return "powershell"
	default:
		return "plaintext"
	}
}

// lspLineAt returns the text of the zero-based line without its trailing
// newline. A negative or past-the-end line yields "".
func lspLineAt(text string, line int) string {
	if line < 0 {
		return ""
	}
	start := 0
	for i := 0; i < line; i++ {
		offset := strings.IndexByte(text[start:], '\n')
		if offset < 0 {
			return ""
		}
		start += offset + 1
	}
	if end := strings.IndexByte(text[start:], '\n'); end >= 0 {
		return text[start : start+end]
	}
	return text[start:]
}

// lspStderrTail flattens and bounds captured stderr so it fits in a one-line
// status message.
func lspStderrTail(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return ""
	}
	if len(stderr) > lspStderrLimit {
		stderr = stderr[len(stderr)-lspStderrLimit:]
		stderr = strings.ToValidUTF8(stderr, "")
	}
	stderr = strings.ReplaceAll(stderr, "\r\n", "\n")
	stderr = strings.ReplaceAll(stderr, "\n", " | ")
	return stderr
}
