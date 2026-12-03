//go:build windows

package app

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// pickFileNative shows the common Open dialog for a single source file. Like
// the folder picker it must run on a locked OS thread from a goroutine because
// the dialog runs a nested modal message loop.
func pickFileNative(owner uintptr, initialDir string) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	comdlg32 := syscall.NewLazyDLL("comdlg32.dll")
	getOpenFileName := comdlg32.NewProc("GetOpenFileNameW")
	filterParts := []string{
		"Go files (*.go)", "*.go",
		"Source and config (*.go;*.mod;*.sum;*.json;*.yaml;*.yml;*.toml;*.md)",
		"*.go;*.mod;*.sum;*.json;*.yaml;*.yml;*.toml;*.md",
		"All files (*.*)", "*.*", "",
	}
	var filter []uint16
	for _, part := range filterParts {
		for _, r := range part {
			filter = append(filter, uint16(r))
		}
		filter = append(filter, 0)
	}
	file := make([]uint16, 32768)
	title, _ := syscall.UTF16PtrFromString("打开文件")
	if initialDir == "" {
		if home := os.Getenv("USERPROFILE"); home != "" {
			initialDir = home
		}
	}
	initialPtr, _ := syscall.UTF16PtrFromString(initialDir)
	ofn := openFileNameW{
		lStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:       owner,
		lpstrFilter:     &filter[0],
		nFilterIndex:    1,
		lpstrFile:       &file[0],
		nMaxFile:        uint32(len(file)),
		lpstrInitialDir: initialPtr,
		lpstrTitle:      title,
		Flags:           0x00001000 | 0x00000800 | 0x00080000 | 0x00000004, // FILEMUSTEXIST | PATHMUSTEXIST | EXPLORER | HIDEREADONLY
	}
	ok, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if ok == 0 {
		return ""
	}
	path := syscall.UTF16ToString(file)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return path
}
