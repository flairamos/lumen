//go:build !windows

package main

// installWindowIcon is a no-op outside Windows.
func installWindowIcon(hwnd uintptr) {}
