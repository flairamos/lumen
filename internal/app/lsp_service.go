package app

// lsp_service.go is the editor-side service layer for lumen/internal/lsp.
//
// It owns the gopls process and turns the low-level LSP client into the
// operations the editor needs (open/change/save/close documents, diagnostics,
// hover, definition, completion, formatting, rename, references, code actions
// and document symbols) while keeping the
// language-server lifecycle separate from the UI state. The service never
// mutates App: diagnostics updates are delivered to the UI through the callback
// installed with SetOnDiagnostics, and the UI decides how to apply them.
//
// # Readiness
//
// A document notification (didOpen/didChange/didSave/didClose) is only valid
// after the initialize/initialized handshake. The service therefore tracks an
// explicit state and queues document notifications that arrive while gopls is
// still starting; markReady flushes them in order once "initialized" has been
// sent. A document is never marked open before its didOpen has actually been
// written to the server, so a later didChange can no longer refer to a
// document the server has never seen.
//
// # Concurrency
//
// A *lspService is safe for concurrent use. One mutex guards the client
// pointer, the lifecycle state, the status string, the diagnostics callback,
// the per-document mirror (version plus last synced text) and the queue of
// document notifications waiting for initialization. Document notifications are
// written while that mutex is held, so concurrent OpenFile/ChangeFile/CloseFile
// calls cannot reorder version numbers. The underlying lsp.Client is itself
// safe for concurrent use by multiple goroutines.
//
// Hover, Definition, Completion and Format never touch the gvcode editors:
// they translate rune columns to UTF-16 columns using the text last passed to
// OpenFile/ChangeFile, so they may be called from a background goroutine. The
// diagnostics callback, by contrast, runs on the LSP client's read-loop
// goroutine: it must not block, and it must not call Start or Stop.
//
// Start, StartAsync, Stop and StopAsync read nothing from the App on a
// background goroutine: Start/StartAsync snapshots the workspace root and the
// configured gopls path on the caller's goroutine before any work is handed
// off. Start/Stop block until the handshake/shutdown completes;
// StartAsync/StopAsync return immediately and report through a channel, which
// is what the frame loop must use when switching or closing a workspace.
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
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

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
	// errLSPServiceStarting is returned by request methods while the initialize
	// handshake is still running. Requests are refused rather than queued: a
	// hover/completion answer for a buffer the server has not opened yet would
	// be wrong, and waiting for readiness on the UI goroutine is exactly the
	// freeze this state exists to avoid.
	errLSPServiceStarting = errors.New("lsp_service: gopls 正在启动")
	// errLSPDocumentClosed is returned when a document was not announced to
	// gopls with OpenFile before an operation that requires it.
	errLSPDocumentClosed = errors.New("lsp_service: 文档未打开")
)

// lspState is the coarse lifecycle state of an lspService.
//
// It is separate from the human readable Status string because a failed start
// embeds the error and a stopped service keeps the status from before Stop.
type lspState int

const (
	lspStateNotStarted lspState = iota
	lspStateStarting
	lspStateReady
	lspStateStopped
	lspStateFailed
)

// docNotificationKind is the kind of a document notification waiting for the
// initialize handshake to finish.
type docNotificationKind int

const (
	docNotifyOpen docNotificationKind = iota
	docNotifyChange
	docNotifyClose
)

