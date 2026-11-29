package dap

import (
	"encoding/json"
	"fmt"
)

// Event names emitted by Delve's DAP adapter.
const (
	EventInitialized  = "initialized"
	EventStopped      = "stopped"
	EventContinued    = "continued"
	EventExited       = "exited"
	EventTerminated   = "terminated"
	EventOutput       = "output"
	EventBreakpoint   = "breakpoint"
	EventModule       = "module"
	EventLoadedSource = "loadedSource"
	EventProcess      = "process"
	EventThread       = "thread"
)

// Event is a DAP event sent by the adapter. The Body is kept raw; the helper
// methods (Stopped, Output, Exited, Terminated, Initialized) decode it into a
// typed payload.
type Event struct {
	// Event is the event name, one of the Event* constants, e.g. "stopped".
	Event string
	// Body is the raw JSON event body.
	Body json.RawMessage
	// Seq is the adapter-assigned sequence number of the event message.
	Seq int
}

// Source describes a source file referenced by the adapter.
type Source struct {
	Name            string `json:"name,omitempty"`
	Path            string `json:"path,omitempty"`
	SourceReference int    `json:"sourceReference,omitempty"`
}

// Thread is a thread reported by the adapter.
type Thread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// StackFrame is one frame of a thread's call stack.
type StackFrame struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Source Source `json:"source"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// Scope is a named group of variables belonging to a stack frame.
type Scope struct {
	Name               string `json:"name"`
	VariablesReference int    `json:"variablesReference"`
	NamedVariables     int    `json:"namedVariables,omitempty"`
	IndexedVariables   int    `json:"indexedVariables,omitempty"`
	Expensive          bool   `json:"expensive,omitempty"`
}

// Variable is a variable in a scope, a child of another variable, or the
// result of an Evaluate.
type Variable struct {
	Name               string `json:"name"`
	Value              string `json:"value"`
	Type               string `json:"type,omitempty"`
	VariablesReference int    `json:"variablesReference"`
	NamedVariables     int    `json:"namedVariables,omitempty"`
	IndexedVariables   int    `json:"indexedVariables,omitempty"`
}

// Breakpoint is a breakpoint reported by the adapter.
type Breakpoint struct {
	ID       int    `json:"id,omitempty"`
	Verified bool   `json:"verified"`
	Message  string `json:"message,omitempty"`
	Source   Source `json:"source"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

// ExceptionBreakpointFilter describes one filter accepted by
// SetExceptionBreakpoints.
type ExceptionBreakpointFilter struct {
	Filter               string `json:"filter"`
	Label                string `json:"label"`
	Default              bool   `json:"default,omitempty"`
	SupportsCondition    bool   `json:"supportsCondition,omitempty"`
	ConditionDescription string `json:"conditionDescription,omitempty"`
}

// Capabilities is the body of the response to an initialize request.
type Capabilities struct {
	SupportsConfigurationDoneRequest  bool                        `json:"supportsConfigurationDoneRequest"`
	SupportsFunctionBreakpoints       bool                        `json:"supportsFunctionBreakpoints"`
	SupportsConditionalBreakpoints    bool                        `json:"supportsConditionalBreakpoints"`
	SupportsHitConditionalBreakpoints bool                        `json:"supportsHitConditionalBreakpoints"`
	SupportsEvaluateForHovers         bool                        `json:"supportsEvaluateForHovers"`
	SupportsSetVariable               bool                        `json:"supportsSetVariable"`
	SupportsSetExpression             bool                        `json:"supportsSetExpression"`
	SupportsRestartRequest            bool                        `json:"supportsRestartRequest"`
	SupportsRestartFrame              bool                        `json:"supportsRestartFrame"`
	SupportsStepBack                  bool                        `json:"supportsStepBack"`
	SupportsExceptionInfoRequest      bool                        `json:"supportsExceptionInfoRequest"`
	SupportsTerminateRequest          bool                        `json:"supportsTerminateRequest"`
	SupportsTerminateDebuggee         bool                        `json:"supportsTerminateDebuggee"`
	SupportsDelayedStackTraceLoading  bool                        `json:"supportsDelayedStackTraceLoading"`
	SupportsLoadedSourcesRequest      bool                        `json:"supportsLoadedSourcesRequest"`
	SupportsLogPoints                 bool                        `json:"supportsLogPoints"`
	SupportsCompletionsRequest        bool                        `json:"supportsCompletionsRequest"`
	SupportsModulesRequest            bool                        `json:"supportsModulesRequest"`
	ExceptionBreakpointFilters        []ExceptionBreakpointFilter `json:"exceptionBreakpointFilters,omitempty"`
}

