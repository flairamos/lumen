//go:build windows

package main

import "syscall"

// enableHighDPI opts the process into per-monitor DPI awareness before the
// first window or monitor query. Without it Windows virtualizes metrics: the
// app would see a 2880x1800-pixel window as 1440x900, and screenshots would
// capture only a scaled half of it.
func enableHighDPI() {
	user32 := syscall.NewLazyDLL("user32.dll")
	setCtx := user32.NewProc("SetProcessDpiAwarenessContext")
	const perMonitorAwareV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	if r, _, _ := setCtx.Call(perMonitorAwareV2); r != 0 {
		return
	}
	setAware := user32.NewProc("SetProcessDPIAware")
	if setAware.Find() == nil {
		_, _, _ = setAware.Call()
	}
}
