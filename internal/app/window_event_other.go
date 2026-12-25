//go:build !windows

package app

import "gioui.org/io/event"

// handlePlatformEvent has no native view events to consume outside Windows.
func (a *App) handlePlatformEvent(event.Event) bool { return false }
