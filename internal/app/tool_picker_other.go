//go:build !windows

package app

func pickExecutableNative(owner uintptr) string { return "" }
