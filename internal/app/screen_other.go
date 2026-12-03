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

func minimizeWindow(hwnd uintptr) {}

func windowScale(hwnd uintptr) float32 { return 1 }
