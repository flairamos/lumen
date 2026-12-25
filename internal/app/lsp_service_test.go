package app

// lsp_service_test.go covers the pure helpers and the lifecycle edges of
// lspService. The one test that launches a real gopls skips when gopls is not
// installed (or in -short mode), so the suite never depends on a language
// server being available.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lumen/internal/lsp"
)

// frameTransport is an in-memory LSP transport used by the service tests. It
// records every frame the client writes and immediately answers requests with a
// null result, so the service lifecycle (queueing, flushing, stopping) can be
// exercised without launching a real gopls process.
type frameTransport struct {
	mu   sync.Mutex
	cond *sync.Cond

	incoming bytes.Buffer // frames waiting to be read by the client
	pending  bytes.Buffer // bytes written by the client but not yet a whole frame
	frames   []transportFrame
	closed   bool
}

type transportFrame struct {
	method string
	params json.RawMessage
}

func newFrameTransport() *frameTransport {
	transport := &frameTransport{}
	transport.cond = sync.NewCond(&transport.mu)
	return transport
}

// Write records frames and answers request frames. lsp.Client writes one
// complete frame per call, but this parser buffers defensively.
func (t *frameTransport) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending.Write(p)
	for {
		header, rest, ok := bytes.Cut(t.pending.Bytes(), []byte("\r\n\r\n"))
		if !ok {
			break
		}
		length := -1
		for _, line := range strings.Split(string(header), "\r\n") {
			name, value, found := strings.Cut(line, ":")
			if !found || !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
				continue
			}
			if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				length = parsed
			}
		}
		if length < 0 || len(rest) < length {
			break
		}
		payload := append([]byte(nil), rest[:length]...)
		t.pending.Next(len(header) + 4 + length)
		t.recordLocked(payload)
	}
	return len(p), nil
}

func (t *frameTransport) recordLocked(payload []byte) {
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(payload, &message); err != nil {
		return
	}
	t.frames = append(t.frames, transportFrame{method: message.Method, params: message.Params})
	id := bytes.TrimSpace(message.ID)
	if message.Method == "" || len(id) == 0 || bytes.Equal(id, []byte("null")) {
		return
	}
	response, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": nil})
	if err != nil {
		return
	}
	fmt.Fprintf(&t.incoming, "Content-Length: %d\r\n\r\n", len(response))
	t.incoming.Write(response)
	t.cond.Broadcast()
}

func (t *frameTransport) Read(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.incoming.Len() == 0 && !t.closed {
		t.cond.Wait()
	}
	if t.incoming.Len() == 0 {
		return 0, io.EOF
	}
	return t.incoming.Read(p)
}

func (t *frameTransport) Close() error {
	t.mu.Lock()
	t.closed = true
	t.cond.Broadcast()
	t.mu.Unlock()
	return nil
}

// push delivers a server notification to the client.
func (t *frameTransport) push(method string, params any) {
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return
	}
	t.mu.Lock()
	fmt.Fprintf(&t.incoming, "Content-Length: %d\r\n\r\n", len(payload))
	t.incoming.Write(payload)
	t.cond.Broadcast()
	t.mu.Unlock()
}

// recorded returns a copy of the frames the client has written so far.
func (t *frameTransport) recorded() []transportFrame {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]transportFrame(nil), t.frames...)
}

func (t *frameTransport) methods() []string {
	frames := t.recorded()
	methods := make([]string, 0, len(frames))
	for _, frame := range frames {
		methods = append(methods, frame.method)
	}
	return methods
}

