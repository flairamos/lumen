//go:build windows

package app

import (
	"context"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// attachKillJob puts cmd into a Windows job object with KILL_ON_JOB_CLOSE.
// Closing the returned handle terminates the process and every child it
// spawned, so helpers such as git's hooks or gopls' build tools cannot linger
// after a timeout. It returns 0 when the job cannot be created, in which case
// callers still kill the direct child via the command context.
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
// function. When ctx is cancelled the whole process tree is terminated, not
// just the direct child.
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