// pendingDocument is one document notification queued before gopls is ready.
//
// Notifications are coalesced per document: only the newest text matters, and
// a close before the first flush cancels the queued open entirely.
type pendingDocument struct {
	kind docNotificationKind
	path string
	text string
	// save requests a didSave after the open/change in the same flush.
	save bool
}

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
// Create it with newLSPService, start it with Start or StartAsync and release
// it with Stop or StopAsync. The zero value is not usable.
type lspService struct {
	app *App

	// Workspace configuration is snapshotted on the UI goroutine. Background
	// startup/format/URI code must never read App.root or App.settings: those
	// fields can be written while the goroutine runs, which is a data race and
	// can produce a half-updated path.
	workspaceRoot   string
	configuredGopls string
	tabSize         int

	mu     sync.Mutex
	client *lsp.Client
	state  lspState
	status string
	// docs maps a document URI (see uriForPath) to its synchronised state.
	docs map[string]*lspDocument
	// pending holds document notifications received before the handshake
	// finished; pendingOrder preserves their arrival order for the flush.
	pending      map[string]*pendingDocument
	pendingOrder []string
	// startCh is the result channel of an in-flight StartAsync, so concurrent
	// callers share one startup instead of launching a second gopls.
	startCh chan error
	// stopEpoch counts Stop/StopAsync calls. A startup that began before a Stop
	// must not attach its client afterwards, otherwise stopping a workspace
	// while gopls was still starting would silently resurrect the service.
	stopEpoch int
	// onDiag is the UI callback forwarded on every publishDiagnostics. It is
	// stored atomically and invoked without the service lock: the client calls
	// it synchronously from OpenFile/ChangeFile while the service holds mu, so a
	// locking callback would self-deadlock.
	onDiag atomic.Pointer[func(uri string)]
}

// newLSPService returns a service bound to a; it does not start gopls. Call
// Start for that. a may be nil, in which case requests have no workspace root
// and the status still works.
func newLSPService(a *App) *lspService {
	s := &lspService{
		app:     a,
		state:   lspStateNotStarted,
		status:  lspStatusNotStarted,
		docs:    make(map[string]*lspDocument),
		pending: make(map[string]*pendingDocument),
	}
	if a != nil {
		s.workspaceRoot = a.root
		s.configuredGopls = a.settings.GoplsPath
		s.tabSize = a.settings.TabSize
	}
	return s
}

// setConfig updates the background-safe workspace snapshot. It must be called
// on the UI goroutine (workspace open/close and settings changes).
func (s *lspService) setConfig(root, goplsPath string, tabSize int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.workspaceRoot = root
	s.configuredGopls = goplsPath
	s.tabSize = tabSize
	s.mu.Unlock()
}

// Start launches gopls, performs the LSP initialize handshake and reports
// readiness through Status/Ready.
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
// Start blocks until the handshake finished; use StartAsync from the frame loop.
// It returns an error when gopls cannot be found, does not start, or refuses
// the handshake; Status then contains a "gopls: 启动失败: …" message including a
// tail of gopls's stderr when available. Start may be retried after a failure
// or after Stop.
func (s *lspService) Start(ctx context.Context) error {
	// The App fields are read on the caller's goroutine: StartAsync hands the
	// snapshot to a worker, and the root/settings are only safe to touch where
	// the App lives. Capture the stop epoch with the configuration so a Stop
	// that happens while gopls is still launching invalidates this start.
	s.mu.Lock()
	root, configured, epoch := s.workspaceRoot, s.configuredGopls, s.stopEpoch
	s.mu.Unlock()
	return s.start(ctx, root, configured, epoch)
}

// StartAsync starts gopls on a background goroutine without blocking the
// caller (the frame loop must never wait for gopls to initialize).
//
// It returns a buffered channel that receives the Start result exactly once and
// is then closed; a caller that does not care about the result may ignore it.
// Concurrent calls share one startup: while a start is in flight every call
// returns the same channel. Calling it on a ready service returns an
// already-completed channel.
func (s *lspService) StartAsync(ctx context.Context) <-chan error {
	s.mu.Lock()
	root, configured, epoch := s.workspaceRoot, s.configuredGopls, s.stopEpoch
	if s.startCh != nil {
		ch := s.startCh
		s.mu.Unlock()
		return ch
	}
	if s.client != nil && s.state == lspStateReady {
		ch := make(chan error, 1)
		ch <- nil
		close(ch)
		s.mu.Unlock()
		return ch
	}
	ch := make(chan error, 1)
	s.startCh = ch
	s.mu.Unlock()

	go func() {
		err := s.start(ctx, root, configured, epoch)
		s.mu.Lock()
		if s.startCh == ch {
			s.startCh = nil
		}
		s.mu.Unlock()
		ch <- err
		close(ch)
	}()
	return ch
}