// newServiceWithTransport builds a service whose client talks to an in-memory
// transport. The handshake is simulated by calling markReady in each test.
func newServiceWithTransport(t *testing.T, root string) (*lspService, *frameTransport, *lsp.Client) {
	t.Helper()
	transport := newFrameTransport()
	client := lsp.Dial(transport)
	t.Cleanup(func() { _ = client.Close() })
	s := newLSPService(&App{root: root})
	s.mu.Lock()
	epoch := s.stopEpoch
	s.mu.Unlock()
	if !s.attachClient(client, epoch, s.workspaceRoot, s.configuredGopls) {
		t.Fatal("attachClient rejected a fresh client")
	}
	return s, transport, client
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRuneColumnToLSP(t *testing.T) {
	tests := []struct {
		name string
		line string
		col  int
		want int
	}{
		{"ascii", "package main", 7, 7},
		{"cjk rune is one unit", "中文 x", 1, 1},
		{"emoji is a surrogate pair before", "a😀b", 2, 3},
		{"emoji is a surrogate pair at", "😀", 1, 2},
		{"past end clamps", "abc", 99, 3},
		{"negative clamps to zero", "abc", -3, 0},
		{"empty line", "", 4, 0},
		{"tab is one unit", "\tx", 1, 1},
		{"crlf line keeps cr as rune", "ab\r", 2, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RuneColumnToLSP(tt.line, tt.col); got != tt.want {
				t.Fatalf("RuneColumnToLSP(%q, %d) = %d, want %d", tt.line, tt.col, got, tt.want)
			}
		})
	}
}

func TestLSPLineAt(t *testing.T) {
	text := "package main\n\nfunc main() {}\n"
	tests := []struct {
		line int
		want string
	}{
		{0, "package main"},
		{1, ""},
		{2, "func main() {}"},
		{3, ""},
		{-1, ""},
	}
	for _, tt := range tests {
		if got := lspLineAt(text, tt.line); got != tt.want {
			t.Fatalf("lspLineAt(line=%d) = %q, want %q", tt.line, got, tt.want)
		}
	}
	if got := lspLineAt("no newline", 0); got != "no newline" {
		t.Fatalf("lspLineAt(no newline, 0) = %q", got)
	}
}

