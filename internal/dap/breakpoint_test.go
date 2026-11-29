package dap

import (
	"encoding/json"
	"testing"
)

// TestBreakpointEventDecoding checks that the adapter's breakpoint event body
// (reason plus the breakpoint object with verified line/message) is decoded;
// the controller relies on it for verification changes that do not come back
// through a setBreakpoints response.
func TestBreakpointEventDecoding(t *testing.T) {
	ev := Event{
		Event: EventBreakpoint,
		Body: json.RawMessage(`{
			"reason": "changed",
			"breakpoint": {
				"id": 7,
				"verified": true,
				"message": "",
				"source": {"path": "C:\\work\\main.go", "name": "main.go"},
				"line": 42,
				"column": 3
			}
		}`),
	}
	got, err := ev.Breakpoint()
	if err != nil {
		t.Fatalf("Breakpoint(): %v", err)
	}
	if got.Reason != "changed" {
		t.Errorf("Reason = %q, want changed", got.Reason)
	}
	if got.Breakpoint.ID != 7 || !got.Breakpoint.Verified {
		t.Errorf("Breakpoint = %+v", got.Breakpoint)
	}
	if got.Breakpoint.Line != 42 || got.Breakpoint.Column != 3 {
		t.Errorf("breakpoint line/column = %d/%d, want 42/3", got.Breakpoint.Line, got.Breakpoint.Column)
	}
	if got.Breakpoint.Source.Path != `C:\work\main.go` {
		t.Errorf("source path = %q", got.Breakpoint.Source.Path)
	}

	// A rejected breakpoint carries the adapter's warning message.
	rejected := Event{
		Event: EventBreakpoint,
		Body:  json.RawMessage(`{"reason":"changed","breakpoint":{"id":8,"verified":false,"message":"no code at line 9","line":9}}`),
	}
	got, err = rejected.Breakpoint()
	if err != nil {
		t.Fatalf("Breakpoint() rejected: %v", err)
	}
	if got.Breakpoint.Verified || got.Breakpoint.Message != "no code at line 9" {
		t.Errorf("rejected breakpoint = %+v", got.Breakpoint)
	}

	// Wrong event names and malformed bodies are errors.
	if _, err := (Event{Event: EventStopped, Body: json.RawMessage(`{}`)}).Breakpoint(); err == nil {
		t.Error("Breakpoint() accepted a stopped event")
	}
	if _, err := (Event{Event: EventBreakpoint, Body: json.RawMessage(`{`)}).Breakpoint(); err == nil {
		t.Error("Breakpoint() accepted malformed JSON")
	}
	// An empty body is valid and yields a zero breakpoint.
	empty, err := (Event{Event: EventBreakpoint, Body: json.RawMessage(`{}`)}).Breakpoint()
	if err != nil {
		t.Fatalf("Breakpoint() empty body: %v", err)
	}
	if empty.Reason != "" || empty.Breakpoint.Verified || empty.Breakpoint.ID != 0 {
		t.Errorf("empty breakpoint event = %+v", empty)
	}
}