// start is Start with the App snapshot already taken.
func (s *lspService) start(ctx context.Context, root, configured string, epoch int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := resolveGoplsPath(configured)
	if err != nil {
		s.setStatus(lspStateFailed, lspStatusFailedPrefix+err.Error())
		return err
	}

	s.mu.Lock()
	if s.stopEpoch != epoch {
		s.mu.Unlock()
		return fmt.Errorf("lsp_service: 启动已取消: %w", lsp.ErrClosed)
	}
	if s.workspaceRoot != root || s.configuredGopls != configured {
		// The workspace or gopls path changed while the launch was pending;
		// never start a server for the previous workspace.
		s.mu.Unlock()
		return fmt.Errorf("lsp_service: 工作区配置已变化: %w", lsp.ErrClosed)
	}
	if s.client != nil || s.state == lspStateStarting {
		s.mu.Unlock()
		return errors.New("lsp_service: gopls 已在运行")
	}
	s.state = lspStateStarting
	s.status = lspStatusStarting
	s.mu.Unlock()

	client, err := lsp.Start([]string{path}, root)
	if err != nil {
		s.setStatus(lspStateFailed, lspStatusFailedPrefix+err.Error())
		return err
	}
	// Install the forwarding callback before the handshake so diagnostics
	// published early are not lost. It reads the current UI callback at call
	// time, so SetOnDiagnostics may be used before or after Start.
	client.SetOnDiagnostics(s.dispatchDiagnostics)

	// Publish the client before the handshake so Stop can always shut down a
	// partially started server. Document notifications that arrive from now on
	// are queued until markReady flushes them. A Stop that happened while the
	// process was being launched invalidates this start.
	if !s.attachClient(client, epoch, root, configured) {
		_ = client.Close()
		s.finishCancelledStart(epoch, root, configured)
		return fmt.Errorf("lsp_service: 启动已取消: %w", lsp.ErrClosed)
	}

	_, err = client.Initialize(ctx, root)
	if err == nil {
		err = client.Initialized(ctx)
	}
	if err == nil {
		err = s.markReady(client)
	}
	if err != nil {
		return s.abortStart(client, err)
	}
	return nil
}

// attachClient publishes a client whose handshake has not completed yet.
//
// It resets the document mirror and the notification queue: they describe the
// previous gopls process, which is gone. epoch is the stopEpoch observed when
// the start began; when a Stop has happened since, the client is rejected so a
// workspace that was closed cannot come back to life.
func (s *lspService) attachClient(client *lsp.Client, epoch int, root, configured string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopEpoch != epoch {
		return false
	}
	if s.workspaceRoot != root || s.configuredGopls != configured {
		return false
	}
	s.client = client
	s.state = lspStateStarting
	s.status = lspStatusStarting
	s.docs = make(map[string]*lspDocument)
	s.pending = make(map[string]*pendingDocument)
	s.pendingOrder = nil
	return true
}

// finishCancelledStart records that a start which a Stop invalidated never
// published a client. It only touches the state while no newer start has
// already taken over, so it cannot clobber a following StartAsync.
func (s *lspService) finishCancelledStart(epoch int, root, configured string) {
	s.mu.Lock()
	if s.client == nil && s.state == lspStateStarting &&
		(s.stopEpoch != epoch || s.workspaceRoot != root || s.configuredGopls != configured) {
		s.state = lspStateStopped
		s.status = lspStatusStopped
	}
	s.mu.Unlock()
}

