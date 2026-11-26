//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

// browseInfo mirrors BROWSEINFOW from shlobj.h. The explicit padding is not
// needed on 64-bit Go because uintptr alignment matches the C struct, but the
// field order must stay identical.
type browseInfo struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

// pickFolderNative shows the Windows folder picker and returns the selected
// directory. It is intentionally called from a goroutine: SHBrowseForFolderW
// runs its own modal message loop and must not block Gio's render goroutine.
func pickFolderNative(owner uintptr) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ole32 := syscall.NewLazyDLL("ole32.dll")
	shell32 := syscall.NewLazyDLL("shell32.dll")
	coInitializeEx := ole32.NewProc("CoInitializeEx")
	coUninitialize := ole32.NewProc("CoUninitialize")
	coTaskMemFree := ole32.NewProc("CoTaskMemFree")
	browse := shell32.NewProc("SHBrowseForFolderW")
	getPath := shell32.NewProc("SHGetPathFromIDListW")

	// COINIT_APARTMENTTHREADED. A failure (e.g. COM already initialized with a
	// different model) is non-fatal for SHBrowseForFolderW.
	hr, _, _ := coInitializeEx.Call(0, 2)
	if hr == 0 {
		defer coUninitialize.Call()
	}

	title, _ := syscall.UTF16PtrFromString("选择工作区文件夹")
	display := make([]uint16, 260)
	bi := browseInfo{
		hwndOwner:      owner,
		pszDisplayName: &display[0],
		lpszTitle:      title,
		ulFlags:        0x00000001 | 0x00000010 | 0x00000040, // RETURNONLYFSDIRS | EDITBOX | NEWDIALOGSTYLE
	}
	pidl, _, _ := browse.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer coTaskMemFree.Call(pidl)

	buf := make([]uint16, 1024)
	ok, _, _ := getPath.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
