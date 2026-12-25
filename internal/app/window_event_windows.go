//go:build windows

package app

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// handlePlatformEvent consumes native view events that only exist on Windows.
// It reports whether ev was handled, in which case the caller skips the
// portable event switch.
func (a *App) handlePlatformEvent(ev event.Event) bool {
	e, ok := ev.(app.Win32ViewEvent)
	if !ok {
		return false
	}
	if e.Valid() {
		a.hwnd = e.HWND
		go a.fitNativeWindow(e.HWND)
		go installWindowIcon(e.HWND)
	}
	return true
}