// markReady flushes the document notifications queued while gopls was starting
// and only then reports readiness. A flush failure aborts the startup: leaving
// the service "ready" after a failed didOpen would silently desynchronise every
// later didChange.
func (s *lspService) markReady(client *lsp.Client) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != client {
		// A concurrent Stop won the race to the client; treat it as an aborted
		// startup.
		return lsp.ErrClosed
	}
	if err := s.flushPendingLocked(client); err != nil {
		return err
	}
	s.state = lspStateReady
	s.status = lspStatusReady
	return nil
}

// abortStart discards a client whose startup failed, forgets all documents and
// surfaces the captured stderr tail for diagnosis.
func (s *lspService) abortStart(client *lsp.Client, cause error) error {
	stderr := lspStderrTail(client.Stderr())
	_ = client.Close()

	s.mu.Lock()
	if s.client == client {
		s.client = nil
		status := lspStatusFailedPrefix + cause.Error()
		if stderr != "" {
			status += "（gopls stderr: " + stderr + "）"
		}
		s.state = lspStateFailed
		s.status = status
	}
	s.docs = make(map[string]*lspDocument)
	s.pending = make(map[string]*pendingDocument)
	s.pendingOrder = nil
	s.mu.Unlock()
	return fmt.Errorf("lsp_service: 启动 gopls 失败: %w", cause)
}

// Stop shuts the service down: it sends the LSP shutdown/exit handshake (best
// effort) and closes the client, terminating the gopls process.
//
// Stop is idempotent and safe to call at any time; calling it before Start is a
// no-op that leaves the "未启动" status untouched. After Stop all open documents
// are forgotten and request methods return errLSPServiceStopped until a
// successful Start. Stop blocks until gopls exited; use StopAsync from the
// frame loop.
func (s *lspService) Stop() error {
	client := s.detachClient()
	if client == nil {
		return nil
	}
	return s.shutdownClient(client)
}

// StopAsync shuts the service down without blocking the caller.
//
// The service is marked stopped immediately, so request methods fail fast and
// the UI can forget the workspace while gopls is still exiting; the shutdown
// handshake and process teardown run on a background goroutine. The returned
// channel receives the Close result once and is then closed.
func (s *lspService) StopAsync() <-chan error {
	client := s.detachClient()
	ch := make(chan error, 1)
	if client == nil {
		ch <- nil
		close(ch)
		return ch
	}
	go func() {
		ch <- s.shutdownClient(client)
		close(ch)
	}()
	return ch
}

// detachClient removes the live client and marks the service stopped. It
// returns the client the caller must shut down, or nil when nothing was
// running.
func (s *lspService) detachClient() *lsp.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.client
	s.client = nil
	// Invalidate any startup that is still running: it must not attach a new
	// client after this stop returned. Clearing startCh lets the next workspace
	// launch its own server instead of joining the cancelled one.
	s.stopEpoch++
	s.startCh = nil
	s.docs = make(map[string]*lspDocument)
	s.pending = make(map[string]*pendingDocument)
	s.pendingOrder = nil
	// A stop during the handshake must end in the stopped state even though no
	// client was published yet, otherwise the status bar would keep showing
	// "启动中…" for a start that was cancelled.
	if client != nil || s.state == lspStateStarting {
		s.state = lspStateStopped
		s.status = lspStatusStopped
	}
	return client
}

// shutdownClient performs the graceful shutdown handshake and closes the
// client. A crashed server legitimately fails the handshake, so only the final
// Close result is reported; Close is what actually kills the process.
func (s *lspService) shutdownClient(client *lsp.Client) error {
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
//
// While gopls is still initializing the notification is queued and flushed once
// the handshake completes; the document is not marked open before its didOpen
// has actually been written.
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
	if s.state != lspStateReady {
		s.queueOpenLocked(uri, path, text)
		return nil
	}
	return s.openFileLocked(client, uri, path, text)
}

