//go:build windows

package main

import (
	"syscall"
	"testing"
	"unsafe"
)

// TestAppIconLoads proves the committed ICO is a valid Windows icon resource:
// LoadImageW parses the directory and decodes the requested 32x32 frame. This
// is the same API installWindowIcon uses, so a corrupt icon fails the test
// instead of silently leaving the taskbar with the default mark.
func TestAppIconLoads(t *testing.T) {
	user32 := syscall.NewLazyDLL("user32.dll")
	load := user32.NewProc("LoadImageW")
	destroy := user32.NewProc("DestroyIcon")
	path, err := syscall.UTF16PtrFromString("assets/icon.ico")
	if err != nil {
		t.Fatal(err)
	}
	const (
		imageIcon      = 1
		lrLoadFromFile = 0x00000010
		lrShared       = 0x00008000
	)
	h, _, callErr := load.Call(0, uintptr(unsafe.Pointer(path)), imageIcon, 32, 32, lrLoadFromFile|lrShared)
	if h == 0 {
		t.Fatalf("LoadImageW(icon.ico) failed: %v", callErr)
	}
	defer destroy.Call(h) //nolint:errcheck
}
