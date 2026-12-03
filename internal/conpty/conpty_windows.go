//go:build windows

package conpty

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ConPTY (CreatePseudoConsole and friends) was added in Windows 10 version
// 1809. The entry points are resolved dynamically so that older Windows
// versions get a clean ErrUnsupported instead of a load-time failure.
var (
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole  = kernel32.NewProc("ClosePseudoConsole")

	conPtyProcsOnce sync.Once
	conPtyProcsErr  error
)

// eNotImpl is E_NOTIMPL, returned by CreatePseudoConsole on systems where the
// feature exists in kernel32 but is not implemented.
const eNotImpl = 0x80004001

// checkPseudoConsole reports whether kernel32.dll exports the ConPTY entry
// points. The result is cached.
func checkPseudoConsole() error {
	conPtyProcsOnce.Do(func() {
		for _, proc := range [...]*windows.LazyProc{
			procCreatePseudoConsole,
			procResizePseudoConsole,
			procClosePseudoConsole,
		} {
			if err := proc.Find(); err != nil {
				conPtyProcsErr = fmt.Errorf(
					"%w: %s is not available (Windows 10 version 1809 or later is required): %v",
					ErrUnsupported, proc.Name, err)
				return
			}
		}
	})
	return conPtyProcsErr
}

// Session is a process attached to a Windows pseudo console.
//
// A Session owns a pseudo console handle, the parent ends of two anonymous
// pipes (child stdin/stdout) and a process handle. Callers must call Close
// when the session is no longer needed; a finalizer provides a best-effort
// safety net.
type Session struct {
	pid int

	hpc  windows.Handle // HPCON pseudo console handle
	in   windows.Handle // parent write end of the child stdin pipe
	out  windows.Handle // parent read end of the child stdout pipe
	proc windows.Handle // process handle, closed by the reaper
	job  windows.Handle // kill-on-close job for the process tree (0 when unavailable)

	mu     sync.Mutex // guards hpc, in, out, proc and closed
	closed bool

	readMu  sync.Mutex // serializes Read calls
	writeMu sync.Mutex // serializes Write calls, keeping each Write atomic

	consoleOnce sync.Once     // guards shutdownConsole
	closeOnce   sync.Once     // guards Close
	jobOnce     sync.Once     // guards job teardown
	waitDone    chan struct{} // closed once the child has been reaped
	waitErr     error         // valid after waitDone is closed
}

// closeGrace bounds how long Close waits for the child process to exit after
// the console has been torn down. A well-behaved child exits in milliseconds;
// the timeout only protects Close from a wedged process.
const closeGrace = 5 * time.Second

// handleGrace bounds how long a teardown waits for an in-flight Read/Write to
// leave a pipe handle. Pending I/O is cancelled first, so this only covers the
// time the kernel needs to return from the aborted call.
const handleGrace = time.Second