// openFileLocked sends didOpen (or didChange for an already open document) and
// records the synchronised state only after the notification was written.
func (s *lspService) openFileLocked(client *lsp.Client, uri, path, text string) error {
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

// queueOpenLocked queues (or updates) the didOpen for a document while gopls
// is initializing. A queued change is folded into the open: the flush sends the
// newest text once.
func (s *lspService) queueOpenLocked(uri, path, text string) {
	if p := s.pending[uri]; p != nil {
		p.kind = docNotifyOpen
		p.path, p.text = path, text
		return
	}
	if s.pending == nil {
		s.pending = make(map[string]*pendingDocument)
	}
	s.pending[uri] = &pendingDocument{kind: docNotifyOpen, path: path, text: text}
	s.pendingOrder = append(s.pendingOrder, uri)
}

// flushPendingLocked applies every queued document notification in arrival
// order. Everything is sent under the service lock so versions stay ordered.
func (s *lspService) flushPendingLocked(client *lsp.Client) error {
	order, pending := s.pendingOrder, s.pending
	s.pending = make(map[string]*pendingDocument)
	s.pendingOrder = nil
	for _, uri := range order {
		p := pending[uri]
		if p == nil {
			continue
		}
		if err := s.applyPendingLocked(client, uri, p); err != nil {
			return err
		}
	}
	return nil
}

// applyPendingLocked writes one queued notification and updates the mirror.
func (s *lspService) applyPendingLocked(client *lsp.Client, uri string, p *pendingDocument) error {
	if p.kind == docNotifyClose {
		return nil
	}
	doc := s.docs[uri]
	if doc == nil {
		doc = &lspDocument{}
		s.docs[uri] = doc
	}
	version := doc.version + 1
	var err error
	if p.kind == docNotifyOpen && !doc.open {
		err = client.DidOpen(uri, languageIDForPath(p.path), version, p.text)
	} else {
		err = client.DidChangeFull(uri, version, p.text)
	}
	if err != nil {
		return fmt.Errorf("lsp_service: 同步 %s: %w", filepath.Base(p.path), err)
	}
	doc.version, doc.text, doc.open = version, p.text, true
	if p.save {
		if err := client.DidSave(uri); err != nil {
			return fmt.Errorf("lsp_service: 保存 %s: %w", filepath.Base(p.path), err)
		}
	}
	return nil
}

// ChangeFile sends a textDocument/didChange notification and increments the
// document version. Small edits are sent as ranged incremental changes; the
// full text is used only when no minimal range can be computed. The document
// must have been opened with OpenFile first.
//
// While gopls is still initializing the newest text is folded into the queued
// didOpen instead, so the server receives the current buffer exactly once.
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
	if s.state != lspStateReady {
		if p := s.pending[uri]; p != nil && p.kind != docNotifyClose {
			p.text = text
			return nil
		}
		return errLSPDocumentClosed
	}
	doc := s.docs[uri]
	if doc == nil || !doc.open {
		return errLSPDocumentClosed
	}
	version := doc.version + 1
	if ch, changed := singleTextChange(doc.text, text); changed {
		if err := client.DidChangeIncremental(uri, version, doc.text, []lsp.TextDocumentContentChangeEvent{ch}); err != nil {
			return fmt.Errorf("lsp_service: ChangeFile %s: %w", filepath.Base(path), err)
		}
	} else if err := client.DidChangeFull(uri, version, text); err != nil {
		return fmt.Errorf("lsp_service: ChangeFile %s: %w", filepath.Base(path), err)
	}
	doc.version, doc.text = version, text
	return nil
}

