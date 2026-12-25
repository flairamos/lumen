//go:build windows

package searchfiles

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// createNoWindow is CREATE_NO_WINDOW: the child gets a console with no window.
const createNoWindow = 0x08000000

// hiddenCommandContext builds a child process that never shows a console
// window. Lumen is built as windowsgui, so a console child has nothing to
// inherit and Windows would create a visible console for it, which disappears
// again the moment the short-lived rg / git helper exits. Without this the
// search sidebar flashed a command window on every debounced keystroke.
func hiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// hidesConsole reports whether cmd was built by hiddenCommandContext. Tests on
// Windows use it to pin every search helper to the hidden launch path.
func hidesConsole(cmd *exec.Cmd) bool {
	return cmd.SysProcAttr != nil && cmd.SysProcAttr.HideWindow &&
		cmd.SysProcAttr.CreationFlags&createNoWindow != 0
}

func attachKillJob(cmd *exec.Cmd) windows.Handle {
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
	return job
}

// startProcess starts cmd inside a kill-on-close job object and returns a wait
// function. Cancelling ctx or finishing the wait closes the job, killing any
// helper process the search child spawned instead of leaving it behind.
func startProcess(ctx context.Context, cmd *exec.Cmd) (func() error, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	job := attachKillJob(cmd)
	var closeOnce sync.Once
	closeJob := func() {
		closeOnce.Do(func() {
			if job != 0 {
				_ = windows.CloseHandle(job)
			}
		})
	}
	done := make(chan struct{})
	if job != 0 {
		go func() {
			select {
			case <-ctx.Done():
				closeJob()
			case <-done:
			}
		}()
	}
	return func() error {
		err := cmd.Wait()
		close(done)
		closeJob()
		return err
	}, nil
}