// Start launches cfg.Command inside a new pseudo console.
//
// The returned Session must be closed by the caller. Start reports
// ErrUnsupported (possibly wrapped) when the running Windows version does not
// provide ConPTY.
func Start(cfg Config) (*Session, error) {
	cfg = applyDefaults(cfg)
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	// Do all pure validation before allocating OS resources.
	envBlock, err := buildEnvBlock(cfg.Env)
	if err != nil {
		return nil, err
	}
	exe, err := resolveExecutable(cfg.Command[0])
	if err != nil {
		return nil, err
	}
	cmdLine, err := windows.UTF16FromString(commandLine(cfg, exe))
	if err != nil {
		return nil, fmt.Errorf("conpty: encoding command line: %w", err)
	}
	appName, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, fmt.Errorf("conpty: encoding executable path: %w", err)
	}
	var cwdPtr *uint16
	if cfg.Cwd != "" {
		cwdPtr, err = windows.UTF16PtrFromString(cfg.Cwd)
		if err != nil {
			return nil, fmt.Errorf("conpty: encoding working directory: %w", err)
		}
	}
	var envPtr *uint16
	if len(envBlock) > 0 {
		envPtr = &envBlock[0]
	}

	if err := checkPseudoConsole(); err != nil {
		return nil, err
	}

	var (
		inRead, inWrite   windows.Handle // child stdin: pseudo console reads inRead, parent writes inWrite
		outRead, outWrite windows.Handle // child stdout: pseudo console writes outWrite, parent reads outRead
		hpc               windows.Handle
		started           bool
	)
	// Clean up on every failure path. Handles are zeroed once ownership is
	// transferred so they are never closed twice.
	defer func() {
		if started {
			return
		}
		if hpc != 0 {
			closePseudoConsole(hpc)
		}
		for _, h := range [...]windows.Handle{inRead, inWrite, outRead, outWrite} {
			closeHandle(h)
		}
	}()

	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: creating stdin pipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: creating stdout pipe: %w", err)
	}
	// bInheritHandles is false for CreateProcess below; also clear the
	// inherit flag on the pipes so an unrelated child can never inherit them
	// accidentally.
	for _, h := range [...]windows.Handle{inRead, inWrite, outRead, outWrite} {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			return nil, fmt.Errorf("conpty: clearing handle inheritance: %w", err)
		}
	}

	hpc, err = createPseudoConsole(cfg.Cols, cfg.Rows, inRead, outWrite)
	if err != nil {
		return nil, err
	}
	// The pseudo console host now owns the read end of the stdin pipe and the
	// write end of the stdout pipe. Drop the parent copies: keeping them open
	// would prevent EOF detection and can deadlock shutdown.
	closeHandle(inRead)
	inRead = 0
	closeHandle(outWrite)
	outWrite = 0

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, fmt.Errorf("conpty: InitializeProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete() // runs after CreateProcess, also on failures

	// For PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE the lpValue argument is the
	// HPCON value itself, not a pointer to it (see the Microsoft
	// "Creating a Pseudoconsole session" sample, which passes hPC with
	// cbSize=sizeof(HPCON)). Reinterpret the handle bits as an unsafe.Pointer
	// so the x/sys helper can pass them through unchanged.
	hpcValue := *(*unsafe.Pointer)(unsafe.Pointer(&hpc))
	if err := attrList.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, hpcValue, unsafe.Sizeof(hpc)); err != nil {
		return nil, fmt.Errorf("conpty: UpdateProcThreadAttribute(PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE): %w", err)
	}

	var siEx windows.StartupInfoEx
	siEx.StartupInfo.Cb = uint32(unsafe.Sizeof(siEx))
	siEx.ProcThreadAttributeList = attrList.List()
	// Force the child's standard handles onto the pseudo console. Without this
	// flag CreateProcess copies the parent's standard handles into the child,
	// so a shell running under a redirected parent (an IDE, go test, a service)
	// would write its output to the parent's handles instead of the pseudo
	// console output pipe.
	siEx.StartupInfo.Flags |= windows.STARTF_USESTDHANDLES

	creationFlags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT)
	if envPtr != nil {
		creationFlags |= windows.CREATE_UNICODE_ENVIRONMENT
	}

	var pi windows.ProcessInformation
	err = windows.CreateProcess(
		appName,
		&cmdLine[0],
		nil,   // process security
		nil,   // thread security
		false, // bInheritHandles: the pseudoconsole attribute carries the HPCON
		creationFlags,
		envPtr,
		cwdPtr,
		&siEx.StartupInfo,
		&pi,
	)
	// CreateProcessW may write into cmdLine, and the attribute list / env block
	// pointers must stay alive for the duration of the call.
	runtime.KeepAlive(cmdLine)
	runtime.KeepAlive(envBlock)
	runtime.KeepAlive(cwdPtr)
	runtime.KeepAlive(siEx)
	runtime.KeepAlive(hpcValue)
	if err != nil {
		return nil, fmt.Errorf("conpty: CreateProcessW(%q): %w", exe, err)
	}

	// The thread handle is not needed; the reaper goroutine owns the process
	// handle.
	closeHandle(pi.Thread)

	s := &Session{
		pid:      int(pi.ProcessId),
		hpc:      hpc,
		in:       inWrite,
		out:      outRead,
		proc:     pi.Process,
		job:      newKillJob(pi.Process),
		waitDone: make(chan struct{}),
	}
	started = true
	// Best-effort safety net if the caller forgets Close. The reaper goroutine
	// keeps s reachable until the child exits, so the finalizer can only run
	// after waitDone is closed.
	runtime.SetFinalizer(s, func(s *Session) { _ = s.Close() })
	go s.reap()
	return s, nil
}