// singleTextChange computes one minimal range replacement between two texts.
// Typing and small edits produce a tiny didChange payload even for large files;
// full-text sync remains the fallback when nothing can be narrowed down.
func singleTextChange(oldText, newText string) (lsp.TextDocumentContentChangeEvent, bool) {
	if oldText == newText {
		return lsp.TextDocumentContentChangeEvent{}, false
	}
	// Compare bytes, not two whole []rune copies. Prefix/suffix are then moved
	// to UTF-8 boundaries so the changed slice always lands on valid runes.
	start := 0
	for start < len(oldText) && start < len(newText) && oldText[start] == newText[start] {
		start++
	}
	for start > 0 && start < len(oldText) && !utf8.RuneStart(oldText[start]) {
		start--
	}
	oldEnd, newEnd := len(oldText), len(newText)
	for oldEnd > start && newEnd > start && oldText[oldEnd-1] == newText[newEnd-1] {
		oldEnd--
		newEnd--
	}
	for oldEnd < len(oldText) && !utf8.RuneStart(oldText[oldEnd]) {
		oldEnd++
	}
	for newEnd < len(newText) && !utf8.RuneStart(newText[newEnd]) {
		newEnd++
	}
	if start == oldEnd && start == newEnd {
		return lsp.TextDocumentContentChangeEvent{}, false
	}
	return lsp.TextDocumentContentChangeEvent{
		Start: start, End: oldEnd, NewText: newText[start:newEnd],
	}, true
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
	if s.state != lspStateReady {
		if p := s.pending[uri]; p != nil && p.kind != docNotifyClose {
			p.save = true
			return nil
		}
		return errLSPDocumentClosed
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
	if s.state != lspStateReady {
		// The didOpen is still queued: dropping it is enough, the server was
		// never told about the document and a didClose would be a protocol
		// violation.
		delete(s.pending, uri)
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
	// Diagnostics are only meaningful while the document is open; dropping the
	// snapshot here prevents long sessions from retaining every file gopls ever
	// diagnosed.
	client.ClearDiagnostics(uri)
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
		s.mu.Lock()
		if s.tabSize > 0 {
			tabSize = s.tabSize
		}
		s.mu.Unlock()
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

// References returns locations referencing the symbol at the zero-based rune
// column.
func (s *lspService) References(ctx context.Context, path string, line, col int, includeDeclaration bool) ([]lsp.Location, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	locations, err := client.References(ctx, uri, pos.Line, pos.Character, includeDeclaration)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: References %s: %w", filepath.Base(path), err)
	}
	return locations, nil
}

// Rename requests workspace edits for renaming the symbol at the position.
func (s *lspService) Rename(ctx context.Context, path string, line, col int, newName string) (*lsp.WorkspaceEdit, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	edit, err := client.Rename(ctx, uri, pos.Line, pos.Character, newName)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: Rename %s: %w", filepath.Base(path), err)
	}
	return edit, nil
}

// CodeAction returns Quick Fixes for the current caret line.
func (s *lspService) CodeAction(ctx context.Context, path string, line, col int) ([]lsp.CodeAction, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	r := lsp.Range{Start: lsp.Position{Line: pos.Line, Character: pos.Character}, End: lsp.Position{Line: pos.Line, Character: pos.Character}}
	actions, err := client.CodeAction(ctx, uri, r, s.Diagnostics(path))
	if err != nil {
		return nil, fmt.Errorf("lsp_service: CodeAction %s: %w", filepath.Base(path), err)
	}
	return actions, nil
}

// DocumentSymbol returns the symbols of path, or nil when gopls has none.
func (s *lspService) DocumentSymbol(ctx context.Context, path string) ([]lsp.DocumentSymbol, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	uri := s.uriForPath(path)
	if uri == "" {
		return nil, errors.New("lsp_service: 空路径")
	}
	symbols, err := client.DocumentSymbol(ctx, uri)
	if err != nil {
		return nil, fmt.Errorf("lsp_service: DocumentSymbol %s: %w", filepath.Base(path), err)
	}
	return symbols, nil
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

// State reports the coarse lifecycle state of the service.
func (s *lspService) State() lspState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Ready reports whether gopls finished the initialize handshake and can serve
// requests. It is the state check the UI must use instead of pattern matching
// the human readable Status text.
func (s *lspService) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == lspStateReady && s.client != nil
}

// Starting reports whether the initialize handshake is still in progress.
// Requests are refused during that window, but document notifications are
// queued instead of being lost.
func (s *lspService) Starting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == lspStateStarting && s.client != nil
}

