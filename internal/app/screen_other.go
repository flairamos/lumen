//go:build !windows

package app

type displayInfo struct {
	Valid                      bool
	WorkX, WorkY, WorkW, WorkH int
	Scale                      float32
}

func (d displayInfo) logical() (x, y, w, h int) { return 0, 0, 0, 0 }

func currentDisplay() displayInfo { return displayInfo{} }

func primaryDisplay() displayInfo { return displayInfo{} }

type w32rect struct{ Left, Top, Right, Bottom int32 }

func windowRects(hwnd uintptr) (outer, client w32rect, ok bool) {
	return outer, client, false
}

func moveWindowToMonitor(hwnd uintptr) {}

func isZoomed(hwnd uintptr) bool { return false }

func resizeWindow(hwnd uintptr, x, y, outerW, outerH int) {}

func maximizeWindow(hwnd uintptr) {}

func minimizeWindow(hwnd uintptr) {}

func windowScale(hwnd uintptr) float32 { return 1 }
