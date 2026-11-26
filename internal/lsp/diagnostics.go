package lsp

import "encoding/json"

// diagnosticsSnapshot is the last publishDiagnostics payload for one URI.
type diagnosticsSnapshot struct {
	items   []Diagnostic
	version int
}

// Diagnostics returns a copy of the most recent diagnostics snapshot published
// for uri, or nil when no notification has been received for it yet.
//
// The returned slice is a fresh copy, so callers may retain or modify it
// without affecting the client. The Diagnostic values themselves are shallow
// copies; Code may still reference decoded JSON data shared with the snapshot.
func (c *Client) Diagnostics(uri string) []Diagnostic {
	c.mu.Lock()
	defer c.mu.Unlock()
	snapshot, ok := c.diagnostics[uri]
	if !ok {
		return nil
	}
	return append([]Diagnostic(nil), snapshot.items...)
}

// DiagnosticsVersion returns the document version reported by the server with
// the last diagnostics snapshot for uri, or 0 when no version was reported (or
// no snapshot exists yet).
func (c *Client) DiagnosticsVersion(uri string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.diagnostics[uri].version
}

// SetOnDiagnostics installs the callback invoked when the diagnostics snapshot
// for a URI is updated. Passing nil unsubscribes. See Client.OnDiagnostics for
// the callback's concurrency requirements.
func (c *Client) SetOnDiagnostics(fn func(uri string)) {
	c.mu.Lock()
	c.OnDiagnostics = fn
	c.mu.Unlock()
}

// handlePublishDiagnostics updates the snapshot for a
// textDocument/publishDiagnostics notification and invokes the callback.
func (c *Client) handlePublishDiagnostics(params json.RawMessage) {
	var published publishDiagnosticsParams
	if err := json.Unmarshal(params, &published); err != nil || published.URI == "" {
		return
	}
	version := 0
	if published.Version != nil {
		version = *published.Version
	}
	items := append([]Diagnostic(nil), published.Diagnostics...)

	c.mu.Lock()
	if c.diagnostics == nil {
		c.diagnostics = make(map[string]diagnosticsSnapshot)
	}
	c.diagnostics[published.URI] = diagnosticsSnapshot{items: items, version: version}
	callback := c.OnDiagnostics
	c.mu.Unlock()

	if callback != nil {
		callback(published.URI)
	}
}
