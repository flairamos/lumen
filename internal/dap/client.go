// Package dap implements a client for the Debug Adapter Protocol (DAP), as
// spoken by Delve's `dlv dap` command.
//
// A Client connects to an adapter over TCP, frames messages with
// Content-Length headers, multiplexes requests and responses by sequence
// number and delivers adapter events on the channel returned by Events.
// Methods are safe for concurrent use.
package dap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	contentLengthHeader = "Content-Length"

	requestType  = "request"
	responseType = "response"
	eventType    = "event"

	// eventBufferSize is how many events may queue before the read loop
	// blocks. Consumers should drain Events continuously.
	eventBufferSize = 256

	maxHeaderLineBytes = 8 << 10
	maxHeaderBytes     = 1 << 20
	maxContentLength   = 64 << 20
)

// ErrClosed is wrapped into errors returned by requests issued on a closed
// client, or that were in flight when the connection went away.
var ErrClosed = errors.New("dap: client is closed")

// wireMessage is a DAP message envelope. Only the fields relevant to the
// message type are populated.
type wireMessage struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Command    string          `json:"command,omitempty"`
	Success    bool            `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Event      string          `json:"event,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// requestMessage is the on-wire form of an outgoing DAP request.
type requestMessage struct {
	Seq       int    `json:"seq"`
	Type      string `json:"type"`
	Command   string `json:"command"`
	Arguments any    `json:"arguments,omitempty"`
}

type pendingResponse struct {
	msg wireMessage
	err error
}

type pendingCall struct {
	ch chan pendingResponse
}

// Client is a connection to a Debug Adapter Protocol server.
type Client struct {
	conn   net.Conn
	reader *bufio.Reader

	seq atomic.Int64

	writeMu sync.Mutex // serializes frame writes

	mu      sync.Mutex
	pending map[int]*pendingCall
	closed  bool
	termErr error

	done     chan struct{} // closed when the connection terminates
	events   chan Event    // adapter events; closed when the read loop exits
	readDone chan struct{} // closed when the read loop exits

	closeOnce sync.Once
}

// Dial connects to a DAP server listening on addr (host:port), such as one
// started with `dlv dap --listen 127.0.0.1:38697`, and starts its read loop.
func Dial(addr string) (*Client, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dap: dial %s: %w", addr, err)
	}
	c := &Client{
		conn:     conn,
		reader:   bufio.NewReader(conn),
		pending:  make(map[int]*pendingCall),
		done:     make(chan struct{}),
		events:   make(chan Event, eventBufferSize),
		readDone: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

// Close terminates the connection and the read loop. It is idempotent, waits
// until no more events can be delivered and fails all in-flight requests.
func (c *Client) Close() error {
	c.terminate(ErrClosed)
	<-c.readDone
	return nil
}

// Events returns the channel on which adapter events are delivered. The
// channel must be drained by the caller. It is closed when the client shuts
// down (Close was called or the connection was lost).
func (c *Client) Events() <-chan Event {
	return c.events
}

// readLoop reads and dispatches messages until the connection terminates.
func (c *Client) readLoop() {
	// LIFO: close the event channel first, then signal that the read loop
	// is fully done.
	defer close(c.readDone)
	defer close(c.events)

	for {
		frame, err := readFrame(c.reader)
		if err != nil {
			c.terminate(fmt.Errorf("dap: read message: %w", err))
			return
		}
		var msg wireMessage
		if err := json.Unmarshal(frame, &msg); err != nil {
			c.terminate(fmt.Errorf("dap: decode message: %w", err))
			return
		}
		switch msg.Type {
		case responseType:
			c.deliverResponse(msg)
		case eventType:
			ev := Event{Event: msg.Event, Body: msg.Body, Seq: msg.Seq}
			select {
			case c.events <- ev:
			case <-c.done:
				return
			}
		default:
			// Reverse requests and unknown message types are ignored; Delve's
			// DAP server does not send them for our launch/attach flow.
		}
	}
}

// deliverResponse hands a response to the goroutine waiting for it.
func (c *Client) deliverResponse(msg wireMessage) {
	c.mu.Lock()
	call := c.pending[msg.RequestSeq]
	delete(c.pending, msg.RequestSeq)
	c.mu.Unlock()
	if call == nil {
		return // late response for an abandoned request
	}
	select {
	case call.ch <- pendingResponse{msg: msg}:
	default: // the channel is buffered and receives at most one value
	}
}

// terminate shuts the client down exactly once and wakes all waiters.
func (c *Client) terminate(err error) {
	c.closeOnce.Do(func() {
		if err == nil {
			err = ErrClosed
		}
		c.mu.Lock()
		c.closed = true
		c.termErr = err
		pending := c.pending
		c.pending = nil
		c.mu.Unlock()

		close(c.done)
		_ = c.conn.Close()

		for _, call := range pending {
			select {
			case call.ch <- pendingResponse{err: err}:
			default:
			}
		}
	})
}

// terminalError reports why the client stopped working.
func (c *Client) terminalError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.termErr != nil {
		return c.termErr
	}
	return ErrClosed
}

