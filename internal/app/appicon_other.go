//go:build !windows

package app

// installWindowIcon is a no-op outside Windows.
func installWindowIcon(hwnd uintptr) {}
