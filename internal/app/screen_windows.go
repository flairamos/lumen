//go:build windows

package app

import (
	"syscall"
	"unsafe"
)

// displayInfo describes the work area of the monitor under the mouse cursor.
type displayInfo struct {
	Valid                      bool
	WorkX, WorkY, WorkW, WorkH int // physical pixels
	Scale                      float32
}

func (d displayInfo) logical() (x, y, w, h int) {
	s := d.Scale
	if s < 0.5 || s > 8 {
		s = 1
	}
	return int(float32(d.WorkX) / s), int(float32(d.WorkY) / s),
		int(float32(d.WorkW) / s), int(float32(d.WorkH) / s)
}

// currentDisplay reports the cursor monitor physical work area and DPI.
func currentDisplay() displayInfo {
	type point struct{ X, Y int32 }
	type rect struct{ Left, Top, Right, Bottom int32 }
	type monitorInfo struct {
		Size    uint32
		Monitor rect
		Work    rect
		Flags   uint32
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	shcore := syscall.NewLazyDLL("shcore.dll")
	getCur := user32.NewProc("GetCursorPos")
	monPoint := user32.NewProc("MonitorFromPoint")
	getMon := user32.NewProc("GetMonitorInfoW")
	getDpi := shcore.NewProc("GetDpiForMonitor")
	var p point
	if ok, _, _ := getCur.Call(uintptr(unsafe.Pointer(&p))); ok == 0 {
		return displayInfo{}
	}
	const monitorDefaultToNearest = 2
	packed := uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32
	mon, _, _ := monPoint.Call(packed, monitorDefaultToNearest)
	if mon == 0 {
		return displayInfo{}
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := getMon.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return displayInfo{}
	}
	scale := float32(1)
	const mdtEffectiveDPI = 0
	var dx, dy uint32
	if r, _, _ := getDpi.Call(mon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
		scale = float32(dx) / 96
	}
	return displayInfo{
		Valid: true,
		WorkX: int(mi.Work.Left), WorkY: int(mi.Work.Top),
		WorkW: int(mi.Work.Right - mi.Work.Left),
		WorkH: int(mi.Work.Bottom - mi.Work.Top),
		Scale: scale,
	}
}

// win32 window helpers -----------------------------------------------------

type w32rect struct{ Left, Top, Right, Bottom int32 }

var (
	user32dll         = syscall.NewLazyDLL("user32.dll")
	procGetWindowRect = user32dll.NewProc("GetWindowRect")
	procGetClientRect = user32dll.NewProc("GetClientRect")
	procSetWindowPos  = user32dll.NewProc("SetWindowPos")
	procShowWindow    = user32dll.NewProc("ShowWindow")
	procSendMessage   = user32dll.NewProc("SendMessageW")
)

func windowRects(hwnd uintptr) (outer, client w32rect, ok bool) {
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&outer))); r == 0 {
		return outer, client, false
	}
	if r, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client))); r == 0 {
		return outer, client, false
	}
	return outer, client, true
}

// moveWindowToMonitor centers the native window on the primary monitor,
// keeping its current size. Windows then sends WM_DPICHANGED and Gio learns
// the target monitor scale.
func moveWindowToMonitor(hwnd uintptr) {
	d := primaryDisplay()
	if !d.Valid || hwnd == 0 {
		return
	}
	outer, _, ok := windowRects(hwnd)
	if !ok {
		return
	}
	w, h := int(outer.Right-outer.Left), int(outer.Bottom-outer.Top)
	x := d.WorkX + (d.WorkW-w)/2
	y := d.WorkY + (d.WorkH-h)/2
	if x < d.WorkX {
		x = d.WorkX
	}
	if y < d.WorkY {
		y = d.WorkY
	}
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

func isZoomed(hwnd uintptr) bool {
	r, _, _ := procIsZoomed.Call(hwnd)
	return r != 0
}

const (
	swpNoSize     = 0x0001
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
)

var (
	procIsZoomed        = user32dll.NewProc("IsZoomed")
	procPostMessage     = user32dll.NewProc("PostMessageW")
	procGetDpiForWindow = user32dll.NewProc("GetDpiForWindow")
)

// windowScale is the effective DPI scale of the monitor currently hosting the
// window. State persistence uses it to store logical dp instead of physical
// pixels, which become wrong after a monitor or DPI change.
func windowScale(hwnd uintptr) float32 {
	if hwnd == 0 {
		return 1
	}
	if r, _, _ := procGetDpiForWindow.Call(hwnd); r > 0 {
		return float32(r) / 96
	}
	return 1
}

func resizeWindow(hwnd uintptr, x, y, outerW, outerH int) {
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(outerW), uintptr(outerH), swpNoZOrder|swpNoActivate)
}

func maximizeWindow(hwnd uintptr) {
	const (
		swMaximize   = 3
		wmSysCommand = 0x0112
		scMaximize   = 0xF030
	)
	// Send the system-menu command first: custom-decorated windows ignore
	// SW_MAXIMIZE until the frame has been recalculated by the system.
	procSendMessage.Call(hwnd, wmSysCommand, scMaximize, 0)
	procShowWindow.Call(hwnd, swMaximize)
}

// minimizeWindow iconifies the window; the taskbar entry restores it. A
// synchronous ShowWindow call can deadlock while Gio is inside a frame, so the
// system-menu command is posted instead.
func minimizeWindow(hwnd uintptr) {
	const (
		wmSysCommand = 0x0112
		scMinimize   = 0xF020
	)
	procPostMessage.Call(hwnd, wmSysCommand, scMinimize, 0)
}

// primaryDisplay reports the primary monitor physical work area and DPI. The
// initial window is placed there instead of the cursor monitor: a stale or
// disconnected secondary monitor can otherwise leave the window completely
// off-screen, which looks like the app failed to start.
func primaryDisplay() displayInfo {
	type rect struct{ Left, Top, Right, Bottom int32 }
	type monitorInfo struct {
		Size    uint32
		Monitor rect
		Work    rect
		Flags   uint32
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	shcore := syscall.NewLazyDLL("shcore.dll")
	monPoint := user32.NewProc("MonitorFromPoint")
	getMon := user32.NewProc("GetMonitorInfoW")
	getDpi := shcore.NewProc("GetDpiForMonitor")
	const monitorDefaultToPrimary = 1
	mon, _, _ := monPoint.Call(0, monitorDefaultToPrimary)
	if mon == 0 {
		return displayInfo{}
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := getMon.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return displayInfo{}
	}
	scale := float32(1)
	const mdtEffectiveDPI = 0
	var dx, dy uint32
	if r, _, _ := getDpi.Call(mon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
		scale = float32(dx) / 96
	}
	return displayInfo{
		Valid: true,
		WorkX: int(mi.Work.Left), WorkY: int(mi.Work.Top),
		WorkW: int(mi.Work.Right - mi.Work.Left), WorkH: int(mi.Work.Bottom - mi.Work.Top),
		Scale: scale,
	}
}