// forget drops the pending call for seq, if any.
func (c *Client) forget(seq int) {
	c.mu.Lock()
	delete(c.pending, seq)
	c.mu.Unlock()
}

// send writes one request and waits for the matching response, returning its
// raw body. The context bounds both the write and the wait for a response, so
// a canceled or timed-out context always unblocks the caller.
func (c *Client) send(ctx context.Context, command string, arguments any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("dap %s: %w", command, err)
	}

	seq := int(c.seq.Add(1))
	call := &pendingCall{ch: make(chan pendingResponse, 1)}

	c.mu.Lock()
	if c.closed {
		err := c.termErr
		if err == nil {
			err = ErrClosed
		}
		c.mu.Unlock()
		return nil, fmt.Errorf("dap %s: %w", command, err)
	}
	c.pending[seq] = call
	c.mu.Unlock()

	frame, err := encodeFrame(requestMessage{Seq: seq, Type: requestType, Command: command, Arguments: arguments})
	if err != nil {
		c.forget(seq)
		return nil, fmt.Errorf("dap %s: %w", command, err)
	}
	if err := c.writeFrame(ctx, frame); err != nil {
		c.forget(seq)
		return nil, fmt.Errorf("dap %s: %w", command, err)
	}

	select {
	case res := <-call.ch:
		if res.err != nil {
			return nil, fmt.Errorf("dap %s: %w", command, res.err)
		}
		if !res.msg.Success {
			message := res.msg.Message
			if message == "" {
				message = "request failed"
			}
			return nil, fmt.Errorf("dap %s: %s", command, message)
		}
		return res.msg.Body, nil
	case <-ctx.Done():
		c.forget(seq)
		return nil, fmt.Errorf("dap %s: %w", command, ctx.Err())
	case <-c.done:
		return nil, fmt.Errorf("dap %s: %w", command, c.terminalError())
	}
}

// writeFrame writes one encoded frame, bounding the write by ctx.
func (c *Client) writeFrame(ctx context.Context, frame []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := c.conn.SetWriteDeadline(deadline); err != nil {
			return err
		}
	}

	// Abort a blocked write when the context is canceled. The watcher is
	// joined before the deadline is cleared, so a late cancellation can not
	// poison the next write.
	writeDone := make(chan struct{})
	watchDone := make(chan struct{})
	if ctx.Done() != nil {
		go func() {
			defer close(watchDone)
			select {
			case <-ctx.Done():
				_ = c.conn.SetWriteDeadline(time.Unix(1, 0))
			case <-writeDone:
			}
		}()
	} else {
		close(watchDone)
	}

	_, err := c.conn.Write(frame)
	close(writeDone)
	<-watchDone
	_ = c.conn.SetWriteDeadline(time.Time{})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// encodeFrame marshals v and prefixes it with the DAP Content-Length header.
//
// The header block deliberately contains only Content-Length: Delve decodes
// incoming messages with github.com/google/go-dap, whose header parser accepts
// exactly "Content-Length: <n>\r\n\r\n" and rejects additional headers (such
// as Content-Type) with "header delimiter is not \r\n\r\n".
func encodeFrame(v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	var buf bytes.Buffer
	buf.Grow(len(body) + 32)
	fmt.Fprintf(&buf, "%s: %d\r\n\r\n", contentLengthHeader, len(body))
	buf.Write(body)
	return buf.Bytes(), nil
}

// readFrame reads one Content-Length framed message from r.
func readFrame(r *bufio.Reader) ([]byte, error) {
	contentLength := -1
	headerBytes := 0
	for {
		line, err := readHeaderLine(r)
		if err != nil {
			return nil, err
		}
		headerBytes += len(line)
		if headerBytes > maxHeaderBytes {
			return nil, fmt.Errorf("header block exceeds %d bytes", maxHeaderBytes)
		}
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("malformed header %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), contentLengthHeader) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("invalid Content-Length %q: %w", value, err)
		}
		if n < 0 || n > maxContentLength {
			return nil, fmt.Errorf("Content-Length %d out of range", n)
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
	return body, nil
}

// readHeaderLine reads a single CRLF-terminated header line, without the
// trailing CR/LF. It bounds the line length to protect against bogus input.
func readHeaderLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		line = append(line, frag...)
		if len(line) > maxHeaderLineBytes {
			return "", fmt.Errorf("header line exceeds %d bytes", maxHeaderLineBytes)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return "", err
	}
	return strings.TrimRight(string(line), "\r\n"), nil
}