// DocumentVersion reports the LSP version the service last synchronised for
// path and whether the document is currently open. A workspace edit carries the
// version it was computed against; comparing them keeps an edit from being
// applied to a buffer that changed while the request was in flight.
func (s *lspService) DocumentVersion(path string) (int, bool) {
	uri := s.uriForPath(path)
	if uri == "" {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.docs[uri]
	if doc == nil || !doc.open {
		return 0, false
	}
	return doc.version, true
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
	if fn == nil {
		s.onDiag.Store(nil)
		return
	}
	s.onDiag.Store(&fn)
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

// startedClient returns the live, initialized client. A client that is still
// starting is refused with errLSPServiceStarting: requests are not queued
// because a stale answer for a not-yet-open document is worse than none.
func (s *lspService) startedClient() (*lsp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, errLSPServiceStopped
	}
	if s.state != lspStateReady {
		return nil, errLSPServiceStarting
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
// callback. The callback is loaded atomically and invoked without the service
// lock: markDocumentChanged calls it synchronously from inside OpenFile while
// OpenFile holds mu, and a locking dispatcher self-deadlocked the UI goroutine.
func (s *lspService) dispatchDiagnostics(uri string) {
	p := s.onDiag.Load()
	if p == nil || *p == nil {
		return
	}
	(*p)(uri)
}

// setStatus updates the lifecycle state and its human readable description
// under the lock.
func (s *lspService) setStatus(state lspState, status string) {
	s.mu.Lock()
	s.state = state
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
	s.mu.Lock()
	root := s.workspaceRoot
	s.mu.Unlock()
	if !filepath.IsAbs(path) && root != "" {
		path = filepath.Join(root, path)
	}
	return lsp.PathToURI(filepath.Clean(path))
}

// resolveGoplsPath locates the gopls executable. A non-empty configured path
// (settings.json "goplsPath") wins, then the same search order the development
// tool panel uses (PATH, GOPATH/bin, GOBIN, well-known install dirs, GOPATH
// tree), so a tool shown as installed can actually be started.
func resolveGoplsPath(configured string) (string, error) {
	if path := resolveExternalTool(configured, "gopls"); path != "" {
		return path, nil
	}
	if strings.TrimSpace(configured) != "" {
		return "", fmt.Errorf("goplsPath %q 不可用", strings.TrimSpace(configured))
	}
	return "", errors.New("PATH 中找不到 gopls（可在 settings.json 的 goplsPath 指定，或运行 go install golang.org/x/tools/gopls@latest）")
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

// RestartAsync stops the current gopls process and starts a fresh one, then
// re-opens every Go document so diagnostics and completion work again without
// closing the editor tabs.
func (a *App) restartLSP() {
	if a.lsp == nil {
		return
	}
	a.status = "正在重启 gopls…"
	go func() {
		_ = a.lsp.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := <-a.lsp.StartAsync(ctx)
		a.post(func() {
			if err != nil {
				a.status = "gopls 重启失败: " + err.Error()
				return
			}
			for _, tab := range a.allTabs() {
				if tab != nil && tab.Editor != nil && isGoSource(tab.Path) {
					_ = a.lsp.OpenFile(tab.Path, tab.Editor.Text())
				}
			}
			a.status = "gopls 已重启"
		})
	}()
}

// WorkspaceSymbol requests project-wide symbols. Empty query is valid and asks
// gopls for its default listing.
func (s *lspService) WorkspaceSymbol(ctx context.Context, query string) ([]lsp.SymbolInformation, error) {
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	return client.WorkspaceSymbol(ctx, query)
}

// SignatureHelp requests parameter hints at the caret.
func (s *lspService) SignatureHelp(ctx context.Context, path string, line, col int) (*lsp.SignatureHelp, error) {
	uri, pos, err := s.positionFor(path, line, col)
	if err != nil {
		return nil, err
	}
	client, err := s.startedClient()
	if err != nil {
		return nil, err
	}
	return client.SignatureHelp(ctx, uri, pos.Line, pos.Character)
}
