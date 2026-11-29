//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// openFileNameW mirrors OPENFILENAMEW from commdlg.h.
type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	Flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
}

// pickExecutableNative shows the common Windows file dialog. Call from a
// goroutine because the dialog runs its own modal message loop.
func pickExecutableNative(owner uintptr) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	comdlg32 := syscall.NewLazyDLL("comdlg32.dll")
	getOpenFileName := comdlg32.NewProc("GetOpenFileNameW")
	filterParts := []string{"Executable (*.exe)", "*.exe", "All files (*.*)", "*.*", ""}
	var filter []uint16
	for _, part := range filterParts {
		for _, r := range part {
			filter = append(filter, uint16(r))
		}
		filter = append(filter, 0)
	}
	file := make([]uint16, 32768)
	title, _ := syscall.UTF16PtrFromString("选择工具程序（例如 gopls.exe 或 dlv.exe）")
	initial := ""
	if home := os.Getenv("USERPROFILE"); home != "" {
		initial = filepath.Join(home, "Downloads")
	}
	initialPtr, _ := syscall.UTF16PtrFromString(initial)
	ofn := openFileNameW{
		lStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:       owner,
		lpstrFilter:     &filter[0],
		nFilterIndex:    1,
		lpstrFile:       &file[0],
		nMaxFile:        uint32(len(file)),
		lpstrInitialDir: initialPtr,
		lpstrTitle:      title,
		Flags:           0x00001000 | 0x00000800 | 0x00080000, // FILEMUSTEXIST | PATHMUSTEXIST | EXPLORER
	}
	ok, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(file)
}
