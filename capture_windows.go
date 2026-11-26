//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// captureWindowPNG saves the client area of this process's Lumen window to
// path. It is used by -screenshot so documentation shots need no external
// tooling. The window is raised first; the pixels are then copied from the
// desktop DC at the client origin. Gio renders through Direct3D, so
// PrintWindow only returns a partially painted surface on some drivers.
func captureWindowPNG(path string) error {
	hwnd, err := findOwnWindow()
	if err != nil {
		return err
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	gdi32 := syscall.NewLazyDLL("gdi32.dll")
	showWindow := user32.NewProc("ShowWindow")
	setForeground := user32.NewProc("SetForegroundWindow")
	setWindowPos := user32.NewProc("SetWindowPos")
	getClientRect := user32.NewProc("GetClientRect")
	clientToScreen := user32.NewProc("ClientToScreen")
	getDC := user32.NewProc("GetDC")
	releaseDC := user32.NewProc("ReleaseDC")
	createCompatibleDC := gdi32.NewProc("CreateCompatibleDC")
	createCompatibleBitmap := gdi32.NewProc("CreateCompatibleBitmap")
	selectObject := gdi32.NewProc("SelectObject")
	bitBlt := gdi32.NewProc("BitBlt")
	getDIBits := gdi32.NewProc("GetDIBits")
	deleteObject := gdi32.NewProc("DeleteObject")
	deleteDC := gdi32.NewProc("DeleteDC")

	type rect struct{ Left, Top, Right, Bottom int32 }
	type point struct{ X, Y int32 }

	showWindow.Call(hwnd, 9) // SW_RESTORE
	// HWND_TOPMOST = -1, SWP_NOMOVE|SWP_NOSIZE|SWP_SHOWWINDOW
	setWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, 0x0003)
	setForeground.Call(hwnd)
	time.Sleep(300 * time.Millisecond)

	var cr rect
	getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	cw, ch := int(cr.Right-cr.Left), int(cr.Bottom-cr.Top)
	if cw <= 0 || ch <= 0 {
		return fmt.Errorf("window has no client area")
	}
	origin := point{}
	clientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin)))

	screenDC, _, _ := getDC.Call(0)
	if screenDC == 0 {
		return fmt.Errorf("getDC failed")
	}
	defer releaseDC.Call(0, screenDC)
	memDC, _, _ := createCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return fmt.Errorf("createCompatibleDC failed")
	}
	defer deleteDC.Call(memDC)
	bitmap, _, _ := createCompatibleBitmap.Call(screenDC, uintptr(cw), uintptr(ch))
	if bitmap == 0 {
		return fmt.Errorf("createCompatibleBitmap failed")
	}
	defer deleteObject.Call(bitmap)
	old, _, _ := selectObject.Call(memDC, bitmap)
	defer selectObject.Call(memDC, old)

	const srcCopy = 0x00CC0020
	if ok, _, _ := bitBlt.Call(memDC, 0, 0, uintptr(cw), uintptr(ch),
		screenDC, uintptr(origin.X), uintptr(origin.Y), srcCopy); ok == 0 {
		return fmt.Errorf("bitBlt failed")
	}

	// Negative height requests a top-down DIB matching our row loop.
	bi := make([]byte, 44)
	binary.LittleEndian.PutUint32(bi[0:], 40)
	binary.LittleEndian.PutUint32(bi[4:], uint32(cw))
	binary.LittleEndian.PutUint32(bi[8:], uint32(int32(-ch)))
	binary.LittleEndian.PutUint16(bi[12:], 1)
	binary.LittleEndian.PutUint16(bi[14:], 32)
	binary.LittleEndian.PutUint32(bi[20:], uint32(cw*ch*4))
	pixels := make([]byte, cw*ch*4)
	if n, _, _ := getDIBits.Call(memDC, bitmap, 0, uintptr(ch), uintptr(unsafe.Pointer(&pixels[0])),
		uintptr(unsafe.Pointer(&bi[0])), 0); n == 0 {
		return fmt.Errorf("getDIBits failed")
	}
	img := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			o := (y*cw + x) * 4
			img.SetNRGBA(x, y, color.NRGBA{R: pixels[o+2], G: pixels[o+1], B: pixels[o], A: 0xff})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func findOwnWindow() (uintptr, error) {
	user32 := syscall.NewLazyDLL("user32.dll")
	enumWindows := user32.NewProc("EnumWindows")
	getWindowThreadProcessId := user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible := user32.NewProc("IsWindowVisible")
	getWindowTextW := user32.NewProc("GetWindowTextW")
	getWindowTextLengthW := user32.NewProc("GetWindowTextLengthW")

	pid := uint32(os.Getpid())
	var found uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		var p uint32
		getWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&p)))
		if p != pid {
			return 1
		}
		if ok, _, _ := isWindowVisible.Call(hwnd); ok == 0 {
			return 1
		}
		n, _, _ := getWindowTextLengthW.Call(hwnd)
		buf := make([]uint16, n+1)
		getWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
		title := syscall.UTF16ToString(buf)
		if len(title) >= 5 && title[:5] == "Lumen" {
			found = hwnd
			return 0
		}
		return 1
	})
	enumWindows.Call(cb, 0)
	if found == 0 {
		return 0, fmt.Errorf("lumen window not found")
	}
	return found, nil
}