// resolveExecutable resolves name the way os/exec does: through PATH when it
// has no path separator, otherwise as the given path.
func resolveExecutable(name string) (string, error) {
	if name == "" {
		return "", errors.New("conpty: Config.Command[0] must not be empty")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("conpty: resolving executable %q: %w", name, err)
	}
	return path, nil
}

// reap waits for the child process to exit, records its status and tears the
// pseudo console down. Running it in a dedicated goroutine means Wait and
// Close never race with the wait itself.
func (s *Session) reap() {
	var waitErr error
	event, err := windows.WaitForSingleObject(s.proc, windows.INFINITE)
	switch {
	case err != nil:
		waitErr = fmt.Errorf("conpty: waiting for process: %w", err)
	case event != windows.WAIT_OBJECT_0:
		waitErr = fmt.Errorf("conpty: unexpected wait result 0x%x", event)
	default:
		var code uint32
		if err := windows.GetExitCodeProcess(s.proc, &code); err != nil {
			waitErr = fmt.Errorf("conpty: reading exit code: %w", err)
		} else if code != 0 {
			waitErr = &ExitError{Code: code}
		}
	}

	// The child is gone. Close the pseudo console so conhost flushes its
	// remaining output and closes the write end of the output pipe; readers
	// then drain the buffered output and see io.EOF. Closing the output read
	// end here instead would discard output that conhost still has in flight.
	s.shutdownConsole()

	s.mu.Lock()
	if s.proc != 0 {
		closeHandle(s.proc)
		s.proc = 0
	}
	s.mu.Unlock()

	s.closeJob()
	s.waitErr = waitErr
	close(s.waitDone)
}

// shutdownConsole closes the pseudo console and the input pipe exactly once.
// It is called both by the reaper (normal child exit) and by Close (forced
// teardown). The output read end is deliberately left open so a reader can
// drain buffered output; Close owns the final close of that handle.
func (s *Session) shutdownConsole() {
	s.consoleOnce.Do(func() {
		s.mu.Lock()
		hpc, in := s.hpc, s.in
		// Zeroing the handles under the lock makes every operation that has not
		// started yet report ErrClosed, so only an operation already inside
		// ReadFile/WriteFile can still be using the handle.
		s.hpc, s.in = 0, 0
		s.mu.Unlock()
		if hpc != 0 {
			closePseudoConsole(hpc)
		}
		// A Write may be blocked inside WriteFile on this handle; cancelling and
		// taking the write slot keeps the handle from being closed underneath
		// it, which would be a use-after-close on a handle number the kernel is
		// free to hand out again.
		closeHandleWhileUsed(in, &s.writeMu, handleGrace)
	})
}

// Pid returns the process ID of the child process.
func (s *Session) Pid() int {
	return s.pid
}

// Read reads raw pseudo console output. The bytes are UTF-8 and may contain
// VT/ANSI escape sequences. At end of stream Read returns io.EOF; on a closed
// session it returns ErrClosed.
//
// Only one Read may run at a time (readMu), and the handle is snapshotted
// after the lock is taken: Close zeroes it under Session.mu, so a Read either
// sees a live handle for its whole ReadFile call or fails with ErrClosed.
func (s *Session) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()

	s.mu.Lock()
	out, closed := s.out, s.closed
	s.mu.Unlock()
	if closed || out == 0 {
		return 0, ErrClosed
	}

	var n uint32
	err := windows.ReadFile(out, p, &n, nil)
	switch {
	case err == nil:
		return int(n), nil
	case isPipeGone(err):
		return int(n), io.EOF
	case errors.Is(err, windows.ERROR_OPERATION_ABORTED), errors.Is(err, windows.ERROR_INVALID_HANDLE):
		// Cancelled by Close or the handle is already gone.
		return int(n), ErrClosed
	default:
		return int(n), fmt.Errorf("conpty: reading pseudo console output: %w", err)
	}
}

