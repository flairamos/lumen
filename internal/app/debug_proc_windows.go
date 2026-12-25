//go:build windows

package app

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// debugJob is a kill-on-close Windows job object that owns the adapter and
// every process it spawns (including the compiled debuggee). Zero means no job
// is held.
type debugJob windows.Handle

// debugHideWindow keeps the console adapter from flashing a console window
// when the GUI editor launches it.
func debugHideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// debugNewKillJob puts cmd into a Windows job object that kills every process
// in it when the handle is closed. The adapter starts the debuggee as a child,
// so closing the job during teardown reliably kills __debug_bin*.exe even when
// the DAP disconnect failed. It returns 0 when a job cannot be created (for
// example when the current process is already in a restrictive job);
// debugTerminateProcessTree then falls back to taskkill /T.
func debugNewKillJob(cmd *exec.Cmd) debugJob {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		uint32(windows.JobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	// AssignProcessToJobObject needs a process handle, not a pid.
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return debugJob(job)
}

// debugTerminateProcessTree force-kills cmd and every process it spawned. The
// job handle (when non-zero) is consumed. taskkill /T runs before the parent is
// killed, otherwise Windows re-parents the children and /T can no longer find
// them.
func debugTerminateProcessTree(cmd *exec.Cmd, job debugJob) {
	if job != 0 {
		// KILL_ON_JOB_CLOSE terminates the adapter and every process it
		// spawned, including the debuggee, so no taskkill fallback is needed.
		if err := debugCloseJob(job); err == nil {
			return
		}
	}
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return
	}
	// Bound the fallback: a wedged taskkill must not freeze session teardown.
	ctx, cancel := context.WithTimeout(context.Background(), debugProcWait)
	defer cancel()
	kill := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	debugHideWindow(kill)
	_ = kill.Run()
	// The adapter may already be gone (taskkill /T then fails); make sure the
	// parent itself is dead as well.
	_ = cmd.Process.Kill()
}

// debugCloseJob closes the job handle, which also terminates every process in
// it because the job was created with KILL_ON_JOB_CLOSE.
func debugCloseJob(job debugJob) error {
	if job == 0 {
		return nil
	}
	return windows.CloseHandle(windows.Handle(job))
}
