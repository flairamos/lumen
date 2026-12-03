package app

import (
	"os"
	"path/filepath"
	"runtime/debug"
)

// crashLogMaxSize is the size above which crash.log is rotated to crash.log.old.
const crashLogMaxSize = 1 << 20

// rotateCrashLog moves path to path+".old" when it has grown beyond
// crashLogMaxSize, so the crash log cannot grow without bound. It must run
// before the log file is opened for append: installCrashLog hands the
// descriptor to the runtime, so rotation has to happen while the path still
// points at the previous file. Any stale crash.log.old is removed first because
// os.Rename does not replace an existing destination on Windows.
func rotateCrashLog(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= crashLogMaxSize {
		return
	}

	oldPath := path + ".old"
	// Failing to remove the stale file only costs us this rotation; the log
	// simply keeps growing until the next attempt.
	_ = os.Remove(oldPath)
	_ = os.Rename(path, oldPath)
}

// installCrashLog routes otherwise invisible GUI panics and fatal runtime
// errors to %APPDATA%\lumen\crash.log. A windowsgui binary has no console, so
// without this a startup crash looks like the window simply disappearing.
// SetCrashOutput duplicates the descriptor, so the file can be closed here.
func installCrashLog() {
	dir := lumenStateDir()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "crash.log")
	rotateCrashLog(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		_ = f.Close()
		return
	}
	_ = f.Close()
}

// crashLogPath is the location described to the user when reporting a crash.
// writeCrashLine appends one diagnostic line to crash.log. It is used for
// non-panic fatal startup/window errors that would otherwise be invisible in a
// windowsgui binary.
func writeCrashLine(line string) {
	dir := lumenStateDir()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "crash.log")
	rotateCrashLog(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
}
