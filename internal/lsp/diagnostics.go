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

// ClearDiagnostics drops the snapshot for a closed document so a workspace
// with many open/close cycles does not retain every URI indefinitely.
func (c *Client) ClearDiagnostics(uri string) {
	c.mu.Lock()
	delete(c.diagnostics, uri)
	c.mu.Unlock()
}

// DiagnosticsVersion returns the document version reported by the server with
// the last diagnostics snapshot for uri, or 0 when no version was reported (or
// no snapshot exists yet).
func (c *Client) DiagnosticsVersion(uri string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.diagnostics[uri].version
}

// DocumentVersion returns the last document version sent to the server for uri
// and whether that document is currently tracked (opened and not yet closed).
func (c *Client) DocumentVersion(uri string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	version, ok := c.versions[uri]
	return version, ok
}

// SetOnDiagnostics installs the callback invoked when the diagnostics snapshot
// for a URI is updated. Passing nil unsubscribes. See Client.OnDiagnostics for
// the callback's concurrency requirements.
func (c *Client) SetOnDiagnostics(fn func(uri string)) {
	c.mu.Lock()
	c.OnDiagnostics = fn
	c.mu.Unlock()
}

// markDocumentChanged records the version just sent to the server and drops the
// diagnostics snapshot for the document.
//
// Diagnostics describe the text the server analysed. After a didChange that
// text is gone, and the editor maps diagnostic ranges by position onto the
// current buffer, so keeping the snapshot would paint squiggles over unrelated
// characters until the server publishes again. Clearing it here means "no
// diagnostics until gopls republishes", which is the honest answer. The
// callback is invoked (outside the lock) when a snapshot was actually dropped
// so the UI can remove the stale squiggles immediately.
func (c *Client) markDocumentChanged(uri string, version int) {
	c.mu.Lock()
	if c.versions == nil {
		c.versions = make(map[string]int)
	}
	c.versions[uri] = version
	hadSnapshot := len(c.diagnostics[uri].items) > 0
	delete(c.diagnostics, uri)
	callback := c.OnDiagnostics
	c.mu.Unlock()
	if hadSnapshot && callback != nil {
		callback(uri)
	}
}

// handlePublishDiagnostics updates the snapshot for a
// textDocument/publishDiagnostics notification and invokes the callback.
//
// A publish that carries a version older than the last version sent for the
// document is dropped: it describes text the editor has already replaced, and
// projecting its ranges onto the current buffer shifts every squiggle. Servers
// are allowed to omit the version (or send 0), in which case the publish is
// accepted because there is nothing to compare against.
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
	current := c.versions[published.URI]
	if version > 0 && current > 0 && version < current {
		c.mu.Unlock()
		return
	}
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