// Write writes keyboard input to the child's stdin. It returns io.ErrClosedPipe
// when the child no longer reads input. Like Read it snapshots the handle
// under the write lock, so teardown (which zeroes the handle first) never
// closes it while a WriteFile is in flight.
func (s *Session) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	in, closed := s.in, s.closed
	s.mu.Unlock()
	if closed || in == 0 {
		return 0, ErrClosed
	}

	written := 0
	for written < len(p) {
		var n uint32
		err := windows.WriteFile(in, p[written:], &n, nil)
		written += int(n)
		switch {
		case err == nil:
			if n == 0 {
				return written, io.ErrShortWrite
			}
		case isPipeGone(err):
			return written, io.ErrClosedPipe
		case errors.Is(err, windows.ERROR_OPERATION_ABORTED), errors.Is(err, windows.ERROR_INVALID_HANDLE):
			return written, ErrClosed
		default:
			return written, fmt.Errorf("conpty: writing pseudo console input: %w", err)
		}
	}
	return written, nil
}

// Resize changes the pseudo console dimensions. It is safe to call while the
// child is running.
func (s *Session) Resize(cols, rows int) error {
	if err := validateDimensions(cols, rows); err != nil {
		return err
	}
	if err := checkPseudoConsole(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.hpc == 0 {
		return ErrClosed
	}
	return resizePseudoConsole(s.hpc, cols, rows)
}

// Wait blocks until the child process exits. A non-zero exit code is returned
// as *ExitError. Wait may be called multiple times and from multiple
// goroutines; every call returns the same result.
func (s *Session) Wait() error {
	if s.waitDone == nil {
		return ErrClosed
	}
	<-s.waitDone
	return s.waitErr
}

// Close releases the pseudo console, the pipes and the process handle.
//
// If the child is still running it is terminated so that neither the shell nor
// a console host process is leaked; a later Wait reports an *ExitError with
// code 1 in that case. Close is idempotent and returns nil.
//
// A Read that is blocked waiting for output has its pending ReadFile cancelled
// by tearing down the pseudo console and by CancelIoEx, so it returns instead
// of keeping the output handle alive. Callers should normally drain the output
// (until io.EOF) before calling Close so that buffered output is not lost.
// newKillJob creates a job object with kill-on-close and assigns proc to it.
// A process can create descendants outside the job only if it explicitly
// breaks away; normal shells inherit the job. Returning 0 keeps ConPTY usable
// on systems where job assignment is blocked.
func newKillJob(proc windows.Handle) windows.Handle {
	if proc == 0 {
		return 0
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, uint32(windows.JobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

// closeJob closes the kill-on-close job exactly once. Windows then terminates
// every process still assigned to it.
func (s *Session) closeJob() {
	s.jobOnce.Do(func() {
		if s.job != 0 {
			_ = windows.CloseHandle(s.job)
			s.job = 0
		}
	})
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		proc, out := s.proc, s.out
		// Drop the output handle from the struct first: a Read that has not
		// entered ReadFile yet must see ErrClosed instead of grabbing a handle
		// this Close is about to release.
		s.out = 0
		if proc != 0 {
			// The reaper closes the process handle under the same lock, so the
			// handle cannot be recycled while TerminateProcess uses it. Errors
			// are expected when the child has already exited.
			_ = windows.TerminateProcess(proc, 1)
		}
		s.mu.Unlock()
		// Closing the job terminates the shell and every descendant it spawned,
		// so `go run server` cannot outlive its terminal tab.
		s.closeJob()

		s.shutdownConsole()

		// Wait for the reaper so the process handle is released, but never let
		// a wedged child hold Close forever.
		if s.waitDone != nil {
			select {
			case <-s.waitDone:
			case <-time.After(closeGrace):
			}
		}

		// Close the output read end last: in the normal case the reader has
		// already drained the remaining output and seen io.EOF. closeHandleWhileUsed
		// cancels a still pending ReadFile and waits (bounded) for the reader, so
		// the handle is never closed while ReadFile is using it.
		closeHandleWhileUsed(out, &s.readMu, handleGrace)
	})
	return nil
}

// coordValue packs a console size into the 32-bit COORD layout (X in the low
// word, Y in the high word) so it can be passed by value through SyscallN.
func coordValue(cols, rows int) uintptr {
	return uintptr(uint16(int16(cols))) | uintptr(uint16(int16(rows)))<<16
}

// createPseudoConsole calls kernel32!CreatePseudoConsole.
func createPseudoConsole(cols, rows int, in, out windows.Handle) (windows.Handle, error) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		return 0, fmt.Errorf("%w: CreatePseudoConsole: %v", ErrUnsupported, err)
	}
	var hpc windows.Handle
	r1, _, _ := syscall.SyscallN(
		procCreatePseudoConsole.Addr(),
		coordValue(cols, rows), // COORD size
		uintptr(in),            // hInput
		uintptr(out),           // hOutput
		0,                      // dwFlags: no PSEUDOCONSOLE_INHERIT_CURSOR
		uintptr(unsafe.Pointer(&hpc)),
	)
	runtime.KeepAlive(&hpc)
	if hr := uint32(r1); hr != 0 {
		return 0, hresultError("CreatePseudoConsole", hr)
	}
	if hpc == 0 {
		return 0, errors.New("conpty: CreatePseudoConsole returned a nil handle")
	}
	return hpc, nil
}

