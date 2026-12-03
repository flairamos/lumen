package dap

import (
	"context"
	"errors"
	"fmt"
)

// initializeArguments is the DAP initialize request payload.
type initializeArguments struct {
	ClientID             string `json:"clientID"`
	AdapterID            string `json:"adapterID"`
	LinesStartAt1        bool   `json:"linesStartAt1"`
	ColumnsStartAt1      bool   `json:"columnsStartAt1"`
	PathFormat           string `json:"pathFormat"`
	SupportsVariableType bool   `json:"supportsVariableType"`
}

// threadArguments is the payload shared by thread-scoped requests.
type threadArguments struct {
	ThreadID int `json:"threadId"`
}

type setBreakpointsArguments struct {
	Source      Source             `json:"source"`
	Breakpoints []sourceBreakpoint `json:"breakpoints"`
}

type sourceBreakpoint struct {
	Line         int    `json:"line"`
	Column       int    `json:"column,omitempty"`
	Condition    string `json:"condition,omitempty"`
	HitCondition string `json:"hitCondition,omitempty"`
	LogMessage   string `json:"logMessage,omitempty"`
}

type setExceptionBreakpointsArguments struct {
	Filters []string `json:"filters"`
}

type stackTraceArguments struct {
	ThreadID   int `json:"threadId"`
	StartFrame int `json:"startFrame,omitempty"`
	Levels     int `json:"levels,omitempty"`
}

type scopesArguments struct {
	FrameID int `json:"frameId"`
}

type variablesArguments struct {
	VariablesReference int `json:"variablesReference"`
}

type evaluateArguments struct {
	Expression string `json:"expression"`
	FrameID    int    `json:"frameId,omitempty"`
}

type disconnectArguments struct {
	TerminateDebuggee bool `json:"terminateDebuggee"`
	Restart           bool `json:"restart,omitempty"`
}

// Initialize performs the DAP handshake. It identifies the client as "lumen",
// targets the "go" adapter and announces 1-based line/column numbering, path
// sources and variable type support.
func (c *Client) Initialize(ctx context.Context) (*Capabilities, error) {
	body, err := c.send(ctx, "initialize", initializeArguments{
		ClientID:             "lumen",
		AdapterID:            "go",
		LinesStartAt1:        true,
		ColumnsStartAt1:      true,
		PathFormat:           "path",
		SupportsVariableType: true,
	})
	if err != nil {
		return nil, err
	}
	var caps Capabilities
	if err := decodeBody(body, &caps); err != nil {
		return nil, fmt.Errorf("dap initialize: %w", err)
	}
	return &caps, nil
}

// Launch starts the debuggee. args is passed to the adapter verbatim; for
// Delve it typically contains name, type, request, mode, program and
// stopOnEntry.
func (c *Client) Launch(ctx context.Context, args map[string]any) (*LaunchResponse, error) {
	if args == nil {
		args = map[string]any{}
	}
	body, err := c.send(ctx, "launch", args)
	if err != nil {
		return nil, err
	}
	var res LaunchResponse
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap launch: %w", err)
	}
	return &res, nil
}

// BreakpointSpec is one breakpoint to send to the adapter. Condition is the
// expression the debugger evaluates before stopping; an empty string means an
// unconditional breakpoint.
type BreakpointSpec struct {
	Line      int
	Condition string
}

// SetBreakpoints replaces the breakpoints in file with one unconditional
// breakpoint per line. It is the simple form used by tests and callers that do
// not need conditions.
func (c *Client) SetBreakpoints(ctx context.Context, file string, lines []int) (*SetBreakpointsResponse, error) {
	specs := make([]BreakpointSpec, len(lines))
	for i, line := range lines {
		specs[i] = BreakpointSpec{Line: line}
	}
	return c.SetBreakpointsWithConditions(ctx, file, specs)
}

// SetBreakpointsWithConditions sends line + condition pairs. The file path is
// sent exactly as given (source.path). The returned breakpoints carry the
// adapter's verified status and resolved lines.
func (c *Client) SetBreakpointsWithConditions(ctx context.Context, file string, specs []BreakpointSpec) (*SetBreakpointsResponse, error) {
	if file == "" {
		return nil, errors.New("dap setBreakpoints: empty source path")
	}
	breakpoints := make([]sourceBreakpoint, len(specs))
	for i, spec := range specs {
		breakpoints[i] = sourceBreakpoint{Line: spec.Line, Condition: spec.Condition}
	}
	body, err := c.send(ctx, "setBreakpoints", setBreakpointsArguments{
		Source:      Source{Path: file},
		Breakpoints: breakpoints,
	})
	if err != nil {
		return nil, err
	}
	var res SetBreakpointsResponse
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap setBreakpoints: %w", err)
	}
	return &res, nil
}

