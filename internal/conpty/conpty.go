// Package conpty provides pseudo terminal (PTY) sessions for the built-in
// terminal.
//
// On Windows 10 version 1809 and later a Session is backed by a real ConPTY
// (CreatePseudoConsole) attached to a child process, so the child believes it
// is running on an interactive console and emits raw UTF-8/VT bytes. Every
// other platform reports ErrUnsupported.
package conpty

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
)

// Default terminal dimensions used when Config.Cols or Config.Rows is zero.
const (
	DefaultCols = 80
	DefaultRows = 24
)

// maxDimension is the largest size a Windows console can express: COORD
// coordinates are signed 16-bit values.
const maxDimension = 32767

var (
	// ErrUnsupported reports that pseudo terminals are unavailable on the
	// current platform. On Windows it is returned when the ConPTY entry points
	// (available since Windows 10 version 1809) cannot be found.
	ErrUnsupported = errors.New("conpty: pseudo terminal is not supported on this platform")

	// ErrClosed is returned by operations on a closed Session.
	ErrClosed = errors.New("conpty: session is closed")
)

// Config describes the process that runs inside a pseudo terminal.
type Config struct {
	// Command is the program to run and its arguments, like os/exec.Cmd.Args.
	// Command[0] is the executable; when it contains no path separator it is
	// resolved through PATH. An empty Command runs the default shell
	// (COMSPEC on Windows, cmd.exe as a fallback).
	Command []string

	// Cwd is the working directory of the child process. Empty inherits the
	// parent's working directory.
	Cwd string

	// Env is the child environment in "KEY=VALUE" form, like os/exec.Cmd.Env.
	// nil or empty inherits the parent environment; a non-nil, non-empty slice
	// replaces it completely. Duplicate keys (compared case-insensitively, as
	// Windows does) keep the last value.
	Env []string

	// Cols and Rows are the initial terminal size. Zero selects
	// DefaultCols/DefaultRows; other non-positive values are invalid.
	Cols, Rows int
}

// ExitError reports that the session process exited with a non-zero code.
type ExitError struct {
	Code uint32
}

// Error implements the error interface.
func (e *ExitError) Error() string {
	return fmt.Sprintf("conpty: process exited with status %d", e.Code)
}

// applyDefaults fills in zero values of c and defensively copies Command.
func applyDefaults(c Config) Config {
	if len(c.Command) == 0 {
		shell := os.Getenv("COMSPEC")
		if shell == "" {
			shell = "cmd.exe"
		}
		c.Command = []string{shell}
	} else {
		c.Command = append([]string(nil), c.Command...)
	}
	if c.Cols == 0 {
		c.Cols = DefaultCols
	}
	if c.Rows == 0 {
		c.Rows = DefaultRows
	}
	return c
}

// validate checks a Config that already went through applyDefaults.
func (c Config) validate() error {
	if len(c.Command) == 0 || c.Command[0] == "" {
		return errors.New("conpty: Config.Command must name an executable")
	}
	return validateDimensions(c.Cols, c.Rows)
}

// validateDimensions reports whether cols and rows can be expressed as COORD.
func validateDimensions(cols, rows int) error {
	if cols < 1 || cols > maxDimension {
		return fmt.Errorf("conpty: invalid column count %d (want 1-%d)", cols, maxDimension)
	}
	if rows < 1 || rows > maxDimension {
		return fmt.Errorf("conpty: invalid row count %d (want 1-%d)", rows, maxDimension)
	}
	return nil
}

// buildCommandLine joins args into a Windows command line, quoting each
// element with quoteWindowsArg.
func buildCommandLine(args []string) string {
	var b strings.Builder
	for i, arg := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(quoteWindowsArg(arg))
	}
	return b.String()
}

// quoteWindowsArg quotes or escapes arg following the Microsoft C runtime
// command line parsing rules:
//
//   - arguments are wrapped in double quotes when they contain whitespace or
//     a double quote;
//   - a run of N backslashes followed by a double quote becomes 2*N
//     backslashes plus an escaped quote (N backslashes plus a literal quote
//     when N is odd);
//   - backslashes before the closing quote are doubled.
func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	var b strings.Builder
	b.Grow(len(arg) + 2)
	b.WriteByte('"')
	backslashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			backslashes++
			b.WriteByte('\\')
		case '"':
			// The N already-written backslashes must end up doubled (2*N),
			// plus the one that escapes the quote itself (2*N+1).
			for i := 0; i <= backslashes; i++ {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
		default:
			backslashes = 0
			b.WriteRune(r)
		}
	}
	// Backslashes immediately before the closing quote must be doubled.
	for i := 0; i < backslashes; i++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

// buildEnvBlock converts env into the UTF-16, double-NUL-terminated block
// CreateProcessW expects. A nil result means "inherit the parent
// environment". Keys are deduplicated case-insensitively (last value wins) and
// sorted, as Windows expects.
//
// Hidden drive variables of the form "=C:=C:\dir" (present in the process
// environment block and therefore in os.Environ's output) are preserved; they
// use a second '=' as separator.
func buildEnvBlock(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return nil, nil
	}
	type entry struct {
		key string
		kv  string
	}
	entries := make([]entry, 0, len(env))
	index := make(map[string]int, len(env))
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			return nil, fmt.Errorf("conpty: invalid environment entry %q (want KEY=VALUE)", kv)
		}
		if eq == 0 {
			// "=C:=C:\dir": find the separator after the drive letter.
			next := strings.IndexByte(kv[1:], '=')
			if next <= 0 {
				return nil, fmt.Errorf("conpty: invalid environment entry %q (want KEY=VALUE)", kv)
			}
			eq = next + 1
		}
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, fmt.Errorf("conpty: environment entry %q contains a NUL byte", kv)
		}
		key := strings.ToUpper(kv[:eq])
		if i, ok := index[key]; ok {
			entries[i].kv = kv
			continue
		}
		index[key] = len(entries)
		entries = append(entries, entry{key: key, kv: kv})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	block := make([]uint16, 0, len(entries)*8+1)
	for _, e := range entries {
		block = append(block, utf16.Encode([]rune(e.kv))...)
		block = append(block, 0)
	}
	block = append(block, 0) // extra terminator: the block ends with two NULs.
	return block, nil
}
