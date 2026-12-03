package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testTimeout = 5 * time.Second

// recordedRequest is a request as seen by the fake server.
type recordedRequest struct {
	seq       int
	command   string
	arguments json.RawMessage
}

// fakeServer is a minimal DAP server: it accepts one connection, reads
// Content-Length framed requests and lets the test respond to them. It does
// not depend on Delve.
type fakeServer struct {
	t  *testing.T
	ln net.Listener

	mu       sync.Mutex
	conn     net.Conn
	requests []*recordedRequest
	sendSeq  int

	writeMu sync.Mutex
	done    chan struct{}
}

// newFakeServer starts a fake DAP server on 127.0.0.1:0. handler is called for
// every request received; if it is nil, every request is answered with an empty
// successful response. The server is closed automatically when the test ends.
func newFakeServer(t *testing.T, handler func(*fakeServer, *recordedRequest)) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fake server: listen: %v", err)
	}
	s := &fakeServer{t: t, ln: ln, done: make(chan struct{})}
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
			req, err := readTestRequest(reader)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.requests = append(s.requests, req)
			s.mu.Unlock()
			if handler == nil {
				s.respond(req, struct{}{})
				continue
			}
			handler(s, req)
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
		case <-time.After(testTimeout):
			t.Errorf("fake server did not shut down")
		}
	})
	return s
}

func (s *fakeServer) addr() string { return s.ln.Addr().String() }

// request returns the i-th request received by the server.
func (s *fakeServer) request(t *testing.T, i int) *recordedRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 || i >= len(s.requests) {
		t.Fatalf("request %d not recorded (have %d)", i, len(s.requests))
	}
	return s.requests[i]
}

// writeMessage writes one framed JSON message to the client.
func (s *fakeServer) writeMessage(msg map[string]any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	s.sendSeq++
	msg["seq"] = s.sendSeq
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return
	}
	body, err := json.Marshal(msg)
	if err != nil {
		s.t.Errorf("fake server: marshal message: %v", err)
		return
	}
	if _, err := fmt.Fprintf(conn, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		// The client may go away while the test tears down; nothing to do.
		return
	}
}

// respond sends a successful response to req with the given body.
func (s *fakeServer) respond(req *recordedRequest, body any) {
	s.writeMessage(map[string]any{
		"type":        "response",
		"request_seq": req.seq,
		"command":     req.command,
		"success":     true,
		"body":        body,
	})
}

// respondError sends a failed response to req.
func (s *fakeServer) respondError(req *recordedRequest, message string) {
	s.writeMessage(map[string]any{
		"type":        "response",
		"request_seq": req.seq,
		"command":     req.command,
		"success":     false,
		"message":     message,
	})
}

// sendEvent sends a DAP event to the client.
func (s *fakeServer) sendEvent(name string, body any) {
	s.writeMessage(map[string]any{"type": "event", "event": name, "body": body})
}