// LaunchResponse is the body of a launch response. The standard DAP launch
// response carries no fields; Delve may add adapter-specific ones in the
// future, which are ignored.
type LaunchResponse struct{}

// SetBreakpointsResponse is the body of a setBreakpoints response.
type SetBreakpointsResponse struct {
	Breakpoints []Breakpoint `json:"breakpoints"`
}

// StoppedEvent is the body of a "stopped" event.
type StoppedEvent struct {
	Reason            string `json:"reason"`
	Description       string `json:"description,omitempty"`
	Text              string `json:"text,omitempty"`
	ThreadID          int    `json:"threadId,omitempty"`
	AllThreadsStopped bool   `json:"allThreadsStopped,omitempty"`
	HitBreakpointIDs  []int  `json:"hitBreakpointIds,omitempty"`
}

// OutputEvent is the body of an "output" event.
type OutputEvent struct {
	Category string `json:"category,omitempty"`
	Output   string `json:"output"`
}

// ExitedEvent is the body of an "exited" event.
type ExitedEvent struct {
	ExitCode int `json:"exitCode"`
}

// TerminatedEvent is the body of a "terminated" event.
type TerminatedEvent struct{}

// BreakpointEvent is the body of a "breakpoint" event. The adapter sends it
// when a breakpoint is added, changed or removed outside a setBreakpoints
// response, for example when Delve binds a pending breakpoint to real code.
type BreakpointEvent struct {
	Reason     string     `json:"reason,omitempty"`
	Breakpoint Breakpoint `json:"breakpoint"`
}

// InitializedEvent is the body of an "initialized" event.
type InitializedEvent struct{}

// decodeBody decodes body into v, treating an absent or JSON null body as an
// empty payload.
func decodeBody(body json.RawMessage, v any) error {
	if len(body) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode body: %w", err)
	}
	return nil
}

// decodeEvent decodes e.Body into v, first checking that e is the named event.
func (e Event) decodeEvent(name string, v any) error {
	if e.Event != name {
		return fmt.Errorf("dap: event %q is not a %q event", e.Event, name)
	}
	return decodeBody(e.Body, v)
}

// Stopped decodes e as a "stopped" event.
func (e Event) Stopped() (StoppedEvent, error) {
	var out StoppedEvent
	err := e.decodeEvent(EventStopped, &out)
	return out, err
}

// Output decodes e as an "output" event.
func (e Event) Output() (OutputEvent, error) {
	var out OutputEvent
	err := e.decodeEvent(EventOutput, &out)
	return out, err
}

// Exited decodes e as an "exited" event.
func (e Event) Exited() (ExitedEvent, error) {
	var out ExitedEvent
	err := e.decodeEvent(EventExited, &out)
	return out, err
}

// Breakpoint decodes e as a "breakpoint" event.
func (e Event) Breakpoint() (BreakpointEvent, error) {
	var out BreakpointEvent
	err := e.decodeEvent(EventBreakpoint, &out)
	return out, err
}

// Terminated decodes e as a "terminated" event.
func (e Event) Terminated() (TerminatedEvent, error) {
	var out TerminatedEvent
	err := e.decodeEvent(EventTerminated, &out)
	return out, err
}

// Initialized decodes e as an "initialized" event.
func (e Event) Initialized() (InitializedEvent, error) {
	var out InitializedEvent
	err := e.decodeEvent(EventInitialized, &out)
	return out, err
}
