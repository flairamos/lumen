//go:build windows

package app

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed assets/icon.ico
var appIconICO []byte

var windowIconOnce sync.Once

// installWindowIcon gives the frameless window the Lumen mark in the taskbar,
// Alt+Tab and the window menu. Windows takes small and large icons separately.
func installWindowIcon(hwnd uintptr) {
	windowIconOnce.Do(func() { installWindowIconNow(hwnd) })
}

func installWindowIconNow(hwnd uintptr) {
	if hwnd == 0 || len(appIconICO) == 0 {
		return
	}
	// Per-process name: two Lumen instances must not overwrite each other's
	// temporary icon file while LoadImage reads it.
	path := filepath.Join(os.TempDir(), fmt.Sprintf("lumen-app-icon-%d.ico", os.Getpid()))
	if err := os.WriteFile(path, appIconICO, 0o644); err != nil {
		return
	}
	defer os.Remove(path)
	user32 := syscall.NewLazyDLL("user32.dll")
	loadImage := user32.NewProc("LoadImageW")
	sendMessage := user32.NewProc("SendMessageW")
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	const (
		imageIcon      = 1
		lrLoadFromFile = 0x00000010
		lrShared       = 0x00008000
		wmSetIcon      = 0x0080
		iconSmall      = 0
		iconBig        = 1
	)
	load := func(size uintptr) uintptr {
		h, _, _ := loadImage.Call(0, uintptr(unsafe.Pointer(pathPtr)), imageIcon,
			size, size, lrLoadFromFile|lrShared)
		return h
	}
	hSmall := load(16)
	hBig := load(32)
	if hSmall == 0 {
		hSmall = hBig
	}
	if hBig == 0 {
		hBig = hSmall
	}
	if hSmall != 0 {
		sendMessage.Call(hwnd, wmSetIcon, iconSmall, hSmall)
	}
	if hBig != 0 {
		sendMessage.Call(hwnd, wmSetIcon, iconBig, hBig)
	}
}
