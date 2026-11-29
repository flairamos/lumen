// Package lsp implements a JSON-RPC 2.0 client for the Language Server
// Protocol (LSP) that is used to drive gopls from lumen.
//
// The client speaks the standard LSP base protocol: every message is framed
// with a "Content-Length" header, requests carry monotonically increasing
// numeric ids, and JSON-RPC responses are matched back to their callers by id.
// One background read loop owns the input side of the connection; it
// dispatches responses to waiting requests and handles server notifications
// (notably textDocument/publishDiagnostics) as well as server-initiated
// requests, which are answered generically so a language server never blocks
// on an unhandled callback.
//
// # Construction
//
// Start launches a language server process (for example gopls) and returns a
// client connected to its stdin/stdout; stderr is captured into a bounded
// buffer and exposed through Stderr for logging. Dial wraps an arbitrary
// io.ReadWriteCloser (net.Pipe, a socket, an in-process pipe) which is useful
// for tests and embedding.
//
// # Concurrency
//
// A Client is safe for concurrent use by multiple goroutines. Writes are
// serialized so frames never interleave. Calls that take a context.Context
// return as soon as the context is done (with its error); the pending entry is
// dropped and a $/cancelRequest notification is sent to the server on a
// best-effort basis. Writing a frame is not itself interruptible by the
// context: a transport that blocks forever in Write can only be released by
// calling Close.
//
// # Closing
//
// Close is idempotent. It unblocks all in-flight calls with ErrClosed, closes
// the transport, and, for clients created by Start, terminates the child
// process. Calls made after Close return ErrClosed. The read loop keeps running
// until the transport fails, so callers that want a clean gopls exit can send
// the LSP shutdown/exit pair themselves via Shutdown before calling Close.
//
// # Diagnostics
//
// Diagnostics are pushed by the server. The client keeps a per-URI snapshot of
// the last textDocument/publishDiagnostics notification; Diagnostics returns a
// copy, DiagnosticsVersion returns the version reported with it, and
// OnDiagnostics (or SetOnDiagnostics) installs a callback that is invoked after
// a snapshot is updated. The callback runs on the read-loop goroutine, so it
// must not block or call Close.
//
// Snapshots are tied to the document version they describe: a didOpen or
// didChange drops the snapshot for that URI (the analysed text is gone), and a
// publish whose version is older than the last version sent for the document is
// ignored. Without that, an editor that maps diagnostic ranges by position would
// paint stale squiggles over unrelated characters after an edit.
//
// # Workspace
//
// Initialize records the workspace folders it advertises before sending the
// initialize request, so a server that asks workspace/workspaceFolders or
// workspace/configuration while it is still initializing gets an answer that
// matches the workspace it was told about. workspace/configuration answers an
// empty settings object per requested item ("no overrides").
//
// # Positions
//
// Positions are zero-based and, following the LSP default, Character counts
// UTF-16 code units. UTF16ColumnToRune, RuneToUTF16, OffsetToPosition and
// PositionToOffset translate between LSP positions, Go rune indexes and byte
// offsets. PathToURI and URIToPath convert between Windows/Unix file paths and
// file URIs.
package lsp