// resizePseudoConsole calls kernel32!ResizePseudoConsole.
func resizePseudoConsole(hpc windows.Handle, cols, rows int) error {
	if err := procResizePseudoConsole.Find(); err != nil {
		return fmt.Errorf("%w: ResizePseudoConsole: %v", ErrUnsupported, err)
	}
	r1, _, _ := syscall.SyscallN(procResizePseudoConsole.Addr(), uintptr(hpc), coordValue(cols, rows))
	if hr := uint32(r1); hr != 0 {
		return fmt.Errorf("conpty: ResizePseudoConsole(%d, %d) failed: HRESULT 0x%08X", cols, rows, hr)
	}
	return nil
}

// closePseudoConsole calls kernel32!ClosePseudoConsole. It is a no-op when the
// ConPTY entry points are missing.
func closePseudoConsole(hpc windows.Handle) {
	if err := procClosePseudoConsole.Find(); err != nil {
		return
	}
	_, _, _ = syscall.SyscallN(procClosePseudoConsole.Addr(), uintptr(hpc))
}

// hresultError converts a failed HRESULT into an error, hinting at the
// Windows version requirement for the most likely cause.
func hresultError(op string, hr uint32) error {
	base := fmt.Errorf("%s failed: HRESULT 0x%08X", op, hr)
	if hr == eNotImpl {
		return fmt.Errorf("%w: %v (Windows 10 version 1809 or later is required)", ErrUnsupported, base)
	}
	return fmt.Errorf("conpty: %w", base)
}

// isPipeGone reports whether err means the other end of the pipe went away.
func isPipeGone(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) ||
		errors.Is(err, windows.ERROR_NO_DATA)
}

// closeHandle closes h if it is valid, ignoring the error.
func closeHandle(h windows.Handle) {
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

// cancelPendingIO best-effort aborts a ReadFile/WriteFile that is blocked on h.
// The pipes are synchronous handles, for which CancelIoEx is only guaranteed to
// work when the driver supports cancellation, so this is a backstop: tearing
// down the pseudo console (which closes the write end of the output pipe) is
// what reliably lets a blocked reader return. A handle without pending I/O
// reports ERROR_NOT_FOUND, which is ignored here.
func cancelPendingIO(h windows.Handle) {
	if h == 0 {
		return
	}
	_ = windows.CancelIoEx(h, nil)
}

// closeHandleWhileUsed closes h once no goroutine is inside a blocking call on
// it any more. The caller must have removed h from the Session first (under
// Session.mu) so that no new operation can pick it up; mu is the mutex that
// serializes those calls (readMu or writeMu).
//
// Cancellation is retried while waiting: a ReadFile that started after the
// first CancelIoEx would otherwise block this close indefinitely. If the
// operation still does not return the handle is deliberately leaked, because
// closing a handle that another goroutine may still be using is worse than
// leaking one handle until the process exits.
func closeHandleWhileUsed(h windows.Handle, mu *sync.Mutex, timeout time.Duration) {
	if h == 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for !mu.TryLock() {
		cancelPendingIO(h)
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	defer mu.Unlock()
	cancelPendingIO(h)
	closeHandle(h)
}
