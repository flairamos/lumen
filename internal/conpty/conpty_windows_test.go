//go:build windows

package conpty

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

// ---- pure unit tests (never skipped, no child process is started) ----

func TestConfigDefaults(t *testing.T) {
	got := applyDefaults(Config{})
	if len(got.Command) != 1 || strings.TrimSpace(got.Command[0]) == "" {
		t.Fatalf("applyDefaults(Config{}).Command = %q, want one default shell", got.Command)
	}
	if got.Cols != DefaultCols || got.Rows != DefaultRows {
		t.Fatalf("applyDefaults size = %dx%d, want %dx%d", got.Cols, got.Rows, DefaultCols, DefaultRows)
	}
	if got.Cwd != "" {
		t.Fatalf("applyDefaults Cwd = %q, want empty (inherit)", got.Cwd)
	}
	if got.Env != nil {
		t.Fatalf("applyDefaults Env = %v, want nil (inherit)", got.Env)
	}
}

func TestConfigDefaultsPreserveExplicitValues(t *testing.T) {
	in := Config{
		Command: []string{"cmd.exe", "/c", "echo hi"},
		Cwd:     `C:\tmp`,
		Env:     []string{"A=1"},
		Cols:    120,
		Rows:    40,
	}
	got := applyDefaults(in)
	if !reflect.DeepEqual(got.Command, in.Command) {
		t.Fatalf("Command = %q, want %q", got.Command, in.Command)
	}
	if got.Cwd != in.Cwd || !reflect.DeepEqual(got.Env, in.Env) || got.Cols != 120 || got.Rows != 40 {
		t.Fatalf("explicit values not preserved: %+v", got)
	}
	// applyDefaults must own a copy of Command: caller mutations must not leak.
	in.Command[0] = "mutated.exe"
	if got.Command[0] != "cmd.exe" {
		t.Fatalf("applyDefaults shares Command backing array with the caller")
	}
}

func TestValidateDimensions(t *testing.T) {
	tests := []struct {
		cols, rows int
		wantErr    bool
	}{
		{80, 24, false},
		{1, 1, false},
		{32767, 32767, false},
		{0, 24, true},
		{-1, 24, true},
		{80, 0, true},
		{80, -1, true},
		{32768, 24, true},
		{80, 32768, true},
	}
	for _, tc := range tests {
		err := validateDimensions(tc.cols, tc.rows)
		if (err != nil) != tc.wantErr {
			t.Errorf("validateDimensions(%d, %d) = %v, wantErr %v", tc.cols, tc.rows, err, tc.wantErr)
		}
	}
}

func TestExitError(t *testing.T) {
	err := error(&ExitError{Code: 3})
	if got, want := err.Error(), "conpty: process exited with status 3"; got != want {
		t.Fatalf("ExitError.Error() = %q, want %q", got, want)
	}
	var target *ExitError
	if !errors.As(err, &target) {
		t.Fatalf("errors.As(%v, *ExitError) = false", err)
	}
	if target.Code != 3 {
		t.Fatalf("ExitError.Code = %d, want 3", target.Code)
	}
}