func TestLanguageIDForPath(t *testing.T) {
	tests := map[string]string{
		"main.go":       "go",
		"go.mod":        "go.mod",
		"go.sum":        "go.sum",
		"README.md":     "markdown",
		"settings.json": "json",
		"MAIN.GO":       "go",
		"notes.txt":     "plaintext",
		"noextension":   "plaintext",
	}
	for path, want := range tests {
		if got := languageIDForPath(path); got != want {
			t.Errorf("languageIDForPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLSPServiceBeforeStart(t *testing.T) {
	s := newLSPService(&App{root: t.TempDir()})
	if got, want := s.Status(), lspStatusNotStarted; got != want {
		t.Fatalf("initial Status() = %q, want %q", got, want)
	}
	if got := s.Diagnostics("a.go"); got != nil {
		t.Fatalf("Diagnostics before Start = %v, want nil", got)
	}
	ctx := context.Background()
	if err := s.OpenFile("a.go", "package a\n"); err == nil {
		t.Fatal("OpenFile before Start should fail")
	}
	if err := s.ChangeFile("a.go", "package a\n"); err == nil {
		t.Fatal("ChangeFile before Start should fail")
	}
	if err := s.SaveFile("a.go"); err == nil {
		t.Fatal("SaveFile before Start should fail")
	}
	if err := s.CloseFile("a.go"); err != nil {
		t.Fatalf("CloseFile before Start should be a no-op, got %v", err)
	}
	if _, err := s.Format(ctx, "a.go", 4); err == nil {
		t.Fatal("Format before Start should fail")
	}
	if _, err := s.Hover(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Hover before Start should fail")
	}
	if _, err := s.Definition(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Definition before Start should fail")
	}
	if _, err := s.Completion(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Completion before Start should fail")
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop before Start = %v, want nil", err)
	}
	if got, want := s.Status(), lspStatusNotStarted; got != want {
		t.Fatalf("Status() after no-op Stop = %q, want %q", got, want)
	}
	if got := s.Stderr(); got != "" {
		t.Fatalf("Stderr before Start = %q, want empty", got)
	}
}

func TestLSPServiceStartFailureStatus(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "definitely-not-gopls.exe")
	// Tool discovery now falls back to PATH/GOPATH so a stale configured path
	// does not break the LSP. Isolate the environment so no real gopls (if the
	// developer machine has one) can be found.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOPATH", t.TempDir())
	t.Setenv("GOBIN", "")
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	s := newLSPService(&App{root: root, settings: Settings{GoplsPath: missing}})
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("Start with no discoverable gopls should fail")
	}
	if got := s.Status(); !strings.Contains(got, "启动失败") {
		t.Fatalf("Status() after failed Start = %q, want it to contain 启动失败", got)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop after failed Start = %v, want nil", err)
	}
}

func TestLSPServicePositionFor(t *testing.T) {
	root := t.TempDir()
	s := newLSPService(&App{root: root})
	path := filepath.Join(root, "x.go")
	uri := s.uriForPath(path)
	// Line 2 mixes a CJK rune and an emoji, so the rune column cannot be sent
	// to gopls verbatim.
	s.mu.Lock()
	s.docs[uri] = &lspDocument{version: 1, open: true, text: "package main\n\nvar 名 = \"😀\"\n"}
	s.mu.Unlock()

	gotURI, pos, err := s.positionFor(path, 2, 10)
	if err != nil {
		t.Fatalf("positionFor: %v", err)
	}
	if gotURI != uri {
		t.Fatalf("positionFor URI = %q, want %q", gotURI, uri)
	}
	if pos.Line != 2 || pos.Character != 11 {
		t.Fatalf("positionFor(line=2, col=10) = %+v, want line 2 character 11", pos)
	}
	if _, pos, err := s.positionFor(path, 2, 4); err != nil || pos.Character != 4 {
		t.Fatalf("positionFor(line=2, col=4) = %+v (err %v), want character 4", pos, err)
	}
	if _, pos, err := s.positionFor(path, 99, 3); err != nil || pos.Character != 0 {
		t.Fatalf("positionFor past end = %+v (err %v), want character 0", pos, err)
	}
	if _, _, err := s.positionFor(path, -1, 0); err == nil {
		t.Fatal("positionFor with a negative line should fail")
	}
	if _, _, err := s.positionFor(filepath.Join(root, "other.go"), 0, 0); err == nil {
		t.Fatal("positionFor for a document that is not open should fail")
	}
}

func TestLSPServiceURIRoundTrip(t *testing.T) {
	root := t.TempDir()
	s := newLSPService(&App{root: root})
	path := filepath.Join(root, "sub dir", "a b.go")
	uri := s.uriForPath(path)
	if !strings.HasPrefix(uri, "file:///") {
		t.Fatalf("uriForPath(%q) = %q, want a file:/// URI", path, uri)
	}
	if strings.Contains(uri, " ") {
		t.Fatalf("uriForPath(%q) = %q, want a percent-encoded URI", path, uri)
	}
	if got := s.PathForURI(uri); got != path {
		t.Fatalf("PathForURI(%q) = %q, want %q", uri, got, path)
	}
	if got, want := s.uriForPath("main.go"), s.uriForPath(filepath.Join(root, "main.go")); got != want {
		t.Fatalf("relative path URI = %q, want %q", got, want)
	}
	if got := s.uriForPath("  "); got != "" {
		t.Fatalf("uriForPath(blank) = %q, want empty", got)
	}
}

func TestLSPServiceLiveGoplsLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过启动 gopls 的联调测试")
	}
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		// The editor resolves tools through the shared resolver, which also
		// knows GOPATH/bin and the well-known install directories; use the same
		// lookup so this test runs on machines where gopls is installed but not
		// on PATH, and skips when it is genuinely absent.
		if resolved := resolveExternalTool("", "gopls"); resolved != "" {
			gopls = resolved
		} else {
			t.Skip("未安装 gopls，跳过联调测试")
		}
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module lumentest\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	s := newLSPService(&App{root: root, settings: Settings{GoplsPath: gopls}})
	t.Cleanup(func() { _ = s.Stop() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Skipf("当前环境无法启动 gopls，跳过联调测试: %v（status: %s）", err, s.Status())
	}
	if got := s.Status(); got != lspStatusReady {
		t.Fatalf("Status() after Start = %q, want %q", got, lspStatusReady)
	}
	if err := s.OpenFile(path, src); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	changed := strings.Replace(src, "\"hello\"", "\"hello world\"", 1)
	if err := s.ChangeFile(path, changed); err != nil {
		t.Fatalf("ChangeFile: %v", err)
	}
	if err := s.SaveFile(path); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	if _, err := s.Format(ctx, path, 4); err != nil {
		t.Skipf("gopls 格式化请求失败，跳过剩余联调: %v", err)
	}
	if err := s.CloseFile(path); err != nil {
		t.Fatalf("CloseFile: %v", err)
	}
	// CloseFile is idempotent.
	if err := s.CloseFile(path); err != nil {
		t.Fatalf("second CloseFile: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := s.Status(); got != lspStatusStopped {
		t.Fatalf("Status() after Stop = %q, want %q", got, lspStatusStopped)
	}
	if _, err := s.Hover(context.Background(), path, 0, 0); err == nil {
		t.Fatal("Hover after Stop should fail")
	}
}

func TestLSPServiceQueuesDocumentNotificationsUntilReady(t *testing.T) {
	root := t.TempDir()
	s, transport, client := newServiceWithTransport(t, root)
	path := filepath.Join(root, "main.go")
	uri := s.uriForPath(path)
	other := filepath.Join(root, "other.go")

	if s.Ready() {
		t.Fatal("Ready() before the initialize handshake")
	}
	if !s.Starting() {
		t.Fatalf("State() = %v, want starting", s.State())
	}

	first := "package main\n"
	latest := "package main\n\nfunc main() {}\n"
	if err := s.OpenFile(path, first); err != nil {
		t.Fatalf("OpenFile while starting: %v", err)
	}
	if err := s.ChangeFile(path, latest); err != nil {
		t.Fatalf("ChangeFile while starting: %v", err)
	}
	if err := s.SaveFile(path); err != nil {
		t.Fatalf("SaveFile while starting: %v", err)
	}
	// A queued document that is closed before the flush must not be announced.
	if err := s.OpenFile(other, "package other\n"); err != nil {
		t.Fatalf("OpenFile(other) while starting: %v", err)
	}
	if err := s.CloseFile(other); err != nil {
		t.Fatalf("CloseFile(other) while starting: %v", err)
	}

	if methods := transport.methods(); len(methods) != 0 {
		t.Fatalf("document notifications written before initialize: %v", methods)
	}
	if _, open := s.DocumentVersion(path); open {
		t.Fatal("document was marked open although its didOpen was never written")
	}
	// Requests are refused while starting instead of blocking the caller.
	if _, err := s.Hover(context.Background(), path, 0, 0); !errors.Is(err, errLSPServiceStarting) {
		t.Fatalf("Hover while starting = %v, want errLSPServiceStarting", err)
	}

	if err := s.markReady(client); err != nil {
		t.Fatalf("markReady: %v", err)
	}
	if !s.Ready() || s.State() != lspStateReady {
		t.Fatalf("service not ready after markReady: Ready=%v State=%v", s.Ready(), s.State())
	}
	if got := s.Status(); got != lspStatusReady {
		t.Fatalf("Status() = %q, want %q", got, lspStatusReady)
	}

	frames := transport.recorded()
	methods := transport.methods()
	wantMethods := []string{"textDocument/didOpen", "textDocument/didSave"}
	if len(methods) != len(wantMethods) {
		t.Fatalf("flushed notifications = %v, want %v", methods, wantMethods)
	}
	for i, want := range wantMethods {
		if methods[i] != want {
			t.Fatalf("flushed notifications = %v, want %v", methods, wantMethods)
		}
	}
	var opened struct {
		TextDocument struct {
			URI        string `json:"uri"`
			LanguageID string `json:"languageId"`
			Version    int    `json:"version"`
			Text       string `json:"text"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(frames[0].params, &opened); err != nil {
		t.Fatalf("decode didOpen: %v", err)
	}
	if opened.TextDocument.URI != uri || opened.TextDocument.LanguageID != "go" ||
		opened.TextDocument.Version != 1 || opened.TextDocument.Text != latest {
		t.Fatalf("didOpen params = %+v, want the newest text at version 1", opened.TextDocument)
	}
	version, open := s.DocumentVersion(path)
	if !open || version != 1 {
		t.Fatalf("DocumentVersion = (%d, %v), want (1, true)", version, open)
	}

	// Once ready, changes go out immediately and keep incrementing the version.
	before := len(transport.recorded())
	if err := s.ChangeFile(path, "package main\n"); err != nil {
		t.Fatalf("ChangeFile after ready: %v", err)
	}
	frames = transport.recorded()
	if len(frames) != before+1 {
		t.Fatalf("frames after ChangeFile = %d, want %d", len(frames), before+1)
	}
	last := frames[len(frames)-1]
	if last.method != "textDocument/didChange" {
		t.Fatalf("last method = %q, want textDocument/didChange", last.method)
	}
	var changed struct {
		TextDocument struct {
			URI     string `json:"uri"`
			Version int    `json:"version"`
		} `json:"textDocument"`
		ContentChanges []struct {
			Text string `json:"text"`
		} `json:"contentChanges"`
	}
	if err := json.Unmarshal(last.params, &changed); err != nil {
		t.Fatalf("decode didChange: %v", err)
	}
	if changed.TextDocument.URI != uri || changed.TextDocument.Version != 2 {
		t.Fatalf("didChange textDocument = %+v, want version 2", changed.TextDocument)
	}
	if len(changed.ContentChanges) != 1 {
		t.Fatalf("didChange carries %d changes, want one ranged change", len(changed.ContentChanges))
	}

	if err := s.CloseFile(path); err != nil {
		t.Fatalf("CloseFile: %v", err)
	}
	methods = transport.methods()
	if got := methods[len(methods)-1]; got != "textDocument/didClose" {
		t.Fatalf("last method = %q, want textDocument/didClose", got)
	}
	if _, open := s.DocumentVersion(path); open {
		t.Fatal("document still reported open after CloseFile")
	}
}

func TestLSPServiceDiagnosticsClearedOnChange(t *testing.T) {
	root := t.TempDir()
	s, transport, client := newServiceWithTransport(t, root)
	path := filepath.Join(root, "main.go")
	uri := s.uriForPath(path)
	if err := s.OpenFile(path, "package main\n"); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if err := s.markReady(client); err != nil {
		t.Fatalf("markReady: %v", err)
	}

	transport.push("textDocument/publishDiagnostics", map[string]any{
		"uri":     uri,
		"version": 1,
		"diagnostics": []any{map[string]any{
			"range":    map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 7}},
			"severity": 1,
			"message":  "undefined: pkg",
		}},
	})
	waitFor(t, "the published diagnostics", func() bool { return len(s.Diagnostics(path)) == 1 })

	// The text those ranges describe is gone after a change. Keeping the
	// snapshot would project the ranges onto unrelated characters.
	if err := s.ChangeFile(path, "package main\n\nvar x = 1\n"); err != nil {
		t.Fatalf("ChangeFile: %v", err)
	}
	if diagnostics := s.Diagnostics(path); len(diagnostics) != 0 {
		t.Fatalf("Diagnostics after ChangeFile = %+v, want nil until gopls republishes", diagnostics)
	}

	transport.push("textDocument/publishDiagnostics", map[string]any{
		"uri":     uri,
		"version": 2,
		"diagnostics": []any{map[string]any{
			"range":    map[string]any{"start": map[string]int{"line": 2, "character": 4}, "end": map[string]int{"line": 2, "character": 5}},
			"severity": 2,
			"message":  "unused variable",
		}},
	})
	waitFor(t, "the republished diagnostics", func() bool {
		diagnostics := s.Diagnostics(path)
		return len(diagnostics) == 1 && diagnostics[0].Message == "unused variable"
	})
}

func TestLSPServiceStopAsync(t *testing.T) {
	root := t.TempDir()
	s, transport, client := newServiceWithTransport(t, root)
	path := filepath.Join(root, "main.go")
	if err := s.OpenFile(path, "package main\n"); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if err := s.markReady(client); err != nil {
		t.Fatalf("markReady: %v", err)
	}

	start := time.Now()
	done := s.StopAsync()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("StopAsync blocked for %v", elapsed)
	}
	// The service is stopped immediately even though gopls is still exiting.
	if s.Ready() || s.State() != lspStateStopped {
		t.Fatalf("Ready=%v State=%v after StopAsync, want stopped", s.Ready(), s.State())
	}
	if got := s.Status(); got != lspStatusStopped {
		t.Fatalf("Status() = %q, want %q", got, lspStatusStopped)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StopAsync: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("StopAsync did not finish")
	}
	methods := transport.methods()
	sawShutdown, sawExit := false, false
	for _, method := range methods {
		switch method {
		case "shutdown":
			sawShutdown = true
		case "exit":
			sawExit = true
		}
	}
	if !sawShutdown || !sawExit {
		t.Fatalf("shutdown handshake methods = %v, want shutdown and exit", methods)
	}
	if err := s.OpenFile(path, "package main\n"); !errors.Is(err, errLSPServiceStopped) {
		t.Fatalf("OpenFile after StopAsync = %v, want errLSPServiceStopped", err)
	}
	// A second StopAsync is an immediately completed no-op.
	select {
	case err := <-s.StopAsync():
		if err != nil {
			t.Fatalf("second StopAsync: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second StopAsync blocked")
	}
}

func TestLSPServiceStopAsyncBeforeStart(t *testing.T) {
	s := newLSPService(&App{root: t.TempDir()})
	select {
	case err := <-s.StopAsync():
		if err != nil {
			t.Fatalf("StopAsync before Start = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StopAsync before Start blocked")
	}
	if got, want := s.Status(), lspStatusNotStarted; got != want {
		t.Fatalf("Status() after no-op StopAsync = %q, want %q", got, want)
	}
}

func TestLSPServiceStopDuringStartup(t *testing.T) {
	s := newLSPService(&App{root: t.TempDir()})
	s.mu.Lock()
	epoch := s.stopEpoch
	s.state = lspStateStarting
	s.status = lspStatusStarting
	s.mu.Unlock()

	select {
	case err := <-s.StopAsync():
		if err != nil {
			t.Fatalf("StopAsync: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StopAsync blocked")
	}
	if s.State() != lspStateStopped || s.Status() != lspStatusStopped {
		t.Fatalf("State=%v Status=%q after stopping a startup, want stopped", s.State(), s.Status())
	}
	// The worker of the cancelled start must not resurrect the service when it
	// finally publishes its client.
	late := lsp.Dial(nil)
	if s.attachClient(late, epoch, s.workspaceRoot, s.configuredGopls) {
		t.Fatal("a client from a cancelled start was attached after Stop")
	}
	if s.Ready() {
		t.Fatal("service became ready through a cancelled start")
	}
}

func TestLSPServiceStartAsyncOnReadyIsImmediate(t *testing.T) {
	s, _, client := newServiceWithTransport(t, t.TempDir())
	if err := s.markReady(client); err != nil {
		t.Fatalf("markReady: %v", err)
	}
	select {
	case err := <-s.StartAsync(context.Background()):
		if err != nil {
			t.Fatalf("StartAsync on a ready service = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StartAsync on a ready service blocked")
	}
}

func TestLSPServiceStartAsyncFailureDoesNotBlock(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOPATH", t.TempDir())
	t.Setenv("GOBIN", "")
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	s := newLSPService(&App{root: root, settings: Settings{GoplsPath: filepath.Join(root, "no-gopls.exe")}})

	start := time.Now()
	result := s.StartAsync(context.Background())
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("StartAsync blocked for %v before returning", elapsed)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("StartAsync without a gopls executable reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartAsync never reported the failure")
	}
	if got := s.Status(); !strings.Contains(got, "启动失败") {
		t.Fatalf("Status() after failed StartAsync = %q, want 启动失败", got)
	}
}
