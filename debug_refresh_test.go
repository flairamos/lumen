//go:build windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lumen/internal/dap"
)

// debugTestRequest is one request as seen by the fake adapter.
type debugTestRequest struct {
	seq       int
	command   string
	arguments json.RawMessage
}

// debugTestServer is a minimal DAP server for controller tests. It speaks the
// same Content-Length framing as Delve but does not need a real dlv binary, so
// refresh/epoch races can be tested deterministically.
type debugTestServer struct {
	t  *testing.T
	ln net.Listener

	mu      sync.Mutex
	conn    net.Conn
	handler func(*debugTestServer, debugTestRequest)

	writeMu sync.Mutex
	seq     int
	done    chan struct{}
}

func newDebugTestServer(t *testing.T, handler func(*debugTestServer, debugTestRequest)) *debugTestServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fake dap: listen: %v", err)
	}
	s := &debugTestServer{t: t, ln: ln, handler: handler, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		reader := bufio.NewReader(conn)
		for {
			req, err := debugTestReadRequest(reader)
			if err != nil {
				return
			}
			s.handler(s, req)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Errorf("fake dap: server did not shut down")
		}
	})
	return s
}

func (s *debugTestServer) addr() string { return s.ln.Addr().String() }

func (s *debugTestServer) write(msg map[string]any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	s.seq++
	msg["seq"] = s.seq
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return
	}
	body, err := json.Marshal(msg)
	if err != nil {
		s.t.Errorf("fake dap: marshal: %v", err)
		return
	}
	_, _ = fmt.Fprintf(conn, "Content-Length: %d\r\n\r\n%s", len(body), body)
}

func (s *debugTestServer) respond(req debugTestRequest, body any) {
	s.write(map[string]any{
		"type":        "response",
		"request_seq": req.seq,
		"command":     req.command,
		"success":     true,
		"body":        body,
	})
}

func (s *debugTestServer) respondError(req debugTestRequest, message string) {
	s.write(map[string]any{
		"type":        "response",
		"request_seq": req.seq,
		"command":     req.command,
		"success":     false,
		"message":     message,
	})
}

// debugTestReadRequest mirrors the client framing; like Delve it accepts only
// one Content-Length header.
func debugTestReadRequest(r *bufio.Reader) (debugTestRequest, error) {
	contentLength := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return debugTestRequest{}, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return debugTestRequest{}, fmt.Errorf("malformed header %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return debugTestRequest{}, err
		}
		contentLength = n
	}
	if contentLength < 0 {
		return debugTestRequest{}, fmt.Errorf("missing Content-Length")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return debugTestRequest{}, err
	}
	var msg struct {
		Seq     int             `json:"seq"`
		Type    string          `json:"type"`
		Command string          `json:"command"`
		Args    json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return debugTestRequest{}, err
	}
	return debugTestRequest{seq: msg.Seq, command: msg.Command, arguments: msg.Args}, nil
}

