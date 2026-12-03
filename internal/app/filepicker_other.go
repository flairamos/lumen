//go:build !windows

package app

func pickFileNative(owner uintptr, initialDir string) string {
	_ = owner
	_ = initialDir
	return ""
}