// SetExceptionBreakpoints configures which exception filters stop the
// debuggee (Delve uses e.g. "unrecovered").
func (c *Client) SetExceptionBreakpoints(ctx context.Context, filters []string) error {
	if filters == nil {
		filters = []string{}
	}
	_, err := c.send(ctx, "setExceptionBreakpoints", setExceptionBreakpointsArguments{Filters: filters})
	return err
}

// ConfigurationDone tells the adapter that the client finished configuring
// breakpoints and is ready for the debuggee to run.
func (c *Client) ConfigurationDone(ctx context.Context) error {
	_, err := c.send(ctx, "configurationDone", nil)
	return err
}

// Threads returns the debuggee's threads.
func (c *Client) Threads(ctx context.Context) ([]Thread, error) {
	body, err := c.send(ctx, "threads", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Threads []Thread `json:"threads"`
	}
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap threads: %w", err)
	}
	return res.Threads, nil
}

// StackTrace returns the call stack of the given thread, innermost frame
// first.
func (c *Client) StackTrace(ctx context.Context, threadID int) ([]StackFrame, error) {
	body, err := c.send(ctx, "stackTrace", stackTraceArguments{ThreadID: threadID})
	if err != nil {
		return nil, err
	}
	var res struct {
		StackFrames []StackFrame `json:"stackFrames"`
		TotalFrames int          `json:"totalFrames,omitempty"`
	}
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap stackTrace: %w", err)
	}
	return res.StackFrames, nil
}

// Scopes returns the variable scopes of the given stack frame.
func (c *Client) Scopes(ctx context.Context, frameID int) ([]Scope, error) {
	body, err := c.send(ctx, "scopes", scopesArguments{FrameID: frameID})
	if err != nil {
		return nil, err
	}
	var res struct {
		Scopes []Scope `json:"scopes"`
	}
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap scopes: %w", err)
	}
	return res.Scopes, nil
}

// Variables returns the variables referenced by variablesReference (a scope or
// a previous variable/Evaluate result).
func (c *Client) Variables(ctx context.Context, variablesReference int) ([]Variable, error) {
	body, err := c.send(ctx, "variables", variablesArguments{VariablesReference: variablesReference})
	if err != nil {
		return nil, err
	}
	var res struct {
		Variables []Variable `json:"variables"`
	}
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap variables: %w", err)
	}
	return res.Variables, nil
}

// sendThreadCommand issues a request that only touches one thread.
func (c *Client) sendThreadCommand(ctx context.Context, command string, threadID int) error {
	_, err := c.send(ctx, command, threadArguments{ThreadID: threadID})
	return err
}

// Continue resumes the given thread.
func (c *Client) Continue(ctx context.Context, threadID int) error {
	return c.sendThreadCommand(ctx, "continue", threadID)
}

// Next resumes the given thread until the next line (step over).
func (c *Client) Next(ctx context.Context, threadID int) error {
	return c.sendThreadCommand(ctx, "next", threadID)
}

// StepIn resumes the given thread and stops at the next call (step in).
func (c *Client) StepIn(ctx context.Context, threadID int) error {
	return c.sendThreadCommand(ctx, "stepIn", threadID)
}

// StepOut resumes the given thread until the current function returns.
func (c *Client) StepOut(ctx context.Context, threadID int) error {
	return c.sendThreadCommand(ctx, "stepOut", threadID)
}

// Pause asks the adapter to pause the given thread.
func (c *Client) Pause(ctx context.Context, threadID int) error {
	return c.sendThreadCommand(ctx, "pause", threadID)
}

// Evaluate evaluates expr in the context of frameID (0 means no specific
// frame). The returned Variable's Value is the formatted result; a non-zero
// VariablesReference means the result can be expanded with Variables.
func (c *Client) Evaluate(ctx context.Context, expr string, frameID int) (*Variable, error) {
	body, err := c.send(ctx, "evaluate", evaluateArguments{Expression: expr, FrameID: frameID})
	if err != nil {
		return nil, err
	}
	var res struct {
		Result             string `json:"result"`
		Type               string `json:"type"`
		VariablesReference int    `json:"variablesReference"`
		NamedVariables     int    `json:"namedVariables"`
		IndexedVariables   int    `json:"indexedVariables"`
	}
	if err := decodeBody(body, &res); err != nil {
		return nil, fmt.Errorf("dap evaluate: %w", err)
	}
	return &Variable{
		Name:               expr,
		Value:              res.Result,
		Type:               res.Type,
		VariablesReference: res.VariablesReference,
		NamedVariables:     res.NamedVariables,
		IndexedVariables:   res.IndexedVariables,
	}, nil
}

// Disconnect detaches from the debuggee. When terminateDebuggee is true
// Delve kills the debuggee process; false merely detaches (and the debuggee
// keeps running).
func (c *Client) Disconnect(ctx context.Context, terminateDebuggee bool) error {
	_, err := c.send(ctx, "disconnect", disconnectArguments{TerminateDebuggee: terminateDebuggee})
	return err
}