// newTestDebugController returns a controller wired to a live fake adapter,
// as if a stop event had already happened.
func newTestDebugController(t *testing.T, srv *debugTestServer) (*debugController, *dap.Client) {
	t.Helper()
	cli, err := dap.Dial(srv.addr())
	if err != nil {
		t.Fatalf("dap.Dial: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	c := newDebugController()
	c.mu.Lock()
	c.session = 1
	c.started = true
	c.stopped = true
	c.threadID = 7
	c.cli = cli
	c.mu.Unlock()
	return c, cli
}

// TestDebugRefreshSurvivesScopeErrors checks that one failing scope does not
// abort the remaining scopes and that the failure is reported for retry.
func TestDebugRefreshSurvivesScopeErrors(t *testing.T) {
	srv := newDebugTestServer(t, func(s *debugTestServer, req debugTestRequest) {
		switch req.command {
		case "stackTrace":
			s.respond(req, map[string]any{"stackFrames": []map[string]any{
				{"id": 100, "name": "main.main", "source": map[string]any{"path": `C:\work\main.go`}, "line": 12, "column": 0},
			}})
		case "scopes":
			s.respond(req, map[string]any{"scopes": []map[string]any{
				{"name": "Locals", "variablesReference": 1000},
				{"name": "Globals", "variablesReference": 1001},
			}})
		case "variables":
			var args struct {
				VariablesReference int `json:"variablesReference"`
			}
			_ = json.Unmarshal(req.arguments, &args)
			if args.VariablesReference == 1000 {
				s.respondError(req, "could not read locals")
				return
			}
			s.respond(req, map[string]any{"variables": []map[string]any{
				{"name": "g", "value": "42", "variablesReference": 0},
			}})
		default:
			s.respondError(req, "unexpected request "+req.command)
		}
	})

	c, _ := newTestDebugController(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := c.Refresh(ctx, 7)
	if err == nil {
		t.Fatal("Refresh = nil error, want the failed scope reported")
	}
	if !strings.Contains(err.Error(), "获取变量失败") {
		t.Errorf("Refresh error = %q", err)
	}

	snap := c.Snapshot()
	if len(snap.Frames) != 1 || snap.Frames[0].Line != 12 {
		t.Fatalf("frames = %+v", snap.Frames)
	}
	if len(snap.Scopes) != 2 {
		t.Fatalf("scopes = %+v, want both scopes", snap.Scopes)
	}
	if len(snap.Variables[1001]) != 1 || snap.Variables[1001][0].Value != "42" {
		t.Errorf("healthy scope variables = %+v", snap.Variables[1001])
	}
	if snap.RefreshError == "" {
		t.Error("Snapshot.RefreshError is empty after a scope failure")
	}
}

// TestDebugRequestRefreshSingleFlight checks the frame-loop guard: repeated
// RequestRefresh calls for the same stop start exactly one stack/scopes/
// variables refresh, and a loaded stop is not refreshed again.
func TestDebugRequestRefreshSingleFlight(t *testing.T) {
	var requests atomic.Int32
	srv := newDebugTestServer(t, func(s *debugTestServer, req debugTestRequest) {
		switch req.command {
		case "stackTrace":
			requests.Add(1)
			s.respond(req, map[string]any{"stackFrames": []map[string]any{
				{"id": 100, "name": "main.main", "source": map[string]any{"path": `C:\work\main.go`}, "line": 4, "column": 1},
			}})
		case "scopes":
			s.respond(req, map[string]any{"scopes": []map[string]any{
				{"name": "Locals", "variablesReference": 1000},
			}})
		case "variables":
			s.respond(req, map[string]any{"variables": []map[string]any{
				{"name": "x", "value": "1", "variablesReference": 0},
			}})
		default:
			s.respondError(req, "unexpected request "+req.command)
		}
	})

	c, _ := newTestDebugController(t, srv)
	// Mimic several UI frames before the first response arrives.
	c.RequestRefresh()
	c.RequestRefresh()
	c.RequestRefresh()

	deadline := time.Now().Add(10 * time.Second)
	for !c.Snapshot().RefreshDone {
		if time.Now().After(deadline) {
			t.Fatalf("refresh never completed (requests=%d)", requests.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("stackTrace requests = %d, want exactly 1 for one stop", got)
	}
	snap := c.Snapshot()
	if len(snap.Scopes) != 1 || len(snap.Variables[1000]) != 1 {
		t.Errorf("refresh data missing: scopes=%+v vars=%+v", snap.Scopes, snap.Variables)
	}

	// A loaded stop is stable: later frames must not issue another refresh.
	c.RequestRefresh()
	time.Sleep(50 * time.Millisecond)
	if got := requests.Load(); got != 1 {
		t.Errorf("loaded stop re-refreshed: stackTrace requests = %d", got)
	}
}

// TestDebugRefreshStaleResponseDiscarded exercises the epoch end to end: the
// stackTrace response is held until a new stop event arrives, and the late
// frames must not replace the newer stop's empty state.
func TestDebugRefreshStaleResponseDiscarded(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	srv := newDebugTestServer(t, func(s *debugTestServer, req debugTestRequest) {
		switch req.command {
		case "stackTrace":
			select {
			case <-arrived:
			default:
				close(arrived)
			}
			<-release
			s.respond(req, map[string]any{"stackFrames": []map[string]any{
				{"id": 100, "name": "stale.frame", "source": map[string]any{"path": `C:\work\main.go`}, "line": 99},
			}})
		default:
			s.respondError(req, "unexpected request "+req.command)
		}
	})

	c, _ := newTestDebugController(t, srv)
	gen := c.currentGeneration()
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done <- c.refreshStop(ctx, 7, gen)
	}()

	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("fake adapter never received stackTrace")
	}

	// A new stop event while the old stackTrace is in flight.
	c.handleEvent(1, dap.Event{
		Event: dap.EventStopped,
		Body:  json.RawMessage(`{"reason":"step","threadId":9}`),
	})
	close(release)

	select {
	case err := <-done:
		if err != nil && !strings.Contains(err.Error(), "superseded") {
			t.Fatalf("refreshStop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refreshStop did not return")
	}

	snap := c.Snapshot()
	if snap.Frames != nil {
		t.Fatalf("stale frames overwrote the new stop: %+v", snap.Frames)
	}
	if snap.ThreadID != 9 || snap.Reason != "step" {
		t.Errorf("new stop state = %+v", snap)
	}
}