// readTestRequest reads and decodes one framed request. It is deliberately
// implemented independently of the client's readFrame so that the encoding
// path is exercised end-to-end. Like Delve's decoder it accepts only a single
// "Content-Length: <n>\r\n\r\n" header.
func readTestRequest(r *bufio.Reader) (*recordedRequest, error) {
	contentLength := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("malformed header %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			return nil, fmt.Errorf("unexpected header %q: only Content-Length is allowed", line)
		}
		if contentLength >= 0 {
			return nil, fmt.Errorf("duplicate Content-Length header")
		}
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("invalid Content-Length %q: %w", value, err)
		}
		contentLength = n
	}
	if contentLength < 0 {
		return nil, errors.New("missing Content-Length header")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var msg struct {
		Seq       int             `json:"seq"`
		Type      string          `json:"type"`
		Command   string          `json:"command"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return nil, fmt.Errorf("decode request: %w", err)
	}
	if msg.Type != "request" {
		return nil, fmt.Errorf("message type = %q, want request", msg.Type)
	}
	return &recordedRequest{seq: msg.Seq, command: msg.Command, arguments: msg.Arguments}, nil
}

// dialFake starts a fake server and returns a client connected to it.
func dialFake(t *testing.T, handler func(*fakeServer, *recordedRequest)) (*Client, *fakeServer) {
	t.Helper()
	srv := newFakeServer(t, handler)
	c, err := Dial(srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, srv
}

// testContext returns a context that expires before the test times out.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	return ctx
}

// nextEvent waits for the next event on the client's event channel.
func nextEvent(t *testing.T, c *Client) Event {
	t.Helper()
	select {
	case ev, ok := <-c.Events():
		if !ok {
			t.Fatal("events channel was closed")
		}
		return ev
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for an event")
		return Event{}
	}
}

func TestInitialize(t *testing.T) {
	c, srv := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		if req.command != "initialize" {
			s.t.Errorf("command = %q, want initialize", req.command)
		}
		s.respond(req, map[string]any{
			"supportsConfigurationDoneRequest": true,
			"supportsFunctionBreakpoints":      false,
			"supportsSetVariable":              true,
			"supportsTerminateRequest":         true,
			"supportsTerminateDebuggee":        true,
			"supportsExceptionInfoRequest":     true,
			"exceptionBreakpointFilters": []map[string]any{
				{"filter": "unrecovered", "label": "Unrecovered panics"},
			},
		})
	})

	caps, err := c.Initialize(testContext(t))
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if !caps.SupportsConfigurationDoneRequest {
		t.Errorf("SupportsConfigurationDoneRequest = false, want true")
	}
	if caps.SupportsFunctionBreakpoints {
		t.Errorf("SupportsFunctionBreakpoints = true, want false")
	}
	if !caps.SupportsSetVariable {
		t.Errorf("SupportsSetVariable = false, want true")
	}
	if !caps.SupportsTerminateDebuggee {
		t.Errorf("SupportsTerminateDebuggee = false, want true")
	}
	if len(caps.ExceptionBreakpointFilters) != 1 ||
		caps.ExceptionBreakpointFilters[0].Filter != "unrecovered" {
		t.Errorf("ExceptionBreakpointFilters = %+v", caps.ExceptionBreakpointFilters)
	}

	req := srv.request(t, 0)
	if req.seq != 1 {
		t.Errorf("initialize seq = %d, want 1 (atomic sequence starts at 1)", req.seq)
	}
	var args struct {
		ClientID             string `json:"clientID"`
		AdapterID            string `json:"adapterID"`
		LinesStartAt1        bool   `json:"linesStartAt1"`
		ColumnsStartAt1      bool   `json:"columnsStartAt1"`
		PathFormat           string `json:"pathFormat"`
		SupportsVariableType bool   `json:"supportsVariableType"`
	}
	if err := json.Unmarshal(req.arguments, &args); err != nil {
		t.Fatalf("decode initialize arguments: %v", err)
	}
	if args.ClientID != "lumen" {
		t.Errorf("clientID = %q, want lumen", args.ClientID)
	}
	if args.AdapterID != "go" {
		t.Errorf("adapterID = %q, want go", args.AdapterID)
	}
	if !args.LinesStartAt1 || !args.ColumnsStartAt1 {
		t.Errorf("linesStartAt1/columnsStartAt1 = %v/%v, want true/true", args.LinesStartAt1, args.ColumnsStartAt1)
	}
	if args.PathFormat != "path" {
		t.Errorf("pathFormat = %q, want path", args.PathFormat)
	}
	if !args.SupportsVariableType {
		t.Errorf("supportsVariableType = false, want true")
	}
}

func TestSetBreakpoints(t *testing.T) {
	const file = `D:\gitrepo\lumen\测试 dir\main.go`
	c, srv := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		if req.command != "setBreakpoints" {
			s.t.Errorf("command = %q, want setBreakpoints", req.command)
		}
		s.respond(req, map[string]any{
			"breakpoints": []map[string]any{
				{"id": 11, "verified": true, "line": 3, "source": map[string]any{"path": file}},
				{"id": 12, "verified": false, "message": "no code at line 8", "line": 8},
			},
		})
	})

	res, err := c.SetBreakpoints(testContext(t), file, []int{3, 8})
	if err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if len(res.Breakpoints) != 2 {
		t.Fatalf("got %d breakpoints in response, want 2", len(res.Breakpoints))
	}
	if res.Breakpoints[0].ID != 11 || !res.Breakpoints[0].Verified || res.Breakpoints[0].Line != 3 {
		t.Errorf("breakpoints[0] = %+v", res.Breakpoints[0])
	}
	if res.Breakpoints[0].Source.Path != file {
		t.Errorf("breakpoints[0].source.path = %q, want %q", res.Breakpoints[0].Source.Path, file)
	}
	if res.Breakpoints[1].Verified || res.Breakpoints[1].Message != "no code at line 8" {
		t.Errorf("breakpoints[1] = %+v", res.Breakpoints[1])
	}

	// The request must carry source.path verbatim and one breakpoint per line.
	var args struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Breakpoints []struct {
			Line int `json:"line"`
		} `json:"breakpoints"`
	}
	first := srv.request(t, 0)
	if err := json.Unmarshal(first.arguments, &args); err != nil {
		t.Fatalf("decode setBreakpoints arguments: %v", err)
	}
	if args.Source.Path != file {
		t.Errorf("source.path = %q, want %q (must be sent verbatim)", args.Source.Path, file)
	}
	wantLines := []int{3, 8}
	if len(args.Breakpoints) != len(wantLines) {
		t.Fatalf("got %d breakpoints in request, want %d", len(args.Breakpoints), len(wantLines))
	}
	for i, want := range wantLines {
		if args.Breakpoints[i].Line != want {
			t.Errorf("breakpoints[%d].line = %d, want %d", i, args.Breakpoints[i].Line, want)
		}
	}

	// An empty line set must be sent as [] rather than null.
	if _, err := c.SetBreakpoints(testContext(t), file, nil); err != nil {
		t.Fatalf("SetBreakpoints(nil): %v", err)
	}
	raw := string(srv.request(t, 1).arguments)
	if !strings.Contains(raw, `"breakpoints":[]`) {
		t.Errorf("nil lines encoded as %s, want an empty breakpoints array", raw)
	}
}

func TestStackTraceScopesVariables(t *testing.T) {
	const mainPath = `C:\work\main.go`
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		switch req.command {
		case "stackTrace":
			var args struct {
				ThreadID int `json:"threadId"`
			}
			if err := json.Unmarshal(req.arguments, &args); err != nil {
				s.t.Errorf("decode stackTrace arguments: %v", err)
			}
			if args.ThreadID != 7 {
				s.t.Errorf("stackTrace threadId = %d, want 7", args.ThreadID)
			}
			s.respond(req, map[string]any{
				"stackFrames": []map[string]any{
					{"id": 100, "name": "main.main", "source": map[string]any{"path": mainPath, "name": "main.go"}, "line": 12, "column": 5},
					{"id": 101, "name": "runtime.main", "source": map[string]any{"path": `C:\go\src\runtime\proc.go`}, "line": 250, "column": 1},
				},
				"totalFrames": 2,
			})
		case "scopes":
			var args struct {
				FrameID int `json:"frameId"`
			}
			if err := json.Unmarshal(req.arguments, &args); err != nil {
				s.t.Errorf("decode scopes arguments: %v", err)
			}
			if args.FrameID != 100 {
				s.t.Errorf("scopes frameId = %d, want 100", args.FrameID)
			}
			s.respond(req, map[string]any{
				"scopes": []map[string]any{
					{"name": "Locals", "variablesReference": 1000, "namedVariables": 2},
					{"name": "Globals", "variablesReference": 1001, "expensive": true},
				},
			})
		case "variables":
			var args struct {
				VariablesReference int `json:"variablesReference"`
			}
			if err := json.Unmarshal(req.arguments, &args); err != nil {
				s.t.Errorf("decode variables arguments: %v", err)
			}
			if args.VariablesReference != 1000 {
				s.t.Errorf("variablesReference = %d, want 1000", args.VariablesReference)
			}
			s.respond(req, map[string]any{
				"variables": []map[string]any{
					{"name": "x", "value": "42", "type": "int", "variablesReference": 0},
					{"name": "p", "value": "*main.Point {X:1, Y:2}", "type": "*main.Point", "variablesReference": 2000, "namedVariables": 2},
				},
			})
		default:
			s.t.Errorf("unexpected command %q", req.command)
			s.respond(req, struct{}{})
		}
	})

	frames, err := c.StackTrace(testContext(t), 7)
	if err != nil {
		t.Fatalf("StackTrace: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(frames))
	}
	if frames[0].ID != 100 || frames[0].Name != "main.main" || frames[0].Line != 12 || frames[0].Column != 5 {
		t.Errorf("frames[0] = %+v", frames[0])
	}
	if frames[0].Source.Path != mainPath {
		t.Errorf("frames[0].source.path = %q, want %q", frames[0].Source.Path, mainPath)
	}
	if frames[1].Name != "runtime.main" || frames[1].Line != 250 {
		t.Errorf("frames[1] = %+v", frames[1])
	}

	scopes, err := c.Scopes(testContext(t), 100)
	if err != nil {
		t.Fatalf("Scopes: %v", err)
	}
	if len(scopes) != 2 {
		t.Fatalf("got %d scopes, want 2", len(scopes))
	}
	if scopes[0].Name != "Locals" || scopes[0].VariablesReference != 1000 || scopes[0].NamedVariables != 2 {
		t.Errorf("scopes[0] = %+v", scopes[0])
	}
	if !scopes[1].Expensive {
		t.Errorf("scopes[1].Expensive = false, want true")
	}

	vars, err := c.Variables(testContext(t), 1000)
	if err != nil {
		t.Fatalf("Variables: %v", err)
	}
	if len(vars) != 2 {
		t.Fatalf("got %d variables, want 2", len(vars))
	}
	if vars[0].Name != "x" || vars[0].Value != "42" || vars[0].Type != "int" || vars[0].VariablesReference != 0 {
		t.Errorf("vars[0] = %+v", vars[0])
	}
	if vars[1].Name != "p" || vars[1].VariablesReference != 2000 || vars[1].NamedVariables != 2 {
		t.Errorf("vars[1] = %+v", vars[1])
	}
}

func TestEvents(t *testing.T) {
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		if req.command != "configurationDone" {
			s.t.Errorf("command = %q, want configurationDone", req.command)
		}
		s.sendEvent(EventInitialized, struct{}{})
		s.sendEvent(EventStopped, map[string]any{
			"reason":            "breakpoint",
			"threadId":          2,
			"allThreadsStopped": true,
			"hitBreakpointIds":  []int{11},
		})
		s.sendEvent(EventOutput, map[string]any{"category": "stdout", "output": "hello\n"})
		s.respond(req, struct{}{})
	})

	if err := c.ConfigurationDone(testContext(t)); err != nil {
		t.Fatalf("ConfigurationDone: %v", err)
	}

	ev := nextEvent(t, c)
	if ev.Event != EventInitialized {
		t.Errorf("event 0 = %q, want initialized", ev.Event)
	}
	if ev.Seq <= 0 {
		t.Errorf("initialized event seq = %d, want > 0", ev.Seq)
	}
	if len(ev.Body) == 0 {
		t.Errorf("initialized event body is empty, want raw JSON body")
	}
	if _, err := ev.Initialized(); err != nil {
		t.Errorf("Initialized(): %v", err)
	}

	ev = nextEvent(t, c)
	if ev.Event != EventStopped {
		t.Errorf("event 1 = %q, want stopped", ev.Event)
	}
	if _, err := ev.Initialized(); err == nil {
		t.Errorf("Initialized() accepted a stopped event, want type mismatch error")
	}
	stopped, err := ev.Stopped()
	if err != nil {
		t.Fatalf("Stopped(): %v", err)
	}
	if stopped.Reason != "breakpoint" || stopped.ThreadID != 2 || !stopped.AllThreadsStopped {
		t.Errorf("stopped = %+v", stopped)
	}
	if !reflect.DeepEqual(stopped.HitBreakpointIDs, []int{11}) {
		t.Errorf("stopped.HitBreakpointIDs = %v, want [11]", stopped.HitBreakpointIDs)
	}

	ev = nextEvent(t, c)
	if ev.Event != EventOutput {
		t.Errorf("event 2 = %q, want output", ev.Event)
	}
	output, err := ev.Output()
	if err != nil {
		t.Fatalf("Output(): %v", err)
	}
	if output.Category != "stdout" || output.Output != "hello\n" {
		t.Errorf("output = %+v", output)
	}
}

func TestEventHelpers(t *testing.T) {
	exited, err := (Event{Event: EventExited, Body: json.RawMessage(`{"exitCode":3}`)}).Exited()
	if err != nil {
		t.Fatalf("Exited(): %v", err)
	}
	if exited.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", exited.ExitCode)
	}

	// Empty bodies are valid for terminated/initialized events.
	if _, err := (Event{Event: EventTerminated}).Terminated(); err != nil {
		t.Errorf("Terminated() with empty body: %v", err)
	}
	if _, err := (Event{Event: EventInitialized, Body: json.RawMessage(`{}`)}).Initialized(); err != nil {
		t.Errorf("Initialized(): %v", err)
	}

	// Wrong event name must be rejected.
	if _, err := (Event{Event: EventOutput, Body: json.RawMessage(`{}`)}).Stopped(); err == nil {
		t.Error("Stopped() accepted an output event")
	}
	// Malformed body must be rejected.
	if _, err := (Event{Event: EventOutput, Body: json.RawMessage(`{`)}).Output(); err == nil {
		t.Error("Output() accepted malformed JSON")
	}
}

func TestErrorResponse(t *testing.T) {
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		switch req.command {
		case "evaluate":
			s.respondError(req, "could not find symbol value for nope")
		case "continue":
			s.respondError(req, "cannot continue while running")
		default:
			s.respond(req, struct{}{})
		}
	})

	_, err := c.Evaluate(testContext(t), "nope", 0)
	if err == nil {
		t.Fatal("Evaluate returned nil error for failed response")
	}
	want := "dap evaluate: could not find symbol value for nope"
	if err.Error() != want {
		t.Errorf("Evaluate error = %q, want %q", err.Error(), want)
	}

	err = c.Continue(testContext(t), 1)
	if err == nil {
		t.Fatal("Continue returned nil error for failed response")
	}
	want = "dap continue: cannot continue while running"
	if err.Error() != want {
		t.Errorf("Continue error = %q, want %q", err.Error(), want)
	}
}

func TestLaunchAndControlCommands(t *testing.T) {
	c, srv := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		s.respond(req, struct{}{})
	})
	ctx := testContext(t)

	launchArgs := map[string]any{
		"name":        "Lumen",
		"type":        "go",
		"request":     "launch",
		"mode":        "exec",
		"program":     `D:\work\lumen.exe`,
		"stopOnEntry": true,
	}
	if _, err := c.Launch(ctx, launchArgs); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := c.SetExceptionBreakpoints(ctx, []string{"unrecovered"}); err != nil {
		t.Fatalf("SetExceptionBreakpoints: %v", err)
	}
	if err := c.SetExceptionBreakpoints(ctx, nil); err != nil {
		t.Fatalf("SetExceptionBreakpoints(nil): %v", err)
	}
	if err := c.ConfigurationDone(ctx); err != nil {
		t.Fatalf("ConfigurationDone: %v", err)
	}
	if err := c.Continue(ctx, 2); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	if err := c.Next(ctx, 2); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if err := c.StepIn(ctx, 2); err != nil {
		t.Fatalf("StepIn: %v", err)
	}
	if err := c.StepOut(ctx, 2); err != nil {
		t.Fatalf("StepOut: %v", err)
	}
	if err := c.Pause(ctx, 2); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := c.Disconnect(ctx, false); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}

	wantCommands := []string{
		"launch", "setExceptionBreakpoints", "setExceptionBreakpoints",
		"configurationDone", "continue", "next", "stepIn", "stepOut", "pause",
		"disconnect",
	}
	for i, want := range wantCommands {
		req := srv.request(t, i)
		if req.command != want {
			t.Errorf("request %d command = %q, want %q", i, req.command, want)
		}
		if req.seq != i+1 {
			t.Errorf("request %d seq = %d, want %d", i, req.seq, i+1)
		}
	}

	var gotLaunch map[string]any
	if err := json.Unmarshal(srv.request(t, 0).arguments, &gotLaunch); err != nil {
		t.Fatalf("decode launch arguments: %v", err)
	}
	if !reflect.DeepEqual(gotLaunch, launchArgs) {
		t.Errorf("launch arguments = %#v, want %#v", gotLaunch, launchArgs)
	}

	var filters struct {
		Filters []string `json:"filters"`
	}
	if err := json.Unmarshal(srv.request(t, 1).arguments, &filters); err != nil {
		t.Fatalf("decode setExceptionBreakpoints arguments: %v", err)
	}
	if !reflect.DeepEqual(filters.Filters, []string{"unrecovered"}) {
		t.Errorf("filters = %v, want [unrecovered]", filters.Filters)
	}
	if raw := string(srv.request(t, 2).arguments); !strings.Contains(raw, `"filters":[]`) {
		t.Errorf("nil filters encoded as %s, want an empty filters array", raw)
	}

	for i := 4; i <= 8; i++ {
		var args struct {
			ThreadID int `json:"threadId"`
		}
		if err := json.Unmarshal(srv.request(t, i).arguments, &args); err != nil {
			t.Fatalf("decode thread arguments of %q: %v", wantCommands[i], err)
		}
		if args.ThreadID != 2 {
			t.Errorf("%s threadId = %d, want 2", wantCommands[i], args.ThreadID)
		}
	}

	// terminateDebuggee must be sent explicitly even when false, because the
	// protocol default is true (kill the debuggee).
	raw := string(srv.request(t, 9).arguments)
	if !strings.Contains(raw, `"terminateDebuggee":false`) {
		t.Errorf("disconnect arguments = %s, want explicit terminateDebuggee:false", raw)
	}
}

func TestOutOfOrderResponses(t *testing.T) {
	var collected []*recordedRequest
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		collected = append(collected, req)
		if len(collected) < 2 {
			return
		}
		// Answer in reverse order to prove responses are correlated by
		// request_seq rather than arrival order.
		for i := len(collected) - 1; i >= 0; i-- {
			r := collected[i]
			switch r.command {
			case "threads":
				s.respond(r, map[string]any{"threads": []map[string]any{{"id": 7, "name": "main"}}})
			case "stackTrace":
				s.respond(r, map[string]any{
					"stackFrames": []map[string]any{{"id": 100, "name": "f", "source": map[string]any{"path": "a.go"}, "line": 9, "column": 2}},
					"totalFrames": 1,
				})
			default:
				s.t.Errorf("unexpected command %q", r.command)
				s.respond(r, struct{}{})
			}
		}
	})

	ctx := testContext(t)
	type threadsResult struct {
		threads []Thread
		err     error
	}
	type framesResult struct {
		frames []StackFrame
		err    error
	}
	threadsCh := make(chan threadsResult, 1)
	framesCh := make(chan framesResult, 1)
	go func() {
		threads, err := c.Threads(ctx)
		threadsCh <- threadsResult{threads: threads, err: err}
	}()
	go func() {
		frames, err := c.StackTrace(ctx, 3)
		framesCh <- framesResult{frames: frames, err: err}
	}()

	tr := <-threadsCh
	if tr.err != nil {
		t.Fatalf("Threads: %v", tr.err)
	}
	if len(tr.threads) != 1 || tr.threads[0].ID != 7 || tr.threads[0].Name != "main" {
		t.Errorf("threads = %+v", tr.threads)
	}
	fr := <-framesCh
	if fr.err != nil {
		t.Fatalf("StackTrace: %v", fr.err)
	}
	if len(fr.frames) != 1 || fr.frames[0].ID != 100 || fr.frames[0].Name != "f" ||
		fr.frames[0].Source.Path != "a.go" || fr.frames[0].Line != 9 || fr.frames[0].Column != 2 {
		t.Errorf("frames = %+v", fr.frames)
	}
}

func TestContextTimeout(t *testing.T) {
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		switch req.command {
		case "evaluate":
			// Deliberately never answer this request.
		case "threads":
			s.respond(req, map[string]any{"threads": []map[string]any{{"id": 1, "name": "main"}}})
		default:
			s.respond(req, struct{}{})
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := c.Evaluate(ctx, "blocking()", 0)
	if err == nil {
		t.Fatal("Evaluate returned nil error for a timed out request")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context deadline exceeded", err)
	}
	if !strings.Contains(err.Error(), "dap evaluate:") {
		t.Errorf("error = %q, want it to name the evaluate command", err.Error())
	}

	// The abandoned call must not leak into the dispatch table: the client
	// keeps working for subsequent requests.
	threads, err := c.Threads(testContext(t))
	if err != nil {
		t.Fatalf("Threads after timeout: %v", err)
	}
	if len(threads) != 1 || threads[0].ID != 1 {
		t.Errorf("threads = %+v", threads)
	}
}

func TestCloseTerminatesReadLoop(t *testing.T) {
	c, _ := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		s.respond(req, struct{}{})
	})

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case ev, ok := <-c.Events():
		if ok {
			t.Fatalf("received event %+v after Close, want closed channel", ev)
		}
	case <-time.After(testTimeout):
		t.Fatal("events channel was not closed by Close")
	}

	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if _, err := c.Threads(context.Background()); err == nil {
		t.Fatal("request on a closed client succeeded")
	} else if !errors.Is(err, ErrClosed) {
		t.Errorf("error = %v, want ErrClosed", err)
	}
}

func TestDialError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	if c, err := Dial(addr); err == nil {
		_ = c.Close()
		t.Fatalf("Dial(%q) succeeded after the listener was closed", addr)
	}
}

func TestSetBreakpointsWithConditions(t *testing.T) {
	const file = `C:\repo\main.go`
	c, srv := dialFake(t, func(s *fakeServer, req *recordedRequest) {
		s.respond(req, map[string]any{"breakpoints": []map[string]any{
			{"id": 1, "verified": true, "line": 10},
			{"id": 2, "verified": true, "line": 20},
		}})
	})
	if _, err := c.SetBreakpointsWithConditions(testContext(t), file, []BreakpointSpec{
		{Line: 10, Condition: "i == 3"},
		{Line: 20},
	}); err != nil {
		t.Fatalf("SetBreakpointsWithConditions: %v", err)
	}
	var args struct {
		Breakpoints []struct {
			Line      int    `json:"line"`
			Condition string `json:"condition"`
		} `json:"breakpoints"`
	}
	if err := json.Unmarshal(srv.request(t, 0).arguments, &args); err != nil {
		t.Fatal(err)
	}
	if len(args.Breakpoints) != 2 {
		t.Fatalf("breakpoints = %+v", args.Breakpoints)
	}
	if args.Breakpoints[0].Line != 10 || args.Breakpoints[0].Condition != "i == 3" {
		t.Fatalf("first breakpoint = %+v", args.Breakpoints[0])
	}
	if args.Breakpoints[1].Line != 20 || args.Breakpoints[1].Condition != "" {
		t.Fatalf("second breakpoint = %+v", args.Breakpoints[1])
	}
}