func TestQuoteWindowsArg(t *testing.T) {
	tests := []struct {
		arg  string
		want string
	}{
		{"", `""`},
		{"hello", "hello"},
		{"hello world", `"hello world"`},
		{"hello\tworld", "\"hello\tworld\""},
		{`a"b`, `"a\"b"`},
		{`say "hi"`, `"say \"hi\""`},
		{`C:\path\`, `C:\path\`},
		{`C:\path with space\`, `"C:\path with space\\"`},
		{`a\\b`, `a\\b`},
		{`x\`, `x\`},
		{`"`, `"\""`},
	}
	for _, tc := range tests {
		if got := quoteWindowsArg(tc.arg); got != tc.want {
			t.Errorf("quoteWindowsArg(%q) = %q, want %q", tc.arg, got, tc.want)
		}
	}
}

// splitWindowsCommandLine is a test-only implementation of the Microsoft C
// runtime argument parser, used to verify that buildCommandLine round-trips.
func splitWindowsCommandLine(cmd string) []string {
	var args []string
	var cur []byte
	haveArg := false
	inQuotes := false
	for i := 0; i < len(cmd); {
		c := cmd[i]
		switch c {
		case '\\':
			n := 0
			for i+n < len(cmd) && cmd[i+n] == '\\' {
				n++
			}
			next := i + n
			if next < len(cmd) && cmd[next] == '"' {
				cur = append(cur, strings.Repeat(`\`, n/2)...)
				if n%2 == 1 {
					cur = append(cur, '"')
				} else {
					inQuotes = !inQuotes
				}
				haveArg = true
				i = next + 1
			} else {
				cur = append(cur, strings.Repeat(`\`, n)...)
				haveArg = true
				i = next
			}
		case '"':
			inQuotes = !inQuotes
			haveArg = true
			i++
		case ' ', '\t':
			if inQuotes {
				cur = append(cur, c)
				haveArg = true
			} else if haveArg {
				args = append(args, string(cur))
				cur = cur[:0]
				haveArg = false
			}
			i++
		default:
			cur = append(cur, c)
			haveArg = true
			i++
		}
	}
	if haveArg {
		args = append(args, string(cur))
	}
	return args
}

func TestBuildCommandLineRoundTrip(t *testing.T) {
	cases := [][]string{
		{},
		{""},
		{"cmd.exe", "/c", "echo", "hello"},
		{`C:\Program Files\App\app.exe`, "--path", `C:\some dir\`},
		{`a"b`, `c:\x\`, `\\server\share`, "中文 参数", "tab\there"},
		{`"`},
		{"", "a b", `trailing\`},
	}
	for _, args := range cases {
		line := buildCommandLine(args)
		got := splitWindowsCommandLine(line)
		if len(got) != len(args) {
			t.Errorf("round-trip of %q: got %d args %q, want %d", args, len(got), got, len(args))
			continue
		}
		for i := range args {
			if got[i] != args[i] {
				t.Errorf("round-trip of %q: arg %d = %q, want %q", args, i, got[i], args[i])
			}
		}
	}
}

// decodeEnvBlock splits a CreateProcessW environment block back into strings.
func decodeEnvBlock(block []uint16) []string {
	var out []string
	start := 0
	for i, v := range block {
		if v != 0 {
			continue
		}
		if i > start {
			out = append(out, string(utf16.Decode(block[start:i])))
		}
		start = i + 1
	}
	return out
}

func TestBuildEnvBlock(t *testing.T) {
	if block, err := buildEnvBlock(nil); err != nil || block != nil {
		t.Fatalf("buildEnvBlock(nil) = %v, %v; want nil, nil", block, err)
	}
	if block, err := buildEnvBlock([]string{}); err != nil || block != nil {
		t.Fatalf("buildEnvBlock([]) = %v, %v; want nil, nil", block, err)
	}

	block, err := buildEnvBlock([]string{
		`PATH=C:\one`,
		"b=2",
		`PATH=D:\two`,
		`=C:=C:\hidden`,
		"A=",
	})
	if err != nil {
		t.Fatalf("buildEnvBlock: %v", err)
	}
	if len(block) < 2 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatal("environment block is not double NUL terminated")
	}
	want := []string{`=C:=C:\hidden`, "A=", "b=2", `PATH=D:\two`}
	if got := decodeEnvBlock(block); !reflect.DeepEqual(got, want) {
		t.Fatalf("environment block = %q, want %q", got, want)
	}

	for _, bad := range []string{"NOEQUALS", "", "=", "=C:", "A=x\x00y"} {
		if _, err := buildEnvBlock([]string{bad}); err == nil {
			t.Errorf("buildEnvBlock(%q) = nil error, want an error", bad)
		}
	}
}

func TestCoordValue(t *testing.T) {
	tests := []struct {
		cols, rows int
		want       uintptr
	}{
		{80, 24, 80 | 24<<16},
		{1, 1, 1 | 1<<16},
		{32767, 32767, 0x7fff | 0x7fff<<16},
	}
	for _, tc := range tests {
		if got := coordValue(tc.cols, tc.rows); got != tc.want {
			t.Errorf("coordValue(%d, %d) = %#x, want %#x", tc.cols, tc.rows, got, tc.want)
		}
	}
}

func TestZeroSessionIsClosed(t *testing.T) {
	var s Session
	if n, err := s.Read(make([]byte, 1)); n != 0 || !errors.Is(err, ErrClosed) {
		t.Fatalf("zero Session.Read = %d, %v; want 0, ErrClosed", n, err)
	}
	if n, err := s.Write([]byte("x")); n != 0 || !errors.Is(err, ErrClosed) {
		t.Fatalf("zero Session.Write = %d, %v; want 0, ErrClosed", n, err)
	}
	if err := s.Resize(80, 24); !errors.Is(err, ErrClosed) {
		t.Fatalf("zero Session.Resize = %v, want ErrClosed", err)
	}
	if err := s.Wait(); !errors.Is(err, ErrClosed) {
		t.Fatalf("zero Session.Wait = %v, want ErrClosed", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("zero Session.Close = %v, want nil", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second zero Session.Close = %v, want nil", err)
	}
	if got := s.Pid(); got != 0 {
		t.Fatalf("zero Session.Pid = %d, want 0", got)
	}
}

func TestStartRejectsInvalidConfig(t *testing.T) {
	configs := []Config{
		{Command: []string{""}},
		{Command: []string{"cmd.exe"}, Cols: -5},
		{Command: []string{"cmd.exe"}, Rows: 1 << 20},
		{Command: []string{"cmd.exe"}, Env: []string{"BROKEN"}},
		{Command: []string{"lumen-conpty-no-such-executable"}},
		// A NUL byte cannot be encoded as UTF-16 for CreateProcessW.
		{Command: []string{"cmd.exe"}, CommandLine: "cmd.exe /c echo \x00"},
	}
	for _, cfg := range configs {
		if s, err := Start(cfg); err == nil {
			_ = s.Close()
			t.Errorf("Start(%+v) = nil error, want an error", cfg)
		}
	}
}

// ---- raw (shell) command lines ----

// cmdPayload applies the documented cmd.exe /S rule to a line built by
// ShellCommandLine and returns the text cmd.exe would actually run: everything
// after /C, with the first and last quote removed when the text starts with a
// quote. It fails when the text is quoted asymmetrically.
func cmdPayload(t *testing.T, line string) string {
	t.Helper()
	const cSwitch = " /c "
	i := strings.Index(line, cSwitch)
	if i < 0 {
		t.Fatalf("command line %q contains no /c switch", line)
	}
	rest := strings.TrimLeft(line[i+len(cSwitch):], " \t")
	if strings.HasPrefix(rest, `"`) {
		if !strings.HasSuffix(rest, `"`) || len(rest) < 2 {
			t.Fatalf("command line %q has unbalanced quoting around the payload", line)
		}
		return rest[1 : len(rest)-1]
	}
	return rest
}

func TestShellCommandLine(t *testing.T) {
	tests := []struct {
		shell, line, want string
	}{
		{"cmd.exe", `echo hi`, `cmd.exe /d /s /c "echo hi"`},
		{"cmd", `dir`, `cmd /d /s /c "dir"`},
		{"CMD.EXE", `dir`, `CMD.EXE /d /s /c "dir"`},
		{``, `dir`, `cmd.exe /d /s /c "dir"`},
		{`C:\Program Files\cmd.exe`, `dir`, `"C:\Program Files\cmd.exe" /d /s /c "dir"`},
		// A payload with quotes must not be re-quoted: cmd.exe strips the outer
		// pair itself and the typed quotes survive.
		{"cmd.exe", `echo "hi there"`, `cmd.exe /d /s /c "echo "hi there""`},
		{"cmd.exe", `dir C:\`, `cmd.exe /d /s /c "dir C:\"`},
		// bash and PowerShell use their native command switches.
		{`C:\Program Files\Git\bin\bash.exe`, `go test ./...`, `"C:\Program Files\Git\bin\bash.exe" -c "go test ./..."`},
		{"bash.exe", `echo "hi there"`, `bash.exe -c "echo \"hi there\""`},
		{"powershell.exe", `Write-Host "hi"`, `powershell.exe -NoProfile -Command "Write-Host \"hi\""`},
		{`C:\Program Files\PowerShell\7\pwsh.exe`, `Get-Date`, `"C:\Program Files\PowerShell\7\pwsh.exe" -NoProfile -Command Get-Date`},
	}
	for _, tc := range tests {
		if got := ShellCommandLine(tc.shell, tc.line); got != tc.want {
			t.Errorf("ShellCommandLine(%q, %q) = %q, want %q", tc.shell, tc.line, got, tc.want)
		}
	}
}

// TestShellCommandLineKeepsTypedPayload is the regression test for the bug this
// path exists for: the argv path quoted `echo "hi there"` with the C runtime
// rules and cmd.exe then printed `\"hi there\"`.
func TestShellCommandLineKeepsTypedPayload(t *testing.T) {
	lines := []string{
		`echo "hi there"`,
		`git commit -m "fix: 引号 消息"`,
		`cd "C:\Program Files"`,
		`go test -run "TestX" ./...`,
		`dir C:\`,
		`echo "a b" & echo "c d"`,
		`echo 100%`,
		`cmd /c "echo nested"`,
		`echo \`,
		`for %i in (*) do @echo "%i"`,
	}
	for _, line := range lines {
		got := ShellCommandLine("cmd.exe", line)
		if payload := cmdPayload(t, got); payload != line {
			t.Errorf("payload of %q = %q, want %q", got, payload, line)
		}
		// The payload must also appear verbatim in the raw line: any escaping
		// applied on the way in would change what cmd.exe parses.
		if !strings.Contains(got, line) {
			t.Errorf("ShellCommandLine(%q) = %q, the typed line is not passed through", line, got)
		}
	}
	// The C runtime escape that broke the old argv path must never be produced
	// for a plain quoted payload: cmd.exe does not unescape it.
	if got := ShellCommandLine("cmd.exe", `echo "hi there"`); strings.Contains(got, `\"`) {
		t.Errorf("ShellCommandLine(%q) = %q, contains a C runtime escaped quote", `echo "hi there"`, got)
	}
}

func TestCommandLineSelection(t *testing.T) {
	exe := `C:\Windows\system32\cmd.exe`

	// An explicit CommandLine is handed to CreateProcessW verbatim: it carries
	// its own, shell-specific quoting and must not be touched.
	raw := `cmd.exe /d /s /c "echo "hi there""`
	if got := commandLine(Config{CommandLine: raw, Command: []string{"cmd.exe"}}, exe); got != raw {
		t.Fatalf("commandLine(raw) = %q, want the raw text unchanged", got)
	}

	// Without CommandLine the argv path keeps quoting with the CRT rules.
	cfg := Config{Command: []string{"cmd.exe", "/c", `echo "hi"`, "", "a b", `trail\`}}
	got := commandLine(cfg, exe)
	want := buildCommandLine([]string{exe, "/c", `echo "hi"`, "", "a b", `trail\`})
	if got != want {
		t.Fatalf("commandLine(argv) = %q, want %q", got, want)
	}
	if got == cfg.CommandLine {
		t.Fatal("argv path must build a command line, not reuse CommandLine")
	}
	if split := splitWindowsCommandLine(got); len(split) != len(cfg.Command) || split[0] != exe {
		t.Fatalf("argv command line %q does not round-trip: %q", got, split)
	}
}

// ---- live integration tests: only run with LUMEN_LIVE=1 ----

func requireLive(t *testing.T) {
	t.Helper()
	if os.Getenv("LUMEN_LIVE") == "" {
		t.Skip("set LUMEN_LIVE=1 to run live ConPTY tests")
	}
}

// startLive starts a session, skipping the test when ConPTY is unavailable.
func startLive(t *testing.T, cfg Config) *Session {
	t.Helper()
	s, err := Start(cfg)
	if err != nil {
		if errors.Is(err, ErrUnsupported) {
			t.Skipf("ConPTY unavailable on this Windows version: %v", err)
		}
		t.Fatalf("Start(%+v): %v", cfg, err)
	}
	return s
}

// await runs f in a goroutine and fails the test if it does not return within
// timeout. f must only assign to variables the caller reads after await
// returns; the channel close provides the necessary happens-before edge.
func await(t *testing.T, timeout time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for %s", timeout, what)
	}
}

// outputPump drains a session's output in the background.
type outputPump struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	err  error
	done chan struct{}
}

func readPump(s *Session) *outputPump {
	p := &outputPump{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		tmp := make([]byte, 8192)
		for {
			n, err := s.Read(tmp)
			if n > 0 {
				p.mu.Lock()
				p.buf.Write(tmp[:n])
				p.mu.Unlock()
			}
			if err != nil {
				p.mu.Lock()
				p.err = err
				p.mu.Unlock()
				return
			}
		}
	}()
	return p
}

func (p *outputPump) snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]byte(nil), p.buf.Bytes()...), p.err
}

// waitEOF waits until the pump saw end of output and returns everything it
// collected.
func (p *outputPump) waitEOF(t *testing.T, timeout time.Duration) []byte {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(timeout):
		data, _ := p.snapshot()
		t.Fatalf("timed out after %s waiting for pseudo console EOF; output so far: %q", timeout, data)
	}
	data, err := p.snapshot()
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, ErrClosed) {
		t.Fatalf("output read failed: %v", err)
	}
	return data
}

// waitFor waits until the collected output contains needle and returns
// everything collected so far.
func (p *outputPump) waitFor(t *testing.T, needle string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		data, _ := p.snapshot()
		if bytes.Contains(data, []byte(needle)) {
			return data
		}
		select {
		case <-p.done:
			data, err := p.snapshot()
			if !bytes.Contains(data, []byte(needle)) {
				t.Fatalf("pseudo console closed before %q appeared; output: %q (read err: %v)", needle, data, err)
			}
			return data
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %q; output so far: %q", timeout, needle, data)
		}
	}
}

func TestLiveEchoHello(t *testing.T) {
	requireLive(t)
	s := startLive(t, Config{Command: []string{"cmd.exe", "/c", "echo", "hello"}, Cols: 80, Rows: 24})
	defer s.Close()

	if pid := s.Pid(); pid <= 0 {
		t.Fatalf("Pid() = %d, want > 0", pid)
	}
	pump := readPump(s)
	out := pump.waitEOF(t, 30*time.Second)
	if !bytes.Contains(out, []byte("hello")) {
		t.Fatalf("output %q does not contain %q", out, "hello")
	}

	var waitErr error
	await(t, 30*time.Second, "Wait", func() { waitErr = s.Wait() })
	if waitErr != nil {
		t.Fatalf("Wait() = %v, want nil", waitErr)
	}
	// A repeated Wait must return the cached result.
	if again := s.Wait(); again != nil {
		t.Fatalf("second Wait() = %v, want nil", again)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
	if n, err := s.Read(make([]byte, 8)); n != 0 || !errors.Is(err, ErrClosed) {
		t.Fatalf("Read after Close = %d, %v; want 0, ErrClosed", n, err)
	}
}

func TestLiveExitCode(t *testing.T) {
	requireLive(t)
	s := startLive(t, Config{Command: []string{"cmd.exe", "/c", "exit", "42"}})
	defer s.Close()

	pump := readPump(s)
	pump.waitEOF(t, 30*time.Second)

	var waitErr error
	await(t, 30*time.Second, "Wait", func() { waitErr = s.Wait() })
	var exitErr *ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("Wait() = %v, want *ExitError", waitErr)
	}
	if exitErr.Code != 42 {
		t.Fatalf("ExitError.Code = %d, want 42", exitErr.Code)
	}
}

func TestLiveInteractiveWriteAndRead(t *testing.T) {
	requireLive(t)
	s := startLive(t, Config{Command: []string{"cmd.exe", "/d", "/q"}, Cols: 80, Rows: 24})
	defer s.Close()

	pump := readPump(s)
	if _, err := s.Write([]byte("ver\r\n")); err != nil {
		t.Fatalf("Write(ver): %v", err)
	}
	// "Microsoft Windows" is printed by cmd.exe itself, so it proves the child
	// read our keyboard input and its stdout reached us.
	pump.waitFor(t, "Microsoft Windows", 20*time.Second)

	if _, err := s.Write([]byte("exit\r\n")); err != nil {
		t.Fatalf("Write(exit): %v", err)
	}
	pump.waitEOF(t, 20*time.Second)

	var waitErr error
	await(t, 20*time.Second, "Wait", func() { waitErr = s.Wait() })
	if waitErr != nil {
		t.Fatalf("Wait() = %v, want nil", waitErr)
	}
}

func TestLiveResize(t *testing.T) {
	requireLive(t)
	// ping gives the test a process that stays alive while we resize.
	s := startLive(t, Config{Command: []string{"cmd.exe", "/c", "ping", "-n", "10", "127.0.0.1"}, Cols: 80, Rows: 24})
	defer s.Close()

	if err := s.Resize(120, 40); err != nil {
		t.Fatalf("Resize(120, 40): %v", err)
	}
	if err := s.Resize(100, 50); err != nil {
		t.Fatalf("Resize(100, 50): %v", err)
	}
	if err := s.Resize(0, 50); err == nil {
		t.Fatal("Resize(0, 50) = nil, want an error")
	}

	var closeErr error
	await(t, 20*time.Second, "Close", func() { closeErr = s.Close() })
	if closeErr != nil {
		t.Fatalf("Close() = %v, want nil", closeErr)
	}
	// Close terminates the still running child, so Wait reports a non-zero
	// exit code through *ExitError.
	var waitErr error
	await(t, 20*time.Second, "Wait", func() { waitErr = s.Wait() })
	var exitErr *ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("Wait() after forced Close = %v, want *ExitError", waitErr)
	}
}

func TestLiveCwdAndEnv(t *testing.T) {
	requireLive(t)
	dir := t.TempDir()
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.IndexByte(kv, '=') > 0 {
			env = append(env, kv)
		}
	}
	env = append(env, "LUMEN_CONPTY_TEST=live-value")

	s := startLive(t, Config{
		Command: []string{"cmd.exe", "/c", "cd & echo %LUMEN_CONPTY_TEST%"},
		Cwd:     dir,
		Env:     env,
		Cols:    80,
		Rows:    24,
	})
	defer s.Close()

	pump := readPump(s)
	out := pump.waitEOF(t, 30*time.Second)
	if !bytes.Contains(out, []byte("live-value")) {
		t.Fatalf("output %q does not contain the child env value", out)
	}
	if !strings.Contains(strings.ToLower(string(out)), strings.ToLower(dir)) {
		t.Fatalf("output %q does not contain working directory %q", out, dir)
	}

	var waitErr error
	await(t, 30*time.Second, "Wait", func() { waitErr = s.Wait() })
	if waitErr != nil {
		t.Fatalf("Wait() = %v, want nil", waitErr)
	}
}

func TestLiveDefaultConfigAndForcedClose(t *testing.T) {
	requireLive(t)
	// An empty Config must start the default shell.
	s := startLive(t, Config{})
	if pid := s.Pid(); pid <= 0 {
		t.Fatalf("Pid() = %d, want > 0", pid)
	}
	if err := s.Resize(132, 43); err != nil {
		t.Fatalf("Resize(132, 43): %v", err)
	}
	var closeErr error
	await(t, 20*time.Second, "Close", func() { closeErr = s.Close() })
	if closeErr != nil {
		t.Fatalf("Close() = %v, want nil", closeErr)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
	var waitErr error
	await(t, 20*time.Second, "Wait", func() { waitErr = s.Wait() })
	var exitErr *ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("Wait() after forced Close = %v, want *ExitError", waitErr)
	}
}

// TestLiveShellCommandLineQuotes is the end-to-end regression test for the
// quoting bug: the raw command line path must let cmd.exe see the quotes the
// user typed instead of the C runtime escaped \" form it cannot parse.
func TestLiveShellCommandLineQuotes(t *testing.T) {
	requireLive(t)
	line := ShellCommandLine("cmd.exe", `echo "hi there"`)
	s := startLive(t, Config{Command: []string{"cmd.exe"}, CommandLine: line, Cols: 80, Rows: 24})
	defer s.Close()

	pump := readPump(s)
	out := pump.waitEOF(t, 30*time.Second)
	if !bytes.Contains(out, []byte(`"hi there"`)) {
		t.Fatalf("output %q does not contain the quoted text %q", out, `"hi there"`)
	}
	if bytes.Contains(out, []byte(`\"hi there\"`)) {
		t.Fatalf("output %q contains C runtime escaped quotes, the raw path regressed", out)
	}

	var waitErr error
	await(t, 30*time.Second, "Wait", func() { waitErr = s.Wait() })
	if waitErr != nil {
		t.Fatalf("Wait() = %v, want nil", waitErr)
	}
}

// TestLiveShellCommandLineCwd runs a raw shell line in a Unix-style path with
// spaces, which the argv path used to mangle as well.
func TestLiveShellCommandLineCwd(t *testing.T) {
	requireLive(t)
	dir := t.TempDir()
	// `cd` prints the resolved directory, so the test sees the working folder
	// even though cmd.exe normalises the case and separators.
	line := ShellCommandLine("cmd.exe", "cd")
	s := startLive(t, Config{Command: []string{"cmd.exe"}, CommandLine: line, Cwd: dir, Cols: 80, Rows: 24})
	defer s.Close()

	pump := readPump(s)
	out := pump.waitEOF(t, 30*time.Second)
	if !strings.Contains(strings.ToLower(string(out)), strings.ToLower(dir)) {
		t.Fatalf("output %q does not contain working directory %q", out, dir)
	}
}

// TestLiveCloseWhileReadBlocked covers the teardown contract: Close must
// unblock a reader that is stuck in ReadFile and must not leave it reading a
// released handle.
func TestLiveCloseWhileReadBlocked(t *testing.T) {
	requireLive(t)
	// An interactive cmd.exe prints a prompt and then produces no output, so
	// the pump is guaranteed to sit inside ReadFile.
	s := startLive(t, Config{Command: []string{"cmd.exe", "/d", "/q"}, Cols: 80, Rows: 24})
	pump := readPump(s)
	pump.waitFor(t, ">", 20*time.Second) // prompt seen: the next Read blocks

	var closeErr error
	await(t, 20*time.Second, "Close while a Read is blocked", func() { closeErr = s.Close() })
	if closeErr != nil {
		t.Fatalf("Close() = %v, want nil", closeErr)
	}
	// Read itself must have returned by now (cancelled ReadFile).
	await(t, 20*time.Second, "blocked Read to return", func() {
		select {
		case <-pump.done:
		case <-time.After(10 * time.Second):
		}
	})
	select {
	case <-pump.done:
	default:
		t.Fatal("the blocked Read did not return after Close")
	}
	if _, err := pump.snapshot(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, ErrClosed) {
		t.Fatalf("blocked Read after Close = %v, want io.EOF or ErrClosed", err)
	}
	// Close is idempotent, and reads on the closed session keep failing.
	if err := s.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
	if n, err := s.Read(make([]byte, 8)); n != 0 || !errors.Is(err, ErrClosed) {
		t.Fatalf("Read after Close = %d, %v; want 0, ErrClosed", n, err)
	}
}
